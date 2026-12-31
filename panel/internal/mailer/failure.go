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

var enhancedCode = regexp.MustCompile(`^[45]\.(\d{1,3})\.\d{1,3}\b`)

// rcptFailure sorts the answer to RCPT TO: a mailbox that does not exist or
// is closed (RFC 3463: x.1, x.2), or a server that does not send for the
// panel (relaying, policy: x.7).
func rcptFailure(err error) error {
	var p *textproto.Error
	if !errors.As(err, &p) {
		return fail(FailServer, err) // the connection
	}
	subject := ""
	if m := enhancedCode.FindStringSubmatch(p.Msg); m != nil {
		subject = m[1]
	}
	switch {
	case p.Code == 530 || strings.Contains(strings.ToLower(p.Msg), "relay"):
		return fail(FailServer, err)
	case p.Code/100 != 5 || subject == "7":
		return err
	case subject == "1" || subject == "2" || (p.Code >= 550 && p.Code <= 553) || p.Code == 556:
		return fail(FailRecipient, err)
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
