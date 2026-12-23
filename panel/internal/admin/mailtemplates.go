package admin

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"
)

// The customer e-mails as templates (internal/mailtpl):
//
//	GET    /api/admin/mail-templates                         every e-mail, which languages the owner changed
//	GET    /api/admin/mail-templates/{key}/{lang}            the current version, the default, the placeholders
//	PUT    /api/admin/mail-templates/{key}/{lang}            save {subject, body, button}
//	DELETE /api/admin/mail-templates/{key}/{lang}            back to the default
//	GET    /api/admin/mail-templates/{key}/{lang}/preview    the current version rendered (the list's small preview)
//	POST   /api/admin/mail-templates/{key}/{lang}/preview    render {subject, body, button} with the examples
//	POST   /api/admin/mail-templates/{key}/{lang}/test       … and send it to the signed-in admin
func (h *Handler) registerMailTemplates(mux *http.ServeMux) {
	p := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", next) }
	mux.HandleFunc("GET /api/admin/mail-templates", p(func(w http.ResponseWriter, r *http.Request) {
		if h.tpl == nil {
			http.NotFound(w, r)
			return
		}
		changed, err := h.st.MailTemplatesChanged(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		type item struct {
			*mailtpl.Def
			Changed []string `json:"changed"`
		}
		out := []item{}
		for _, d := range mailtpl.Defs {
			it := item{Def: d, Changed: []string{}}
			for _, l := range h.b.Supported() {
				if changed[d.Key+"/"+l] {
					it.Changed = append(it.Changed, l)
				}
			}
			out = append(out, it)
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"templates": out, "langs": h.b.Supported()})
	}))
	one := func(next func(w http.ResponseWriter, r *http.Request, d *mailtpl.Def, lang string)) http.HandlerFunc {
		return p(func(w http.ResponseWriter, r *http.Request) {
			d := mailtpl.ByKey(r.PathValue("key"))
			lang := r.PathValue("lang")
			if h.tpl == nil || d == nil || h.b.Match(lang) != lang {
				http.NotFound(w, r)
				return
			}
			next(w, r, d, lang)
		})
	}
	read := func(w http.ResponseWriter, r *http.Request, d *mailtpl.Def) (mailtpl.Content, bool) {
		var c mailtpl.Content
		if err := decode(w, r, &c); err != nil {
			h.badRequest(w, r, err.Error())
			return c, false
		}
		c.Subject, c.Body, c.Button = strings.TrimSpace(c.Subject), strings.TrimSpace(c.Body), strings.TrimSpace(c.Button)
		if c.Subject == "" || len(c.Subject) > 300 || c.Body == "" || len(c.Body) > 20000 || len(c.Button) > 80 {
			h.badRequest(w, r, "a subject (at most 300 characters), a text (at most 20000) and a button label of at most 80 are needed")
			return c, false
		}
		if bad := mailtpl.Check(d, c); len(bad) > 0 {
			httpx.JSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"code": "bad_placeholders", "message": "unknown placeholders or open sections: " + strings.Join(bad, ", "), "placeholders": bad}})
			return c, false
		}
		return c, true
	}
	mux.HandleFunc("GET /api/admin/mail-templates/{key}/{lang}", one(func(w http.ResponseWriter, r *http.Request, d *mailtpl.Def, lang string) {
		cur, custom := h.tpl.Current(r.Context(), d, lang)
		httpx.JSON(w, http.StatusOK, map[string]any{"key": d.Key, "lang": lang, "content": cur, "default": h.tpl.Default(d, lang), "custom": custom, "vars": d.Vars})
	}))
	mux.HandleFunc("GET /api/admin/mail-templates/{key}/{lang}/preview", one(func(w http.ResponseWriter, r *http.Request, d *mailtpl.Def, lang string) {
		cur, _ := h.tpl.Current(r.Context(), d, lang)
		httpx.JSON(w, http.StatusOK, h.tpl.Render(d, cur, mailtpl.Examples(d)))
	}))
	mux.HandleFunc("PUT /api/admin/mail-templates/{key}/{lang}", one(func(w http.ResponseWriter, r *http.Request, d *mailtpl.Def, lang string) {
		c, ok := read(w, r, d)
		if !ok {
			return
		}
		if err := h.tpl.Save(r.Context(), d, lang, c, principalName(r)); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("DELETE /api/admin/mail-templates/{key}/{lang}", one(func(w http.ResponseWriter, r *http.Request, d *mailtpl.Def, lang string) {
		if err := h.tpl.Reset(r.Context(), d, lang); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/admin/mail-templates/{key}/{lang}/preview", one(func(w http.ResponseWriter, r *http.Request, d *mailtpl.Def, lang string) {
		c, ok := read(w, r, d)
		if !ok {
			return
		}
		httpx.JSON(w, http.StatusOK, h.tpl.Render(d, c, mailtpl.Examples(d)))
	}))
	mux.HandleFunc("POST /api/admin/mail-templates/{key}/{lang}/test", one(func(w http.ResponseWriter, r *http.Request, d *mailtpl.Def, lang string) {
		c, ok := read(w, r, d)
		if !ok {
			return
		}
		pr := principal(r)
		if pr == nil || pr.Admin == nil || pr.Admin.Email == "" {
			h.badRequest(w, r, "your account has no e-mail address")
			return
		}
		if !h.mailOK() {
			h.badRequest(w, r, "e-mail is not set up")
			return
		}
		rd := h.tpl.Render(d, c, mailtpl.Examples(d))
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		msg := mailer.Message{Category: "test", To: pr.Admin.Email, Subject: "[Test] " + rd.Subject, Text: rd.Text, HTML: rd.HTML}
		if err := h.mail.Send(ctx, msg); err != nil {
			httpx.JSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "to": pr.Admin.Email})
	}))
}

// SetMailTemplates gives the handler the e-mail templates.
func (h *Handler) SetMailTemplates(t *mailtpl.Service) { h.tpl = t }
