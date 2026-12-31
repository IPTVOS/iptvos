package mailer

import (
	"errors"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"regexp"
	"strings"
)

// Failure: why a message did not go out.
type Failure int

const (
	FailMessage   Failure = iota // this message was not taken, for now or for its text
	FailRecipient                // the address is refused for good
	FailServer                   // the mail server or its settings: every message would fail
	FailUnclear                  // sent, but the answer was lost: it may have arrived
)

type failure struct {
	error
	kind Failure
}

func (f *failure) Unwrap() error { return f.error }

func fail(kind Failure, err error) error { return &failure{err, kind} }

// FailureOf says which kind of failure an error of Send, SendID or SendWith is.
func FailureOf(err error) Failure {
	var f *failure
	var limit *RateLimitError
	switch {
	case errors.As(err, &f):
		return f.kind
	case errors.As(err, &limit):
		return FailServer
	}
	return FailMessage
}

var (
	enhancedCode = regexp.MustCompile(`^[245]\.(\d{1,3}\.\d{1,3})\b`)
	quoted       = regexp.MustCompile(`<[^>]*>`)

	// what a server says about the panel's side: relaying, the sender, sign-in, block lists, sending limits
	serverText = regexp.MustCompile(`relay access denied|relaying (is )?(denied|not (allowed|permitted))|(unable|not (allowed|permitted)) to relay|relay (is )?(denied|prohibited|not (allowed|permitted))|` +
		`\bsender\b|authenticat(ion|e) (is )?(required|first)|allowed rcpthosts|` +
		`client host|blocked using|black ?list|block ?list|dnsbl|\brbl\b|spamhaus|(\d+\.\d+\.\d+\.\d+\]?|\b(ip|host|client|server))\b.{0,60}\b(listed|blocked)\b|` +
		`(sending|daily|hourly|rate) (quota|limit)`)
	// what it says about a mailbox that takes no mail
	mailboxText = regexp.MustCompile(`(unknown|no such|invalid|disabled) (local )?(user|mailbox|recipient|account|address)|` +
		`\b(user|mailbox|recipient|account|address)\b.{0,60}\b(unknown|not found|unavailable|disabled|does ?n[o']t exist|not exist)\b`)
)

// answer is a mail server's reply without the addresses in it.
func answer(p *textproto.Error) (enhanced, text string) {
	if m := enhancedCode.FindStringSubmatch(p.Msg); m != nil {
		enhanced = m[1]
	}
	return enhanced, strings.ToLower(quoted.ReplaceAllString(p.Msg, ""))
}

// serverSide: the reply is about the server or the panel's use of it, not
// about this recipient or message.
func serverSide(p *textproto.Error) bool {
	enhanced, text := answer(p)
	switch enhanced { // RFC 3463, RFC 7505
	case "1.7", "1.8", "4.5", "4.6": // the sender, a limit, a loop
		return true
	case "1.1", "1.2", "1.3", "1.6", "1.10", "2.1", "2.2", "2.3": // the recipient, whatever the text names
		return false
	}
	return p.Code == 421 || p.Code == 530 || p.Code == 535 || serverText.MatchString(text)
}

// replyFailure sorts what came instead of an accepting answer.
func replyFailure(err error) error {
	var p *textproto.Error
	if !errors.As(err, &p) || serverSide(p) { // no reply: the connection
		return fail(FailServer, err)
	}
	return err
}

// rcptFailure sorts the answer to RCPT TO. Only one that names the mailbox
// is final: a wrong guess here takes a customer off the newsletter.
func rcptFailure(err error) error {
	err = replyFailure(err)
	var p *textproto.Error
	if FailureOf(err) != FailMessage || !errors.As(err, &p) || p.Code/100 != 5 {
		return err
	}
	switch enhanced, text := answer(p); enhanced {
	case "1.1", "1.2", "1.3", "1.6", "1.10", "2.1":
		return fail(FailRecipient, err)
	case "4.1":
		if strings.Contains(text, "recipient address rejected") {
			return fail(FailRecipient, err)
		}
	case "":
		if mailboxText.MatchString(text) {
			return fail(FailRecipient, err)
		}
	}
	return err
}

// post sends req. Without an answer the message may have arrived, unless
// there was no connection at all.
func post(req *http.Request) (*http.Response, error) {
	connected := false
	resp, err := resendClient.Do(req.WithContext(httptrace.WithClientTrace(req.Context(),
		&httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected = true }})))
	switch {
	case err == nil:
		return resp, nil
	case connected:
		return nil, fail(FailUnclear, err)
	}
	return nil, fail(FailServer, err)
}

// statusFailure sorts an API's error answer; recipient: it is about the address.
func statusFailure(status int, recipient bool, err error) error {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusBadGateway, status == http.StatusServiceUnavailable:
		return fail(FailServer, err)
	case status == http.StatusGatewayTimeout:
		return fail(FailUnclear, err)
	case recipient && status/100 == 4:
		return fail(FailRecipient, err)
	}
	return err
}
