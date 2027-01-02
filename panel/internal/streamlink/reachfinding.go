package streamlink

// Findings of the arrival statistics (Monitor › Reach): a network whose
// viewers arrive at a server clearly worse than they used to and than those
// of the other networks do at the same time.
//
// Judged once a minute over the lines sent in the last ten minutes, each by
// its last start, per network and server:
//   - at least MinStarts lines of the network were sent there, and at least
//     MinLines of them and FailPct of them did not arrive
//   - in its own past (seven days, the quarters without a finding) less than
//     half of that share did not arrive, with enough lines to compare with: a
//     network that always arrives badly is not new
//   - of the server's other networks at least MinStarts lines were sent there
//     in the same minutes, and less than half of that share did not arrive: a
//     server that is down or was just updated fails for everybody
//   - it is far more than chance makes of what is usual (chance)
//   - the server reported all the while
// It becomes a finding when that holds in two checks in a row: "worse", or
// "gone" when at most a tenth arrives. It ends when the network arrives again
// in five checks in a row, or when nobody of it was sent there for an hour.
//
// A finding says what the numbers show and what the panel and the other
// servers saw of the server's addresses (reachdiag.go), never why.

import (
	"context"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/events"
)

// States of a network at a server.
const (
	ReachFine  = "fine"
	ReachWorse = "worse"
	ReachGone  = "gone"
)

const (
	reachWindow = 10 * time.Minute
	// a token's fate is known this long after it was issued
	reachKnown      = time.Minute
	reachOpenAfter  = 2 // checks in a row before a finding opens
	reachGoodAfter  = 5 // checks in a row that look fine before it ends
	reachQuietAfter = time.Hour
	reachFindLines  = 2000             // lines named in a finding at most
	reachDiagEvery  = 15 * time.Minute // the play addresses of an open finding are looked at again
	reachMaxOpen    = 500              // open findings at most
	reachToldFor    = 24 * time.Hour   // how a finding ended is remembered this long (the alert's end, also after quiet hours)
)

// reachCase is what a judgement is made from, in lines.
type reachCase struct {
	sent, failed          int   // the network at the server in the window
	baseSent, baseArrived int64 // its own past
	oSent, oFailed        int   // the server's other networks in the window
	fresh                 bool  // the server reported all the while
}

// share is the state a share that did not arrive stands for.
func (c reachCase) share(s ReachSettings) string {
	switch {
	case c.sent == 0 || c.failed*100 < s.FailPct*c.sent:
		return ReachFine
	case (c.sent-c.failed)*10 <= c.sent:
		return ReachGone
	}
	return ReachWorse
}

// judge tells how the network arrives (pure).
func (c reachCase) judge(s ReachSettings) string {
	if !c.fresh || c.sent < s.MinStarts || c.failed < s.MinLines || c.baseSent < int64(2*s.MinStarts) || c.oSent < s.MinStarts {
		return ReachFine
	}
	usual := max(1-float64(c.baseArrived)/float64(c.baseSent), float64(c.oFailed)/float64(c.oSent))
	if usual*200 >= float64(s.FailPct) || float64(c.failed) < chance(c.sent, usual) {
		return ReachFine
	}
	return c.share(s)
}

// chance is the number of n lines that may fail by chance when a share of
// usual fails: the expected number, five standard deviations and two. Of ten
// lines six must fail, more where failing is usual: thousands of networks are
// looked at every minute, and one of them always has a bad moment.
func chance(n int, usual float64) float64 {
	p, N := max(usual, 0.05), float64(n)
	return N*p + 5*math.Sqrt(N*p*(1-p)) + 2
}

// recovered: the window shows the network arriving again.
func (c reachCase) recovered(s ReachSettings) bool {
	return c.fresh && c.sent >= 3 && c.failed*200 < s.FailPct*c.sent
}

// ReachOther is the same network at another server of the panel, in the
// same minutes.
type ReachOther struct {
	Server  uint32 `json:"server"`
	Name    string `json:"name"`
	Sent    int    `json:"sent"`
	Arrived int    `json:"arrived"`
}

// reachOpen is a finding that is open.
type reachOpen struct {
	id            int64
	key           reachPairKey
	network       string
	state         string
	since, found  time.Time
	sent, arrived int
	lines         map[uint64]struct{} // whose last start there did not arrive
	full          bool                // more lines than are named
	others        []ReachOther
	good          int
	lastStart     time.Time
	dirty         bool
	checking      bool
	checks        *ReachChecks
}

// note takes the fate of a start of the finding's network (r.mu held).
func (f *reachOpen) note(line uint64, failing bool) {
	_, in := f.lines[line]
	switch {
	case failing && !in:
		if len(f.lines) >= reachFindLines {
			f.full = true
			return
		}
		f.lines[line] = struct{}{}
	case !failing && in:
		delete(f.lines, line)
		f.full = false
	default:
		return
	}
	f.dirty = true
}

type reachFinds struct {
	open   map[reachPairKey]*reachOpen
	streak map[reachPairKey]int
	over   map[reachPairKey]reachOver // ended lately
	loaded bool
}

// reachOver is how a finding ended.
type reachOver struct {
	at  time.Time
	why string
}

// covers: a drop of viewers is part of a finding that is open already.
func (x *reachFinds) covers(f ReachFinding) bool {
	for k := range x.open {
		if k.lb != f.Server {
			continue
		}
		if g := groupKeys(k.net.cc, strconv.FormatInt(k.net.asn, 10)); slices.Contains(g[1:], f.Group) {
			return true
		}
	}
	return false
}

// troubleSince is since when a pair's lines do not arrive: the first failed
// starts of its failing lines, without the earliest tenth (somebody whose own
// connection failed before).
func (p *reachPair) troubleSince() int64 {
	var first []int64
	for _, m := range p.marks {
		if m.failing() {
			first = append(first, m.first)
		}
	}
	if len(first) == 0 {
		return 0
	}
	slices.Sort(first)
	return first[len(first)/10]
}

// stateSince is how the lines sent since from (Unix seconds) arrive.
func (p *reachPair) stateSince(from int64, s ReachSettings) string {
	var c reachCase
	c.sent, c.failed = p.window(from)
	return c.share(s)
}

// reachLook is what a check changed.
type reachLook struct {
	opened, changed []*reachOpen
	ended           []reachEnd
}

type reachEnd struct {
	f   *reachOpen
	why string // recovered | quiet | off | "" (its server is gone)
}

// look judges every network once (r.mu held; no I/O): it opens, updates and
// ends the findings. servers: the names of those there are.
func (r *reachState) look(now time.Time, conf ReachSettings, servers map[uint32]string) reachLook {
	var out reachLook
	if r.finds.open == nil {
		r.finds.open = map[reachPairKey]*reachOpen{}
	}
	if r.finds.streak == nil {
		r.finds.streak, r.finds.over = map[reachPairKey]int{}, map[reachPairKey]reachOver{}
	}
	from := now.Add(-reachWindow - reachKnown).Unix()
	type win struct{ sent, failed int }
	wins := make(map[reachPairKey]win, len(r.pairs))
	total := map[uint32]win{}
	for k, p := range r.pairs {
		s, f := p.window(from)
		if s == 0 {
			continue
		}
		wins[k] = win{s, f}
		t := total[k.lb]
		total[k.lb] = win{t.sent + s, t.failed + f}
	}
	caseOf := func(k reachPairKey) reachCase {
		w, t, b := wins[k], total[k.lb], r.base[k]
		c := reachCase{sent: w.sent, failed: w.failed, baseSent: b.sent, baseArrived: b.arrived, oSent: t.sent - w.sent, oFailed: t.failed - w.failed}
		if s := r.srv[k.lb]; s != nil {
			c.fresh = s.sampled(now.Unix()/60, int64(reachWindow/time.Minute))
		}
		return c
	}
	streak := map[reachPairKey]int{}
	for k, w := range wins {
		if !conf.On || k.net.asn == 0 || r.finds.open[k] != nil {
			continue
		}
		c := caseOf(k)
		st := c.judge(conf)
		if st == ReachFine {
			continue
		}
		if streak[k] = r.finds.streak[k] + 1; streak[k] < reachOpenAfter || len(r.finds.open) >= reachMaxOpen {
			continue
		}
		delete(streak, k)
		since := r.pairs[k].troubleSince()
		if s := r.pairs[k].stateSince(since, conf); s != ReachFine { // the window still holds starts of before
			st = s
		}
		f := &reachOpen{key: k, network: r.names[k.net.asn], state: st, since: time.Unix(since, 0).UTC(), found: now,
			sent: w.sent, arrived: w.sent - w.failed, lines: map[uint64]struct{}{}, lastStart: now}
		for line, m := range r.pairs[k].marks {
			if m.failing() {
				f.note(line, true)
			}
		}
		r.finds.open[k] = f
		out.opened = append(out.opened, f)
	}
	r.finds.streak = streak
	end := func(f *reachOpen, why string) {
		delete(r.finds.open, f.key)
		r.finds.over[f.key] = reachOver{now, why}
		out.ended = append(out.ended, reachEnd{f, why})
	}
	for k, f := range r.finds.open {
		if _, ok := servers[k.lb]; !ok { // the server was removed, and its rows with it
			end(f, "")
			continue
		}
		if !conf.On {
			end(f, "off")
			continue
		}
		c := caseOf(k)
		if c.sent > 0 {
			f.lastStart = now
		}
		switch {
		case c.recovered(conf):
			if f.good++; f.good >= reachGoodAfter {
				end(f, "recovered")
				continue
			}
		case c.fresh && c.sent > 0:
			f.good = 0
			// what it says follows the numbers, not whether it would open now
			if st := r.pairs[k].stateSince(max(from, f.since.Unix()), conf); c.sent >= conf.MinStarts && st != ReachFine && st != f.state {
				f.state, f.dirty = st, true
			}
		}
		if c.fresh && c.sent > 0 && (f.sent != c.sent || f.arrived != c.sent-c.failed) {
			f.sent, f.arrived, f.dirty = c.sent, c.sent-c.failed, true
		}
		if now.Sub(f.lastStart) >= reachQuietAfter { // the window has been empty for an hour
			end(f, "quiet")
			continue
		}
		var others []ReachOther // the same network at the other servers
		for id, name := range servers {
			if w, ok := wins[reachPairKey{id, k.net}]; ok && id != k.lb {
				others = append(others, ReachOther{Server: id, Name: name, Sent: w.sent, Arrived: w.sent - w.failed})
			}
		}
		slices.SortFunc(others, func(a, b ReachOther) int { return int(a.Server) - int(b.Server) })
		if !slices.Equal(others, f.others) {
			f.others, f.dirty = others, true
		}
		if f.dirty && f.id != 0 {
			out.changed = append(out.changed, f)
		}
	}
	for k, o := range r.finds.over {
		if now.Sub(o.at) > reachToldFor {
			delete(r.finds.over, k)
		}
	}
	return out
}

// reachJudge looks at every network (once a minute, outside e.mu), writes
// what changed and has the addresses of new findings looked at.
func (e *Engine) reachJudge(ctx context.Context, now time.Time, conf ReachSettings) {
	r := &e.reach
	r.mu.Lock()
	loaded := r.finds.loaded
	r.mu.Unlock()
	if !loaded { // those open from before the start
		list, err := e.d.openReachFindings(ctx)
		if err != nil {
			return
		}
		r.mu.Lock()
		if r.finds.open == nil {
			r.finds.open = map[reachPairKey]*reachOpen{}
		}
		for _, f := range list {
			f.lastStart = now
			r.finds.open[f.key] = f
		}
		r.finds.loaded = true
		r.mu.Unlock()
	}
	e.mu.Lock()
	servers := make(map[uint32]string, len(e.servers))
	for id, s := range e.servers {
		servers[id] = s.Name
	}
	e.mu.Unlock()

	r.mu.Lock()
	out := r.look(now, conf, servers)
	type write struct {
		f   *reachOpen
		row ReachFindingRow
	}
	var writes []write // copied under the lock
	for _, f := range append(out.opened, out.changed...) {
		f.dirty = false
		writes = append(writes, write{f, f.row()})
	}
	r.mu.Unlock()

	for _, w := range writes {
		if w.row.ID != 0 {
			if err := e.d.updateReachFinding(ctx, w.row); err != nil && ctx.Err() == nil {
				e.log.Warn("reach finding not updated", "id", w.row.ID, "err", err)
			}
			continue
		}
		id, err := e.d.insertReachFinding(ctx, w.row)
		r.mu.Lock()
		if w.f.id = id; err != nil {
			delete(r.finds.open, w.f.key) // judged again at the next check
		}
		r.mu.Unlock()
		if err != nil {
			if ctx.Err() == nil {
				e.log.Warn("reach finding not saved", "server", w.row.Server, "asn", w.row.ASN, "err", err)
			}
			continue
		}
		e.log.Info("reach finding", "server", w.row.Server, "asn", w.row.ASN, "country", w.row.Country, "state", w.row.State,
			"sent", w.row.Sent, "arrived", w.row.Arrived, "lines", w.row.LineCount)
	}
	for _, x := range out.ended {
		e.log.Info("reach finding over", "id", x.f.id, "why", x.why)
		if x.f.id == 0 || x.why == "" {
			continue
		}
		if err := e.d.endReachFinding(ctx, x.f.id, now, x.why); err != nil && ctx.Err() == nil {
			e.log.Warn("reach finding not ended", "id", x.f.id, "err", err)
		}
	}
	e.reachDiagnose(ctx, now)
}

// whose names a network at a server in the key of its alert.
func (k reachPairKey) whose() string {
	return strconv.FormatUint(uint64(k.lb), 10) + "/" + strconv.FormatInt(k.net.asn, 10) + "/" + k.net.cc
}

// reachFacts are the open findings and how the others ended, for the alert
// thresholds (events.Rules.Reach); names: the servers'.
func (e *Engine) reachFacts(f *events.Facts, names map[uint32]string) {
	r := &e.reach
	r.mu.Lock()
	defer r.mu.Unlock()
	f.ReachRead = r.finds.loaded
	for k, x := range r.finds.open {
		if x.id == 0 { // not saved yet
			continue
		}
		n := x.network
		if n == "" {
			n = "AS" + strconv.FormatInt(k.net.asn, 10)
		}
		if k.net.cc != "" {
			n += " (" + k.net.cc + ")"
		}
		f.Reach = append(f.Reach, events.ReachFinding{Whose: k.whose(), Server: names[k.lb], Network: n, Gone: x.state == ReachGone, Since: x.since, Lines: len(x.lines)})
	}
	f.ReachEnds = make(map[string]string, len(r.finds.over))
	for k, o := range r.finds.over {
		f.ReachEnds[k.whose()] = o.why
	}
}

// ReachFindingRow is a finding as the database keeps it.
type ReachFindingRow struct {
	ID        int64
	Server    uint32
	ASN       int64
	Country   string
	Network   string
	State     string
	Since     time.Time
	FoundAt   time.Time
	EndedAt   *time.Time
	EndedWhy  string
	Sent      int
	Arrived   int
	Lines     []int64
	LineCount int
	Others    []ReachOther
	Checks    *ReachChecks
}

// row copies a finding for the database (r.mu held).
func (f *reachOpen) row() ReachFindingRow {
	lines := make([]int64, 0, len(f.lines))
	for l := range f.lines {
		lines = append(lines, int64(l))
	}
	slices.Sort(lines)
	n := len(lines)
	if f.full {
		n = reachFindLines + 1 // "more than": the page says so
	}
	return ReachFindingRow{ID: f.id, Server: f.key.lb, ASN: f.key.net.asn, Country: f.key.net.cc, Network: f.network, State: f.state,
		Since: f.since, FoundAt: f.found, Sent: f.sent, Arrived: f.arrived, Lines: lines, LineCount: n, Others: slices.Clone(f.others)}
}
