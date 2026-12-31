package mailer

import (
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"testing"
)

func TestProblem(t *testing.T) {
	for want, err := range map[string]error{
		"connect": fmt.Errorf("send: %w", &net.OpError{Op: "dial", Err: errors.New("connection refused")}),
		"login":   &textproto.Error{Code: 535, Msg: "authentication failed"},
		"address": &textproto.Error{Code: 550, Msg: "no such user"},
		"tls":     noTLS("mail.example.com"),
		"":        errors.New("resend: HTTP 500"),
	} {
		if got := Problem(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
	if Problem(nil) != "" || Problem(&textproto.Error{Code: 421}) != "" {
		t.Error("nothing to name")
	}
}
