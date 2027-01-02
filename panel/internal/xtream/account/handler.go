// Package account is the customer area and the shop (/api/account/…,
// /api/shop/…, /api/status): sign-in of customers and lines, self service,
// renewals and orders, tickets and help. It belongs to the panel side; the
// player API (package xtream) does not depend on it.
package account

import (
	"github.com/IPTVOS/iptvos/panel/internal/analytics"
	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/requests"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tickets"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

type Handler struct {
	tpl     *mailtpl.Service // the customer e-mails as templates (nil: the plain texts)
	xc      *xtream.Handler  // request gate, failed-login counting, error answers
	altcha  *altcha.Service  // public forms
	tickets *tickets.Service
	cfg     *config.Config
	b       *i18n.Bundle
	log     *i18n.Logger
	auth    *auth.Service
	st      *store.Store
	c       *cache.Cache
	set     *settings.Service
	box     *secure.Box      // line passwords (self service)
	doms    *domains.Service // customer links under the reseller's domain
	brands  *branding.Service
	hooks   *webhooks.Service
	bill    *billing.Service   // renewals, shop
	mail    *mailer.Mailer     // account e-mails
	req     *requests.Service  // title requests and reports of lines
	an      *analytics.Service // visitors of the shop
	engine  StreamEngine       // the stream servers (nil: none)

	// networkOf: an address's network and country (the notes on the status page; nil: not known)
	networkOf func(ip string) (asn int64, country string)
	notes     noteCache // the notes on the status page (help.go)
}

// StreamEngine ends a line's sessions on the stream servers.
type StreamEngine interface{ EndLine(line int64) }

// SetStreamEngine plugs in the stream servers (disconnecting a line's devices).
func (h *Handler) SetStreamEngine(e StreamEngine) { h.engine = e }

// SetAnalytics: the shop's visitor statistics (the beacon POST /api/a).
func (h *Handler) SetAnalytics(a *analytics.Service) { h.an = a }

func New(xc *xtream.Handler, cfg *config.Config, b *i18n.Bundle, log *i18n.Logger, a *auth.Service, st *store.Store, c *cache.Cache, set *settings.Service) *Handler {
	box, _ := secure.NewBox(cfg.SecretKey)
	return &Handler{xc: xc, cfg: cfg, b: b, log: log, auth: a, st: st, c: c, set: set, box: box}
}

// SetDomains, SetBranding, SetWebhooks: see the player API's setters.
func (h *Handler) SetDomains(d *domains.Service)   { h.doms = d }
func (h *Handler) SetBranding(b *branding.Service) { h.brands = b }
func (h *Handler) SetWebhooks(w *webhooks.Service) { h.hooks = w }

func (h *Handler) serverName() string { return h.set.Get().ServerName }

func (h *Handler) authError(w http.ResponseWriter, r *http.Request, err error) {
	h.xc.AuthError(w, r, err)
}
func (h *Handler) gate(w http.ResponseWriter, r *http.Request) bool { return h.xc.Gate(w, r) }
func (h *Handler) failedLogin(r *http.Request, username string)     { h.xc.FailedLogin(r, username) }

func stbHash(tok string) string { return xtream.TokenHash(tok) }

// Register adds the customer area's and the shop's routes.
func (h *Handler) Register(mux *http.ServeMux) {
	h.registerAccount(mux)
	h.registerShop(mux)
	if h.an != nil {
		mux.HandleFunc("POST /api/a", h.an.Handler())
	}
	h.registerSelfService(mux)
	h.registerLineRequests(mux)
}
