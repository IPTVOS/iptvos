package apiv1

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/whmcsmod"
)

// What the WHMCS module needs beyond provisioning: its own updates from
// the panel it talks to (ping's whmcs_module, the download), "Open in panel"
// (sso) and the setup wizard's storefront step (storefront/external-urls).

// SetWHMCSModule tells where the release's WHMCS module lives (the release
// directory; "" = nowhere, ping's whmcs_module is null).
func (a *API) SetWHMCSModule(dir func() string) { a.moduleDir = dir }

// Storefronts are the storefront settings the setup wizard fills in
// (manage.Service); without them storefront/external-urls is not_found.
type Storefronts interface {
	ExternalShops(ctx context.Context, p *adminauth.Principal) ([]store.Storefront, error)
	SetExternalShop(ctx context.Context, p *adminauth.Principal, id int64, on *bool, e store.SFExternal) (*store.Storefront, string, error)
}

// SetStorefronts mounts storefront/external-urls.
func (a *API) SetStorefronts(s Storefronts) { a.fronts = s }

func (a *API) registerWHMCS(mux Router) {
	mux.HandleFunc("GET /api/v1/whmcs-module/download", a.read(a.moduleDownload))
	mux.HandleFunc("POST /api/v1/sso", a.guard.ProtectAny(a.sso)) // not replayed: the link works once
	if a.fronts != nil {
		mux.HandleFunc("GET /api/v1/storefront/external-urls", a.read(a.externalURLs))
		mux.HandleFunc("PUT /api/v1/storefront/external-urls", a.write(a.setExternalURLs))
	}
}

// moduleView is ping's whmcs_module: the module this panel ships.
type moduleView struct {
	Version   string   `json:"version"`
	File      string   `json:"file"`
	Size      int64    `json:"size"`
	SHA256    string   `json:"sha256"`
	Changelog []string `json:"changelog"` // this version's entries
	// MinAPIVersion: the lowest panel api_version the module works with.
	MinAPIVersion int    `json:"min_api_version"`
	DownloadURL   string `json:"download_url"` // with the key (lines:read)
	// SHA256SUMS: the sha256sum line of the zip, signed with the release
	// key (Signature: ed25519, base64). Both null: the release is unsigned.
	SHA256SUMS *string `json:"sha256sums"`
	Signature  *string `json:"signature"`
}

func (a *API) module(r *http.Request) *moduleView {
	if a.moduleDir == nil {
		return nil
	}
	m, err := whmcsmod.Find(a.moduleDir())
	if err != nil {
		return nil
	}
	scheme := "http"
	if httpx.IsHTTPS(r) {
		scheme = "https"
	}
	v := &moduleView{Version: m.Version, File: m.File, Size: m.Size, SHA256: m.SHA256, Changelog: m.Changelog,
		MinAPIVersion: m.MinAPIVersion, DownloadURL: scheme + "://" + r.Host + "/api/v1/whmcs-module/download"}
	if m.Sig != nil {
		sums, sig := string(m.Sums), base64.StdEncoding.EncodeToString(m.Sig)
		v.SHA256SUMS, v.Signature = &sums, &sig
	}
	return v
}

// moduleDownload: GET /api/v1/whmcs-module/download, the zip of ping's
// whmcs_module.
func (a *API) moduleDownload(w http.ResponseWriter, r *http.Request) {
	if a.moduleDir == nil || !whmcsmod.Serve(w, r, a.moduleDir()) {
		a.fail(w, r, http.StatusNotFound, "error.not_found")
	}
}

// sso: POST /api/v1/sso {line_id?} – a one-time sign-in link (60 seconds)
// to the panel as the key's account, on the line's page when line_id is
// one of its lines. Only with a key (panel:login): a browser session has
// no use for it, and a "sign in as" session must not become a full one.
func (a *API) sso(w http.ResponseWriter, r *http.Request) {
	var in struct {
		LineID int64 `json:"line_id"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	p := adminauth.PrincipalFrom(r.Context())
	if p.KeyID == 0 || p.Admin == nil {
		a.fail(w, r, http.StatusForbidden, "error.forbidden", "detail", "sign-in links are made with a personal API key")
		return
	}
	page := ""
	if in.LineID != 0 {
		u, ok := a.lineByID(w, r, in.LineID)
		if !ok {
			return
		}
		page = "lines/" + strconv.FormatInt(u.ID, 10) + "/edit"
	}
	link, exp, err := a.guard.SSOLink(r.Context(), r, p, page)
	if adminauth.IsNoLinkBase(err) {
		a.fail(w, r, http.StatusServiceUnavailable, "error.public_url_missing")
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"url": link, "expires_at": exp.UTC().Format(time.RFC3339)})
}

// externalView is a storefront as the setup wizard sees it: whether it
// sells through another shop – which then bills every line there, the
// panel takes no money – and the addresses (see store.SFExternal).
type externalView struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Slug        string            `json:"slug"`
	Status      string            `json:"status"` // draft | published
	IsDefault   bool              `json:"is_default"`
	External    bool              `json:"external"`     // its plans link to the other shop
	URL         string            `json:"url"`          // for every package without its own
	Packages    map[string]string `json:"packages"`     // package id -> order address (without one, and no url: not shown)
	RenewURL    string            `json:"renew_url"`    // the client area; required while external
	PanelTrials bool              `json:"panel_trials"` // free trials stay on the panel
	// PanelLogin: the customers sign in to the panel read-only (readonly)
	// or not at all (off).
	PanelLogin string `json:"panel_login"`
	// OpenOrders: unpaid orders of the panel's checkout (they stay open).
	OpenOrders int `json:"open_orders"`
}

func (a *API) externalOf(ctx context.Context, f *store.Storefront) externalView {
	e := f.Options.OrderVia.External
	v := externalView{ID: f.ID, Name: f.Name, Slug: f.Slug, Status: f.Status, IsDefault: f.IsDefault,
		External: f.Options.OrderVia.Mode == "external", URL: e.URL, Packages: e.Packages,
		RenewURL: e.RenewURL, PanelTrials: e.PanelTrials, PanelLogin: e.PanelLogin}
	if v.Packages == nil {
		v.Packages = map[string]string{}
	}
	if v.PanelLogin == "" {
		v.PanelLogin = store.PanelLoginReadonly
	}
	v.OpenOrders, _ = a.st.OpenStorefrontOrders(ctx, f.ID, f.IsDefault)
	return v
}

// externalURLs: GET /api/v1/storefront/external-urls, the account's storefronts.
func (a *API) externalURLs(w http.ResponseWriter, r *http.Request) {
	list, err := a.fronts.ExternalShops(r.Context(), adminauth.PrincipalFrom(r.Context()))
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]externalView, 0, len(list))
	for i := range list {
		out = append(out, a.externalOf(r.Context(), &list[i]))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"storefronts": out})
}

// setExternalURLs: PUT /api/v1/storefront/external-urls – replaces the
// external-shop addresses of one storefront (storefront_id; may be left
// out when the account has only one) and with external: true / false
// switches selling there on or back to the checkout.
func (a *API) setExternalURLs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		StorefrontID int64             `json:"storefront_id"`
		External     *bool             `json:"external"`
		URL          string            `json:"url"`
		Packages     map[string]string `json:"packages"`
		RenewURL     string            `json:"renew_url"`
		PanelTrials  bool              `json:"panel_trials"`
		PanelLogin   string            `json:"panel_login"` // readonly ("" too) | off
	}
	if !a.Decode(w, r, &in) {
		return
	}
	p := adminauth.PrincipalFrom(r.Context())
	if in.StorefrontID == 0 {
		list, err := a.fronts.ExternalShops(r.Context(), p)
		if err != nil {
			a.internal(w, r, err)
			return
		}
		if len(list) != 1 {
			a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "storefront_id is required: the account has "+strconv.Itoa(len(list))+" storefronts")
			return
		}
		in.StorefrontID = list[0].ID
	}
	f, bad, err := a.fronts.SetExternalShop(r.Context(), p, in.StorefrontID, in.External,
		store.SFExternal{URL: in.URL, Packages: in.Packages, RenewURL: in.RenewURL, PanelTrials: in.PanelTrials, PanelLogin: in.PanelLogin})
	switch {
	case errors.Is(err, store.ErrNotFound):
		a.fail(w, r, http.StatusNotFound, "error.not_found")
	case err != nil:
		a.internal(w, r, err)
	case bad != "":
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", bad)
	default:
		httpx.JSON(w, http.StatusOK, a.externalOf(r.Context(), f))
	}
}
