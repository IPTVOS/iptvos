package main

import (
	"crypto/tls"
	"crypto/x509"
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
		t.Run(fmt.Sprint(port), func(t *testing.T) {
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
				done <- smtpSink(c, fixture.TLS, port)
			}()
			c, err := net.Dial("tcp", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			m := accountMailer{Host: "example.com", Port: port, From: "merchant@example.test", User: "sender", Password: token(18)}
			msg := letter{To: "buyer@example.test", Subject: "Ödeme · 1", Text: ".one\nTwo: €"}
			err = m.submit(c, msg, true, &tls.Config{ServerName: m.Host, RootCAs: roots, MinVersion: tls.VersionTLS12})
			if sinkErr := <-done; sinkErr != nil {
				t.Fatal(sinkErr)
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
func smtpSink(c net.Conn, config *tls.Config, port int) error {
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
	for _, step := range [][2]string{{"EHLO ", "250-localhost\r\n250 AUTH PLAIN"}, {"AUTH PLAIN ", "235 ok"}, {"MAIL FROM:<merchant@example.test>", "250 ok"}, {"RCPT TO:<buyer@example.test>", "250 ok"}, {"DATA", "354 ok"}} {
		if err := expect(step[0], step[1]); err != nil {
			return err
		}
	}
	msg, err := mail.ReadMessage(p.DotReader())
	if err != nil {
		return err
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "Ödeme · 1" {
		return fmt.Errorf("subject")
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil || strings.TrimSpace(strings.ReplaceAll(string(body), "\r", "")) != ".one\nTwo: €" {
		return fmt.Errorf("body")
	}
	return p.PrintfLine("250 queued")
}
