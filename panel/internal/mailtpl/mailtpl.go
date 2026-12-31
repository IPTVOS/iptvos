// Package mailtpl: the e-mails the panel sends its customers as templates
// the owner can change per language – subject, text and button – with
// placeholders ({{customer.name}}, {{link}} …) and sections that show only
// when a value is there ({{#coupon}}…{{/coupon}}, {{^renew}}…{{/renew}}).
// Without a change the panel's own texts (the locale files) are the
// template. Every e-mail goes out with the same layout: the panel's logo and
// colour (Settings › Customer portal), the text, a button, the panel's name.
package mailtpl

import (
	"context"
	"fmt"
	"sync"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/mailkit"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Var is a placeholder of a template, with an example for the preview.
type Var = mailkit.Var

// Def is one e-mail.
type Def struct {
	Key  string `json:"key"`
	Vars []Var  `json:"vars"`
	// the default: subject and text in template form (from the locale files)
	subject func(t T) string
	body    func(t T) string
	button  string // locale key of the button's label ("" none)
}

// T translates for a default: the placeholders come back as {{…}}.
type T func(key string, args ...string) string

var common = []Var{mkVar("panel.name", "Demo TV"), mkVar("customer.name", "Alex"), mkVar("customer.email", "alex@example.com"), mkVar("account.url", "https://tv.example.com/account")}

func mkVar(name, example string) Var { return Var{Name: name, Example: example} }

func vars(own ...Var) []Var { return append(append([]Var{}, common...), own...) }

// Defs: every template, in the order the editor shows them.
var Defs = []*Def{
	{Key: "verify", Vars: vars(mkVar("link", "https://tv.example.com/account/verify?token=…")),
		subject: func(t T) string { return t("mail.verify_subject", "name", "{{panel.name}}") },
		body:    func(t T) string { return t("mail.verify_text", "name", "{{panel.name}}", "url", "{{link}}") }, button: "mailtpl.btn_verify"},
	{Key: "reset", Vars: vars(mkVar("link", "https://tv.example.com/account/reset?token=…")),
		subject: func(t T) string { return t("mail.reset_subject", "name", "{{panel.name}}") },
		body:    func(t T) string { return t("mail.reset_text", "url", "{{link}}") }, button: "mailtpl.btn_reset"},
	{Key: "invite", Vars: vars(mkVar("link", "https://tv.example.com/account/reset?token=…")),
		subject: func(t T) string { return t("mail.invite_subject", "name", "{{panel.name}}") },
		body:    func(t T) string { return t("mail.invite_text", "name", "{{panel.name}}", "url", "{{link}}") }, button: "mailtpl.btn_invite"},
	{Key: "line", Vars: vars(mkVar("access", "Server: http://tv.example.com:8080\nUser: alex42\nPassword: ••••••"), mkVar("line.expires", "2026-12-31")),
		subject: func(t T) string { return t("mail.line_subject", "name", "{{panel.name}}") },
		body: func(t T) string {
			return t("mail.line_hello", "name", "{{panel.name}}") + "\n\n{{access}}\n\n" + t("mail.line_expires", "date", "{{line.expires}}") + "\n" + t("mail.line_account", "url", "{{account.url}}")
		}},
	{Key: "reminder", Vars: vars(mkVar("line.username", "alex42"), mkVar("line.expires", "2026-12-31"), mkVar("link", "https://tv.example.com/account/lines/42"), mkVar("renew", "yes")),
		subject: func(t T) string {
			return t("mail.reminder_subject", "name", "{{panel.name}}", "line", "{{line.username}}")
		},
		body: func(t T) string {
			return t("mail.reminder_text", "name", "{{panel.name}}", "line", "{{line.username}}", "date", "{{line.expires}}") +
				"\n\n{{#renew}}" + t("mail.reminder_renew") + "{{/renew}}{{^renew}}" + t("mail.reminder_contact") + "{{/renew}}\n{{link}}"
		}, button: "mailtpl.btn_line"},
	{Key: "recover", Vars: vars(mkVar("order.what", "12 months"), mkVar("order.amount", "49.00 EUR"), mkVar("link", "https://tv.example.com/shop/order/…"), mkVar("coupon", "COMEBACK10")),
		subject: func(t T) string { return t("mail.recover_subject", "name", "{{panel.name}}") },
		body: func(t T) string {
			return t("mail.recover_text", "name", "{{panel.name}}", "what", "{{order.what}}", "amount", "{{order.amount}}") + "\n\n{{link}}\n\n{{#coupon}}" + t("mail.recover_coupon", "code", "{{coupon}}") + "{{/coupon}}"
		}, button: "mailtpl.btn_recover"},
	{Key: "reward", Vars: vars(mkVar("reward.amount", "5.00 EUR"), mkVar("reward.balance", "15.00 EUR")),
		subject: func(t T) string { return t("mail.reward_subject", "name", "{{panel.name}}") },
		body: func(t T) string {
			return t("mail.reward_text", "name", "{{panel.name}}", "amount", "{{reward.amount}}", "balance", "{{reward.balance}}", "url", "{{account.url}}")
		}},
}

// ByKey finds a template.
func ByKey(key string) *Def {
	for _, d := range Defs {
		if d.Key == key {
			return d
		}
	}
	return nil
}

// Service renders and sends the templates.
type Service struct {
	st  *store.Store
	b   *i18n.Bundle
	set *settings.Service

	mu    sync.RWMutex
	cache map[string]*store.MailTemplate // key/lang → the owner's version (nil: none)
}

func New(st *store.Store, b *i18n.Bundle, set *settings.Service) *Service {
	return &Service{st: st, b: b, set: set, cache: map[string]*store.MailTemplate{}}
}

// Content: subject, text and button of a template in one language.
type Content = mailkit.Content

// Default: the panel's own version.
func (s *Service) Default(d *Def, lang string) Content {
	t := func(k string, args ...string) string { return s.b.T(lang, k, args...) }
	c := Content{Subject: d.subject(t), Body: d.body(t)}
	if d.button != "" {
		c.Button = t(d.button)
	}
	return c
}

// Current: the owner's version, else the default; custom says which.
func (s *Service) Current(ctx context.Context, d *Def, lang string) (c Content, custom bool) {
	k := d.Key + "/" + lang
	s.mu.RLock()
	mt, ok := s.cache[k]
	s.mu.RUnlock()
	if !ok {
		var err error
		if mt, err = s.st.MailTemplate(ctx, d.Key, lang); err == nil { // a failed read is tried again the next time
			s.mu.Lock()
			s.cache[k] = mt
			s.mu.Unlock()
		}
	}
	if mt == nil {
		return s.Default(d, lang), false
	}
	return Content{Subject: mt.Subject, Body: mt.Body, Button: mt.Button}, true
}

// Save keeps the owner's version (Reset goes back to the default).
func (s *Service) Save(ctx context.Context, d *Def, lang string, c Content, by string) error {
	if err := s.st.SaveMailTemplate(ctx, d.Key, lang, c.Subject, c.Body, c.Button, by); err != nil {
		return err
	}
	s.forget(d.Key, lang)
	return nil
}

func (s *Service) Reset(ctx context.Context, d *Def, lang string) error {
	if err := s.st.DeleteMailTemplate(ctx, d.Key, lang); err != nil {
		return err
	}
	s.forget(d.Key, lang)
	return nil
}

func (s *Service) forget(key, lang string) {
	s.mu.Lock()
	delete(s.cache, key+"/"+lang)
	s.mu.Unlock()
}

// Check: the placeholders the template uses that the e-mail does not have,
// and sections that are not closed.
func Check(d *Def, c Content) []string { return mailkit.Check(d.Vars, c) }

// Fill puts the values in (mailkit.Fill).
func Fill(text string, v map[string]string) string { return mailkit.Fill(text, v) }

// Rendered: an e-mail ready to send.
type Rendered = mailkit.Rendered

// Render fills a template's content with values; vars["link"] is the button.
func (s *Service) Render(d *Def, c Content, vals map[string]string) Rendered {
	v := s.withCommon(vals)
	set := s.set.Get()
	// A storefront's e-mails carry its own name, logo and colour (the values
	// brand.logo and brand.color; panel.name is replaced by the caller).
	brand := mailkit.Brand{Name: v["panel.name"], Logo: set.PortalLogo, Color: set.PortalColor}
	if v["brand.logo"] != "" || v["brand.color"] != "" {
		brand.Logo, brand.Color = v["brand.logo"], v["brand.color"]
	}
	return mailkit.Render(brand, c, v, "", "")
}

func (s *Service) withCommon(vals map[string]string) map[string]string {
	v := map[string]string{}
	set := s.set.Get()
	v["panel.name"] = set.ServerName
	for k, x := range vals {
		v[k] = x
	}
	return v
}

// Message renders the current template for lang (its own version or the default).
func (s *Service) Message(ctx context.Context, key, lang, to string, vals map[string]string) (mailer.Message, error) {
	d := ByKey(key)
	if d == nil {
		return mailer.Message{}, fmt.Errorf("no e-mail template %q", key)
	}
	lang = s.b.Resolve(lang, "", "")
	c, _ := s.Current(ctx, d, lang)
	r := s.Render(d, c, vals)
	return mailer.Message{Category: key, To: to, Subject: r.Subject, Text: r.Text, HTML: r.HTML}, nil
}

// Examples: the example values of a template (the preview shows the panel's own name).
func Examples(d *Def) map[string]string { return mailkit.Examples(d.Vars, "panel.name") }
