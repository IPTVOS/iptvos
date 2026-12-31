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

// TestRecipientAnswers: only an answer that names the mailbox is final. What
// is about the sender, the panel's server or a quota is the server's.
func TestRecipientAnswers(t *testing.T) {
	for reply, want := range map[string]Failure{
		"550 5.1.1 <a@example.test>: Recipient address rejected: User unknown in relay recipient table": FailRecipient,
		"550 5.1.2 bad destination":                           FailRecipient,
		"550 5.1.3 bad address":                               FailRecipient,
		"550 5.1.6 moved":                                     FailRecipient,
		"556 5.1.10 null MX":                                  FailRecipient,
		"550 5.2.1 disabled":                                  FailRecipient,
		"550 5.4.1 Recipient address rejected: Access denied": FailRecipient,
		"550 5.4.1 no answer from host":                       FailMessage,
		"550 5.1.7 bad sender syntax":                         FailServer,
		"550 5.1.8 Sender address rejected":                   FailServer,
		"450 4.1.8 Sender address rejected: Domain not found": FailServer,
		"550 5.4.5 Daily sending quota exceeded":              FailServer,
		"550 5.4.6 routing loop":                              FailServer,
		"552 5.2.2 mailbox full":                              FailMessage,
		"552 5.2.3 message too large":                         FailMessage,
		"550 5.7.1 rejected by policy":                        FailMessage,
		"550 sender verify failed":                            FailServer,
		"550 Sender address does not exist":                   FailServer,
		"550 administrative prohibition":                      FailMessage,
		"554 5.7.1 Service unavailable; client host [192.0.2.7] blocked using bl.example.test": FailServer,
		"550 192.0.2.7 is listed at bl.example.test":                                           FailServer,
		"550 authentication required":                                                          FailServer,
		"530 5.7.0 authenticate first":                                                         FailServer,
		"553 sorry, that domain isn't in my list of allowed rcpthosts":                         FailServer,
		"554 5.7.1 <a@example.test>: Relay access denied":                                      FailServer,
		"454 4.7.1 <a@example.test>: Relay access denied":                                      FailServer,
		"550 5.7.1 Unable to relay":                                                            FailServer,
		"550 relaying denied":                                                                  FailServer,
		"550 relay not permitted":                                                              FailServer,
		"550 <relay@example.test> user unknown":                                                FailRecipient,
		"550 no such user here":                                                                FailRecipient,
		"550 unknown recipient":                                                                FailRecipient,
		"550 mailbox unavailable":                                                              FailRecipient,
		"550 account disabled":                                                                 FailRecipient,
		"550 that address does not exist":                                                      FailRecipient,
		"550 unknown error":                                                                    FailMessage,
		"554 transaction failed":                                                               FailMessage,
		"450 mailbox unavailable":                                                              FailMessage,
	} {
		err := SendWith(context.Background(), smtpServer(t, map[string]string{"RCPT": reply}), Message{To: "a@example.test", Subject: "x", Text: "x"})
		if err == nil || FailureOf(err) != want {
			t.Errorf("%s: %d, want %d", reply, FailureOf(err), want)
		}
	}
}

// TestServerGivesUp: the server ends the session or has a limit: nobody's try.
func TestServerGivesUp(t *testing.T) {
	for name, replies := range map[string]map[string]string{
		"421 to RCPT":            {"RCPT": "421 4.7.0 try again later"},
		"421 to DATA":            {"DATA": "421 closing"},
		"421 to the text":        {".": "421 4.7.0 too many"},
		"gone at DATA":           {"DATA": ""},
		"quota after the text":   {".": "550 5.4.5 Daily user sending limit exceeded"},
		"quota, plain":           {".": "550 sending quota exceeded"},
		"rate, for now":          {".": "451 4.7.1 rate limit exceeded"},
		"listed, after the text": {".": "554 5.7.1 client host [192.0.2.7] blocked using bl.example.test"},
		"RCPT without an answer": {"RCPT": ""},
	} {
		err := SendWith(context.Background(), smtpServer(t, replies), Message{To: "a@example.test", Subject: "x", Text: "x"})
		if err == nil || FailureOf(err) != FailServer {
			t.Errorf("%s: %v (%d)", name, err, FailureOf(err))
		}
	}
	// the connection is cut in the middle of a long text
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		in := bufio.NewReader(c)
		_, _ = io.WriteString(c, "220 mail.example.test\r\n")
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(line, "DATA") {
				_, _ = io.WriteString(c, "354 go on\r\n")
				_, _ = io.CopyN(io.Discard, in, 1000)
				_ = c.(*net.TCPConn).SetLinger(0)
				c.Close()
				return
			}
			_, _ = io.WriteString(c, "250 ok\r\n")
		}
	}()
	err = SendWith(context.Background(), Config{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, TLS: "none", From: "shop@example.test"},
		Message{To: "a@example.test", Subject: "x", Text: strings.Repeat("A long text. ", 2_000_000)})
	if err == nil || FailureOf(err) != FailServer {
		t.Errorf("cut in the middle of the text: %v (%d)", err, FailureOf(err))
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
