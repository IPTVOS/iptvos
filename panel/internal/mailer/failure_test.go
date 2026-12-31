package mailer

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// smtpServer answers one connection: replies by command (a missing one: 250);
// "." is the reply to the text, "" ends the connection without one.
func smtpServer(t *testing.T, replies map[string]string) Config {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		in := bufio.NewScanner(c)
		say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
		say("220 mail.example.test")
		text := false
		for in.Scan() {
			cmd, _, _ := strings.Cut(in.Text(), " ")
			if text && in.Text() != "." {
				continue
			}
			text = cmd == "DATA"
			reply, set := replies[cmd]
			switch {
			case set && reply == "":
				return
			case set:
				say(reply)
			case text:
				say("354 go on")
			default:
				say("250 ok")
			}
		}
	}()
	return Config{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, TLS: "none", From: "shop@example.test"}
}

func TestSMTPFailures(t *testing.T) {
	msg := Message{To: "a@example.test", Subject: "x", Text: "x"}
	for name, tc := range map[string]struct {
		replies map[string]string
		want    Failure
		ok      bool
	}{
		"sent":                           {nil, 0, true},
		"accepted, no answer to QUIT":    {map[string]string{"QUIT": ""}, 0, true},
		"no such mailbox":                {map[string]string{"RCPT": "550 5.1.1 no such user"}, FailRecipient, false},
		"mailbox closed, plain":          {map[string]string{"RCPT": "550 unknown user"}, FailRecipient, false},
		"mailbox closed, 554":            {map[string]string{"RCPT": "554 5.2.1 disabled"}, FailRecipient, false},
		"relaying denied":                {map[string]string{"RCPT": "550 5.7.1 relaying denied"}, FailServer, false},
		"relaying denied, plain":         {map[string]string{"RCPT": "550 relay not permitted"}, FailServer, false},
		"greylisted":                     {map[string]string{"RCPT": "450 4.2.0 later"}, FailMessage, false},
		"sender refused":                 {map[string]string{"MAIL": "550 5.1.8 bad sender"}, FailServer, false},
		"text refused":                   {map[string]string{".": "554 5.6.0 no"}, FailMessage, false},
		"answer to the text never comes": {map[string]string{".": ""}, FailUnclear, false},
	} {
		err := SendWith(context.Background(), smtpServer(t, tc.replies), msg)
		if (err == nil) != tc.ok || (err != nil && FailureOf(err) != tc.want) {
			t.Errorf("%s: %v (%d), want %d", name, err, FailureOf(err), tc.want)
		}
	}
	if err := SendWith(context.Background(), Config{Host: "127.0.0.1", Port: 1, TLS: "none", From: "shop@example.test"}, msg); FailureOf(err) != FailServer {
		t.Errorf("nobody listens: %v", err)
	}
	if err := SendWith(context.Background(), Config{Host: "127.0.0.1", Port: 1, From: "shop@example.test"}, Message{To: "nobody"}); FailureOf(err) != FailRecipient {
		t.Errorf("no address: %v", err)
	}
}

func TestAPIFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		provider string
		status   int // 0: the connection ends without an answer
		body     string
		want     Failure
	}{
		"plunk: no answer":           {"plunk", 0, "", FailUnclear},
		"plunk: half an answer":      {"plunk", 200, `{"success":tr`, FailUnclear},
		"plunk: address refused":     {"plunk", 422, `{"success":false,"error":{"message":"invalid","errors":[{"field":"to","message":"Invalid email"}]}}`, FailRecipient},
		"plunk: another field":       {"plunk", 422, `{"success":false,"error":{"message":"invalid","errors":[{"field":"from","message":"Invalid email"}]}}`, FailMessage},
		"plunk: wrong key":           {"plunk", 401, `{}`, FailServer},
		"plunk: down":                {"plunk", 502, `down`, FailServer},
		"plunk: timed out behind it": {"plunk", 504, `late`, FailUnclear},
		"plunk: too many":            {"plunk", 429, `{}`, FailServer},
		"resend: address refused":    {"resend", 422, "{\"name\":\"validation_error\",\"message\":\"Invalid `to` field.\"}", FailRecipient},
		"resend: another field":      {"resend", 422, "{\"name\":\"validation_error\",\"message\":\"Invalid `from` field.\"}", FailMessage},
		"resend: not verified":       {"resend", 403, `{"message":"The domain is not verified"}`, FailServer},
		"resend: no answer":          {"resend", 0, "", FailUnclear},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			if tc.status == 0 {
				panic(http.ErrAbortHandler)
			}
			w.Header().Set("Retry-After", strconv.Itoa(7))
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		cfg := Config{Provider: tc.provider, Host: srv.URL, APIKey: "k", From: "shop@example.test"}
		if tc.provider == "resend" {
			old := resendURL
			resendURL = srv.URL
			t.Cleanup(func() { resendURL = old })
		}
		_, err := New(cfg).SendID(context.Background(), Message{To: "a@example.test", Subject: "x", Text: "x"})
		srv.Close()
		if err == nil || FailureOf(err) != tc.want {
			t.Errorf("%s: %v (%d), want %d", name, err, FailureOf(err), tc.want)
		}
	}
	srv := httptest.NewServer(nil)
	srv.Close()
	if _, err := New(Config{Provider: "plunk", Host: srv.URL, APIKey: "k", From: "shop@example.test"}).SendID(context.Background(), Message{To: "a@example.test"}); FailureOf(err) != FailServer {
		t.Errorf("nobody listens: %v", err)
	}
	m := New(Config{Provider: "plunk", Host: srv.URL, APIKey: "k", From: "shop@example.test"})
	m.SetHooks(Hooks{Before: func(context.Context, Message) error { return io.EOF }})
	if _, err := m.SendID(context.Background(), Message{To: "a@example.test"}); FailureOf(err) != FailRecipient {
		t.Errorf("on the suppression list: %v", err)
	}
}
