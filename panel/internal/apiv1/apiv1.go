// Package apiv1 is the Reseller API v1 (/api/v1/…): a thin, versioned layer
// for billing systems such as WHMCS. It authenticates like the panel API
// (personal ipk_ keys, the account's role, scope and credits, audit log,
// webhooks) and calls the same store functions, but its contract is frozen:
//
//   - request bodies ignore unknown fields (Decode);
//   - errors carry stable codes (httpx.V1Code), never the panel's message keys;
//   - every write accepts an Idempotency-Key header (idempotent): the first
//     successful response is kept 48 hours and replayed for the same key and
//     request, so a retry never charges twice;
//   - it changes only with a new version (/api/v2).
//
// Endpoints (the contract: openapi.json, served at GET /api/v1/openapi.json
// and shown on the panel's /api-docs page):
//
//	GET    /api/v1/ping                         account, role, credits, key scopes, panel and API version, whmcs_module
//	GET    /api/v1/packages                     the packages lines can be made with
//	GET    /api/v1/addons                       the add-ons lines can get on top (addons.go), with /lines/{id}/addons
//	GET    /api/v1/credits                      balance and credits.low threshold
//	GET    /api/v1/lines?external_ref=&username=&status=&updated_since=&after=&limit=  list and find lines, a page at a time
//	POST   /api/v1/lines                        create
//	GET    /api/v1/lines/{id}                   status, expiry, package
//	DELETE /api/v1/lines/{id}                   delete (refund inside the refund window)
//	POST   /api/v1/lines/{id}/suspend|unsuspend
//	POST   /api/v1/lines/{id}/renew             {package_id?}
//	POST   /api/v1/lines/{id}/extend            {days}: without a package (the team, unlimited plans)
//	POST   /api/v1/lines/{id}/change-package    {package_id}: expiry kept, upgrade pro-rated
//	POST   /api/v1/lines/{id}/password          {password?}
//	GET    /api/v1/lines/{id}/access            M3U, Xtream, Enigma2, MAG portal
//	POST   /api/v1/lines/{id}/external-ref      {external_ref}: link the line to a billing system's service (reconcile.go)
//	GET    /api/v1/lines/panel-orders?after=&limit=  panel orders on lines a billing system manages
//	GET    /api/v1/whmcs-module/download        the WHMCS module this panel ships (whmcs.go)
//	POST   /api/v1/sso                          {line_id?}: one-time sign-in link to the panel (panel:login)
//	GET    /api/v1/storefront/external-urls     the account's storefronts and their external-shop addresses (storefront:write)
//	PUT    /api/v1/storefront/external-urls     set them
//	GET    /api/v1/lines/{id}/activity          the addresses a line was used from (connections.go)
//	GET    /api/v1/connections?line_id=         live connections; DELETE /api/v1/connections/{id} ends one
//	GET    /api/v1/channels, /bouquets, /categories, /titles   the content the account's lines may contain (catalog.go)
//	GET    /api/v1/stats                        lines, viewers and (the team) channels (stats.go)
//	GET    /api/v1/servers                      the stream servers and their load (the team; stats.go)
//	GET    /api/v1/resellers …                  reseller accounts below the caller, their credits and prices (resellers.go)
package apiv1

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Version is the API version this panel speaks (ping's api_version).
// 2: every credit amount is a decimal number with one place (2.5), where
// version 1 sent and took whole numbers (migration 0216, CHANGELOG).
const Version = 2

// maxBody: the largest request body of a v1 call.
const maxBody = 256 << 10

type API struct {
	guard   *adminauth.Service
	st      *store.Store
	b       *i18n.Bundle
	log     *i18n.Logger
	version string // panel version
	lines   Lines  // the panel's line handlers (SetLines)
	// moduleDir: where the release's WHMCS module lives (SetWHMCSModule).
	moduleDir func() string
	fronts    Storefronts // SetStorefronts
	engine    Engine      // SetEngine (nil: no stream engine)
}

func New(guard *adminauth.Service, st *store.Store, b *i18n.Bundle, log *i18n.Logger, panelVersion string) *API {
	return &API{guard: guard, st: st, b: b, log: log, version: panelVersion}
}

// Router is where the routes go (the public *http.ServeMux).
type Router interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// Register mounts /api/v1/ on the public mux.
func (a *API) Register(mux Router) {
	mux.HandleFunc("GET /api/v1/ping", a.read(a.ping))
	mux.HandleFunc("GET /api/v1/openapi.json", a.openAPI)
	mux.HandleFunc("GET /api/v1/packages", a.read(a.packages))
	mux.HandleFunc("GET /api/v1/addons", a.read(a.addons))
	mux.HandleFunc("GET /api/v1/credits", a.read(a.credits))
	if a.lines != nil {
		a.registerLines(mux)
		mux.HandleFunc("GET /api/v1/stats", a.read(a.stats))
	}
	a.registerCatalog(mux)
	mux.HandleFunc("GET /api/v1/servers", a.read(a.servers))
	a.registerResellers(mux)
	a.registerWHMCS(mux)
}

// NotFound answers every /api/v1/ request the mux has no v1 route for with a
// v1 not_found and passes everything else to next.
// A "/api/v1/" catch-all on the mux itself is not possible: it conflicts with
// the Xtream short URL GET /{username}/{password}/{file}, which would
// otherwise also take /api/v1/<name>.
func (a *API) NotFound(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpx.IsV1(r.URL.Path) {
			if _, pattern := mux.Handler(r); !isV1Pattern(pattern) {
				a.fail(w, r, http.StatusNotFound, "error.not_found")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isV1Pattern: a mux pattern ("GET /api/v1/ping") routes a v1 path.
func isV1Pattern(pattern string) bool {
	if i := strings.IndexByte(pattern, '/'); i >= 0 {
		return httpx.IsV1(pattern[i:])
	}
	return false
}

// read guards a v1 read; write guards a v1 write and makes it idempotent.
// Both admit every account role; the key's scopes, the reseller scope and
// the staff rights are checked by the guard.
func (a *API) read(h http.HandlerFunc) http.HandlerFunc  { return a.guard.ProtectAny(h) }
func (a *API) write(h http.HandlerFunc) http.HandlerFunc { return a.guard.ProtectAny(a.idempotent(h)) }

// fail writes a v1 error (the stable code of key, a localized message).
func (a *API) fail(w http.ResponseWriter, r *http.Request, status int, key string, args ...string) {
	httpx.Error(w, r, a.b, status, key, args...)
}

func (a *API) internal(w http.ResponseWriter, r *http.Request, err error) {
	a.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
	a.fail(w, r, http.StatusInternalServerError, "error.internal")
}

// Decode reads a JSON body into v. Unknown fields are ignored – a client
// written for a later v1 keeps working – and an empty body is no error.
// false: a bad_request error was written.
func (a *API) Decode(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v)
	if err == nil || err == io.EOF {
		return true
	}
	a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON body")
	return false
}

type pingView struct {
	APIVersion   int            `json:"api_version"`
	PanelVersion string         `json:"panel_version"`
	AccountID    int64          `json:"account_id"` // 0 = the panel's ADMIN_TOKEN
	Username     string         `json:"username"`
	Role         string         `json:"role"`
	Credits      *credit.Amount `json:"credits"` // reseller accounts (one decimal place, e.g. 2.5); null = not billed in credits
	Scopes       []string       `json:"scopes"`
	KeyName      string         `json:"key_name,omitempty"`
	// KeyExpiresAt: when the key stops working (null = never, and for the ADMIN_TOKEN).
	KeyExpiresAt *time.Time `json:"key_expires_at"`
	// AllowedIPs: the key's allow-list (empty = any address); ClientIP: the
	// address this call came from, as the panel sees it (the one to allow).
	AllowedIPs []string `json:"allowed_ips"`
	ClientIP   string   `json:"client_ip"`
	// WHMCSModule: the WHMCS module this panel ships (null = none).
	WHMCSModule *moduleView `json:"whmcs_module"`
}

// ping: "Test connection" of a billing system.
func (a *API) ping(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	v := pingView{APIVersion: Version, PanelVersion: strings.TrimPrefix(a.version, "v"), Role: p.Role, Scopes: adminauth.AllScopes,
		WHMCSModule: a.module(r), AllowedIPs: []string{}, ClientIP: httpx.ClientIP(r)}
	if p.KeyID != 0 {
		v.Scopes, v.KeyName, v.KeyExpiresAt = p.Scopes, p.KeyName, p.KeyExpires
		if p.AllowedIPs != nil {
			v.AllowedIPs = p.AllowedIPs
		}
	}
	if p.Admin != nil {
		v.AccountID, v.Username = p.Admin.ID, p.Admin.Username
		if store.IsResellerRole(p.Admin.Role) {
			c := p.Admin.Credits
			v.Credits = &c
		}
	}
	httpx.JSON(w, http.StatusOK, v)
}

// packageView is a package in v1.
type packageView struct {
	ID             int           `json:"id"`
	Name           string        `json:"name"`
	DurationDays   int           `json:"duration_days"`
	TrialHours     *int          `json:"trial_hours"`     // trial packages: runtime in hours (null = duration_days)
	MaxConnections int           `json:"max_connections"` // 0 = unlimited
	Credits        credit.Amount `json:"credits"`         // charged per line and per renewal (a reseller: its own price); one decimal place
	IsTrial        bool          `json:"is_trial"`
	Enabled        bool          `json:"enabled"` // resellers only see the enabled packages they may sell
	// What a line made with the package starts with (its access rules), and
	// the kinds of line the package is for: all | line | mag.
	AllowedCountries []string `json:"allowed_countries"`
	AllowedUAs       []string `json:"allowed_uas"`
	ISPLock          bool     `json:"isp_lock"`
	AllowVPN         bool     `json:"allow_vpn"`
	LineKinds        string   `json:"line_kinds"`
	// … and how it is served: the stream server its viewers go to first
	// (0 = none), the output formats its players may ask for (ts, hls,
	// player; empty = all) and the rule when all connections are in use.
	// for the team's keys only
	PreferServer *int      `json:"prefer_server,omitempty"`
	OutFormats   *[]string `json:"out_formats,omitempty"`
	ConnRule     *string   `json:"conn_rule,omitempty"`
}

func (a *API) packages(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	var list []store.Package
	var err error
	if p.IsStaff() {
		list, err = a.st.ListPackages(r.Context(), false)
	} else {
		list, err = a.st.PackagesFor(r.Context(), p.Admin, a.guard.TrialDefaults())
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]packageView, 0, len(list))
	staff := p.IsStaff()
	for _, p := range list {
		v := packageView{ID: p.ID, Name: p.Name, DurationDays: p.DurationDays, TrialHours: p.TrialHours,
			MaxConnections: p.MaxConnections, Credits: p.Credits, IsTrial: p.IsTrial, Enabled: p.Enabled,
			AllowedCountries: nonNil(p.Rules.AllowedCountries), AllowedUAs: nonNil(p.Rules.AllowedUAs),
			ISPLock: p.Rules.ISPLock, AllowVPN: p.Rules.AllowVPN, LineKinds: p.LineKinds}
		if staff {
			v.PreferServer, v.OutFormats, v.ConnRule = &p.Rules.PreferServer, new(nonNil(p.Rules.OutFormats)), &p.Rules.ConnRule
		}
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"packages": out})
}

// credits: the balance of a reseller account (null for the team, which is
// not billed in credits) and its credits.low threshold (0 = off).
func (a *API) credits(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	out := map[string]any{"credits": nil, "credits_low_at": 0, "sub_reseller_fee": 0, "trial_min_credits": 0}
	if p.Admin != nil && store.IsResellerRole(p.Admin.Role) {
		out["credits"], out["credits_low_at"] = p.Admin.Credits, p.Admin.CreditsLowAt
		// what its permissions ask: the fee POST /resellers books, the balance a trial line needs
		rights, err := a.guard.Rights(r.Context(), p)
		if err != nil {
			a.internal(w, r, err)
			return
		}
		out["sub_reseller_fee"], out["trial_min_credits"] = rights.SubFee, rights.TrialMinCredits
		if rights.TrialMinCredits > 0 { // not asked of an account on an unlimited plan
			plan, err := a.st.PlanFor(r.Context(), p.ID())
			if err != nil {
				a.internal(w, r, err)
				return
			}
			if plan != nil {
				out["trial_min_credits"] = 0
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// nonNil: a list for JSON, never null.
func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}
