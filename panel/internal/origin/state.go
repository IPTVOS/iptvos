package origin

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// Whether the Cloudflare mode fits what really happens, and how far the
// setup behind Cloudflare is (Settings › Origin protection). Running without
// Cloudflare is the default and needs none of it.

// Notices about the mode.
const (
	NoticeModeOff    = "mode_off"    // requests come through Cloudflare while the mode is off
	NoticeModeUnused = "mode_unused" // the mode is on, and nothing comes through Cloudflare
)

// Only requests through Cloudflare to a name the panel itself found proxied
// are counted, over this hour and the one before: a scanner that sends a few
// requests through Cloudflare's networks, or many with another Host, says
// nothing. The other way round the panel waits for more: its own servers and
// a visitor who knows the address come straight.
const (
	seenEnough   = 100
	directEnough = 300
)

// Notice tells whether the Cloudflare mode fits the requests of the last
// hour or two ("" = it does, or too few were seen).
func (s *Service) Notice() string {
	proxied, at := s.ProxiedNames()
	return notice(s.set.Get().CFMode, len(proxied), !at.IsZero())
}

// notice: proxied is how many of Main's names the last look found proxied,
// looked whether there was a look at all. A proxied name with the mode off
// is known before any request came; "nobody comes through Cloudflare" is
// said only while no name is proxied.
func notice(on bool, proxied int, looked bool) string {
	edge, direct := clientip.Seen()
	switch {
	case !on && (proxied > 0 || edge >= seenEnough):
		return NoticeModeOff
	case on && looked && proxied == 0 && edge == 0 && direct >= directEnough:
		return NoticeModeUnused
	}
	return ""
}

// PlayHost is a name viewers are sent to.
type PlayHost struct {
	Server string
	Main   bool
	Host   string
}

// SetResolver replaces the name lookup (tests of the packages that use
// this one).
func (s *Service) SetResolver(f func(ctx context.Context, host string) []string) { s.resolve = f }

// SetPlayHosts plugs in the stream servers' play names.
func (s *Service) SetPlayHosts(f func() []PlayHost) { s.playHosts = f }

// PlayHosts are the stream servers' play names (none without a stream engine).
func (s *Service) PlayHosts() []PlayHost {
	if s.playHosts == nil {
		return nil
	}
	return s.playHosts()
}

// MainStreams is the number of live channels Main serves viewers for.
func (s *Service) MainStreams() int {
	if s.mainStreams == nil {
		return 0
	}
	return s.mainStreams()
}

// SetToken plugs in whether a Cloudflare API token is stored.
func (s *Service) SetToken(f func(ctx context.Context) bool) { s.token = f }

// Step states.
const (
	StepDone     = "done"
	StepTodo     = "todo"
	StepProblem  = "problem"
	StepOptional = "optional" // not done, and not needed
)

// Step is one step of the setup behind Cloudflare.
type Step struct {
	Key   string `json:"key"` // domain | records | ssl | token | mode | check | leaks
	State string `json:"state"`
}

// State is what the Origin protection page shows.
type State struct {
	Mode           bool       `json:"mode"`
	Notice         string     `json:"notice"`
	SeenCloudflare int64      `json:"seen_cloudflare"`
	SeenDirect     int64      `json:"seen_direct"`
	Proxied        []string   `json:"proxied"`         // Main's names that run through Cloudflare
	ServersProxied []string   `json:"servers_proxied"` // stream servers' names that do, and must not
	Steps          []Step     `json:"steps"`
	CheckedAt      *time.Time `json:"checked_at"` // the last Cloudflare check of all domains
	LeaksAt        *time.Time `json:"leaks_at"`   // the last leak check
}

// checked is what is kept of the last check of a kind.
type checked struct {
	At   time.Time `json:"at"`
	Bad  int       `json:"bad"`
	Warn int       `json:"warn"`
	SSL  bool      `json:"ssl"` // the encryption mode is in order
}

const (
	cfCheckKey   = "origin_cf_check"
	leakCheckKey = "origin_leak_check"
)

func (s *Service) last(ctx context.Context, key string) *checked {
	raw, _ := s.st.Setting(ctx, key, "")
	var c checked
	if raw == "" || json.Unmarshal([]byte(raw), &c) != nil || c.At.IsZero() {
		return nil
	}
	return &c
}

// NoteCloudflareCheck keeps the result of a Cloudflare check of all domains.
func (s *Service) NoteCloudflareCheck(ctx context.Context, bad, warn int, sslOK bool) {
	b, _ := json.Marshal(checked{At: time.Now(), Bad: bad, Warn: warn, SSL: sslOK})
	_ = s.st.SetSetting(ctx, cfCheckKey, string(b))
}

func (s *Service) noteLeaks(ctx context.Context, list []Finding) {
	c := checked{At: time.Now()}
	for _, f := range list {
		if f.Level == "warn" {
			c.Warn++
		}
	}
	b, _ := json.Marshal(c)
	_ = s.st.SetSetting(ctx, leakCheckKey, string(b))
}

// MainNames are the names the panel answers on: its enabled domains and the
// PUBLIC_URL host.
func (s *Service) MainNames(ctx context.Context) []string {
	var out []string
	seen := map[string]bool{}
	add := func(h string) {
		if h != "" && net.ParseIP(h) == nil && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	if u, err := url.Parse(s.publicURL); err == nil {
		add(u.Hostname())
	}
	if doms, err := s.st.ListDomains(ctx); err == nil {
		for _, d := range doms {
			if d.Enabled && d.NodeID == nil {
				add(d.Host)
			}
		}
	}
	return out
}

// Proxied tells whether every address of host is one of Cloudflare's.
func (s *Service) Proxied(ctx context.Context, host string) bool {
	ips := s.lookup(ctx, host)
	if len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if !s.IsCloudflare(ip) {
			return false
		}
	}
	return true
}

// lookup resolves host; an answer is kept for a minute (the page asks again
// and again).
func (s *Service) lookup(ctx context.Context, host string) []string {
	s.mu.Lock()
	c, ok := s.looked[host]
	s.mu.Unlock()
	if ok && time.Since(c.at) < time.Minute {
		return c.ips
	}
	ips := s.resolve(ctx, host)
	s.mu.Lock()
	if s.looked == nil || len(s.looked) > 500 {
		s.looked = map[string]lookedUp{}
	}
	s.looked[host] = lookedUp{ips, time.Now()}
	s.mu.Unlock()
	return ips
}

type lookedUp struct {
	ips []string
	at  time.Time
}

// atCloudflare tells whether the zone of host has Cloudflare's name servers.
func (s *Service) atCloudflare(ctx context.Context, host string) bool {
	for h := host; strings.Contains(h, "."); _, h, _ = strings.Cut(h, ".") {
		ns := s.nameServers(ctx, h)
		if len(ns) == 0 {
			continue // not the zone's own name
		}
		for _, n := range ns {
			if !strings.HasSuffix(strings.TrimSuffix(strings.ToLower(n), "."), ".ns.cloudflare.com") {
				return false
			}
		}
		return true
	}
	return false
}

func nameServers(ctx context.Context, name string) []string {
	var r net.Resolver
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ns, _ := r.LookupNS(ctx, name)
	var out []string
	for _, n := range ns {
		out = append(out, n.Host)
	}
	return out
}

// State tells how the mode fits and how far the setup behind Cloudflare is.
func (s *Service) State(ctx context.Context) State {
	v := s.set.Get()
	st := State{Mode: v.CFMode, Proxied: []string{}, ServersProxied: []string{}}
	st.SeenCloudflare, st.SeenDirect = clientip.Seen()
	// the page goes by a look of its own time: a record just switched at
	// Cloudflare shows at once (requests go by the look in the background)
	if _, at := s.ProxiedNames(); time.Since(at) > 30*time.Second {
		s.Look(ctx)
	}
	names := s.MainNames(ctx)
	zone := false
	st.Proxied, _ = s.ProxiedNames()
	if st.Proxied == nil {
		st.Proxied = []string{}
	}
	if len(st.Proxied) > 0 {
		zone = true
	} else {
		s.mu.Lock()
		at, was := s.zoneAt, s.zone
		s.mu.Unlock()
		if zone = was; time.Since(at) > time.Minute {
			zone = false
			for _, h := range names {
				if s.atCloudflare(ctx, h) {
					zone = true
					break
				}
			}
			s.mu.Lock()
			s.zoneAt, s.zone = time.Now(), zone
			s.mu.Unlock()
		}
	}
	for _, p := range s.PlayHosts() {
		if !p.Main && s.Proxied(ctx, p.Host) {
			st.ServersProxied = append(st.ServersProxied, p.Host)
		}
	}
	st.Notice = s.Notice()
	cf, leaks := s.last(ctx, cfCheckKey), s.last(ctx, leakCheckKey)
	if cf != nil {
		st.CheckedAt = &cf.At
	}
	if leaks != nil {
		st.LeaksAt = &leaks.At
	}
	step := func(key string, done, problem bool) {
		state := StepTodo
		switch {
		case problem:
			state = StepProblem
		case done:
			state = StepDone
		}
		st.Steps = append(st.Steps, Step{key, state})
	}
	step("domain", zone, false)
	step("records", len(st.Proxied) > 0, len(st.ServersProxied) > 0)
	step("ssl", cf != nil && cf.SSL, cf != nil && !cf.SSL)
	if s.token != nil && s.token(ctx) {
		st.Steps = append(st.Steps, Step{"token", StepDone})
	} else {
		st.Steps = append(st.Steps, Step{"token", StepOptional})
	}
	step("mode", v.CFMode, st.Notice == NoticeModeOff)
	step("check", cf != nil && cf.Bad == 0, cf != nil && cf.Bad > 0)
	step("leaks", leaks != nil && leaks.Warn == 0, leaks != nil && leaks.Warn > 0)
	return st
}
