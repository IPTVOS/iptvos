package provider

// The operator's source proxies (migration 0334) as the panel itself uses
// them: the playlist download, the account check (player_api), the source
// check and the titles the panel passes on go out through the provider's
// proxy or group, with the same failover as on the stream servers
// (internal/engine/srcproxy). The panel has a pool of its own: what it sees
// of a proxy from its server.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/panel/internal/proxyset"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// setFor is how long the proxies read from the database are used: a title's
// every request asks for its provider's route.
const setFor = 5 * time.Second

// Pool is the panel's own knowledge of the proxies.
func (s *Gate) Pool() *srcproxy.Pool { return s.pool }

// ProxySet is the proxies and groups, read at most every few seconds.
func (s *Gate) ProxySet(ctx context.Context) (*proxyset.Set, error) {
	s.setMu.Lock()
	defer s.setMu.Unlock()
	if s.set != nil && time.Since(s.setAt) < setFor {
		return s.set, nil
	}
	set, err := proxyset.Load(ctx, s.st, s.box.Open)
	if err != nil {
		return nil, err
	}
	s.set, s.setAt = set, time.Now()
	limits := map[int64]int{}
	for id, e := range set.Proxies {
		if e.Max > 0 {
			limits[id] = e.Max
		}
	}
	s.pool.SetWholeLimits(limits) // without the stream engine the panel is alone
	return set, nil
}

// ForgetProxies makes the next ProxySet read the database (a proxy, a group
// or a provider's choice changed).
func (s *Gate) ForgetProxies() {
	s.setMu.Lock()
	s.set = nil
	s.setMu.Unlock()
}

// client is the panel's HTTP client for a provider's address: through its
// route when it has one (done ends the use), else as before.
func (s *Gate) client(timeout time.Duration, conn Conn, provider int64) (c *http.Client, done func()) {
	base := webhooks.SourceClient(timeout, conn.Proxy)
	if conn.Route == nil {
		return base, func() {}
	}
	tr := base.Transport.(*http.Transport)
	tr.DisableKeepAlives = true
	d := proxyDialer(tr)
	tr.DialContext = source.ICYDial(tr.DialContext) // older radio servers answer "ICY 200 OK"
	sess := &srcproxy.Session{Pool: s.pool, Route: *conn.Route, Key: "provider/" + strconv.FormatInt(provider, 10), Alive: d.Alive,
		Make: func(via *srcproxy.Proxy) http.RoundTripper {
			if via == nil {
				return tr
			}
			t := d.Transport(tr, *via)
			t.DialContext = source.ICYDial(t.DialContext)
			return t
		}}
	return &http.Client{Timeout: timeout, Transport: sess, CheckRedirect: base.CheckRedirect}, sess.Close
}

// proxyDialer reaches the proxies through tr's guard: none in the server's
// own network. That says nothing about the proxy, and is said so.
func proxyDialer(tr *http.Transport) *srcproxy.Dialer {
	dial := tr.DialContext
	return &srcproxy.Dialer{ConnectTimeout: 10 * time.Second, Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if errors.Is(err, webhooks.ErrPrivate) {
			return nil, &srcproxy.Error{Fault: srcproxy.FaultProxy, Why: srcproxy.WhyPrivate, Err: err}
		}
		return c, err
	}}
}

// aliveProxy looks whether a proxy that was set aside works again.
func aliveProxy(ctx context.Context, p srcproxy.Proxy) (srcproxy.Fault, string) {
	return proxyDialer(webhooks.SourceClient(0, nil).Transport.(*http.Transport)).Alive(ctx, p)
}

// transport is the way out for a check of one of the provider's sources
// (package probe); nil: the probe's own.
func (s *Gate) transport(conn Conn, provider int64) (rt http.RoundTripper, done func()) {
	if conn.Route == nil {
		return nil, func() {}
	}
	c, done := s.client(0, conn, provider)
	return c.Transport, done
}

// ParseProxyURL reads a proxy written as an address: kind://[user:pass@]host:port,
// the kind one of http, https, socks5 or socks5h.
func ParseProxyURL(raw string) (kind, host string, port int, user, pass string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return "", "", 0, "", "", false
	}
	switch u.Scheme {
	case "http", "https", "socks5":
		kind = u.Scheme
	case "socks5h":
		kind = srcproxy.KindSOCKS5
	default:
		return "", "", 0, "", "", false
	}
	port, _ = strconv.Atoi(u.Port())
	if u.Hostname() == "" || port < 1 || port > 65535 {
		return "", "", 0, "", "", false
	}
	pass, _ = u.User.Password()
	return kind, u.Hostname(), port, u.User.Username(), pass, true
}

// AdoptProxyURL makes sure the proxy written as raw is an entry, named after
// what it is for when it is new, and returns its id.
func (s *Gate) AdoptProxyURL(ctx context.Context, name, raw string) (int64, error) {
	kind, host, port, user, pass, ok := ParseProxyURL(raw)
	if !ok {
		return 0, errors.New("not a proxy address")
	}
	sealed := ""
	if pass != "" {
		sealed = s.box.Seal(pass)
	}
	if name == "" {
		name = net.JoinHostPort(host, strconv.Itoa(port))
	}
	id, err := s.st.AdoptProxy(ctx, name, kind, host, port, user, sealed)
	if err != nil {
		return 0, err
	}
	s.ForgetProxies()
	// the entry was there already: it must be the same login, or the
	// provider would go out with another one's password
	row, err := s.st.SourceProxyByID(ctx, id)
	if err != nil {
		return 0, err
	}
	have := ""
	if row.PasswordEnc != "" {
		if have, err = s.box.Open(row.PasswordEnc); err != nil {
			return 0, err
		}
	}
	if have != pass {
		return 0, store.ErrConflict
	}
	return id, nil
}

// AdoptLegacyProxies turns every provider's single proxy of before
// (providers.proxy_enc) into an entry of its own and makes the provider use
// it: the same HTTP proxy, read the same way. A proxy that cannot be read
// stays as it is (its provider's sources stay off, as before), and so does
// one whose address and user are an entry with another password. It
// returns how many were taken over.
func (s *Gate) AdoptLegacyProxies(ctx context.Context) (int, error) {
	list, err := s.st.LegacyProxies(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, l := range list {
		raw, err := s.box.Open(l.ProxyEnc)
		if err != nil {
			continue
		}
		id, err := s.AdoptProxyURL(ctx, l.Name, raw)
		if err != nil {
			continue
		}
		if err := s.st.SetProviderProxy(ctx, l.Provider, &id, nil); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// proxyRoute is the route of provider p with its table (nil: no proxy).
func (s *Gate) proxyRoute(p *store.Provider) (*srcproxy.Route, string, error) {
	if p.ProxyID == nil && p.ProxyGroupID == nil {
		return nil, "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	set, err := s.ProxySet(ctx)
	if err != nil {
		return nil, "", err
	}
	r := set.Route(p.ProxyID, p.ProxyGroupID)
	return set.WithTable(r), set.Single(r), nil
}
