package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

// A loopback sink, using Go's test fixture certificate. No external recipients.
func TestSellerSMTP(t *testing.T) {
	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	for _, port := range []int{465, 587} {
		for _, role := range []string{"merchant", "platform"} {
			for _, result := range []string{"ok", "bad-name", "untrusted", "temporary", "permanent", "lost"} {
				t.Run(fmt.Sprintf("%s/%d/%s", role, port, result), func(t *testing.T) {
					checkSMTPSubmission(t, fixture, roots, port, role, result)
				})
			}
		}
	}
}

func checkSMTPSubmission(t *testing.T, fixture *httptest.Server, roots *x509.CertPool, port int, role, result string) {
	t.Helper()
	from, to := "merchant@example.test", "buyer@example.test"
	if role == "platform" {
		from, to = "accounts@example.test", "operator@example.test"
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		done <- smtpSink(c, fixture.TLS, port, from, to, result)
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	m := accountMailer{Host: "example.com", Port: port, From: from, User: "sender", Password: token(18)}
	msg := letter{To: to, Subject: "Ödeme · 1", Text: ".one\nTwo: €"}
	cfg := &tls.Config{ServerName: m.Host, RootCAs: roots, MinVersion: tls.VersionTLS12}
	if result == "bad-name" {
		cfg.ServerName = "wrong.example.test"
	}
	if result == "untrusted" {
		cfg.RootCAs = x509.NewCertPool()
	}
	err = m.submit(c, msg, role == "merchant", cfg)
	c.Close()
	sinkErr := <-done
	if result == "bad-name" || result == "untrusted" {
		var verification *tls.CertificateVerificationError
		if !errors.As(err, &verification) || sinkErr == nil {
			t.Fatal("unverified TLS session")
		}
		return
	}
	if sinkErr != nil {
		t.Fatal(sinkErr)
	}
	switch result {
	case "ok":
		if err != nil {
			t.Fatal(err)
		}
	case "temporary", "permanent":
		var reply *textproto.Error
		if !errors.As(err, &reply) || permanentSMTP(err) != (result == "permanent") {
			t.Fatal("wrong error classification")
		}
	case "lost":
		if !errors.Is(err, errAmbiguousDelivery) {
			t.Fatal("missing acknowledgement treated as retryable")
		}
	}
}

func smtpSink(c net.Conn, config *tls.Config, port int, from, to, result string) error {
	secure := func() *textproto.Conn { return textproto.NewConn(tls.Server(c, config)) }
	var p *textproto.Conn
	if port == 465 {
		p = secure()
	} else {
		p = textproto.NewConn(c)
	}
	if err := p.PrintfLine("220 localhost"); err != nil {
		return err
	}
	expect := func(prefix, response string) error {
		line, err := p.ReadLine()
		if err != nil {
			return err
		}
		if !strings.HasPrefix(line, prefix) {
			return fmt.Errorf("expected %s", prefix)
		}
		return p.PrintfLine("%s", response)
	}
	if port == 587 {
		if err := expect("EHLO ", "250-localhost\r\n250 STARTTLS"); err != nil {
			return err
		}
		if err := expect("STARTTLS", "220 go"); err != nil {
			return err
		}
		p = secure()
	}
	for _, step := range [][2]string{{"EHLO ", "250-localhost\r\n250 AUTH PLAIN"}, {"AUTH PLAIN ", "235 ok"}, {"MAIL FROM:<" + from + ">", "250 ok"}, {"RCPT TO:<" + to + ">", "250 ok"}, {"DATA", "354 ok"}} {
		if err := expect(step[0], step[1]); err != nil {
			return err
		}
	}
	msg, err := mail.ReadMessage(p.DotReader())
	if err != nil {
		return err
	}
	sender := "<" + from + ">"
	if from == "accounts@example.test" {
		sender = "11Pay " + sender
	}
	if msg.Header.Get("From") != sender || msg.Header.Get("To") != "<"+to+">" {
		return errors.New("incorrect transport headers")
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "Ödeme · 1" {
		return fmt.Errorf("subject")
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil || strings.TrimSpace(strings.ReplaceAll(string(body), "\r", "")) != ".one\nTwo: €" {
		return fmt.Errorf("body")
	}
	switch result {
	case "temporary":
		return p.PrintfLine("451 try again")
	case "permanent":
		return p.PrintfLine("550 rejected")
	case "lost":
		return nil
	}
	return p.PrintfLine("250 queued")
}

func TestAccountMailRetries(t *testing.T) {
	for _, scenario := range []string{"temporary", "rejected", "lost", "expired", "mismatched-address", "disabled", "exhausted"} {
		t.Run(scenario, func(t *testing.T) {
			r, _, _ := consoleRig(t)
			now := time.Now().UTC().Truncate(time.Second)
			r.s.now = func() time.Time { return now }
			const recipient = "owner@example.test"
			attempts := 0
			r.s.console.mail = &accountMailer{Registration: true, send: func(_ context.Context, msg letter) error {
				if msg.To != recipient {
					t.Fatal("unexpected recipient")
				}
				attempts++
				switch scenario {
				case "rejected":
					return &textproto.Error{Code: 550}
				case "lost":
					return errAmbiguousDelivery
				}
				if attempts == 1 || scenario == "exhausted" {
					return &textproto.Error{Code: 451}
				}
				return nil
			}}
			const challenge = "signup/mailtest"
			link := emailChallenge{Kind: "signup", Email: recipient, Expires: now.Add(time.Hour)}
			if err := r.s.j.put(challenge, link); err != nil {
				t.Fatal(err)
			}
			if err := r.s.enqueueLetter("test", challenge, link.Expires, letter{To: recipient, Subject: "Test"}); err != nil {
				t.Fatal(err)
			}
			pump := func(want int, queued bool) {
				t.Helper()
				r.s.sendPending(t.Context())
				if attempts != want || (len(r.s.j.list("mail/")) != 0) != queued {
					t.Fatal("unexpected delivery attempts or queue state", attempts)
				}
			}
			if scenario == "rejected" || scenario == "lost" {
				pump(1, false)
				now = now.Add(time.Hour)
				pump(1, false)
				return
			}
			pump(1, true)
			if scenario == "exhausted" {
				for n := 1; n <= 4; n++ {
					now = now.Add(time.Minute*(1<<(n-1)) - time.Second)
					pump(n, true)
					now = now.Add(time.Second)
					pump(n+1, n < 4)
				}
				return
			}
			now = now.Add(59 * time.Second)
			pump(1, true)
			now = now.Add(time.Second)
			switch scenario {
			case "temporary":
				pump(2, false)
				return
			case "disabled":
				r.s.console.mail.Registration = false
			case "mismatched-address":
				link.Email = "replacement@example.test"
				if err := r.s.j.put(challenge, link); err != nil {
					t.Fatal(err)
				}
			case "expired":
				now = link.Expires
			}
			pump(1, false)
		})
	}
}

func TestAccountMailReplaced(t *testing.T) {
	r, guest, _ := consoleRig(t)
	now := time.Now().UTC().Truncate(time.Second)
	r.s.now = func() time.Time { return now }
	var attempts []string
	r.s.console.mail = &accountMailer{Registration: true, send: func(_ context.Context, msg letter) error {
		attempts = append(attempts, msg.Text)
		if len(attempts) == 1 {
			return &textproto.Error{Code: 451}
		}
		return nil
	}}
	request := func() { guest.call("signup", map[string]string{"email": "owner@example.test"}, 204) }
	request()
	r.s.sendPending(t.Context())
	if len(attempts) != 1 {
		t.Fatal("first send missing")
	}
	now = now.Add(30 * time.Second)
	request()
	if len(r.s.j.list("mail/")) != 1 {
		t.Fatal("duplicate queued during cooldown")
	}
	now = now.Add(time.Minute)
	request()
	r.s.sendPending(t.Context())
	if len(attempts) != 2 || attempts[0] == attempts[1] || len(r.s.j.list("mail/")) != 0 || len(r.s.j.list("challenge/")) != 1 {
		t.Fatal("replaced challenge delivered or left queued")
	}
}
