package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
)

// External services at a glance (Settings › Integrations): whether each is
// set up, and its last known error. Secrets never leave the server.
//
//	GET /api/admin/integrations
func (h *Handler) registerIntegrations(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/integrations", h.guard.Protect("admin", h.integrations))
}

type integration struct {
	Key    string `json:"key"`
	State  string `json:"state"`            // ok | off | error
	Count  int    `json:"count,omitempty"`  // entries (channels …)
	Detail string `json:"detail,omitempty"` // server or address, never a secret
	Error  string `json:"error,omitempty"`  // last known error, word for word: only for the owner
	// how the last use went (mail, tmdb, cloudflare, proxycheck)
	Problem string     `json:"problem,omitempty"`  // what is missing, a key the page has a text for
	ErrorAt *time.Time `json:"error_at,omitempty"` // when Error happened
	OKAt    *time.Time `json:"ok_at,omitempty"`    // when it worked last (to about ten minutes)
}

// SetUses plugs in what remembers the services' last use.
func (h *Handler) SetUses(t *lastuse.Tracker) { h.uses = t }

// usedService is a service with its last use; off when it is not set up.
func (h *Handler) usedService(ctx context.Context, key string, configured bool) integration {
	it := integration{Key: key, State: integrationState(configured, "")}
	if !configured {
		return it
	}
	u := h.uses.Last(ctx, key)
	it.State, it.OKAt = integrationState(true, u.Error), u.OKAt
	if u.Error != "" {
		it.Error, it.Problem, it.ErrorAt = u.Error, u.Problem, u.ErrorAt
	}
	return it
}

// ownerReads: the request is the owner's (or the API token's), who may read
// what other servers and programs answered word for word.
func ownerReads(r *http.Request) bool {
	p := principal(r)
	return p != nil && (p.APIKey || p.Role == "owner")
}

// integrationState: off when not set up, error when the last use failed.
func integrationState(ok bool, errMsg string) string {
	switch {
	case !ok:
		return "off"
	case errMsg != "":
		return "error"
	}
	return "ok"
}

func urlHost(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return ""
}

func (h *Handler) integrations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var out []integration

	mail := h.usedService(ctx, lastuse.Mail, h.mailOK())
	if h.mailOK() {
		mail.Detail = h.mail.Config().Host
	}
	out = append(out, mail)

	if h.tickets != nil {
		b, st := h.tickets.Mailbox(ctx)
		on := b.Enabled && b.Host != ""
		it := integration{Key: "ticket_mailbox", State: integrationState(on, st.LastError)}
		if on {
			it.Detail, it.Error = b.Address, st.LastError
		}
		out = append(out, it)
	}

	out = append(out, h.usedService(ctx, lastuse.TMDB, h.vod != nil && h.vod.TMDBConfigured(ctx)))
	if h.subs != nil {
		out = append(out, h.usedService(ctx, subtitles.Use, h.subs.Configured(ctx)))
	}
	out = append(out, h.usedService(ctx, lastuse.Cloudflare, h.dns != nil && h.dns.DNSConnected(ctx)))
	pcUsed := h.set.Get().VPNDetection == "proxycheck" // it also works without a key
	pc := h.usedService(ctx, lastuse.Proxycheck, h.ng != nil && (pcUsed || h.ng.KeySet(ctx)))
	if pc.State != "off" && pcUsed {
		pc.Detail = "active"
	}
	out = append(out, pc)

	if c, err := h.st.SelectedPay11(ctx, nil); err == nil || errors.Is(err, store.ErrNotFound) {
		it := integration{Key: "11pay", State: integrationState(c != nil && c.Enabled, "")}
		if c != nil {
			it.Detail = urlHost(c.Origin)
		}
		out = append(out, it)
	}

	if list, err := h.st.ListNotifyChannels(ctx); err == nil {
		it := integration{Key: "notify"}
		for _, x := range list {
			if x.Enabled {
				it.Count++
				if x.LastError != "" && it.Error == "" {
					it.Error = x.Name + ": " + x.LastError
				}
			}
		}
		it.State = integrationState(it.Count > 0, it.Error)
		out = append(out, it)
	}
	if !ownerReads(r) {
		for i := range out {
			out[i].Error = "" // State and Problem say what others need
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
}
