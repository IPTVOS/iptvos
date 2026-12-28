package admin

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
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
	Error  string `json:"error,omitempty"`  // last known error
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

	mail := integration{Key: "mail", State: integrationState(h.mailOK(), "")}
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

	out = append(out, integration{Key: "tmdb", State: integrationState(h.vod != nil && h.vod.TMDBConfigured(ctx), "")})
	out = append(out, integration{Key: "cloudflare", State: integrationState(h.dns != nil && h.dns.DNSConnected(ctx), "")})
	pc := integration{Key: "proxycheck", State: integrationState(h.ng != nil && h.ng.KeySet(ctx), "")}
	if pc.State == "ok" && h.set.Get().VPNDetection == "proxycheck" {
		pc.Detail = "active"
	}
	out = append(out, pc)

	if cfg, err := h.st.BillingConfig(ctx); err == nil {
		on := cfg.APIKeyEnc != "" && cfg.ServerURL != "" && cfg.StoreID != ""
		it := integration{Key: "btcpay", State: integrationState(on, "")}
		if on {
			it.Detail = urlHost(cfg.ServerURL)
		}
		out = append(out, it)
	}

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
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
}
