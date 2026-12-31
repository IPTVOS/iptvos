package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// E-mail sending (SMTP) for password resets, invitations, tickets,
// notifications and customer mails – owner only, it holds the SMTP password:
//
//	GET    /api/admin/mail-settings       current settings (password masked)
//	PUT    /api/admin/mail-settings       save and use at once (empty password = keep the stored one)
//	DELETE /api/admin/mail-settings       remove them: no e-mail is sent until set up again
//	POST   /api/admin/mail-settings/test  send a test mail with the given settings (not saved)
//	GET    /api/admin/mail-failures       the e-mails that were not sent {items}
//	DELETE /api/admin/mail-failures       empty that list
func (h *Handler) registerMailSettings(mux *http.ServeMux) {
	p := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("owner", next) }
	mux.HandleFunc("GET /api/admin/mail-settings", p(h.getMailSettings))
	mux.HandleFunc("PUT /api/admin/mail-settings", p(h.saveMailSettings))
	mux.HandleFunc("DELETE /api/admin/mail-settings", p(h.deleteMailSettings))
	mux.HandleFunc("POST /api/admin/mail-settings/test", p(h.testMailSettings))
	mux.HandleFunc("GET /api/admin/mail-failures", p(h.mailFailures))
	mux.HandleFunc("DELETE /api/admin/mail-failures", p(h.clearMailFailures))
}

// mailSettingKey holds the panel's SMTP settings, sealed (password included).
const mailSettingKey = "smtp_config_enc"

type mailSettings struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
	Pass string `json:"pass,omitempty"`
	From string `json:"from"`
	TLS  string `json:"tls"` // starttls | tls | none
}

func (m mailSettings) config() mailer.Config {
	return mailer.Config{Host: m.Host, Port: m.Port, User: m.User, Pass: m.Pass, From: m.From, TLS: m.TLS}
}

func panelMailSettings(ctx context.Context, st *store.Store, box *secure.Box) (*mailSettings, error) {
	sealed, err := st.Setting(ctx, mailSettingKey, "")
	if err != nil || sealed == "" {
		return nil, err
	}
	raw, err := box.Open(sealed)
	if err != nil {
		return nil, err
	}
	var m mailSettings
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// mailImportedKey marks that SMTP_* of the server configuration was taken over
// into the database once (afterwards only the panel's settings count).
const mailImportedKey = "smtp_env_imported"

// LoadMailSettings applies the SMTP settings of the database at start. They
// are the only source (and part of every backup): SMTP_* of the server
// configuration is taken over once, on the first start that finds it.
func LoadMailSettings(ctx context.Context, st *store.Store, box *secure.Box, m *mailer.Mailer, env mailer.Config) error {
	s, err := panelMailSettings(ctx, st, box)
	if err != nil {
		return err
	}
	if s == nil && env.Host != "" {
		if done, _ := st.Setting(ctx, mailImportedKey, ""); done == "" {
			s = &mailSettings{Host: env.Host, Port: env.Port, User: env.User, Pass: env.Pass, From: env.From, TLS: env.TLS}
			if s.TLS == "" {
				s.TLS = "starttls"
			}
			raw, _ := json.Marshal(s)
			if err := st.SetSetting(ctx, mailSettingKey, box.Seal(string(raw))); err != nil {
				m.Set(s.config()) // e.g. a read-only database: send with them anyway
				return err
			}
		}
	}
	_ = st.SetSetting(ctx, mailImportedKey, "1")
	if s == nil {
		m.Set(mailer.Config{}) // no e-mail until it is set up in the panel
		return nil
	}
	m.Set(s.config())
	return nil
}

// SetMailer gives the handler the mailer (sending, test mails, status).
func (h *Handler) SetMailer(m *mailer.Mailer) { h.mail = m }

// WatchMail keeps how the panel's e-mails went: the last use, for Settings ›
// Integrations, and each one that was not sent, for Settings › E-mail. A
// newsletter's are in its own list.
func WatchMail(m *mailer.Mailer, st *store.Store, uses *lastuse.Tracker) {
	m.Watch(func(msg mailer.Message, err error) {
		if err != nil && !m.Enabled() {
			return // no mail server: nothing was tried (the page says so)
		}
		uses.Note(lastuse.Mail, err, mailer.Problem(err))
		if err == nil || msg.Category == "newsletter" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = st.NoteMailFailure(ctx, msg.To, msg.Category, err.Error())
	})
}

func (h *Handler) mailFailures(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.MailFailures(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list})
}

func (h *Handler) clearMailFailures(w http.ResponseWriter, r *http.Request) {
	if err := h.st.ClearMailFailures(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mailOK: e-mail can be sent.
func (h *Handler) mailOK() bool { return h.mail != nil && h.mail.Enabled() }

func (h *Handler) getMailSettings(w http.ResponseWriter, r *http.Request) {
	s, err := panelMailSettings(r.Context(), h.st, h.secretBox)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	source, cur := "none", mailSettings{Port: 587, TLS: "starttls"}
	if s != nil {
		source, cur = "panel", *s
	}
	hasPass := cur.Pass != ""
	cur.Pass = ""
	if cur.TLS == "" {
		cur.TLS = "starttls"
	}
	out := map[string]any{"source": source, "settings": cur, "has_password": hasPass, "configured": h.mailOK()}
	httpx.JSON(w, http.StatusOK, out)
}

// readMailSettings decodes and checks the form; an empty password keeps the
// one saved in the panel.
func (h *Handler) readMailSettings(w http.ResponseWriter, r *http.Request, in any) (*mailSettings, bool) {
	if err := decode(w, r, in); err != nil {
		h.badRequest(w, r, err.Error())
		return nil, false
	}
	var m *mailSettings
	switch v := in.(type) {
	case *mailSettings:
		m = v
	case *mailTestInput:
		m = &v.mailSettings
	}
	m.Host, m.User, m.From = strings.TrimSpace(m.Host), strings.TrimSpace(m.User), strings.TrimSpace(m.From)
	if m.TLS == "" {
		m.TLS = "starttls"
	}
	if m.Port == 0 {
		m.Port = map[string]int{"tls": 465, "none": 25}[m.TLS]
		if m.Port == 0 {
			m.Port = 587
		}
	}
	if _, err := mail.ParseAddress(m.From); err != nil || m.Host == "" || strings.ContainsAny(m.Host, " /:") ||
		m.Port < 1 || m.Port > 65535 || (m.TLS != "starttls" && m.TLS != "tls" && m.TLS != "none") {
		h.badRequest(w, r, "server, port (1–65535), encryption (starttls, tls, none) and a sender address like \"IPTVOS <no-reply@example.com>\" are required")
		return nil, false
	}
	if m.Pass == "" && m.User != "" {
		if old, _ := panelMailSettings(r.Context(), h.st, h.secretBox); old != nil && old.User == m.User {
			m.Pass = old.Pass
		}
	}
	if m.User == "" {
		m.Pass = ""
	}
	return m, true
}

func (h *Handler) saveMailSettings(w http.ResponseWriter, r *http.Request) {
	m, ok := h.readMailSettings(w, r, &mailSettings{})
	if !ok {
		return
	}
	raw, _ := json.Marshal(m)
	if err := h.st.SetSetting(r.Context(), mailSettingKey, h.secretBox.Seal(string(raw))); err != nil {
		h.fail(w, r, err)
		return
	}
	if h.mail != nil {
		h.mail.Set(m.config())
		h.uses.Forget(r.Context(), lastuse.Mail)
	}
	h.getMailSettings(w, r)
}

func (h *Handler) deleteMailSettings(w http.ResponseWriter, r *http.Request) {
	if err := h.st.SetSetting(r.Context(), mailSettingKey, ""); err != nil {
		h.fail(w, r, err)
		return
	}
	if h.mail != nil {
		h.mail.Set(mailer.Config{}) // e-mail off
	}
	h.getMailSettings(w, r)
}

type mailTestInput struct {
	mailSettings
	To string `json:"to"`
}

func (h *Handler) testMailSettings(w http.ResponseWriter, r *http.Request) {
	var in mailTestInput
	m, ok := h.readMailSettings(w, r, &in)
	if !ok {
		return
	}
	if _, err := mail.ParseAddress(in.To); err != nil {
		h.badRequest(w, r, "to: a valid e-mail address is required")
		return
	}
	lang := i18n.LangFrom(r.Context())
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	server := m.Host
	err := mailer.SendWith(ctx, m.config(), mailer.Message{Category: "test", To: in.To,
		Subject: h.b.T(lang, "mail.smtp_test_subject"), Text: h.b.T(lang, "mail.smtp_test_body", "server", server)})
	if err != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true})
}
