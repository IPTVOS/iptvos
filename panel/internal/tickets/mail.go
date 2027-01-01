package tickets

import (
	"cmp"
	"context"
	"fmt"
	"net/mail"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// E-mail out: every answer goes to the other side by mail – to customers in
// the brand of the account that owns the line. With the support mailbox set
// up, replies to these mails come back into the ticket ([#id-token] in the
// subject, Reply-To the mailbox).

// Ref is the ticket reference in subjects: [#123-ab12cd34ef].
func Ref(t *store.Ticket) string { return fmt.Sprintf("#%d-%s", t.ID, t.ReplyToken) }

// announce tells the other side about a new message (in the background).
func (s *Service) announce(ctx context.Context, t *store.Ticket, m store.TicketMessage, created bool) {
	ctx = context.WithoutCancel(ctx)
	if m.Side == "handler" && !created {
		s.hooks.Ticket(ctx, "ticket.answered", t)
	}
	switch m.Side {
	case "requester":
		if t.HandlerID == nil {
			if s.notify != nil {
				key := "notify.ticket_reply"
				if created {
					key = "notify.ticket_new"
				}
				who := t.AccountName
				if t.Kind == "customer" {
					who = t.RequesterName + " (" + t.LineName + ")"
				}
				level := notify.LevelInfo
				if t.Priority == "urgent" || t.Priority == "high" {
					level = notify.LevelWarning
				}
				s.notify.Notify(notify.Event{Type: notify.TypeTickets, Level: level, Key: key,
					Args: map[string]string{"account": who, "subject": t.Subject}, Link: "/tickets/" + strconv.FormatInt(t.ID, 10)})
			}
			return
		}
		if acc, err := s.st.AdminByID(ctx, *t.HandlerID); err == nil {
			go s.mailAccount(ctx, acc, t, m, created, true)
		}
	case "handler":
		if t.Kind == "customer" {
			go s.mailCustomer(ctx, t, m)
			return
		}
		if t.AccountID != nil {
			if acc, err := s.st.AdminByID(ctx, *t.AccountID); err == nil {
				go s.mailAccount(ctx, acc, t, m, created, false)
			}
		}
	}
}

func (s *Service) mailReady() bool { return s.mail != nil && s.mail.Enabled() }

// webURL is the panel's address for links: PUBLIC_URL, else the one the team
// opens the panel under.
func (s *Service) webURL() string {
	if s.publicURL == "" && s.set != nil {
		return strings.TrimRight(s.set.Get().PanelURL, "/")
	}
	return s.publicURL
}

// panelLink is the ticket in the account's panel.
func (s *Service) panelLink(role string, id int64) string {
	base := s.webURL()
	if base == "" {
		return ""
	}
	v := s.set.Get()
	path := v.AdminPath
	if store.IsResellerRole(role) {
		path = v.ResellerPath
	}
	return base + "/" + strings.Trim(path, "/") + "/tickets/" + strconv.FormatInt(id, 10)
}

// mailAccount mails an account of the reseller tree or the team: a new
// ticket or reply for it to handle (toHandler), or an answer from the tier above.
func (s *Service) mailAccount(ctx context.Context, acc *store.Admin, t *store.Ticket, m store.TicketMessage, created, toHandler bool) {
	if !s.mailReady() || acc.Email == "" || acc.Disabled {
		return
	}
	lang := s.b.Resolve(acc.Lang, "", "")
	from := s.serverName()
	if !toHandler && t.HandlerID != nil {
		if b, err := s.st.EffectiveBrandOf(ctx, *t.HandlerID); err == nil && b.Name != "" {
			from = b.Name
		}
	}
	key := "mail.ticket_answer"
	switch {
	case toHandler && created:
		key = "mail.ticket_new"
	case toHandler:
		key = "mail.ticket_reply"
	}
	body := s.b.T(lang, key+"_body", "name", acc.Username, "from", m.AuthorName, "subject", t.Subject, "message", m.Body)
	if link := s.panelLink(acc.Role, t.ID); link != "" {
		body += "\n\n" + s.b.T(lang, "mail.ticket_open", "url", link)
	}
	s.send(ctx, t, m, acc.Email, lang, from, s.b.T(lang, key+"_subject", "subject", t.Subject), body)
}

// mailCustomer mails the customer an answer, in the brand of the line's owner.
func (s *Service) mailCustomer(ctx context.Context, t *store.Ticket, m store.TicketMessage) {
	if !s.mailReady() {
		return
	}
	to, lang := t.RequesterEmail, t.Lang
	if t.CustomerID != nil {
		if c, err := s.st.CustomerByID(ctx, *t.CustomerID); err == nil {
			if c.Email != "" {
				to = c.Email
			}
			if lang == "" {
				lang = c.Lang
			}
		}
	}
	if to == "" {
		return
	}
	lang = s.b.Resolve(lang, "", "")
	from, base := s.serverName(), s.webURL()
	if t.HandlerID != nil {
		if b, err := s.st.EffectiveBrandOf(ctx, *t.HandlerID); err == nil {
			if b.Name != "" {
				from = b.Name
			}
			if b.DNS != "" {
				base = strings.TrimRight(b.DNS, "/")
			}
		}
	}
	body := s.b.T(lang, "mail.ticket_customer_body", "name", t.RequesterName, "brand", from, "subject", t.Subject, "message", m.Body)
	if base != "" {
		body += "\n\n" + s.b.T(lang, "mail.ticket_open", "url", base+"/account/tickets/"+strconv.FormatInt(t.ID, 10))
		if t.Status == "resolved" {
			body += "\n" + s.b.T(lang, "mail.ticket_rate", "url", base+"/account/tickets/"+strconv.FormatInt(t.ID, 10)+"#rate")
		}
	}
	s.send(ctx, t, m, to, lang, from, s.b.T(lang, "mail.ticket_customer_subject", "brand", from, "subject", t.Subject), body)
}

// send adds the reference, the reply marker and threading, and sends.
func (s *Service) send(ctx context.Context, t *store.Ticket, m store.TicketMessage, to, lang, fromName, subject, body string) {
	box := s.mailbox(ctx)
	msg := mailer.Message{Category: "ticket", To: to, FromName: fromName, Subject: subject + " [" + Ref(t) + "]"}
	if box.Enabled && box.Address != "" {
		msg.ReplyTo = (&mail.Address{Name: fromName, Address: box.replyAddress(t)}).String()
		body = s.b.T(lang, "mail.ticket_marker") + "\n\n" + body
	} else {
		body += "\n\n" + s.b.T(lang, "mail.ticket_no_reply")
	}
	msg.Text = body
	host := "iptvos.local"
	if i := strings.LastIndex(box.Address, "@"); i >= 0 {
		host = box.Address[i+1:]
	}
	msg.MessageID = fmt.Sprintf("ticket.%d.%d.%s@%s", t.ID, m.ID, token(), host)
	msg.InReplyTo = s.st.LastTicketEmail(ctx, t.ID)
	if err := s.mail.Send(ctx, msg); err != nil {
		s.log.Warn("log.ticket_mail_failed", "ticket", strconv.FormatInt(t.ID, 10), "error", err.Error())
		_ = s.st.AddTicketEvent(ctx, t.ID, nil, "", "mail_failed", map[string]any{"to": to, "reason": cmp.Or(mailer.Problem(err), "other")})
		return
	}
	if m.ID != 0 {
		_ = s.st.SetTicketMessageEmail(ctx, m.ID, msg.MessageID)
	}
	_ = s.st.AddTicketEvent(ctx, t.ID, nil, "", "mail_sent", map[string]any{"to": to, "message_id": m.ID})
}

// mailMessage is a plain notification e-mail.
func mailMessage(to, fromName, subject, body string) mailer.Message {
	return mailer.Message{Category: "ticket", To: to, FromName: fromName, Subject: subject, Text: body}
}
