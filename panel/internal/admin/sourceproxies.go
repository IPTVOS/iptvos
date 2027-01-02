package admin

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The operator's source proxies (Streams › Providers › Proxies): what a
// provider's sources go out through. A password is sealed and never
// returned; the audit log masks it and the pasted list.
//
//	GET    /api/admin/providers/proxies             proxies (state per server, who uses them) and groups
//	POST   /api/admin/providers/proxies             add {name, kind, host, port, username, password, country, enabled, max_connections}
//	PATCH  /api/admin/providers/proxies/{id}        change (only what is sent; password "" removes it; another host or port needs the password again)
//	DELETE /api/admin/providers/proxies/{id}        delete; in use: 409 with the users, ?force=1 deletes anyway
//	POST   /api/admin/providers/proxies/import      {kind, secret_list} add a pasted list, one proxy per line
//	POST   /api/admin/providers/proxies/{id}/check  check it now: reachable, time, exit address and country
//	POST   /api/admin/providers/proxy-groups        add {name, mode, direct, proxies}
//	PUT    /api/admin/providers/proxy-groups/{id}   replace
//	DELETE /api/admin/providers/proxy-groups/{id}   delete; in use: 409, ?force=1

func (h *Handler) registerSourceProxies(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/providers/proxies", h.protect(h.listSourceProxies))
	mux.HandleFunc("POST /api/admin/providers/proxies", h.protect(h.createSourceProxy))
	mux.HandleFunc("PATCH /api/admin/providers/proxies/{id}", h.protect(h.updateSourceProxy))
	mux.HandleFunc("DELETE /api/admin/providers/proxies/{id}", h.protect(h.deleteSourceProxy))
	mux.HandleFunc("POST /api/admin/providers/proxies/import", h.protect(h.importSourceProxies))
	mux.HandleFunc("POST /api/admin/providers/proxies/{id}/check", h.protect(h.checkSourceProxy))
	mux.HandleFunc("POST /api/admin/providers/proxy-groups", h.protect(h.saveProxyGroup))
	mux.HandleFunc("PUT /api/admin/providers/proxy-groups/{id}", h.protect(h.saveProxyGroup))
	mux.HandleFunc("DELETE /api/admin/providers/proxy-groups/{id}", h.protect(h.deleteProxyGroup))
	// the one-time path a running check asks for through the proxy, to see
	// its exit address (provider/proxycheck.go); open, and 404 otherwise
	mux.HandleFunc("GET /api/proxy-echo/{nonce}", func(w http.ResponseWriter, r *http.Request) { h.prov.ProxyEcho(w, r) })
}

type sourceProxyView struct {
	store.SourceProxy
	// On: what each server that uses it sees of it, the panel itself first
	// (server_id 0). Open is the connections through it on all of them.
	On     []streamlink.SourceProxyOn `json:"on"`
	Open   int                        `json:"open"`
	UsedBy []store.ProxyUser          `json:"used_by"` // providers that use it alone
	Groups []int64                    `json:"groups"`  // the groups it is in
}

type proxyGroupView struct {
	store.ProxyGroup
	UsedBy []store.ProxyUser `json:"used_by"`
}

// sourceProxyStates is every proxy's state: from the stream engine (all
// servers and the panel), or the panel's own alone.
func (h *Handler) sourceProxyStates() map[int64][]streamlink.SourceProxyOn {
	if h.engine2 != nil {
		return h.engine2.SourceProxyStates()
	}
	out := map[int64][]streamlink.SourceProxyOn{}
	for _, st := range h.prov.Pool().States() {
		out[st.ID] = append(out[st.ID], streamlink.SourceProxyOn{Open: st.Open, Aside: st.Aside, Since: st.Since, Why: st.Why, LastOK: st.LastOK, Refused: st.Refused})
	}
	return out
}

func (h *Handler) listSourceProxies(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListSourceProxies(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	groups, err := h.st.ListProxyGroups(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	byProxy, byGroup, err := h.st.ProxyUsers(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	states := h.sourceProxyStates()
	in := map[int64][]int64{}
	gv := make([]proxyGroupView, len(groups))
	for i, g := range groups {
		gv[i] = proxyGroupView{ProxyGroup: g, UsedBy: byGroup[g.ID]}
		if gv[i].UsedBy == nil {
			gv[i].UsedBy = []store.ProxyUser{}
		}
		for _, p := range g.Proxies {
			in[p] = append(in[p], g.ID)
		}
	}
	pv := make([]sourceProxyView, len(list))
	for i, p := range list {
		v := sourceProxyView{SourceProxy: p, On: states[p.ID], UsedBy: byProxy[p.ID], Groups: in[p.ID]}
		if v.On == nil {
			v.On = []streamlink.SourceProxyOn{}
		}
		if v.UsedBy == nil {
			v.UsedBy = []store.ProxyUser{}
		}
		if v.Groups == nil {
			v.Groups = []int64{}
		}
		for _, on := range v.On {
			v.Open += on.Open
		}
		pv[i] = v
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"proxies": pv, "groups": gv})
}

type sourceProxyInput struct {
	Name           *string `json:"name"`
	Kind           *string `json:"kind"`
	Host           *string `json:"host"`
	Port           *int    `json:"port"`
	Username       *string `json:"username"`
	Password       *string `json:"password"`
	Country        *string `json:"country"`
	Enabled        *bool   `json:"enabled"`
	MaxConnections *int    `json:"max_connections"`
}

func validProxyKind(k string) bool {
	return k == srcproxy.KindHTTP || k == srcproxy.KindHTTPS || k == srcproxy.KindSOCKS5
}

// validProxyHost: a host name or an IP address, nothing else.
func validProxyHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_') {
			return false
		}
	}
	return true
}

// validProxyLogin: what a proxy's user name or password may be (SOCKS5
// carries at most 255 bytes of each).
func validProxyLogin(s string) bool {
	return len(s) <= 255 && !strings.ContainsAny(s, "\r\n\x00")
}

func (h *Handler) sourceProxyToStore(in sourceProxyInput, create bool) (store.SourceProxyInput, string) {
	out := store.SourceProxyInput{Enabled: in.Enabled, Port: in.Port, MaxConnections: in.MaxConnections}
	if in.Kind != nil {
		if !validProxyKind(*in.Kind) {
			return out, "kind must be http, https or socks5"
		}
		out.Kind = in.Kind
	} else if create {
		return out, "kind is required"
	}
	if in.Host != nil {
		host := strings.TrimSpace(*in.Host)
		if !validProxyHost(host) {
			return out, "host must be a host name or an IP address"
		}
		out.Host = &host
	} else if create {
		return out, "host is required"
	}
	if in.Port != nil {
		if *in.Port < 1 || *in.Port > 65535 {
			return out, "port must be between 1 and 65535"
		}
	} else if create {
		return out, "port is required"
	}
	if in.Username != nil {
		if !validProxyLogin(*in.Username) {
			return out, "invalid username"
		}
		out.Username = in.Username
	}
	if in.Password != nil {
		if !validProxyLogin(*in.Password) {
			return out, "invalid password"
		}
		sealed := ""
		if *in.Password != "" {
			sealed = h.prov.Seal(*in.Password)
		}
		out.PasswordEnc = &sealed
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if utf8.RuneCountInString(n) > 100 {
			return out, "name is too long (max 100 characters)"
		}
		out.Name = &n
	}
	if create && (out.Name == nil || *out.Name == "") { // named after its address
		n := net.JoinHostPort(*out.Host, strconv.Itoa(*in.Port))
		out.Name = &n
	} else if out.Name != nil && *out.Name == "" {
		return out, "name is required"
	}
	if in.Country != nil {
		c := strings.ToUpper(strings.TrimSpace(*in.Country))
		if c != "" && (len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z') {
			return out, "country must be a two-letter code"
		}
		out.Country = &c
	}
	if in.MaxConnections != nil && (*in.MaxConnections < 0 || *in.MaxConnections > 100000) {
		return out, "max_connections must be between 0 and 100000"
	}
	return out, ""
}

func (h *Handler) proxyFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrProxyPassword) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.source_proxy_password_again")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.source_proxy_exists")
		return
	}
	h.fail(w, r, err)
}

func (h *Handler) createSourceProxy(w http.ResponseWriter, r *http.Request) {
	var in sourceProxyInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	si, msg := h.sourceProxyToStore(in, true)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	p, err := h.st.CreateSourceProxy(r.Context(), si)
	if err != nil {
		h.proxyFail(w, r, err)
		return
	}
	h.prov.ForgetProxies()
	h.log.Info("log.source_proxy_saved", "proxy", p.Name, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusCreated, p)
}

func (h *Handler) updateSourceProxy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in sourceProxyInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	si, msg := h.sourceProxyToStore(in, false)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	p, err := h.st.UpdateSourceProxy(r.Context(), id, si)
	if err != nil {
		h.proxyFail(w, r, err)
		return
	}
	h.prov.ForgetProxies()
	h.log.Info("log.source_proxy_saved", "proxy", p.Name, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, p)
}

// inUse answers 409 with the providers that use a proxy or a group, unless
// the request says to go on (?force=1). With seen=<provider ids> it goes on
// for these only: somebody else may have chosen it for another one since.
func (h *Handler) inUse(w http.ResponseWriter, r *http.Request, users []store.ProxyUser) bool {
	q := r.URL.Query()
	seen := strings.Split(q.Get("seen"), ",")
	if len(users) == 0 || (q.Get("force") == "1" && (!q.Has("seen") ||
		!slices.ContainsFunc(users, func(u store.ProxyUser) bool { return !slices.Contains(seen, strconv.FormatInt(u.ID, 10)) }))) {
		return false
	}
	names := make([]string, len(users))
	for i, u := range users {
		names[i] = u.Name
	}
	httpx.Error(w, r, h.b, http.StatusConflict, "error.source_proxy_in_use", "providers", strings.Join(names, ", "))
	return true
}

func (h *Handler) deleteSourceProxy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	p, err := h.st.SourceProxyByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	byProxy, byGroup, err := h.st.ProxyUsers(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	users := byProxy[id]
	groups, err := h.st.ListProxyGroups(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for _, g := range groups { // also the providers of its groups: they lose one of their proxies
		for _, m := range g.Proxies {
			if m == id {
				users = append(users, byGroup[g.ID]...)
			}
		}
	}
	if h.inUse(w, r, users) {
		return
	}
	if err := h.st.DeleteSourceProxy(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.prov.ForgetProxies()
	h.log.Info("log.source_proxy_deleted", "proxy", p.Name, "by", h.guard.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}

// maxProxyLines is how many lines one pasted list may have.
const maxProxyLines = 500

// parseProxyLine reads one line of a pasted list. The forms:
//
//	host:port
//	host:port:user:password
//	user:password@host:port
//	kind://host:port, kind://user:password@host:port, kind://host:port:user:password
//
// The kind (http, https, socks5, socks5h) is the list's when the line does
// not say it. An IPv6 address stands in brackets.
func parseProxyLine(line, kind string) (in store.SourceProxyInput, pass string, ok bool) {
	if i := strings.Index(line, "://"); i >= 0 {
		kind = strings.ToLower(line[:i])
		if kind == "socks5h" {
			kind = srcproxy.KindSOCKS5
		}
		line = line[i+3:]
	}
	line = strings.TrimSuffix(line, "/")
	if !validProxyKind(kind) || line == "" || strings.ContainsAny(line, " \t") {
		return in, "", false
	}
	user := ""
	addr := line
	if i := strings.LastIndex(line, "@"); i >= 0 {
		login := line[:i]
		addr = line[i+1:]
		user, pass, _ = strings.Cut(login, ":")
		if u, err := url.PathUnescape(user); err == nil {
			user = u
		}
		if p, err := url.PathUnescape(pass); err == nil {
			pass = p
		}
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil && user == "" { // host:port:user:password
		var rest string
		if strings.HasPrefix(addr, "[") {
			end := strings.Index(addr, "]:")
			if end < 0 {
				return in, "", false
			}
			host, rest = addr[1:end], addr[end+2:]
		} else {
			host, rest, _ = strings.Cut(addr, ":")
		}
		parts := strings.SplitN(rest, ":", 3)
		if len(parts) != 3 {
			return in, "", false
		}
		port, user, pass = parts[0], parts[1], parts[2]
		err = nil
	}
	n, perr := strconv.Atoi(port)
	if err != nil || perr != nil || n < 1 || n > 65535 || !validProxyHost(host) || !validProxyLogin(user) || !validProxyLogin(pass) {
		return in, "", false
	}
	name := net.JoinHostPort(host, port)
	return store.SourceProxyInput{Name: &name, Kind: &kind, Host: &host, Port: &n, Username: &user}, pass, true
}

// importSourceProxies adds a pasted list. The answer names every line that
// could not be read by its number (never by its text: it may hold a
// password) and says how many were there already.
func (h *Handler) importSourceProxies(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
		List string `json:"secret_list"` // the name keeps it out of the audit log
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Kind == "" {
		in.Kind = srcproxy.KindHTTP
	}
	if !validProxyKind(in.Kind) {
		h.badRequest(w, r, "kind must be http, https or socks5")
		return
	}
	lines := strings.Split(strings.ReplaceAll(in.List, "\r", ""), "\n")
	if len(lines) > maxProxyLines {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.source_proxy_list_long", "max", strconv.Itoa(maxProxyLines))
		return
	}
	added, existing, bad := 0, 0, []int{}
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		si, pass, ok := parseProxyLine(line, in.Kind)
		if !ok {
			bad = append(bad, i+1)
			continue
		}
		sealed := ""
		if pass != "" {
			sealed = h.prov.Seal(pass)
		}
		si.PasswordEnc = &sealed
		switch _, err := h.st.CreateSourceProxy(r.Context(), si); {
		case errors.Is(err, store.ErrConflict):
			existing++
		case err != nil:
			h.fail(w, r, err)
			return
		default:
			added++
		}
	}
	h.prov.ForgetProxies()
	h.log.Info("log.source_proxies_imported", "added", strconv.Itoa(added), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"added": added, "existing": existing, "bad_lines": bad})
}

func (h *Handler) checkSourceProxy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	res, err := h.prov.CheckStoredProxy(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) saveProxyGroup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string  `json:"name"`
		Mode    string  `json:"mode"`
		Direct  bool    `json:"direct"`
		Proxies []int64 `json:"proxies"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	g := store.ProxyGroup{Name: strings.TrimSpace(in.Name), Mode: in.Mode, Direct: in.Direct, Proxies: in.Proxies}
	if r.Method == http.MethodPut {
		id, ok := pathID(r)
		if !ok {
			h.fail(w, r, store.ErrNotFound)
			return
		}
		g.ID = id
	}
	seen := map[int64]bool{}
	for _, p := range g.Proxies {
		if seen[p] {
			h.badRequest(w, r, "a proxy is in the group twice")
			return
		}
		seen[p] = true
	}
	switch {
	case g.Name == "" || utf8.RuneCountInString(g.Name) > 100:
		h.badRequest(w, r, "name is required (max 100 characters)")
		return
	case g.Mode != "ordered" && g.Mode != "shared":
		h.badRequest(w, r, "mode must be ordered or shared")
		return
	case len(g.Proxies) > srcproxy.MaxGroup:
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.source_proxy_group_large", "max", strconv.Itoa(srcproxy.MaxGroup))
		return
	}
	id, err := h.st.SaveProxyGroup(r.Context(), g)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.source_proxy_group_exists")
			return
		}
		h.fail(w, r, err)
		return
	}
	g.ID = id
	if g.Proxies == nil {
		g.Proxies = []int64{}
	}
	h.prov.ForgetProxies()
	h.log.Info("log.source_proxy_group_saved", "group", g.Name, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, g)
}

func (h *Handler) deleteProxyGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	_, byGroup, err := h.st.ProxyUsers(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if h.inUse(w, r, byGroup[id]) {
		return
	}
	if err := h.st.DeleteProxyGroup(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.prov.ForgetProxies()
	h.log.Info("log.source_proxy_group_deleted", "group", strconv.FormatInt(id, 10), "by", h.guard.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}

// proxyChoice puts what a provider's sources go out through into si, as the
// provider's form sends it: proxy_id or proxy_group_id (0: none), or the
// single HTTP proxy of before as an address (proxy; "" removes it), which
// becomes an entry. Nothing of the three sent: it stays as it is. It is saved
// with the provider in one step: no provider is ever stored without its proxy.
func (h *Handler) proxyChoice(r *http.Request, id int64, in providerInput, si *store.ProviderInput) error {
	switch {
	case in.ProxyID != nil && *in.ProxyID > 0:
		si.ProxyID = in.ProxyID
	case in.ProxyGroupID != nil && *in.ProxyGroupID > 0:
		si.ProxyGroupID = in.ProxyGroupID
	case in.Proxy != nil && strings.TrimSpace(*in.Proxy) != "":
		name := ""
		if si.Name != nil {
			name = *si.Name
		} else if p, err := h.st.ProviderByID(r.Context(), id); err != nil {
			return err
		} else {
			name = p.Name
		}
		proxy, err := h.prov.AdoptProxyURL(r.Context(), name, strings.TrimSpace(*in.Proxy))
		if err != nil {
			return err
		}
		si.ProxyID = &proxy
	case in.ProxyID == nil && in.ProxyGroupID == nil && in.Proxy == nil:
		return nil
	}
	si.SetProxy = true
	return nil
}
