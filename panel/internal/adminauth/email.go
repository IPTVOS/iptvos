package adminauth

import (
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// resetMail renders the password-reset or invitation e-mail.
func (s *Service) resetMail(a *store.Admin, link string, invite bool, inviter string, ttl time.Duration) mailer.Message {
	prefix := "email.reset_"
	if invite {
		prefix = "email.invite_"
	}
	return s.renderMail(a, prefix, link, ttl, []string{"inviter", inviter})
}

// renderMail builds a one-button e-mail from the i18n keys <prefix>subject,
// body, button and ignore, in the account's language (text + minimal HTML).
func (s *Service) renderMail(a *store.Admin, prefix, link string, ttl time.Duration, extra []string) mailer.Message {
	lang := a.Lang
	validity := s.b.T(lang, "email.valid_minutes", "n", strconv.Itoa(int(ttl.Minutes())))
	if ttl >= 2*time.Hour {
		validity = s.b.T(lang, "email.valid_hours", "n", strconv.Itoa(int(ttl.Hours())))
	}
	args := append([]string{"name", a.Username, "role", s.b.T(lang, "admin.role_"+a.Role), "server", s.serverName()}, extra...)
	subject := s.b.T(lang, prefix+"subject", args...)
	intro := s.b.T(lang, prefix+"body", args...)
	button := s.b.T(lang, prefix+"button")
	ignore := s.b.T(lang, prefix+"ignore")
	greeting := s.b.T(lang, "email.greeting", "name", a.Username)

	text := fmt.Sprintf("%s\n\n%s\n\n%s\n%s\n\n%s\n", greeting, intro, link, validity, ignore)

	esc := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, `<!doctype html><html><body style="margin:0;background:#f4f5f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#1b1d21">`)
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:32px 16px">`)
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" style="max-width:480px;background:#fff;border:1px solid #e2e5e9;border-radius:12px" cellpadding="0" cellspacing="0"><tr><td style="padding:28px">`)
	fmt.Fprintf(&b, `<div style="font-size:15px;font-weight:600;margin-bottom:20px"><span style="display:inline-block;width:22px;height:22px;border-radius:6px;background:#f6821f;vertical-align:-6px;margin-right:8px"></span>%s</div>`, esc(s.serverName()))
	fmt.Fprintf(&b, `<p style="margin:0 0 12px;font-size:15px">%s</p>`, esc(greeting))
	fmt.Fprintf(&b, `<p style="margin:0 0 24px;font-size:15px;line-height:1.5;color:#464b54">%s</p>`, esc(intro))
	fmt.Fprintf(&b, `<a href="%s" style="display:inline-block;background:#0051c3;color:#fff;text-decoration:none;font-weight:600;font-size:14px;padding:10px 18px;border-radius:6px">%s</a>`, esc(link), esc(button))
	fmt.Fprintf(&b, `<p style="margin:24px 0 0;font-size:13px;color:#6b7280">%s<br>%s</p>`, esc(validity), esc(ignore))
	fmt.Fprintf(&b, `<p style="margin:16px 0 0;font-size:12px;color:#9aa1ad;word-break:break-all">%s</p>`, esc(link))
	fmt.Fprintf(&b, `</td></tr></table></td></tr></table></body></html>`)

	// sign-in and password mails: IPTVOS mail sends them even when the panel's quota is used up
	return mailer.Message{Category: "signin", To: a.Email, Subject: subject, Text: text, HTML: b.String()}
}
