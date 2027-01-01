package admin

import (
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Notification channels (admin and owner only – they hold bot tokens):
//
//	GET    /api/admin/notify/channels            list (secrets masked)
//	POST   /api/admin/notify/channels            create
//	PATCH  /api/admin/notify/channels/{id}       update (empty secret = keep)
//	DELETE /api/admin/notify/channels/{id}
//	POST   /api/admin/notify/channels/{id}/test  send a test message now
//	GET    /api/admin/notify/stream-digest       the channel report (interval, threshold)
//	PUT    /api/admin/notify/stream-digest
func (h *Handler) registerNotify(mux *http.ServeMux) {
	p := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.ProtectLead(next) }
	mux.HandleFunc("GET /api/admin/notify/channels", p(h.listNotify))
	mux.HandleFunc("POST /api/admin/notify/channels", p(h.createNotify))
	mux.HandleFunc("PATCH /api/admin/notify/channels/{id}", p(h.updateNotify))
	mux.HandleFunc("DELETE /api/admin/notify/channels/{id}", p(h.deleteNotify))
	mux.HandleFunc("POST /api/admin/notify/channels/{id}/test", p(h.testNotify))
	mux.HandleFunc("POST /api/admin/notify/expiry-mails", h.guard.Protect("admin", h.sendExpiryMails)) // Settings › General, with the settings right
	mux.HandleFunc("GET /api/admin/notify/stream-digest", p(func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{"digest": h.notify.DigestConfig(r.Context()), "intervals": notify.DigestIntervals})
	}))
	mux.HandleFunc("PUT /api/admin/notify/stream-digest", p(func(w http.ResponseWriter, r *http.Request) {
		var in notify.DigestSettings
		if err := decode(w, r, &in); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
		if !slices.Contains(notify.DigestIntervals, in.Interval) || in.Threshold < 1 || in.Threshold > 1000 {
			h.badRequest(w, r, "interval: one of 0, 15, 30, 60, 120; threshold: 1 to 1000")
			return
		}
		if err := h.notify.SetDigestConfig(r.Context(), in); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"digest": in})
	}))
}

// sendExpiryMails e-mails every reseller their expiring lines now.
func (h *Handler) sendExpiryMails(w http.ResponseWriter, r *http.Request) {
	n, err := h.notify.MailResellersNow(r.Context(), h.tz(), h.set.Get().ExpiryNoticeDays)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"sent": n})
}

type notifyView struct {
	store.NotifyChannel
	ChatID     string `json:"chat_id,omitempty"`
	HasToken   bool   `json:"has_token,omitempty"`
	To         string `json:"to,omitempty"`
	URL        string `json:"url,omitempty"`
	HasSecret  bool   `json:"has_secret,omitempty"`
	ConfigLost bool   `json:"config_lost,omitempty"` // cannot be decrypted
}

func (h *Handler) notifyView(c store.NotifyChannel) notifyView {
	v := notifyView{NotifyChannel: c}
	cfg, err := h.notify.Open(c)
	if err != nil {
		v.ConfigLost = true
		return v
	}
	v.ChatID, v.HasToken, v.To, v.HasSecret = cfg.ChatID, cfg.BotToken != "", cfg.To, cfg.Secret != ""
	v.URL = redactURL(cfg.URL)
	return v
}

// redactURL hides user info and query values (tokens) of a webhook URL.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return raw
	}
	if u.User != nil {
		u.User = url.User("•••")
	}
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			q.Set(k, "•••")
		}
		u.RawQuery = q.Encode()
	}
	return strings.ReplaceAll(u.String(), url.QueryEscape("•••"), "•••")
}

type notifyInput struct {
	Name     *string   `json:"name"`
	Kind     string    `json:"kind"`
	Events   *[]string `json:"events"`
	Enabled  *bool     `json:"enabled"`
	BotToken *string   `json:"bot_token"`
	ChatID   *string   `json:"chat_id"`
	To       *string   `json:"to"`
	URL      *string   `json:"url"`
	Secret   *string   `json:"secret"`
}

var telegramTokenRe = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{30,64}$`)

// apply merges the input into channel c and its config; "" for a secret
// keeps the stored one.
func (h *Handler) applyNotify(c *store.NotifyChannel, cfg *notify.Config, in notifyInput) string {
	if in.Name != nil {
		c.Name = strings.TrimSpace(*in.Name)
	}
	if c.Name == "" {
		return "name is required"
	}
	if in.Events != nil {
		ev := []string{}
		for _, e := range *in.Events {
			if !slices.Contains(notify.Types, e) {
				return "unknown event type " + e
			}
			if !slices.Contains(ev, e) {
				ev = append(ev, e)
			}
		}
		c.Events = ev
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	set := func(dst *string, v *string) {
		if v != nil && strings.TrimSpace(*v) != "" {
			*dst = strings.TrimSpace(*v)
		}
	}
	switch c.Kind {
	case "telegram":
		set(&cfg.BotToken, in.BotToken)
		set(&cfg.ChatID, in.ChatID)
		if !telegramTokenRe.MatchString(cfg.BotToken) {
			return "bot_token must look like 123456789:ABC… (from @BotFather)"
		}
		if cfg.ChatID == "" {
			return "chat_id is required"
		}
	case "email":
		set(&cfg.To, in.To)
		if cfg.To == "" {
			return "to is required"
		}
		for _, a := range strings.Split(cfg.To, ",") {
			if _, err := mail.ParseAddress(strings.TrimSpace(a)); err != nil {
				return "invalid e-mail address: " + strings.TrimSpace(a)
			}
		}
	case "webhook":
		set(&cfg.URL, in.URL)
		if in.Secret != nil {
			cfg.Secret = strings.TrimSpace(*in.Secret) // "" removes the signature
		}
		u, err := url.Parse(cfg.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return "url must be an absolute http(s) URL"
		}
	default:
		return "kind must be telegram, email or webhook"
	}
	return ""
}

func (h *Handler) listNotify(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListNotifyChannels(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]notifyView, 0, len(list))
	for _, c := range list {
		out = append(out, h.notifyView(c))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": out, "types": notify.Types, "email_ready": h.mailOK()})
}

func (h *Handler) createNotify(w http.ResponseWriter, r *http.Request) {
	var in notifyInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	c := store.NotifyChannel{Kind: in.Kind, Enabled: true, Events: []string{notify.TypeHealth, notify.TypeStream}}
	var cfg notify.Config
	if msg := h.applyNotify(&c, &cfg, in); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	sealed, err := h.notify.Seal(cfg)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	c.ConfigEnc = sealed
	saved, err := h.st.CreateNotifyChannel(r.Context(), c)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, h.notifyView(*saved))
}

func (h *Handler) loadNotify(w http.ResponseWriter, r *http.Request) (*store.NotifyChannel, bool) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return nil, false
	}
	c, err := h.st.NotifyChannel(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	return c, true
}

func (h *Handler) updateNotify(w http.ResponseWriter, r *http.Request) {
	c, ok := h.loadNotify(w, r)
	if !ok {
		return
	}
	var in notifyInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Kind = c.Kind // the kind of a channel never changes
	cfg, err := h.notify.Open(*c)
	if err != nil {
		cfg = notify.Config{} // lost key: the secrets must be entered again
	}
	if msg := h.applyNotify(c, &cfg, in); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if c.ConfigEnc, err = h.notify.Seal(cfg); err != nil {
		h.fail(w, r, err)
		return
	}
	saved, err := h.st.UpdateNotifyChannel(r.Context(), *c)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, h.notifyView(*saved))
}

func (h *Handler) deleteNotify(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	if err := h.st.DeleteNotifyChannel(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) testNotify(w http.ResponseWriter, r *http.Request) {
	c, ok := h.loadNotify(w, r)
	if !ok {
		return
	}
	if err := h.notify.Test(r.Context(), *c); err != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true})
}
