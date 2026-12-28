package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Only the platform operator can provision the transport for account mail.
// Store SMTP credentials are never used for identity or recovery.
type accountMailer struct {
	Host, User, Password, From string
	Port                       int
	Registration               bool
	send                       func(context.Context, letter) error
}
type letter struct {
	To, Subject, Text, Recipient, Store, Status, Exception string
	Refunded                                               bool
}
type mailTask struct {
	Cipher        []byte
	Try           int
	Next, Expires time.Time
	Challenge     string
}
type emailChallenge struct {
	Kind, Email, Principal, Binding, Version string
	Expires                                  time.Time
}

func loadMailer(dir string) (*accountMailer, error) {
	path := filepath.Join(dir, "account-mail.json")
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var m accountMailer
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("account mail configuration must be private")
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &m) != nil || !validContact(m.From) || strings.ContainsAny(m.From+m.Host, "\r\n") || m.Host == "" || m.Password == "" || m.User == "" || m.Port != 465 && m.Port != 587 {
		return nil, errors.New("invalid account mail configuration")
	}
	m.send = m.deliver
	return &m, nil
}
func (m *accountMailer) deliver(ctx context.Context, msg letter) error {
	return m.sendSMTP(ctx, msg, false)
}

var errAmbiguousDelivery = errors.New("SMTP acknowledgment unknown")

func (m *accountMailer) sendSMTP(ctx context.Context, msg letter, merchant bool) error {
	if !validContact(m.From) || !validContact(msg.To) || strings.ContainsAny(msg.To+m.From+msg.Subject, "\x00\r\n") {
		return errNotFound
	}
	dial := outboundDialer(!merchant)
	conn, err := dial.DialContext(ctx, "tcp", net.JoinHostPort(m.Host, fmt.Sprint(m.Port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(16 * time.Second)); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return m.submit(conn, msg, merchant, &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12})
}
func (m *accountMailer) submit(conn net.Conn, msg letter, merchant bool, cfg *tls.Config) error {
	if m.Port == 465 {
		conn = tls.Client(conn, cfg)
	}
	client, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		return err
	}
	defer client.Close()
	if m.Port == 587 {
		if err := client.StartTLS(cfg); err != nil {
			return err
		}
	}
	if err := client.Auth(smtp.PlainAuth("", m.User, m.Password, m.Host)); err != nil {
		return err
	}
	if err := client.Mail(m.From); err != nil {
		return err
	}
	if err := client.Rcpt(msg.To); err != nil {
		return err
	}
	wc, err := client.Data()
	if err != nil {
		return err
	}
	sender := "11Pay "
	if merchant {
		sender = ""
	}
	if _, err := fmt.Fprintf(wc, "From: %s<%s>\r\nTo: <%s>\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", sender, m.From, msg.To, mime.QEncoding.Encode("utf-8", msg.Subject), time.Now().UTC().Format(time.RFC1123Z)); err != nil {
		return err
	}
	enc := quotedprintable.NewWriter(wc)
	if _, err := enc.Write([]byte(msg.Text)); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return smtpAcknowledgment(wc.Close())
}
func smtpAcknowledgment(err error) error {
	var reply *textproto.Error
	if err == nil || errors.As(err, &reply) && reply.Code >= 400 && reply.Code < 600 {
		return err
	}
	return errAmbiguousDelivery
}
func permanentSMTP(err error) bool {
	var reply *textproto.Error
	return errors.As(err, &reply) && reply.Code >= 500 && reply.Code < 600
}
func (s *server) enqueueLetter(id, challenge string, expires time.Time, msg letter) error {
	if !validContact(msg.To) || strings.ContainsAny(msg.To+msg.Subject, "\r\n") {
		return errNotFound
	}
	k := "mail/" + id
	var old mailTask
	if s.j.get(k, &old) {
		return nil
	}
	aead, err := s.box(k)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return s.j.put(k, mailTask{Cipher: aead.Seal(nil, nil, raw, nil), Next: s.now(), Expires: expires, Challenge: challenge})
}
func (c *console) challengeUser(s *server, link emailChallenge) (membership, bool) {
	for _, m := range c.directory(s) {
		if m.blocked() || securityKey(m.User) != link.Principal || identityBinding(m.User) != link.Binding {
			continue
		}
		sec := s.security(m.User)
		return m, sec.Binding == link.Binding && link.Version == versionOf(sec)
	}
	return membership{}, false
}
func (c *console) maySend(s *server, v emailChallenge, msg letter) bool {
	if v.Kind != "" {
		if v.Email != msg.To {
			return false
		}
		if v.Kind == "signup" {
			_, exists := c.byEmail(s, v.Email)
			return c.registration() && !exists
		}
		_, ok := c.challengeUser(s, v)
		return ok
	}
	m, ok := c.byEmail(s, msg.To)
	if !ok || m.blocked() || m.Access != "owner" || securityKey(m.User) != msg.Recipient {
		return false
	}
	sec := s.security(m.User)
	var st payStore
	if !s.j.get("store/"+msg.Store, &st) || st.ID != m.User.Store && st.Parent != m.User.Store {
		return false
	}
	return matchesRoute(sec.AlertRoute, msg.Status, msg.Exception, msg.Refunded) && sec.Email == msg.To && sec.Alerts && sec.Binding == identityBinding(m.User)
}
func (s *server) sendPending(ctx context.Context) {
	if s.console == nil || s.console.mail == nil {
		return
	}
	for _, k := range s.j.list("mail/") {
		if ctx.Err() != nil {
			return
		}
		var task mailTask
		if !s.j.get(k, &task) || s.now().Before(task.Next) {
			continue
		}
		var v emailChallenge
		if !s.now().Before(task.Expires) || task.Challenge != "" && !s.j.get(task.Challenge, &v) {
			_ = s.j.put(k, nil)
			continue
		}
		box, err := s.box(k)
		if err != nil {
			continue
		}
		raw, err := box.Open(nil, nil, task.Cipher, nil)
		var msg letter
		if err != nil || json.Unmarshal(raw, &msg) != nil {
			continue
		}
		if !s.console.maySend(s, v, msg) {
			_ = s.j.put(k, nil)
			continue
		}
		timeout, cancel := context.WithTimeout(ctx, 18*time.Second)
		err = s.console.mail.send(timeout, msg)
		cancel()
		if err == nil || permanentSMTP(err) || errors.Is(err, errAmbiguousDelivery) || task.Try >= 4 {
			label := "Success"
			if err != nil {
				label = "Delivery failed"
			}
			s.logAction("", msg.Store, "email delivery", label)
			_ = s.j.put(k, nil)
		} else {
			task.Next = s.now().Add(time.Duration(1<<task.Try) * time.Minute)
			task.Try++
			_ = s.j.put(k, task)
		}
	}
}
func (s *server) mailWorker(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sendPending(ctx)
		}
	}
}
func (c *console) registration() bool {
	return c.mail != nil && c.mail.Registration && c.AllowSetup && c.Network == "mainnet"
}
func (c *console) byEmail(s *server, email string) (membership, bool) {
	for _, m := range c.directory(s) {
		sec := s.security(m.User)
		if sec.Binding == identityBinding(m.User) && strings.EqualFold(sec.Email, email) {
			return m, true
		}
	}
	return membership{}, false
}
func versionOf(sec accountSecurity) string { return hash(string(sec.Verifier) + "\x00" + sec.Email) }
func (c *console) mailRequest(s *server, r *http.Request, user operator) (any, error) {
	kind := r.PathValue("action")
	if c.mail == nil || kind == "signup" && !c.registration() {
		return nil, errNotFound
	}
	var in struct {
		proofFields
		Email   string
		Enabled bool
		Route   string
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	now := s.now()
	if kind == "verify-email" || kind == "payment-alerts" {
		if err := c.permission(s, user, r, in.proofFields); err != nil {
			return nil, err
		}
		if kind == "payment-alerts" {
			sec := s.security(user)
			if sec.Email == "" || user.Role != "merchant" {
				return nil, errNotFound
			}
			if !validRoute(in.Route) {
				return nil, errNotFound
			}
			sec.AlertRoute = in.Route
			sec.Alerts = in.Enabled
			return nil, s.j.put(securityKey(user), sec)
		}
	}
	email := strings.TrimSpace(in.Email)
	if email == "" || !validContact(email) || strings.ContainsAny(email, "\r\n") {
		return nil, bad("mail", "Enter a valid email address.")
	}
	if !now.Before(c.mailWindow) {
		c.mailWindow = now.Add(time.Minute)
		c.mailCount = 0
	}
	if c.mailCount >= 20 {
		return nil, busy
	}
	c.mailCount++
	link := emailChallenge{Kind: kind, Email: email, Expires: now.Add(20 * time.Minute)}
	who, exists := c.byEmail(s, email)
	title := "Verify your 11Pay email"
	switch kind {
	case "recover":
		if !exists || who.blocked() {
			return nil, nil
		}
		user = who.User
		link.Email = s.security(user).Email
		title = "Reset your 11Pay password"
	case "signup":
		if exists {
			return nil, nil
		}
		title = "Create your 11Pay merchant account"
	case "verify-email":
		if exists {
			return nil, bad("email", "This address cannot be added.")
		}
	default:
		return nil, errNotFound
	}
	if kind != "signup" {
		link.Principal = securityKey(user)
		link.Binding = identityBinding(user)
		link.Version = versionOf(s.security(user))
	}
	for _, k := range s.j.list("challenge/") {
		var old emailChallenge
		if !s.j.get(k, &old) || !now.Before(old.Expires) {
			_ = s.j.put(k, nil)
			continue
		}
		if old.Kind == kind && (old.Principal == link.Principal && (old.Principal != "" || strings.EqualFold(old.Email, email))) {
			if old.Expires.Sub(now) > 19*time.Minute && strings.EqualFold(old.Email, email) {
				if kind == "verify-email" {
					return nil, bad("retry", "Check your inbox or wait one minute to resend.")
				}
				return nil, nil
			}
			if err := s.j.put(k, nil); err != nil {
				return nil, err
			}
		}
	}
	raw := token(32)
	k := "challenge/" + hash(raw)
	if err := s.j.put(k, link); err != nil {
		return nil, err
	}
	body := "Open the following link within 20 minutes. If you did not request this, ignore this message.\r\n\r\n" + c.Origin + "/console/#" + kind + "=" + raw
	return nil, s.enqueueLetter(hash(raw), k, link.Expires, letter{To: link.Email, Subject: title, Text: body})
}
func (c *console) mailFinish(s *server, r *http.Request) (any, error) {
	var in struct{ Token, Name, Password, OTP string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	if c.mail == nil {
		return nil, errNotFound
	}
	if err := c.budget(s.now()); err != nil {
		return nil, err
	}
	k := "challenge/" + hash(in.Token)
	var link emailChallenge
	invalid := bad("link", "This link has expired or was already used.")
	if !s.j.get(k, &link) || !s.now().Before(link.Expires) || r.PathValue("action") != "finish-"+link.Kind {
		return nil, invalid
	}
	if link.Kind == "signup" {
		if !c.registration() {
			return nil, invalid
		}
		if _, exists := c.byEmail(s, link.Email); exists {
			return nil, invalid
		}
		inv := invitation{Access: "owner", Store: "st" + hash(token(24))[:16]}
		if err := c.createMember(s, in.Name, in.Password, inv, link.Email, k); err != nil {
			return nil, err
		}
		c.attempts--
		return nil, nil
	}
	for _, m := range c.directory(s) {
		a := m.User
		if securityKey(a) != link.Principal || m.blocked() || link.Binding != identityBinding(a) {
			continue
		}
		sec := s.security(a)
		if sec.Binding != link.Binding || link.Version != versionOf(sec) {
			return nil, invalid
		}
		switch link.Kind {
		case "verify-email":
			if _, exists := c.byEmail(s, link.Email); exists {
				return nil, invalid
			}
			sec.Email = link.Email
			sec.Alerts = false
		case "recover":
			if err := c.passkeyNeeded(s, a, proofFields{}); err != nil {
				return nil, bad("proof", "This account is protected by a passkey. Sign in with it.")
			}
			if !strings.EqualFold(sec.Email, link.Email) || !s.useFactor(a, &sec, in.OTP, s.now()) {
				return nil, bad("proof", "Enter your authenticator or recovery code.")
			}
			if err := setPassword(&sec, a, in.Password); err != nil {
				return nil, err
			}
			sec.Keys = nil
		default:
			return nil, invalid
		}
		if err := s.j.put(securityKey(a), sec); err != nil {
			return nil, err
		}
		c.revokeUser(a.Name)
		if err := s.j.put(k, nil); err != nil {
			return nil, err
		}
		s.logAction(a.Name, a.Store, link.Kind, "Success")
		c.attempts--
		return nil, nil
	}
	return nil, invalid
}
func (s *server) paymentAlerts(rec payRecord, id string, v *paymentView) {
	if s.console == nil || s.console.mail == nil {
		return
	}
	for _, m := range s.console.directory(s) {
		if m.Access != "owner" || m.blocked() {
			continue
		}
		if m.User.Store != rec.Store {
			var store payStore
			if !s.j.get("store/"+rec.Store, &store) || store.Parent != m.User.Store {
				continue
			}
		}
		sec := s.security(m.User)
		if !matchesRoute(sec.AlertRoute, v.Status, rec.Exception, rec.Refunded) || sec.Binding != identityBinding(m.User) || !sec.Alerts || sec.Email == "" {
			continue
		}
		state := v.Status
		if rec.Refunded {
			state = "refunded"
		} else if rec.Exception != "" && rec.Exception != "none" {
			state += " (review required)"
		}
		body := "Invoice " + id + " is now " + state + ". Open your 11Pay console to review the payment before fulfilling the order.\r\n" + s.console.Origin + "/console/#invoices"
		if err := s.enqueueLetter(hash(id+"/"+securityKey(m.User)+"/"+v.Status+"/"+v.Paid+"/"+rec.Exception+"/"+fmt.Sprint(rec.Refunded)), "", s.now().Add(24*time.Hour), letter{To: sec.Email, Subject: "11Pay payment update", Text: body, Recipient: securityKey(m.User), Store: rec.Store, Status: v.Status, Exception: rec.Exception, Refunded: rec.Refunded}); err != nil {
			s.logAction("", rec.Store, "queue payment notification", "Failed")
		}
	}
}
