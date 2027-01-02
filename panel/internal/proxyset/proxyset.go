// Package proxyset reads the operator's source proxies and their groups
// (migration 0334) into what the readers use: a provider's route
// (internal/engine/srcproxy), with the passwords unsealed. It is the one
// place that turns the stored choice into a route, for the panel's own
// requests to a provider and for the stream servers.
package proxyset

import (
	"context"
	"net"
	"net/url"
	"strconv"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Entry is one proxy. Usable is false when it is switched off (Off) or its
// password cannot be read (sealed with another key): it is then used by
// nobody, and nothing goes past it because of that.
type Entry struct {
	srcproxy.Proxy
	Name   string
	Usable bool
	Off    bool
	Max    int // its connection limit (0: none)
}

// Set is every proxy and group as of one moment.
type Set struct {
	Proxies map[int64]Entry
	Groups  map[int64]store.ProxyGroup
}

// Load reads the set; open unseals a password.
func Load(ctx context.Context, st *store.Store, open func(string) (string, error)) (*Set, error) {
	list, err := st.ListSourceProxies(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := st.ListProxyGroups(ctx)
	if err != nil {
		return nil, err
	}
	s := &Set{Proxies: make(map[int64]Entry, len(list)), Groups: make(map[int64]store.ProxyGroup, len(groups))}
	for _, p := range list {
		s.Proxies[p.ID] = entry(p, open)
	}
	for _, g := range groups {
		s.Groups[g.ID] = g
	}
	return s, nil
}

func entry(p store.SourceProxy, open func(string) (string, error)) Entry {
	e := Entry{Proxy: srcproxy.Proxy{ID: p.ID, Kind: p.Kind, Addr: net.JoinHostPort(p.Host, strconv.Itoa(p.Port)), User: p.Username},
		Name: p.Name, Usable: p.Enabled, Off: !p.Enabled, Max: p.MaxConnections}
	if p.PasswordEnc != "" {
		pass, err := open(p.PasswordEnc)
		if err != nil {
			e.Usable = false
		}
		e.Pass = pass
	}
	if e.Validate() != nil {
		e.Usable = false
	}
	return e
}

// One is p as a proxy to dial (a check of one proxy).
func One(p store.SourceProxy, open func(string) (string, error)) (srcproxy.Proxy, bool) {
	e := entry(p, open)
	return e.Proxy, e.Validate() == nil && (p.PasswordEnc == "" || e.Pass != "")
}

// Route is the route of a provider that uses proxy or group (nil, nil:
// none, and the route is nil). A route may be empty: a proxy that is
// switched off, a group without one that is on. Its sources are then not
// read, unless the group says they may go directly. A proxy whose password
// cannot be read stays in a route by its id: no reader knows it, and none
// takes the group for down because of it.
func (s *Set) Route(proxy, group *int64) *srcproxy.Route {
	switch {
	case proxy != nil:
		r := &srcproxy.Route{Proxies: []int64{}}
		if e, ok := s.Proxies[*proxy]; ok && !e.Off {
			r.Proxies = append(r.Proxies, e.ID)
		}
		return r
	case group != nil:
		g := s.Groups[*group]
		r := &srcproxy.Route{Group: *group, Shared: g.Mode == "shared", Direct: g.Direct, Proxies: []int64{}}
		for _, id := range g.Proxies {
			if e, ok := s.Proxies[id]; ok && !e.Off && len(r.Proxies) < srcproxy.MaxGroup {
				r.Proxies = append(r.Proxies, e.ID)
			}
		}
		return r
	}
	return nil
}

// WithTable is r with its proxies' addresses and logins in it: for a
// reader that has no table of its own.
func (s *Set) WithTable(r *srcproxy.Route) *srcproxy.Route {
	if r == nil {
		return nil
	}
	out := *r
	out.Table = make([]srcproxy.Proxy, 0, len(r.Proxies))
	for _, id := range r.Proxies {
		if e := s.Proxies[id]; e.Usable {
			out.Table = append(out.Table, e.Proxy)
		}
	}
	return &out
}

// Single is the route as the single HTTP proxy of before
// (http://[user:pass@]host:port), for a stream server that knows no other:
// its first proxy when that is an HTTP one, else "" (such a server cannot
// read the route's sources).
func (s *Set) Single(r *srcproxy.Route) string {
	if r == nil || len(r.Proxies) == 0 {
		return ""
	}
	e := s.Proxies[r.Proxies[0]]
	if e.Kind != srcproxy.KindHTTP || !e.Usable {
		return ""
	}
	u := url.URL{Scheme: "http", Host: e.Addr}
	if e.User != "" || e.Pass != "" {
		u.User = url.UserPassword(e.User, e.Pass)
	}
	return u.String()
}
