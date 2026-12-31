package tickets

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	_ "github.com/emersion/go-message/charset" // mails in other charsets
	gomail "github.com/emersion/go-message/mail"

	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/mailquote"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// E-mail in: the support mailbox is read over IMAP every minute. A mail whose
// subject (or plus address) carries a ticket reference and whose sender is
// the requester or the handler of that ticket becomes a reply; the quoted
// text below the marker is cut off, attachments are kept.

const mailboxKey = "ticket_mailbox"

// Mailbox is the support mailbox (settings).
type Mailbox struct {
	Enabled     bool   `json:"enabled"`
	Address     string `json:"address"` // support@example.com – Reply-To of ticket mails
	Plus        bool   `json:"plus"`    // replies to support+t123-token@ (the provider supports plus addresses)
	Host        string `json:"host"`
	Port        int    `json:"port"`
	TLS         string `json:"tls"` // tls | starttls | none
	User        string `json:"user"`
	Folder      string `json:"folder"`
	PasswordEnc string `json:"password_enc,omitempty"`
	HasPassword bool   `json:"has_password"`
	password    string
}

// InboxStatus is the last mailbox poll (panel).
type InboxStatus struct {
	LastPoll   *time.Time `json:"last_poll"`
	LastError  string     `json:"last_error"`
	Problem    string     `json:"-"`        // LastError in a word (MailboxProblem)
	Imported   int        `json:"imported"` // since start
	Rejected   int        `json:"rejected"` // no ticket, unknown sender
	LastImport *time.Time `json:"last_import"`
}

func (b Mailbox) replyAddress(t *store.Ticket) string {
	if !b.Plus {
		return b.Address
	}
	local, domain, ok := strings.Cut(b.Address, "@")
	if !ok {
		return b.Address
	}
	return fmt.Sprintf("%s+t%d-%s@%s", local, t.ID, t.ReplyToken, domain)
}

func (s *Service) mailbox(ctx context.Context) Mailbox {
	var b Mailbox
	raw, _ := s.st.Setting(ctx, mailboxKey, "")
	if raw == "" || json.Unmarshal([]byte(raw), &b) != nil {
		return Mailbox{Port: 993, TLS: "tls", Folder: "INBOX"}
	}
	if b.PasswordEnc != "" && s.box != nil {
		b.password, _ = s.box.Open(b.PasswordEnc)
	}
	b.HasPassword = b.PasswordEnc != ""
	if b.Folder == "" {
		b.Folder = "INBOX"
	}
	return b
}

// Mailbox returns the settings for the panel (no password).
func (s *Service) Mailbox(ctx context.Context) (Mailbox, InboxStatus) {
	b := s.mailbox(ctx)
	b.PasswordEnc = ""
	s.mu.Lock()
	st := s.inbox
	s.mu.Unlock()
	return b, st
}

var addrRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// SetMailbox stores the settings; password nil keeps the stored one.
func (s *Service) SetMailbox(ctx context.Context, in Mailbox, password *string) error {
	cur := s.mailbox(ctx)
	in.Address, in.Host, in.User = strings.TrimSpace(in.Address), strings.TrimSpace(in.Host), strings.TrimSpace(in.User)
	if in.Enabled && (!addrRe.MatchString(in.Address) || in.Host == "" || in.User == "") {
		return ErrInvalid
	}
	if in.Port <= 0 || in.Port > 65535 {
		in.Port = 993
	}
	if in.TLS != "starttls" && in.TLS != "none" {
		in.TLS = "tls"
	}
	if in.Folder == "" {
		in.Folder = "INBOX"
	}
	in.PasswordEnc = cur.PasswordEnc
	if password != nil {
		in.PasswordEnc = ""
		if *password != "" {
			in.PasswordEnc = s.box.Seal(*password)
		}
	}
	in.HasPassword, in.password = false, ""
	b, _ := json.Marshal(in)
	if err := s.st.SetSetting(ctx, mailboxKey, string(b)); err != nil {
		return err
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

// TestMailbox logs in and counts the unread mails.
func (s *Service) TestMailbox(ctx context.Context) (int, error) {
	b := s.mailbox(ctx)
	c, err := dialIMAP(b)
	if err != nil {
		return 0, err
	}
	defer c.Logout()
	st, err := c.Select(b.Folder, true)
	if err != nil {
		return 0, mailboxError{"folder", err}
	}
	return int(st.Unseen), nil
}

func dialIMAP(b Mailbox) (*client.Client, error) {
	addr := net.JoinHostPort(b.Host, strconv.Itoa(b.Port))
	d := &net.Dialer{Timeout: 15 * time.Second}
	var c *client.Client
	var err error
	if b.TLS == "tls" {
		c, err = client.DialWithDialerTLS(d, addr, &tls.Config{ServerName: b.Host})
	} else {
		c, err = client.DialWithDialer(d, addr)
		if err == nil && b.TLS == "starttls" {
			err = c.StartTLS(&tls.Config{ServerName: b.Host})
		}
	}
	if err != nil {
		return nil, err
	}
	c.Timeout = 60 * time.Second
	if err := c.Login(b.User, b.password); err != nil {
		_ = c.Logout()
		return nil, mailboxError{"login", err}
	}
	return c, nil
}

// mailboxError is an answer of the mail server and what it was asked for.
type mailboxError struct {
	problem string
	error
}

func (e mailboxError) Unwrap() error { return e.error }

// MailboxProblem names in a word why the mailbox was not read, without what
// the mail server said: connect, tls, login, folder or other.
func MailboxProblem(err error) string {
	var said mailboxError
	_ = errors.As(err, &said)
	return cmp.Or(mailer.Problem(err), said.problem, "other")
}

// pollInbox imports new mails (at most 50 per round).
func (s *Service) pollInbox(ctx context.Context) {
	b := s.mailbox(ctx)
	if !b.Enabled || b.Host == "" {
		return
	}
	now := time.Now()
	err := s.readInbox(ctx, b)
	s.mu.Lock()
	s.inbox.LastPoll = &now
	s.inbox.LastError, s.inbox.Problem = "", ""
	if err != nil {
		s.inbox.LastError, s.inbox.Problem = err.Error(), MailboxProblem(err)
	}
	s.mu.Unlock()
	if err != nil {
		s.log.Warn("log.ticket_inbox_failed", "error", err.Error())
	}
}

func (s *Service) readInbox(ctx context.Context, b Mailbox) error {
	c, err := dialIMAP(b)
	if err != nil {
		return err
	}
	defer c.Logout()
	if _, err := c.Select(b.Folder, false); err != nil {
		return mailboxError{"folder", err}
	}
	crit := imap.NewSearchCriteria()
	crit.WithoutFlags = []string{imap.SeenFlag}
	uids, err := c.UidSearch(crit)
	if err != nil || len(uids) == 0 {
		return err
	}
	if len(uids) > 50 {
		uids = uids[:50]
	}
	set := new(imap.SeqSet)
	set.AddNum(uids...)
	section := &imap.BodySectionName{Peek: true}
	msgs := make(chan *imap.Message, 10)
	done := make(chan error, 1)
	go func() { done <- c.UidFetch(set, []imap.FetchItem{section.FetchItem(), imap.FetchUid}, msgs) }()
	var raws [][]byte
	for m := range msgs {
		if r := m.GetBody(section); r != nil {
			if raw, err := io.ReadAll(io.LimitReader(r, 40<<20)); err == nil {
				raws = append(raws, raw)
			}
		}
	}
	if err := <-done; err != nil {
		return err
	}
	for _, raw := range raws {
		ok := s.Ingest(ctx, raw)
		s.mu.Lock()
		if ok {
			s.inbox.Imported++
			now := time.Now()
			s.inbox.LastImport = &now
		} else {
			s.inbox.Rejected++
		}
		s.mu.Unlock()
	}
	// Seen: handled (imported or not for us) – never read twice.
	return c.UidStore(set, imap.FormatFlagsOp(imap.AddFlags, true), []interface{}{imap.SeenFlag}, nil)
}

var (
	refRe  = regexp.MustCompile(`\[#(\d+)-([0-9a-f]{10})\]`)
	plusRe = regexp.MustCompile(`\+t(\d+)-([0-9a-f]{10})@`)
)

// Parsed is a received mail.
type Parsed struct {
	From      string
	Subject   string
	MessageID string
	To        []string
	Text      string
	Files     []store.TicketFile
	Auto      bool // written by a program (an out-of-office note, a delivery report), not by a person
}

// automatic: the mail says itself that no person wrote it (RFC 3834 and the
// older ways to say so).
func automatic(h *gomail.Header) bool {
	if v := strings.ToLower(strings.TrimSpace(h.Get("Auto-Submitted"))); v != "" && !strings.HasPrefix(v, "no") {
		return true
	}
	if h.Get("X-Autoreply") != "" || h.Get("X-Autorespond") != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "auto_reply", "auto-reply", "bulk", "junk":
		return true
	}
	return false
}

// ParseMail reads a raw mail (text, attachments, addresses).
func ParseMail(raw []byte, maxFile int) (*Parsed, error) {
	mr, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	p := &Parsed{}
	h := mr.Header
	p.Subject, _ = h.Subject()
	p.MessageID, _ = h.MessageID()
	p.Auto = automatic(&h)
	if from, err := h.AddressList("From"); err == nil && len(from) > 0 {
		p.From = strings.ToLower(from[0].Address)
	}
	for _, k := range []string{"To", "Cc", "Delivered-To", "X-Original-To"} {
		if l, err := h.AddressList(k); err == nil {
			for _, a := range l {
				p.To = append(p.To, strings.ToLower(a.Address))
			}
		}
	}
	var htmlBody string
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		switch ph := part.Header.(type) {
		case *gomail.InlineHeader:
			ct, _, _ := ph.ContentType()
			data, _ := io.ReadAll(io.LimitReader(part.Body, int64(maxFile)+1))
			switch {
			case ct == "text/plain" && p.Text == "":
				p.Text = string(data)
			case ct == "text/html" && htmlBody == "":
				htmlBody = string(data)
			case strings.HasPrefix(ct, "image/") && len(data) <= maxFile:
				name := "image." + strings.TrimPrefix(ct, "image/")
				p.Files = append(p.Files, store.TicketFile{Name: name, Data: data})
			}
		case *gomail.AttachmentHeader:
			name, _ := ph.Filename()
			data, _ := io.ReadAll(io.LimitReader(part.Body, int64(maxFile)+1))
			if len(data) <= maxFile {
				p.Files = append(p.Files, store.TicketFile{Name: name, Data: data})
			}
		}
	}
	if p.Text == "" && htmlBody != "" {
		p.Text = htmlText(htmlBody)
	}
	// a mail that does not name its charset: the database takes only UTF-8
	p.Subject, p.Text = cleanText(p.Subject), cleanText(p.Text)
	return p, nil
}

func cleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

var (
	tagRe   = regexp.MustCompile(`(?s)<(script|style)[^>]*>.*?</(script|style)>|<[^>]+>`)
	brRe    = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</div>|</tr>`)
	blankRe = regexp.MustCompile(`\n{3,}`)
)

func htmlText(h string) string {
	h = brRe.ReplaceAllString(h, "\n")
	h = tagRe.ReplaceAllString(h, "")
	return strings.TrimSpace(blankRe.ReplaceAllString(html.UnescapeString(h), "\n\n"))
}

// StripQuote keeps the new text of a reply (mailquote.Strip).
func StripQuote(text string) string { return mailquote.Strip(text) }

// Ingest turns a mail into a ticket reply; false when it belongs to no ticket
// or comes from someone who is not part of it.
func (s *Service) Ingest(ctx context.Context, raw []byte) bool {
	limit := 5 << 20
	if v := s.set.Get().TicketsFileMB; v > 0 {
		limit = v << 20
	}
	p, err := ParseMail(raw, limit)
	if err != nil || p.From == "" {
		return false
	}
	return s.IngestParsed(ctx, p)
}

// IngestParsed turns a parsed mail into a ticket reply (Ingest; the replies
// IPTVOS mail received for the panel come parsed already).
func (s *Service) IngestParsed(ctx context.Context, p *Parsed) bool {
	if p.From == "" || p.Auto { // an out-of-office note must not reopen a ticket
		return false
	}
	if p.MessageID != "" {
		if seen, err := s.st.TicketEmailSeen(ctx, p.MessageID); err != nil || seen {
			return false
		}
	}
	var id int64
	var tok string
	if m := refRe.FindStringSubmatch(p.Subject); m != nil {
		id, _ = strconv.ParseInt(m[1], 10, 64)
		tok = m[2]
	} else {
		for _, to := range p.To {
			if m := plusRe.FindStringSubmatch(to); m != nil {
				id, _ = strconv.ParseInt(m[1], 10, 64)
				tok = m[2]
				break
			}
		}
	}
	if id == 0 {
		return false
	}
	t, err := s.st.TicketByID(ctx, id)
	if err != nil || t.ReplyToken != tok {
		return false
	}
	a, ok := s.senderActor(ctx, t, p.From)
	if !ok {
		_ = s.st.AddTicketEvent(ctx, t.ID, nil, "", "mail_rejected", map[string]any{"from": p.From})
		return false
	}
	body := StripQuote(p.Text)
	if body == "" && len(p.Files) == 0 {
		return false
	}
	if body == "" {
		body = "(attachment)"
	}
	if len(p.Files) > MaxFiles {
		p.Files = p.Files[:MaxFiles]
	}
	files := p.Files[:0]
	for _, f := range p.Files {
		if s.checkFiles([]store.TicketFile{f}) == nil {
			files = append(files, f)
		}
	}
	_ = s.checkFiles(files) // fills in the types
	if _, err := s.Reply(ctx, a, t, ReplyInput{Body: body, Files: files, Via: "email", EmailID: p.MessageID}); err != nil {
		_ = s.st.AddTicketEvent(ctx, t.ID, nil, "", "mail_rejected", map[string]any{"from": p.From, "error": err.Error()})
		return false
	}
	return true
}

// senderActor: who of the ticket wrote the mail (requester or handler side).
func (s *Service) senderActor(ctx context.Context, t *store.Ticket, from string) (Actor, bool) {
	eq := func(a, b string) bool { return a != "" && strings.EqualFold(strings.TrimSpace(a), b) }
	if t.Kind == "customer" {
		email := t.RequesterEmail
		if t.CustomerID != nil {
			if c, err := s.st.CustomerByID(ctx, *t.CustomerID); err == nil {
				if eq(c.Email, from) {
					return Actor{CustomerID: c.ID, LineIDs: lineIDs(t), Name: firstNonEmpty(c.Name, t.RequesterName), Email: c.Email}, true
				}
			}
		}
		if eq(email, from) {
			a := Actor{LineIDs: lineIDs(t), Name: t.RequesterName, Email: email}
			if t.CustomerID != nil {
				a.CustomerID = *t.CustomerID
			}
			return a, true
		}
	} else if t.AccountID != nil {
		if acc, err := s.st.AdminByID(ctx, *t.AccountID); err == nil && eq(acc.Email, from) && !acc.Disabled {
			return Actor{AdminID: acc.ID, Role: acc.Role, Name: acc.Username, Email: acc.Email}, true
		}
	}
	if t.HandlerID != nil {
		if acc, err := s.st.AdminByID(ctx, *t.HandlerID); err == nil && eq(acc.Email, from) && !acc.Disabled {
			return Actor{AdminID: acc.ID, Role: acc.Role, Name: acc.Username, Email: acc.Email}, true
		}
		return Actor{}, false
	}
	// The team: any active team member with this address.
	if acc, err := s.st.AdminByEmail(ctx, from); err == nil && acc.IsStaff() && !acc.Disabled {
		return Actor{Team: true, AdminID: acc.ID, Role: acc.Role, Name: acc.Username, Email: acc.Email}, true
	}
	return Actor{}, false
}

func lineIDs(t *store.Ticket) []int64 {
	if t.LineID == nil {
		return nil
	}
	return []int64{*t.LineID}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
