// Package mailer sends transactional e-mail (password reset, invitations)
// over SMTP using only the standard library.
package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Config struct {
	Host string
	Port int
	User string
	Pass string
	From string // "IPTVOS <no-reply@example.com>"
	// TLS: "starttls" (default, port 587), "tls" (implicit, port 465) or
	// "none" (local catchers such as Mailpit only).
	TLS string
	// Provider "resend" or "plunk": the HTTP API with APIKey instead of SMTP
	// (Host is not needed then; with Plunk it can be a self-hosted API's URL).
	Provider string
	APIKey   string
}

// Mailer sends with the current configuration; the panel can change it at
// runtime (Settings › E-mail), otherwise it comes from SMTP_* in the environment.
type Mailer struct {
	cfg   atomic.Pointer[Config]
	hooks atomic.Pointer[Hooks]
	watch atomic.Pointer[func(msg Message, err error)]
}

// Watch learns how each message went (err nil: the mail server took it). A
// message the Before hook refused was not tried and is not told.
func (m *Mailer) Watch(f func(msg Message, err error)) { m.watch.Store(&f) }

// Hooks: Before may refuse a message (an address on the suppression list);
// After learns each message sent and the provider's id for it (a log the
// bounce and complaint webhooks are matched against).
type Hooks struct {
	Before func(ctx context.Context, msg Message) error
	After  func(ctx context.Context, msg Message, id string)
}

func (m *Mailer) SetHooks(h Hooks) { m.hooks.Store(&h) }

func (m *Mailer) before(ctx context.Context, msg Message) error {
	if h := m.hooks.Load(); h != nil && h.Before != nil {
		return h.Before(ctx, msg)
	}
	return nil
}

func (m *Mailer) after(ctx context.Context, msg Message, id string) {
	if h := m.hooks.Load(); h != nil && h.After != nil {
		h.After(ctx, msg, id)
	}
}

func New(cfg Config) *Mailer {
	m := &Mailer{}
	m.Set(cfg)
	return m
}

// Set replaces the configuration (the next mail uses it).
func (m *Mailer) Set(cfg Config) { m.cfg.Store(&cfg) }

func (m *Mailer) Config() Config { return *m.cfg.Load() }

func (m *Mailer) Enabled() bool {
	c := m.cfg.Load()
	if c.Provider == "resend" || c.Provider == "plunk" {
		return c.APIKey != "" && c.From != ""
	}
	return c.Host != "" && c.From != ""
}

type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
	// Optional: the sender shown (white label; the address stays SMTP_FROM),
	// where replies go and e-mail threading.
	FromName  string
	ReplyTo   string
	MessageID string // without angle brackets
	InReplyTo string // Message-ID of the mail this answers (threads in the inbox)
	// Unsubscribe: an https link for List-Unsubscribe with one-click
	// unsubscribing (RFC 8058) – marketing mails.
	Unsubscribe string
	// Category: what the e-mail is (signin, order, ticket, alert, newsletter,
	// a template's key …).
	Category string
	// Resend and Plunk only: another sender address than the configured one (e.g. the
	// newsletter's) and tags (campaign, kind) that come back in webhooks.
	From string
	Tags map[string]string
}

func (m *Mailer) Send(ctx context.Context, msg Message) error {
	_, err := m.SendID(ctx, msg)
	return err
}

// maxSubject: RFC 5322 allows 998 characters a line; providers refuse more.
const maxSubject = 500

// Subject makes s a mail subject: one line (a multi-line notification keeps
// its first line), without control characters, at most maxSubject runes. A
// line break in a subject corrupts the SMTP headers and is refused by the
// APIs (Plunk 422).
func Subject(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxSubject {
		s = strings.TrimSpace(string(r[:maxSubject-1])) + "…"
	}
	return s
}

// clean normalises what every provider needs the same way.
func (msg Message) clean() Message {
	msg.Subject = Subject(msg.Subject)
	return msg
}

// SendID sends one message and returns the provider's id for it (Resend,
// Plunk; empty with SMTP).
func (m *Mailer) SendID(ctx context.Context, msg Message) (string, error) {
	msg = msg.clean()
	if err := m.before(ctx, msg); err != nil {
		return "", fail(FailRecipient, err)
	}
	cfg := m.Config()
	var id string
	var err error
	switch cfg.Provider {
	case "resend":
		id, err = sendResendID(ctx, cfg, msg)
	case "plunk":
		id, err = sendPlunkID(ctx, cfg, msg, "")
	default:
		err = SendWith(ctx, cfg, msg)
	}
	if err == nil {
		m.after(ctx, msg, id)
	}
	if w := m.watch.Load(); w != nil {
		(*w)(msg, err)
	}
	return id, err
}

// SendWith sends one message with the given configuration (also used to test
// settings before they are saved).
func SendWith(ctx context.Context, cfg Config, msg Message) (err error) {
	msg = msg.clean()
	if cfg.Provider == "resend" {
		return sendResend(ctx, cfg, msg)
	}
	if cfg.Provider == "plunk" {
		_, err := sendPlunkID(ctx, cfg, msg, "")
		return err
	}
	greeted := false // the server takes mail from the panel: what fails before is not about the message
	defer func() {
		var known *failure
		if err != nil && !greeted && !errors.As(err, &known) {
			err = fail(FailServer, err)
		}
	}()
	if cfg.Port == 0 {
		cfg.Port = 587
	}
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return fmt.Errorf("sender address: %w", err)
	}
	to, err := mail.ParseAddress(msg.To)
	if err != nil {
		return fail(FailRecipient, err)
	}
	if msg.FromName != "" {
		from = &mail.Address{Name: msg.FromName, Address: from.Address}
	}
	body := build(from, to, msg)

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	if cfg.TLS == "tls" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: cfg.Host})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()

	if cfg.TLS == "" || cfg.TLS == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return noTLS(cfg.Host)
		}
		if err := c.StartTLS(&tls.Config{ServerName: cfg.Host}); err != nil {
			return err
		}
	}
	if cfg.User != "" {
		if err := c.Auth(smtp.PlainAuth("", cfg.User, cfg.Pass, cfg.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	greeted = true
	if err := c.Rcpt(to.Address); err != nil {
		return rcptFailure(err)
	}
	w, err := c.Data()
	if err != nil {
		return replyFailure(err)
	}
	if _, err := w.Write(body); err != nil {
		return fail(FailServer, err) // cut off before the end of the text: not taken
	}
	if err := w.Close(); err != nil {
		var refused *textproto.Error
		if errors.As(err, &refused) || c.Text.W.Flush() != nil { // the end of the text did not go out
			return replyFailure(err)
		}
		return fail(FailUnclear, err)
	}
	_ = c.Quit() // the server has taken the message
	return nil
}

func build(from, to *mail.Address, msg Message) []byte {
	var buf bytes.Buffer
	boundary := randomBoundary()
	host := "iptvos.local"
	if i := strings.LastIndex(from.Address, "@"); i >= 0 {
		host = from.Address[i+1:]
	}
	// a header value never holds a line break (nothing a user typed may add headers)
	hdr := func(k, v string) {
		fmt.Fprintf(&buf, "%s: %s\r\n", k, strings.NewReplacer("\r", "", "\n", " ").Replace(v))
	}
	hdr("From", from.String())
	hdr("To", to.String())
	hdr("Subject", mime.QEncoding.Encode("utf-8", msg.Subject))
	hdr("Date", time.Now().Format(time.RFC1123Z))
	if msg.MessageID != "" {
		hdr("Message-ID", "<"+msg.MessageID+">")
	} else {
		hdr("Message-ID", fmt.Sprintf("<%s@%s>", randomBoundary(), host))
	}
	if msg.InReplyTo != "" {
		hdr("In-Reply-To", "<"+msg.InReplyTo+">")
		hdr("References", "<"+msg.InReplyTo+">")
	}
	if msg.ReplyTo != "" {
		hdr("Reply-To", msg.ReplyTo)
	}
	if msg.Unsubscribe != "" {
		hdr("List-Unsubscribe", "<"+msg.Unsubscribe+">")
		hdr("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
	}
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	buf.WriteString("\r\n")
	part := func(ctype, content string) {
		fmt.Fprintf(&buf, "--%s\r\nContent-Type: %s; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", boundary, ctype)
		qp := quotedprintable.NewWriter(&buf)
		_, _ = qp.Write([]byte(content))
		_ = qp.Close()
		buf.WriteString("\r\n")
	}
	part("text/plain", msg.Text)
	if msg.HTML != "" {
		part("text/html", msg.HTML)
	}
	fmt.Fprintf(&buf, "--%s--\r\n", boundary)
	return buf.Bytes()
}

func randomBoundary() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
