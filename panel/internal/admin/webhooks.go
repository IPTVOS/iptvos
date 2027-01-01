package admin

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// API webhooks (team: all; resellers: their own, for their lines):
//
//	GET    /api/admin/webhooks                    list + available events (of the caller's hooks, and of each hook's account)
//	POST   /api/admin/webhooks                    {url, events, description, enabled} -> includes the secret once
//	PUT    /api/admin/webhooks/{id}
//	DELETE /api/admin/webhooks/{id}
//	POST   /api/admin/webhooks/{id}/secret        new secret (returned once)
//	POST   /api/admin/webhooks/{id}/test          send a ping now
//	GET    /api/admin/webhooks/{id}/deliveries    last attempts
func (h *Handler) registerWebhooks(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/webhooks", h.guard.ProtectAny(h.listWebhooks))
	mux.HandleFunc("POST /api/admin/webhooks", h.guard.ProtectAny(func(w http.ResponseWriter, r *http.Request) { h.saveWebhook(w, r, nil) }))
	mux.HandleFunc("PUT /api/admin/webhooks/{id}", h.guard.ProtectAny(func(w http.ResponseWriter, r *http.Request) {
		if hk, ok := h.ownWebhook(w, r); ok {
			h.saveWebhook(w, r, hk)
		}
	}))
	mux.HandleFunc("DELETE /api/admin/webhooks/{id}", h.guard.ProtectAny(h.deleteWebhook))
	mux.HandleFunc("POST /api/admin/webhooks/{id}/secret", h.guard.ProtectAny(h.rotateWebhookSecret))
	mux.HandleFunc("POST /api/admin/webhooks/{id}/test", h.guard.ProtectAny(h.testWebhook))
	mux.HandleFunc("GET /api/admin/webhooks/{id}/deliveries", h.guard.ProtectAny(h.webhookDeliveries))
}

// SetWebhooks enables the webhook endpoints.
func (h *Handler) SetWebhooks(s *webhooks.Service) { h.hooks = s }

// webhookScope: nil for the team (all hooks), else the caller's own account.
// A viewer sees its own only.
func webhookScope(r *http.Request) []int64 {
	p := principal(r)
	if p.IsStaff() && p.Role != "viewer" {
		return nil
	}
	return []int64{p.ID()}
}

func newSecret() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return "whsec_" + hex.EncodeToString(b[:])
}

func (h *Handler) listWebhooks(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListWebhooks(r.Context(), webhookScope(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	type hookView struct {
		store.Webhook
		Offered []string `json:"offered"` // the events it may have: its account's
	}
	out := make([]hookView, 0, len(list))
	offered := map[int64][]string{}
	for _, hk := range list {
		var id int64
		if hk.AccountID != nil {
			id = *hk.AccountID
		}
		if offered[id] == nil {
			if offered[id], err = h.hookEvents(r, hk.AccountID); err != nil {
				h.fail(w, r, err)
				return
			}
		}
		out = append(out, hookView{hk, offered[id]})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"webhooks": out, "events": webhooks.EventsFor(principal(r).Admin)})
}

// hookEvents are the events the hooks of an account may have.
func (h *Handler) hookEvents(r *http.Request, account *int64) ([]string, error) {
	if account == nil {
		return webhooks.EventsFor(nil), nil
	}
	a, err := h.st.AdminByID(r.Context(), *account)
	if err != nil {
		return nil, err
	}
	return webhooks.EventsFor(a), nil
}

// ownWebhook loads the hook in the path if the caller may manage it.
func (h *Handler) ownWebhook(w http.ResponseWriter, r *http.Request) (*store.Webhook, bool) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return nil, false
	}
	hk, err := h.st.WebhookByID(r.Context(), id)
	if err == nil {
		if scope := webhookScope(r); scope != nil && (hk.AccountID == nil || *hk.AccountID != scope[0]) {
			err = store.ErrNotFound
		}
	}
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	return hk, true
}

func (h *Handler) saveWebhook(w http.ResponseWriter, r *http.Request, cur *store.Webhook) {
	var in struct {
		URL         string   `json:"url"`
		Events      []string `json:"events"`
		Description string   `json:"description"`
		Enabled     *bool    `json:"enabled"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.URL = strings.TrimSpace(in.URL)
	if !webhooks.ValidURL(in.URL) {
		h.badRequest(w, r, "url must be an http(s) URL of a public server")
		return
	}
	allowed := webhooks.EventsFor(principal(r).Admin)
	if cur != nil { // the team may change a reseller's hook, not give it more
		var err error
		if allowed, err = h.hookEvents(r, cur.AccountID); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	for _, e := range in.Events {
		if !slices.Contains(allowed, e) {
			h.badRequest(w, r, "unknown event: "+e)
			return
		}
	}
	if utf8.RuneCountInString(in.Description) > 200 {
		h.badRequest(w, r, "description: max 200 characters")
		return
	}
	hk := store.Webhook{URL: in.URL, Events: in.Events, Description: strings.TrimSpace(in.Description), Enabled: in.Enabled == nil || *in.Enabled}
	var id int64
	secret := ""
	if cur == nil {
		if p := principal(r); p.Admin != nil {
			aid := p.Admin.ID
			hk.AccountID = &aid
		}
		list, err := h.st.ListWebhooks(r.Context(), webhookScope(r))
		if err != nil {
			h.fail(w, r, err)
			return
		}
		own := 0 // the team sees every account's hooks; the limit is the account's
		for _, x := range list {
			if (x.AccountID == nil) == (hk.AccountID == nil) && (hk.AccountID == nil || *x.AccountID == *hk.AccountID) {
				own++
			}
		}
		if own >= 20 {
			h.badRequest(w, r, "at most 20 webhooks")
			return
		}
		secret = newSecret()
		hk.SecretEnc = h.secretBox.Seal(secret)
	} else {
		id = cur.ID
	}
	saved, err := h.st.SaveWebhook(r.Context(), id, hk)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := map[string]any{"webhook": saved}
	if secret != "" {
		out["secret"] = secret
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	hk, ok := h.ownWebhook(w, r)
	if !ok {
		return
	}
	if err := h.st.DeleteWebhook(r.Context(), hk.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) rotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	hk, ok := h.ownWebhook(w, r)
	if !ok {
		return
	}
	secret := newSecret()
	hk.SecretEnc = h.secretBox.Seal(secret)
	if _, err := h.st.SaveWebhook(r.Context(), hk.ID, *hk); err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"secret": secret})
}

func (h *Handler) testWebhook(w http.ResponseWriter, r *http.Request) {
	hk, ok := h.ownWebhook(w, r)
	if !ok || h.hooks == nil {
		return
	}
	httpx.JSON(w, http.StatusOK, h.hooks.Test(r.Context(), *hk))
}

func (h *Handler) webhookDeliveries(w http.ResponseWriter, r *http.Request) {
	hk, ok := h.ownWebhook(w, r)
	if !ok {
		return
	}
	list, err := h.st.WebhookDeliveries(r.Context(), hk.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}
