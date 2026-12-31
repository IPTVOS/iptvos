package mailer

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/textproto"
)

// Problem names in a word why an e-mail was not sent, without what the mail
// server said ("" = something else): connect, tls, login or address (the sender or the recipient).
func Problem(err error) string {
	var said *textproto.Error
	var cert *tls.CertificateVerificationError
	var host x509.HostnameError
	var record tls.RecordHeaderError
	var plain noTLS
	var network net.Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &said):
		switch said.Code {
		case 530, 534, 535, 538:
			return "login"
		case 550, 551, 552, 553:
			return "address"
		}
		return ""
	case errors.As(err, &cert), errors.As(err, &host), errors.As(err, &record), errors.As(err, &plain):
		return "tls"
	case errors.As(err, &network):
		return "connect"
	}
	return ""
}

// noTLS: the server at host cannot encrypt.
type noTLS string

func (h noTLS) Error() string {
	return "SMTP server " + string(h) + " does not offer STARTTLS (encryption \"none\" is only for local test servers)"
}
