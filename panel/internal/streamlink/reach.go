package streamlink

// The reach watch (#193: the operator should know early when viewers of one
// network stop arriving). Two things are followed per server:
//   - its viewers by country and by network (ASN), minute by minute, from the
//     sessions of its reports (this file): when one group's viewers fall to
//     near zero (DropPct below its usual number, at least MinViewers) while
//     the server's other viewers stay, a health incident tells the numbers
//   - the viewers Main sends there: a viewer token the server never reports
//     as shown to it (uplink.Arrival) is a viewer who did not arrive. Counted
//     per network, server and quarter of an hour and kept 30 days
//     (reachstats.go); a network whose arrivals fall clearly below its own
//     past and below the other networks at the same time is a finding
//     (reachfinding.go), and the panel and the other servers look at the
//     server's play addresses (reachdiag.go)
// Neither is judged while the server's reports are stale, and neither says
// why. Nothing is changed by itself: no viewer goes to another server or
// address because of it. The settings (engine_reach) are on Settings ›
// Streaming; the minutes live in memory (a panel restart starts them again).

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
)

const settingReach = "engine_reach" // ReachSettings as JSON

// ReachSettings are the reach watch's thresholds.
type ReachSettings struct {
	On         bool `json:"on"`
	MinViewers int  `json:"min_viewers"` // a group watched for a drop has at least this many viewers usually (5–10000)
	DropPct    int  `json:"drop_pct"`    // a drop: this much below its usual number (50–100)
	MinSent    int  `json:"min_sent"`    // arrivals are judged from this many different lines sent in 10 minutes (5–10000)
	FailPct    int  `json:"fail_pct"`    // this share of them did not arrive (10–100)
	MinLines   int  `json:"min_lines"`   // … and at least this many lines (1–50)
}

// DefaultReach: on, 20 viewers falling by 90 %, half of 10 lines and at
// least 5 of them not arriving.
var DefaultReach = ReachSettings{On: true, MinViewers: 20, DropPct: 90, MinSent: 10, FailPct: 50, MinLines: 5}

func (s ReachSettings) valid() bool {
	return s.MinViewers >= 5 && s.MinViewers <= 10000 && s.DropPct >= 50 && s.DropPct <= 100 &&
		s.MinSent >= 5 && s.MinSent <= 10000 && s.FailPct >= 10 && s.FailPct <= 100 &&
		s.MinLines >= 1 && s.MinLines <= 50
}

var errBadReach = fmt.Errorf("%w: reach watch", errBadSetting) // 400

// Windows of the watch, in minutes.
const (
	reachEvery    = 10 * time.Second // viewers are counted this often
	reachRecent   = 5                // a drop: the mean of the last five minutes …
	reachBaseFrom = 65               // … against the mean of 65 to 10 minutes ago
	reachBaseTo   = 10
	reachBaseMin  = 30 // minutes of the baseline the server must have been seen in
	reachKeep     = 75 // minutes kept
	reachMaxGrp   = 300
	reachKeepUp   = 0.7 // the others "stay": at least 70 % of their usual number
)

// reachMin is one minute of one group on one server.
type reachMin struct {
	viewers float64 // the sum of its samples (divided by the server's samples of the minute)
}

// reachSrv is one server's series: per minute (Unix minute) the number of
// samples taken while it reported, and per group its minutes. Group "*"
// is everyone; "c:DE" a country, "a:3320" a network.
type reachSrv struct {
	samples map[int64]int
	groups  map[string]map[int64]*reachMin
	names   map[string]string // a network's name
}

// reachTokID names a token Main issued.
type reachTokID struct {
	lb    uint32
	nonce uint64
}

type reachTok struct {
	viewer reachViewer
	at     time.Time
}

// reachViewer is a line at an address on its way to a server.
type reachViewer struct {
	lb   uint32
	line uint64
	ip   string
}

// reachCame is a token a server reported as shown to it.
type reachCame struct {
	seen  time.Time     // when a report first said so
	after time.Duration // from issuing it to its arrival
}

// reachReps follows a server's reports: the newest, and the last one that
// came after a break (what arrived meanwhile may be in no report).
type reachReps struct{ last, broke time.Time }

// reachGrace: a report after a token's life still counts its arrival
// (three report intervals).
const reachGrace = 15 * time.Second

// reachTokens are the viewer tokens whose fate is not known yet (under e.mu).
type reachTokens struct {
	at   time.Time // the last viewer count
	toks map[reachTokID]*reachTok
	came map[reachTokID]reachCame  // the tokens the servers reported lately (reachSeen)
	here map[reachViewer]time.Time // who arrived lately: when that token was issued
	reps map[uint32]reachReps
}

// reachState is the watch. What it counts has a lock of its own, which a
// check or a page may hold for some tens of milliseconds. It is never taken
// under e.mu (nor e.mu under it): a channel start, which needs e.mu, waits
// for none of this.
type reachState struct {
	reachTokens
	mu         sync.Mutex // everything below
	checked    int64      // the last minute checked
	srv        map[uint32]*reachSrv
	conf       *ReachSettings // nil: read it again
	geo        reachGeo
	reachStats // the arrivals per network and the findings (reachstats.go, reachfinding.go)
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

// reachSeen keeps the tokens a report says were shown to its server (e.mu
// held; onReport).
func (e *Engine) reachSeen(lb uint32, rep uplink.Report, behind time.Duration, now time.Time) {
	r := &e.reach
	if r.reps == nil {
		r.reps, r.came = map[uint32]reachReps{}, map[reachTokID]reachCame{}
	}
	p := r.reps[lb]
	if p.last.IsZero() || now.Sub(p.last) > reportFresh {
		p.broke = now
	}
	p.last = now
	r.reps[lb] = p
	for _, a := range rep.Arrivals {
		k := reachTokID{lb, a.Nonce}
		if _, ok := r.came[k]; ok {
			continue
		}
		c := reachCame{seen: now}
		if a.MS != 0 {
			c.after = max(time.Duration(a.MS)*time.Millisecond+behind, 0)
		}
		r.came[k] = c
	}
}

// reachSnap is what reachSample takes from the engine for reachRecord:
// the tokens whose life is over and the viewers of each fresh report.
type reachSnap struct {
	now     time.Time
	ended   []reachEnded
	viewers map[uint32]map[string]int // server → address → sessions
	servers map[uint32]bool           // those there are
}

type reachEnded struct {
	lb     uint32
	line   uint64
	ip     string
	at     time.Time
	failed bool
	delay  time.Duration // from the token to its arrival
}

// forget drops a token that is no start any more (e.mu held).
func (r *reachState) forget(lb uint32, nonce uint64) { delete(r.toks, reachTokID{lb, nonce}) }

// reachSample follows the viewer tokens and takes the viewers of every
// server that reports (e.mu held; the watch's loop, at most every
// reachEvery). The addresses are looked up afterwards, outside e.mu
// (reachRecord).
func (e *Engine) reachSample(now time.Time) *reachSnap {
	r := &e.reach
	if !r.at.IsZero() && now.Sub(r.at) < reachEvery && !now.Before(r.at) {
		return nil
	}
	r.at = now
	if r.toks == nil {
		r.toks, r.here = map[reachTokID]*reachTok{}, map[reachViewer]time.Time{}
	}
	for i := range e.tokens {
		t := &e.tokens[i]
		// a request that only asked (HEAD) is no start: its play may never come
		k := reachTokID{t.lb, t.nonce}
		if t.line == PreviewLine || t.probe || t.asked || r.toks[k] != nil || now.Sub(t.at) >= access.TokenTTL+reachGrace {
			continue
		}
		r.toks[k] = &reachTok{viewer: reachViewer{t.lb, t.line, t.ip.String()}, at: t.at}
	}
	for k, rt := range r.toks {
		if _, ok := r.came[k]; ok && rt.at.After(r.here[rt.viewer]) {
			r.here[rt.viewer] = rt.at
		}
	}
	snap := &reachSnap{now: now, viewers: map[uint32]map[string]int{}, servers: make(map[uint32]bool, len(e.servers))}
	for id := range e.servers {
		snap.servers[id] = true
	}
	// A token's life is over: its viewer arrived when the server said that it
	// was shown to it. Nobody can tell of a server that did not report all
	// the while, or whose agent does not name the arrivals: its tokens are
	// not counted at all. A token that never came, of a viewer who reached the
	// same server around that time or watches there, was only asked for (an
	// app that looks whether a channel is there): it is no start.
	failed := map[reachViewer]time.Time{}
	for k, rt := range r.toks {
		if now.Sub(rt.at) < access.TokenTTL+reachGrace {
			continue
		}
		delete(r.toks, k)
		l, p := e.live[k.lb], r.reps[k.lb]
		if l == nil || !l.connected || !l.rep.TellsArrivals || p.last.Before(rt.at.Add(access.TokenTTL)) || p.broke.After(rt.at) {
			continue
		}
		end := reachEnded{lb: k.lb, line: rt.viewer.line, ip: rt.viewer.ip, at: rt.at}
		if c, ok := r.came[k]; ok {
			end.delay = c.after
			snap.ended = append(snap.ended, end)
		} else if at, ok := r.here[rt.viewer]; (!ok || at.Before(rt.at.Add(-access.TokenTTL))) && rt.at.After(failed[rt.viewer]) {
			failed[rt.viewer] = rt.at // of several in one sample the last one is enough
		}
	}
	for id, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		v := map[string]int{}
		for i := range l.rep.Sessions {
			ss := &l.rep.Sessions[i]
			v[ss.IP]++
			if len(failed) > 0 && !ss.Idle {
				delete(failed, reachViewer{id, ss.Line, ss.IP})
			}
		}
		snap.viewers[id] = v
	}
	for w, at := range failed {
		snap.ended = append(snap.ended, reachEnded{lb: w.lb, line: w.line, ip: w.ip, at: at, failed: true})
	}
	horizon := now.Add(-2 * (access.TokenTTL + reachGrace))
	for k, c := range r.came {
		if c.seen.Before(horizon) {
			delete(r.came, k)
		}
	}
	for w, at := range r.here {
		if at.Before(horizon) {
			delete(r.here, w)
		}
	}
	for id := range r.reps {
		if _, ok := e.servers[id]; !ok {
			delete(r.reps, id)
		}
	}
	return snap
}

// reachRecord counts a sample: the ended tokens as arrivals per network
// (reachstats.go) and the viewers by country and network into the minutes
// (no e.mu: the GeoIP lookups run here).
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
		g := look[t.ip]
		asn, _ := strconv.ParseInt(g.n, 10, 64)
		r.count(t.lb, netKey{asn, g.c}, g.name, t)
	}
	m := snap.now.Unix() / 60
	for id, s := range r.srv {
		if !snap.servers[id] {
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

// ReachFinding is one group whose viewers on a server are nearly gone.
type ReachFinding struct {
	Server uint32
	Group  string // "c:DE", "a:3320"
	Now    float64
	Before float64 // the usual number of viewers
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
	sampled := func(win int64) bool { return s.sampled(cur, win) }
	dropFresh := sampled(reachRecent)
	allBase, nb := mean("*", reachBaseFrom, reachBaseTo)
	allNow, _ := mean("*", reachRecent, 0)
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
				out = append(out, ReachFinding{Server: id, Group: g, Now: round1(now), Before: round1(base)})
			}
		}
	}
	return out
}

// sampled: the server reported in the last minute before cur and in all but
// one of the win minutes before it (a stale or lost report is no finding).
func (s *reachSrv) sampled(cur, win int64) bool {
	n := 0
	for m := cur - win; m < cur; m++ {
		if s.samples[m] > 0 {
			n++
		}
	}
	return s.samples[cur-1] > 0 && n >= int(win)-1
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// reachLoop runs the watch beside the main loop: nothing of it holds up the
// servers' control streams.
func (e *Engine) reachLoop(ctx context.Context) {
	t := time.NewTicker(reachEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := time.Now()
		e.mu.Lock()
		snap := e.reachSample(now)
		e.mu.Unlock()
		e.reachRecord(snap) // the GeoIP lookups, outside e.mu
		e.reachFlush(ctx, now)
		e.reachCheck(ctx, now)
	}
}

// reachConf is the watch's settings, read once after each change.
func (e *Engine) reachConf(ctx context.Context) (ReachSettings, error) {
	r := &e.reach
	r.mu.Lock()
	conf := r.conf
	r.mu.Unlock()
	if conf != nil {
		return *conf, nil
	}
	c, err := e.ReachSettings(ctx)
	if err != nil {
		return c, err
	}
	r.mu.Lock()
	r.conf = &c
	r.mu.Unlock()
	return c, nil
}

// reachCheck judges once a minute (outside e.mu): the arrivals
// (reachfinding.go), then the drops. A drop's incident stays open while it
// lasts and resolves 30 minutes after the last; a drop of a network that is a
// finding already is not told twice, as long as the findings are told at all.
func (e *Engine) reachCheck(ctx context.Context, now time.Time) {
	r := &e.reach
	cur := now.Unix() / 60
	r.mu.Lock()
	done := r.checked == cur
	r.mu.Unlock()
	if done {
		return
	}
	conf, err := e.reachConf(ctx)
	if err != nil {
		return
	}
	r.mu.Lock()
	r.checked = cur
	r.mu.Unlock()
	e.reachJudge(ctx, now, conf)
	if !conf.On {
		return
	}
	type named struct {
		f    ReachFinding
		name string
	}
	var found, told []named
	r.mu.Lock()
	for id, s := range r.srv {
		for _, f := range reachFind(id, s, cur, conf) {
			if x := (named{f, s.names[f.Group]}); r.finds.covers(f) {
				told = append(told, x)
			} else {
				found = append(found, x)
			}
		}
	}
	r.mu.Unlock()
	if len(told) > 0 && (e.o.ReachAlerts == nil || !e.o.ReachAlerts()) {
		found = append(found, told...)
	}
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
		args := map[string]string{"who": who, "server": names[f.Server], "now": fmtNum(f.Now), "before": fmtNum(f.Before)}
		e.log.Info("reach watch", "server", f.Server, "group", f.Group, "now", f.Now, "before", f.Before)
		alert.Send(e.o.Notify, alert.Event{Type: alert.TypeHealth, Level: alert.LevelWarning, Key: "notify.reach_drop", Args: args,
			Link: "/reach?server=" + strconv.FormatUint(uint64(f.Server), 10), Dedupe: key + ":drop", Window: 6 * time.Hour,
			Incident: key, ResolveAfter: 30 * time.Minute})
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
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return DefaultReach, nil
		}
		c.fromStarts(raw)
		if !c.valid() {
			c = DefaultReach
		}
	}
	return c, nil
}

// fromStarts takes over what was saved before 2.1.0, when starts were counted
// (at least 25 by default, failing from at least 5 addresses) and not lines:
// the default becomes the default, another number keeps its proportion.
func (s *ReachSettings) fromStarts(raw string) {
	var old struct {
		Sent   *int `json:"min_sent"`
		Starts int  `json:"min_starts"`
		IPs    int  `json:"min_ips"`
	}
	if json.Unmarshal([]byte(raw), &old) != nil || old.Sent != nil || old.Starts == 0 {
		return
	}
	s.MinSent = min(max(old.Starts*DefaultReach.MinSent/25, 5), 10000)
	s.MinLines = min(max(old.IPs, 1), 50)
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
