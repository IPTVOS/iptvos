package streamlink

// The reach watch (#193, owner 19 Dec 2026: blocks that hit customers by
// mistake – the operator should know early). Per server the panel follows
// its viewers and its starts by country and by network (ASN) minute by
// minute: viewers from the sessions of its reports, starts from the viewer
// tokens the panel hands out for it – a start that never shows up as a
// session on that server in any report while the token lived (or shortly
// after) failed (a refused TLS handshake, a connection that never came, a
// block on the way); a server that did not report fresh meanwhile cannot
// tell and its tokens are not counted. Two
// patterns raise a health incident "Viewers from <country/network> may
// not reach <server>" with the numbers and no claim about the cause:
//   - drop: one group's viewers fall to near zero (DropPct below its usual
//     number, at least MinViewers) while the server's other viewers stay
//   - failed starts: in the last ten minutes at least MinStarts starts of
//     one group from at least MinIPs addresses, FailPct or more of them
//     failed, where they did not before, and the server's other starts are
//     enough to judge (MinStarts) and do not fail alike
// Neither is judged while the server's reports are stale.
// Nothing is changed by itself: the incident points to the server's page
// (other addresses #190, proxies #191). The settings (engine_reach) are on
// Settings › Streaming; the state lives in memory (a panel restart starts
// the series again, the first findings come after the baseline filled).

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

const settingReach = "engine_reach" // ReachSettings as JSON

// ReachSettings are the reach watch's thresholds.
type ReachSettings struct {
	On         bool `json:"on"`
	MinViewers int  `json:"min_viewers"` // a group watched for a drop has at least this many viewers usually (5–10000)
	DropPct    int  `json:"drop_pct"`    // a drop: this much below its usual number (50–100)
	MinStarts  int  `json:"min_starts"`  // failed starts are judged from this many starts in 10 minutes (5–10000)
	FailPct    int  `json:"fail_pct"`    // this share of them failed (10–100)
	MinIPs     int  `json:"min_ips"`     // … from at least this many viewer addresses (1–50)
}

// DefaultReach: on, 20 viewers falling by 90 %, half of 25 starts from 5
// addresses failing.
var DefaultReach = ReachSettings{On: true, MinViewers: 20, DropPct: 90, MinStarts: 25, FailPct: 50, MinIPs: 5}

func (s ReachSettings) valid() bool {
	return s.MinViewers >= 5 && s.MinViewers <= 10000 && s.DropPct >= 50 && s.DropPct <= 100 &&
		s.MinStarts >= 5 && s.MinStarts <= 10000 && s.FailPct >= 10 && s.FailPct <= 100 &&
		s.MinIPs >= 1 && s.MinIPs <= 50
}

var errBadReach = fmt.Errorf("%w: reach watch", errBadSetting) // 400

// Windows of the watch, in minutes.
const (
	reachEvery    = 10 * time.Second // viewers are counted this often
	reachRecent   = 5                // a drop: the mean of the last five minutes …
	reachBaseFrom = 65               // … against the mean of 65 to 10 minutes ago
	reachBaseTo   = 10
	reachBaseMin  = 30 // minutes of the baseline the server must have been seen in
	reachFailWin  = 10 // failed starts: the last ten minutes …
	reachFailBase = 70 // … against the 60 before
	reachKeep     = 75 // minutes kept
	reachMaxGrp   = 300
	reachKeepUp   = 0.7 // the others "stay": at least 70 % of their usual number
)

// reachMin is one minute of one group on one server.
type reachMin struct {
	viewers float64 // the sum of its samples (divided by the server's samples of the minute)
	starts  int
	fails   int
	failIPs map[string]struct{} // the addresses of the failed starts, at most reachMaxIPs
}

// reachMaxIPs is how many failed addresses a minute keeps: enough to
// count up to the largest MinIPs.
const reachMaxIPs = 64

// reachSrv is one server's series: per minute (Unix minute) the number of
// samples taken while it reported, and per group its minutes. Group "*"
// is everyone; "c:DE" a country, "a:3320" a network.
type reachSrv struct {
	samples map[int64]int
	groups  map[string]map[int64]*reachMin
	names   map[string]string // a network's name
}

type reachTok struct {
	lb   uint32
	line uint64
	ip   string
	at   time.Time
}

// reachSess is a session as the reports name it: its line and address.
type reachSess struct {
	line uint64
	ip   string
}

// reachSeenKeep is how many recent starts of one line and address a
// server keeps (a household zapping opens several in a token's life).
const reachSeenKeep = 4

// reachGrace: a report after a token's life still counts its session
// (three report intervals).
const reachGrace = 15 * time.Second

// reachState is the watch (its own lock: taken under e.mu, never e.mu
// under it).
type reachState struct {
	mu      sync.Mutex
	at      time.Time // the last viewer count
	checked int64     // the last minute checked
	srv     map[uint32]*reachSrv
	toks    map[issued]*reachTok
	// seen: per server the sessions that started lately, from every
	// report (reachSeen), so a short one between two samples counts too
	seen map[uint32]map[reachSess][]time.Time
	conf *ReachSettings // nil: read it again
	geo  reachGeo
}

// reachGeo caches the country and network of an address: two
// generations, the newer filled by lookups and hits on the older; when it
// is full the older is dropped (an address seen lately stays). Its own
// lock: lookups run outside e.mu and r.mu.
type reachGeo struct {
	mu        sync.Mutex
	cur, prev map[string][3]string
}

const reachGeoGen = 25000 // addresses per generation

func (g *reachGeo) get(ip string) ([3]string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if v, ok := g.cur[ip]; ok {
		return v, true
	}
	v, ok := g.prev[ip]
	if ok {
		g.putLocked(ip, v)
	}
	return v, ok
}

func (g *reachGeo) put(ip string, v [3]string) {
	g.mu.Lock()
	g.putLocked(ip, v)
	g.mu.Unlock()
}

func (g *reachGeo) putLocked(ip string, v [3]string) {
	if g.cur == nil {
		g.cur = map[string][3]string{}
	}
	if len(g.cur) >= reachGeoGen {
		g.prev, g.cur = g.cur, map[string][3]string{}
	}
	g.cur[ip] = v
}

func (r *reachState) server(id uint32) *reachSrv {
	if r.srv == nil {
		r.srv = map[uint32]*reachSrv{}
	}
	s := r.srv[id]
	if s == nil {
		s = &reachSrv{samples: map[int64]int{}, groups: map[string]map[int64]*reachMin{}, names: map[string]string{}}
		r.srv[id] = s
	}
	return s
}

func (s *reachSrv) min(group string, m int64) *reachMin {
	g := s.groups[group]
	if g == nil {
		if len(s.groups) >= reachMaxGrp && group != "*" {
			return nil
		}
		g = map[int64]*reachMin{}
		s.groups[group] = g
	}
	x := g[m]
	if x == nil {
		x = &reachMin{}
		g[m] = x
	}
	return x
}

// groupsOf are the groups of an address: its country and its network
// (looked up once and cached; no lock of the engine held).
func (e *Engine) groupsOf(ip string) (country, network, name string) {
	r := &e.reach
	if g, ok := r.geo.get(ip); ok {
		return g[0], g[1], g[2]
	}
	if e.o.Country != nil {
		country = e.o.Country(ip)
	}
	if e.o.ASN != nil {
		if n, org := e.o.ASN(ip); n > 0 {
			network, name = strconv.FormatInt(n, 10), org
		}
	}
	r.geo.put(ip, [3]string{country, network, name})
	return country, network, name
}

// reachSeen keeps the sessions of a report that started lately (e.mu
// held; onReport): a token counts as arrived when its session shows up in
// any report while the token lived or within reachGrace after, also one
// that was gone again by the next sample.
func (e *Engine) reachSeen(lb uint32, sessions []uplink.ReportSession, now time.Time) {
	horizon := now.Add(-(access.TokenTTL + reachGrace + access.ClockSkew + reachEvery))
	r := &e.reach
	r.mu.Lock()
	defer r.mu.Unlock()
	var m map[reachSess][]time.Time
	for _, ss := range sessions {
		if ss.Started.Before(horizon) || ss.Line == PreviewLine {
			continue
		}
		if m == nil {
			if r.seen == nil {
				r.seen = map[uint32]map[reachSess][]time.Time{}
			}
			if m = r.seen[lb]; m == nil {
				m = map[reachSess][]time.Time{}
				r.seen[lb] = m
			}
		}
		k := reachSess{ss.Line, ss.IP}
		list := m[k]
		if slices.ContainsFunc(list, ss.Started.Equal) {
			continue
		}
		list = append(list, ss.Started)
		if len(list) > reachSeenKeep {
			list = list[len(list)-reachSeenKeep:]
		}
		m[k] = list
	}
}

// reachSnap is what reachSample takes from the engine for reachRecord:
// the tokens whose life is over and the viewers of each fresh report.
type reachSnap struct {
	now     time.Time
	ended   []reachEnded
	viewers map[uint32]map[string]int // server → address → sessions
}

type reachEnded struct {
	lb     uint32
	ip     string
	at     time.Time
	failed bool
}

// forget drops a token that is no start any more.
func (r *reachState) forget(lb uint32, nonce uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for t := range r.toks {
		if t.lb == lb && t.nonce == nonce {
			delete(r.toks, t)
		}
	}
}

// reachSample follows the viewer tokens and takes the viewers of every
// server that reports (e.mu held; every tick, at most every reachEvery).
// The addresses are looked up afterwards, outside e.mu (reachRecord).
func (e *Engine) reachSample(now time.Time) *reachSnap {
	r := &e.reach
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.at.IsZero() && now.Sub(r.at) < reachEvery && !now.Before(r.at) {
		return nil
	}
	r.at = now
	if r.toks == nil {
		r.toks = map[issued]*reachTok{}
	}
	for _, t := range e.tokens {
		if t.line == PreviewLine || r.toks[t] != nil {
			continue
		}
		r.toks[t] = &reachTok{lb: t.lb, line: t.line, ip: t.ip.String(), at: t.at}
	}
	snap := &reachSnap{now: now, viewers: map[uint32]map[string]int{}}
	// a token's life is over: it arrived when its server reported a
	// session of its line from its address that started while the token
	// lived. A server that did not report fresh since (away, stale) cannot
	// tell: its tokens are not counted at all
	for k, rt := range r.toks {
		if now.Sub(rt.at) < access.TokenTTL+reachGrace {
			continue
		}
		delete(r.toks, k)
		l := e.live[rt.lb]
		if l == nil || !l.connected || l.repAt.Before(rt.at.Add(access.TokenTTL)) {
			continue
		}
		arrived := slices.ContainsFunc(r.seen[rt.lb][reachSess{rt.line, rt.ip}], func(st time.Time) bool {
			return !st.Before(rt.at.Add(-access.ClockSkew)) && !st.After(rt.at.Add(access.TokenTTL+access.ClockSkew))
		})
		snap.ended = append(snap.ended, reachEnded{lb: rt.lb, ip: rt.ip, at: rt.at, failed: !arrived})
	}
	for id, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		v := map[string]int{}
		for _, ss := range l.rep.Sessions {
			v[ss.IP]++
		}
		snap.viewers[id] = v
	}
	// forget the starts no token can match any more, and servers gone
	horizon := now.Add(-(access.TokenTTL + reachGrace + access.ClockSkew + reachEvery))
	for id, m := range r.seen {
		if _, ok := e.servers[id]; !ok {
			delete(r.seen, id)
			continue
		}
		for k, list := range m {
			if list[len(list)-1].Before(horizon) {
				delete(m, k)
			}
		}
		if len(m) == 0 {
			delete(r.seen, id)
		}
	}
	m := now.Unix() / 60
	for id, s := range r.srv {
		if _, ok := e.servers[id]; !ok {
			delete(r.srv, id)
			continue
		}
		for mm := range s.samples {
			if mm < m-reachKeep {
				delete(s.samples, mm)
			}
		}
		for g, mins := range s.groups {
			for mm := range mins {
				if mm < m-reachKeep {
					delete(mins, mm)
				}
			}
			if len(mins) == 0 {
				delete(s.groups, g)
			}
		}
	}
	return snap
}

// reachRecord counts a sample into the series: the ended tokens as starts
// (and failures) and the viewers, by country and network (no e.mu: the
// GeoIP lookups run here).
func (e *Engine) reachRecord(snap *reachSnap) {
	if snap == nil {
		return
	}
	type geo struct{ c, n, name string }
	look := map[string]geo{}
	lookup := func(ip string) geo {
		g, ok := look[ip]
		if !ok {
			c, n, name := e.groupsOf(ip)
			g = geo{c, n, name}
			look[ip] = g
		}
		return g
	}
	for _, t := range snap.ended {
		lookup(t.ip)
	}
	for _, v := range snap.viewers {
		for ip := range v {
			lookup(ip)
		}
	}
	r := &e.reach
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range snap.ended {
		s := r.server(t.lb)
		m := t.at.Unix() / 60
		g := look[t.ip]
		for _, k := range groupKeys(g.c, g.n) {
			x := s.min(k, m)
			if x == nil {
				continue
			}
			x.starts++
			if t.failed {
				x.fails++
				if x.failIPs == nil {
					x.failIPs = map[string]struct{}{}
				}
				if len(x.failIPs) < reachMaxIPs {
					x.failIPs[t.ip] = struct{}{}
				}
			}
		}
		if g.n != "" && g.name != "" {
			s.names["a:"+g.n] = g.name
		}
	}
	m := snap.now.Unix() / 60
	for id, v := range snap.viewers {
		s := r.server(id)
		s.samples[m]++
		count := map[string]int{"*": 0}
		for ip, n := range v {
			g := look[ip]
			for _, k := range groupKeys(g.c, g.n) {
				count[k] += n
			}
			if g.n != "" && g.name != "" {
				s.names["a:"+g.n] = g.name
			}
		}
		for k, n := range count {
			if x := s.min(k, m); x != nil {
				x.viewers += float64(n)
			}
		}
	}
}

// groupKeys: everyone, the country and the network of an address.
func groupKeys(country, network string) []string {
	out := []string{"*"}
	if country != "" {
		out = append(out, "c:"+country)
	}
	if network != "" {
		out = append(out, "a:"+network)
	}
	return out
}

// ReachFinding is one group that may not reach a server.
type ReachFinding struct {
	Server uint32
	Group  string // "c:DE", "a:3320"
	Kind   string // "drop" | "fail"
	Now    float64
	Before float64 // viewers: the usual number; starts: the usual failure share in %
	Starts int
	Fails  int
}

// reachFind looks at the minutes before cur (pure; the series of one
// server).
func reachFind(id uint32, s *reachSrv, cur int64, c ReachSettings) []ReachFinding {
	mean := func(group string, from, to int64) (float64, int) { // per sampled minute in [cur-from, cur-to)
		sum, n := 0.0, 0
		for m := cur - from; m < cur-to; m++ {
			k := s.samples[m]
			if k == 0 {
				continue
			}
			n++
			if x := s.groups[group][m]; x != nil {
				sum += x.viewers / float64(k)
			}
		}
		if n == 0 {
			return 0, 0
		}
		return sum / float64(n), n
	}
	starts := func(group string, from, to int64) (int, int) {
		st, f := 0, 0
		for m := cur - from; m < cur-to; m++ {
			if x := s.groups[group][m]; x != nil {
				st += x.starts
				f += x.fails
			}
		}
		return st, f
	}
	failIPs := func(group string, from, to int64) int {
		ips := map[string]struct{}{}
		for m := cur - from; m < cur-to; m++ {
			if x := s.groups[group][m]; x != nil {
				for ip := range x.failIPs {
					ips[ip] = struct{}{}
				}
			}
		}
		return len(ips)
	}
	// freshness: the server reported in the last minute and in all but one
	// of the windows' minutes (a stale or lost report is no finding)
	sampled := func(win int64) bool {
		n := 0
		for m := cur - win; m < cur; m++ {
			if s.samples[m] > 0 {
				n++
			}
		}
		return s.samples[cur-1] > 0 && n >= int(win)-1
	}
	dropFresh, failFresh := sampled(reachRecent), sampled(reachFailWin)
	allBase, nb := mean("*", reachBaseFrom, reachBaseTo)
	allNow, _ := mean("*", reachRecent, 0)
	ast, af := starts("*", reachFailWin, 0)
	var out []ReachFinding
	groups := make([]string, 0, len(s.groups))
	for g := range s.groups {
		if g != "*" {
			groups = append(groups, g)
		}
	}
	sort.Strings(groups)
	for _, g := range groups {
		// a drop to near zero while the others stay
		if dropFresh && nb >= reachBaseMin {
			base, _ := mean(g, reachBaseFrom, reachBaseTo)
			now, _ := mean(g, reachRecent, 0)
			othersBase, othersNow := allBase-base, allNow-now
			if base >= float64(c.MinViewers) && now <= base*float64(100-c.DropPct)/100 &&
				othersBase >= float64(c.MinViewers) && othersNow >= reachKeepUp*othersBase {
				out = append(out, ReachFinding{Server: id, Group: g, Kind: "drop", Now: round1(now), Before: round1(base)})
				continue
			}
		}
		if !failFresh {
			continue
		}
		// failed starts that jumped, from enough addresses (one household
		// zapping is not a network)
		st, f := starts(g, reachFailWin, 0)
		if st < c.MinStarts || f*100 < c.FailPct*st || failIPs(g, reachFailWin, 0) < c.MinIPs {
			continue
		}
		bst, bf := starts(g, reachFailBase, reachFailWin)
		half := float64(c.FailPct) / 2
		if bst >= c.MinStarts && float64(bf*100) >= half*float64(bst) {
			continue // it failed as much before: not new
		}
		// compared with everyone ("*"): the others must have started
		// enough to tell the group from the server, and started fine. A
		// group that is nearly all of the server's starts (one dominant
		// country in an outage of the whole server) is the server
		ost, of := ast-st, af-f
		if ost < c.MinStarts || float64(of*100) >= half*float64(ost) {
			continue
		}
		before := 0.0
		if bst > 0 {
			before = round1(float64(bf*100) / float64(bst))
		}
		out = append(out, ReachFinding{Server: id, Group: g, Kind: "fail", Starts: st, Fails: f, Before: before})
	}
	return out
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// reachCheck runs the watch once a minute (outside e.mu) and raises the
// incidents of what it finds; an incident stays open while the finding
// lasts and resolves 30 minutes after the last one.
func (e *Engine) reachCheck(ctx context.Context, now time.Time) {
	r := &e.reach
	cur := now.Unix() / 60
	r.mu.Lock()
	if r.checked == cur {
		r.mu.Unlock()
		return
	}
	r.checked = cur
	conf := r.conf
	r.mu.Unlock()
	if conf == nil {
		c, err := e.ReachSettings(ctx)
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conf = &c
		r.mu.Unlock()
		conf = &c
	}
	if !conf.On {
		return
	}
	type named struct {
		f    ReachFinding
		name string
	}
	var found []named
	r.mu.Lock()
	for id, s := range r.srv {
		for _, f := range reachFind(id, s, cur, *conf) {
			found = append(found, named{f, s.names[f.Group]})
		}
	}
	r.mu.Unlock()
	if len(found) == 0 {
		return
	}
	e.mu.Lock()
	names := map[uint32]string{}
	for _, x := range found {
		names[x.f.Server] = e.servers[x.f.Server].Name
	}
	e.mu.Unlock()
	for _, x := range found {
		f := x.f
		who := f.Group[2:]
		if f.Group[0] == 'a' {
			who = "AS" + who
			if x.name != "" {
				who += " (" + x.name + ")"
			}
		}
		key := "reach:" + strconv.FormatUint(uint64(f.Server), 10) + ":" + f.Group
		args := map[string]string{"who": who, "server": names[f.Server]}
		ev := alert.Event{Type: alert.TypeHealth, Level: alert.LevelWarning, Args: args,
			Link: "/servers/" + strconv.FormatUint(uint64(f.Server), 10), Dedupe: key + ":" + f.Kind, Window: 6 * time.Hour,
			Incident: key, ResolveAfter: 30 * time.Minute}
		if f.Kind == "drop" {
			ev.Key = "notify.reach_drop"
			args["now"], args["before"] = fmtNum(f.Now), fmtNum(f.Before)
		} else {
			ev.Key = "notify.reach_fail"
			args["fails"], args["starts"], args["before"] = strconv.Itoa(f.Fails), strconv.Itoa(f.Starts), fmtNum(f.Before)
		}
		e.log.Info("reach watch", "server", f.Server, "group", f.Group, "kind", f.Kind, "now", f.Now, "before", f.Before,
			"starts", f.Starts, "fails", f.Fails)
		alert.Send(e.o.Notify, ev)
	}
}

func fmtNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// ReachSettings reads the watch's settings (defaults when none are saved).
func (e *Engine) ReachSettings(ctx context.Context) (ReachSettings, error) {
	raw, err := e.d.setting(ctx, settingReach, "")
	if err != nil {
		return ReachSettings{}, err
	}
	c := DefaultReach
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &c); err != nil || !c.valid() {
			c = DefaultReach
		}
	}
	return c, nil
}

// SetReachSettings saves them; the next check uses them.
func (e *Engine) SetReachSettings(ctx context.Context, c ReachSettings) error {
	if !c.valid() {
		return errBadReach
	}
	b, _ := json.Marshal(c)
	if err := e.d.setSetting(ctx, settingReach, string(b)); err != nil {
		return err
	}
	e.reach.mu.Lock()
	e.reach.conf = nil
	e.reach.mu.Unlock()
	return nil
}

// registerReach serves the watch's settings:
//
//	GET /api/admin/engine/reach   ReachSettings
//	PUT /api/admin/engine/reach   ReachSettings (all fields)
func (a api) registerReach(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/engine/reach", protect(func(w http.ResponseWriter, r *http.Request) {
		c, err := a.e.ReachSettings(r.Context())
		if err != nil {
			a.fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, c)
	}))
	mux.HandleFunc("PUT /api/admin/engine/reach", protect(func(w http.ResponseWriter, r *http.Request) {
		var in ReachSettings
		if err := decode(r, &in); err != nil {
			a.fail(w, r, err)
			return
		}
		if err := a.e.SetReachSettings(r.Context(), in); err != nil {
			a.fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, in)
	}))
}
