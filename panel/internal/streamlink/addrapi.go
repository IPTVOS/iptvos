package streamlink

// The API of the play addresses (#190) and the proxy servers (#191):
//
//	GET  /api/admin/engine/servers/{id}/addresses  its list, distribution and where its domains must point
//	PUT  /api/admin/engine/servers/{id}/addresses  {distribution, addresses: [{id?, url, enabled, reseller_id, countries, tls, panel}]} (the whole list, in order; tls false: HTTP only; panel: Main only)
//	DELETE /api/admin/engine/servers/{id}/addresses/{addr}  removes one address
//	POST /api/admin/engine/servers/{id}/addresses/check  check them now
//	GET  /api/admin/engine/servers/{id}/proxies    its proxy servers, in order, and proxy_direct
//	PUT  /api/admin/engine/servers/{id}/proxies    {direct, proxies: [{proxy_id, countries}]}
//
// Resellers add no addresses (owner, 20 Dec 2026): a reseller's own domain
// is a CNAME to one of Main's names (MainTargets), never a stream server's.

import (
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

func (a api) registerAddresses(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/engine/servers/{id}/addresses", protect(a.addresses))
	mux.HandleFunc("PUT /api/admin/engine/servers/{id}/addresses", protect(a.setAddresses))
	mux.HandleFunc("DELETE /api/admin/engine/servers/{id}/addresses/{addr}", protect(a.deleteAddress))
	mux.HandleFunc("POST /api/admin/engine/servers/{id}/addresses/check", protect(a.checkAddresses))
	mux.HandleFunc("GET /api/admin/engine/servers/{id}/proxies", protect(a.serverProxies))
	mux.HandleFunc("PUT /api/admin/engine/servers/{id}/proxies", protect(a.setServerProxies))
}

func (a api) addrFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errBadAddress), errors.Is(err, errBadProxy):
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.bad_request")
	case errors.Is(err, errAddressTaken):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.engine_address_taken")
	case errors.Is(err, errNameReserved):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.engine_address_reserved")
	default:
		a.fail(w, r, err)
	}
}

// AddressesView is a server's play addresses.
type AddressesView struct {
	Distribution string        `json:"distribution"`
	Addresses    []PlayAddress `json:"addresses"`
	// PointTo: the server's public addresses, where its domains' DNS
	// records must point.
	PointTo []string `json:"point_to"`
	// BehindProxies: proxy servers stand in front of it (#191): its own
	// addresses reach only viewers no proxy is meant for, or all when
	// direct viewers are allowed.
	BehindProxies bool `json:"behind_proxies"`
	// Main only (maindomains.go): Default is the address viewers get while
	// the list is empty (the panel's own), PanelURL the panel's primary
	// address (PUBLIC_URL, `iptvos domain`), CertsKnown whether the panel
	// sees Caddy's certificates (the installed server; not in development).
	Default    string `json:"default,omitempty"`
	PanelURL   string `json:"panel_url,omitempty"`
	CertsKnown bool   `json:"certs_known,omitempty"`
}

// Addresses is server id's address list with its health.
func (e *Engine) Addresses(id uint32) (AddressesView, error) {
	pc := e.playSnap()
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.servers[id]
	if !ok {
		return AddressesView{}, errNotFound
	}
	v := AddressesView{Distribution: s.AddressDist, Addresses: e.addrViews(id, pc.domains), PointTo: e.pointTo(s),
		BehindProxies: len(e.proxies[id]) > 0}
	if s.Role == RoleMain {
		v.Default, v.PanelURL, v.CertsKnown = e.mainDefault(s), e.o.PublicURL, e.o.CaddyCertDir != ""
	}
	return v, nil
}

// addrViews are a server's addresses with their certificates (e.mu held).
func (e *Engine) addrViews(id uint32, playNames []string) []PlayAddress {
	out := []PlayAddress{}
	main := e.servers[id].Role == RoleMain
	for _, a := range e.addrs[id] {
		if main {
			a.Cert = e.mainCertView(a, time.Now(), playNames)
		} else {
			a.Cert = addrCertView(a, playNames)
		}
		out = append(out, a)
	}
	return out
}

// pointTo are a server's public addresses (e.mu held).
func (e *Engine) pointTo(s Server) []string {
	out := []string{}
	var addrs []string
	if l := e.live[s.ID]; l != nil && l.rep.Host != nil {
		addrs = l.rep.Host.Addrs
	}
	ssh := s.SSHHost
	if s.Role == RoleMain { // Main: the address the servers reach the panel at
		ssh = strings.Trim(hostOf(e.o.LinkHost), "[]")
	}
	for _, ip := range serverIPs(e.hub.Addr(s.ID), addrs, ssh, nil) {
		if !ip.Private {
			out = append(out, ip.IP)
		}
	}
	return out
}

func (a api) addresses(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	v, err := a.e.Addresses(id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (a api) setAddresses(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		Distribution string   `json:"distribution"`
		Addresses    []addrIn `json:"addresses"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	s, err := a.e.d.server(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if in.Distribution == "" {
		in.Distribution = AddrFailover
	}
	// Main's list may be empty (the panel's own address again); a stream
	// server keeps one address at least
	if (in.Distribution != AddrFailover && in.Distribution != AddrRoundRobin) || (len(in.Addresses) == 0 && s.Role != RoleMain) ||
		len(in.Addresses) > maxAddresses {
		a.addrFail(w, r, errBadAddress)
		return
	}
	a.e.mu.Lock()
	had := map[int]string{} // the operator's rows as they are: a name already there is not checked again
	for _, ad := range a.e.addrs[id] {
		had[ad.ID] = ad.URL
	}
	a.e.mu.Unlock()
	seen := map[string]bool{}
	for i := range in.Addresses {
		ad := &in.Addresses[i]
		if u := strings.TrimSpace(ad.URL); u != "" && !strings.Contains(u, "://") {
			ad.URL = "https://" + u // a bare name, as typed
		}
		if ad.URL, err = normAddrURL(ad.URL); err != nil {
			a.addrFail(w, r, err)
			return
		}
		// Main's rows are http://name (Caddy serves HTTPS beside it once it
		// holds a certificate); elsewhere an address without a certificate
		// is HTTP; only Main's names may serve the panels
		switch {
		case s.Role == RoleMain:
			ad.URL = "http://" + strings.SplitN(ad.URL, "://", 2)[1]
		case !ad.tlsOn():
			ad.URL = strings.Replace(ad.URL, "https://", "http://", 1)
		}
		if ad.Panel && (s.Role != RoleMain || ad.ResellerID != nil || len(ad.Countries) > 0) {
			a.addrFail(w, r, errBadAddress)
			return
		}
		if seen[ad.URL] {
			a.addrFail(w, r, errAddressTaken)
			return
		}
		seen[ad.URL] = true
		// a new name: not one of the panel's own (reserved.go; the play
		// certificate's names on Main only)
		if pa := (PlayAddress{URL: ad.URL}); pa.isDomain() && (ad.ID <= 0 || !strings.EqualFold(had[ad.ID], ad.URL)) {
			reserved, err := a.e.reservedName(r.Context(), pa.host(), s.Role == RoleMain)
			if err != nil {
				a.fail(w, r, err)
				return
			}
			if reserved {
				a.addrFail(w, r, errNameReserved)
				return
			}
		}
		if ad.Countries, err = normCountries(ad.Countries); err != nil {
			a.addrFail(w, r, err)
			return
		}
		if ad.ResellerID != nil && (*ad.ResellerID <= 0 || len(ad.Countries) > 0) {
			a.addrFail(w, r, errBadAddress)
			return
		}
		if ad.ResellerID != nil {
			var ok bool
			if err := a.e.o.Pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM admins WHERE id = $1 AND role = 'reseller')`,
				*ad.ResellerID).Scan(&ok); err != nil || !ok {
				a.addrFail(w, r, errBadAddress)
				return
			}
		}
	}
	if err := a.e.d.setAddresses(r.Context(), id, in.Distribution, in.Addresses); err != nil {
		a.addrFail(w, r, err)
		return
	}
	_ = a.e.refresh(r.Context())
	a.e.kickAddrs()
	v, err := a.e.Addresses(id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (a api) deleteAddress(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	n, err := strconv.Atoi(r.PathValue("addr"))
	if err != nil || n <= 0 {
		a.fail(w, r, errNotFound)
		return
	}
	if err := a.e.d.deleteAddress(r.Context(), id, n); err != nil {
		a.addrFail(w, r, err)
		return
	}
	_ = a.e.refresh(r.Context())
	a.e.kickAddrs() // its certificate leaves the server with the next round
	w.WriteHeader(http.StatusNoContent)
}

func (a api) checkAddresses(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.e.d.server(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.kickAddrs()
	w.WriteHeader(http.StatusAccepted)
}

// ProxiesView is a stream server's proxy servers.
type ProxiesView struct {
	Direct  bool        `json:"direct"`
	Proxies []ProxyView `json:"proxies"`
}

func (a api) serverProxies(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.mu.Lock()
	s, ok := a.e.servers[id]
	v := ProxiesView{Direct: s.ProxyDirect, Proxies: a.e.proxyViews(id, time.Now())}
	a.e.mu.Unlock()
	if !ok {
		a.fail(w, r, errNotFound)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (a api) setServerProxies(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		Direct  *bool         `json:"direct"`
		Proxies []ServerProxy `json:"proxies"`
	}
	if err := decode(r, &in); err != nil || in.Direct == nil || len(in.Proxies) > 20 {
		a.addrFail(w, r, errBadProxy)
		return
	}
	seen := map[uint32]bool{}
	for i := range in.Proxies {
		p := &in.Proxies[i]
		if p.Proxy == 0 || p.Proxy == id || seen[p.Proxy] {
			a.addrFail(w, r, errBadProxy)
			return
		}
		seen[p.Proxy] = true
		if p.Countries, err = normCountries(p.Countries); err != nil {
			a.addrFail(w, r, errBadProxy)
			return
		}
	}
	if err := a.e.d.setServerProxies(r.Context(), id, *in.Direct, in.Proxies); err != nil {
		a.addrFail(w, r, err)
		return
	}
	_ = a.e.refresh(r.Context())
	a.e.mu.Lock()
	v := ProxiesView{Direct: a.e.servers[id].ProxyDirect, Proxies: a.e.proxyViews(id, time.Now())}
	a.e.mu.Unlock()
	httpx.JSON(w, http.StatusOK, v)
}

// ---- resellers' domains ---------------------------------------------------------

// MainTargets is where a reseller's own domain points (owner, 20 Dec 2026:
// a CNAME to Main only, as in XUI): names, Main's names for viewers – its
// enabled general domains that are not failing, in the list's order, then
// the panel's own address when it is a name; ips, Main's public addresses
// (an A record when Main has no name). Everything a viewer uses answers on
// Main under any name pointed there (Caddy's catch-all on port 80, HTTPS on
// demand for a reseller's domain); Main sends the streams on to the load
// balancers as for every viewer.
func (e *Engine) MainTargets() (names, ips []string) {
	names, ips = []string{}, []string{}
	add := func(n string) {
		n = strings.ToLower(strings.TrimSuffix(n, "."))
		if n != "" && net.ParseIP(strings.Trim(n, "[]")) == nil && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	e.mu.Lock()
	if id := e.mainID(); id != 0 {
		for _, a := range e.addrs[id] {
			if a.Enabled && a.general() && a.isDomain() && a.State != AddrFailed {
				add(a.host())
			}
		}
		ips = e.pointTo(e.servers[id])
	}
	e.mu.Unlock()
	add(publicHost(e.o.PublicURL))
	if len(ips) == 0 { // no Main row yet: the address the servers reach the panel at
		for _, ip := range serverIPs("", nil, strings.Trim(hostOf(e.o.LinkHost), "[]"), nil) {
			if !ip.Private {
				ips = append(ips, ip.IP)
			}
		}
	}
	return names, ips
}
