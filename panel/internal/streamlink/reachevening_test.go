package streamlink

import (
	"fmt"
	"math/rand"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/events"
)

// Simulated evenings: viewers of several networks zap on two servers, the
// servers report every five seconds what came, and the watch looks at it as it
// does in the panel, in virtual time.

// simNet is a network with its viewers' lines.
type simNet struct {
	asn     int64
	cc      string
	viewers int
	zap     time.Duration // a viewer starts a channel about this often
}

// simStart is what becomes of a start.
type simStart int

const (
	arrives simStart = iota
	lost             // the viewer does not reach the server; the player tries again
	probe            // the app only looked and did not follow
)

type evening struct {
	t     *testing.T
	e     *Engine
	rnd   *rand.Rand
	now   time.Time
	start time.Time
	nets  []simNet
	conf  ReachSettings
	nonce uint64
	came  map[uint32][]uplink.Arrival
	next  map[uint64]time.Time // line → its next start
	on    map[uint64]uint32    // line → the server it watches on
	// fate decides a start; reports whether a server's reports come.
	fate    func(at time.Duration, n simNet, lb uint32) simStart
	viewer  int // the one whose start fate decides
	reports func(at time.Duration, lb uint32) bool
	log     []string // what was opened and ended
	found   []ReachFindingRow
}

func (ev *evening) at() time.Duration { return ev.now.Sub(ev.start) }

func simIP(net, i int) netip.Addr {
	return netip.AddrFrom4([4]byte{10, byte(net), byte(i >> 8), byte(i)})
}

func newEvening(t *testing.T, nets ...simNet) *evening {
	e := pickRig(t)
	net := func(ip string) simNet { return nets[netip.MustParseAddr(ip).As4()[1]] }
	e.o.Country = func(ip string) string { return net(ip).cc }
	e.o.ASN = func(ip string) (int64, string) { n := net(ip); return n.asn, fmt.Sprintf("Example Net %d", n.asn) }
	now := time.Unix(1_800_000_000, 0) // on a quarter's border
	ev := &evening{t: t, e: e, rnd: rand.New(rand.NewSource(1)), now: now, start: now, nets: nets, conf: DefaultReach,
		came: map[uint32][]uplink.Arrival{}, next: map[uint64]time.Time{}, on: map[uint64]uint32{},
		fate:    func(time.Duration, simNet, uint32) simStart { return arrives },
		reports: func(time.Duration, uint32) bool { return true }}
	return ev
}

func (ev *evening) line(net, i int) uint64 { return uint64(net+1)*100000 + uint64(i) }

// run lets the time pass.
func (ev *evening) run(d time.Duration) {
	const step = 5 * time.Second
	e := ev.e
	for end := ev.now.Add(d); ev.now.Before(end); ev.now = ev.now.Add(step) {
		now := ev.now
		for n, net := range ev.nets {
			for i := range net.viewers {
				line := ev.line(n, i)
				if ev.next[line].IsZero() {
					ev.next[line] = now.Add(time.Duration(ev.rnd.Int63n(int64(net.zap))))
				}
				if now.Before(ev.next[line]) {
					continue
				}
				lb := uint32(1 + i%2)
				ev.nonce++
				e.tokens = append(e.tokens, issued{line: line, ch: 1, nonce: ev.nonce, lb: lb, ip: simIP(n, i), at: now})
				ev.next[line] = now.Add(net.zap/2 + time.Duration(ev.rnd.Int63n(int64(net.zap))))
				ev.viewer = i
				switch ev.fate(ev.at(), net, lb) {
				case arrives:
					ev.came[lb] = append(ev.came[lb], uplink.Arrival{Nonce: ev.nonce, MS: int64(80 + ev.rnd.Intn(200))})
					ev.on[line] = lb
				case lost:
					delete(ev.on, line)
					ev.next[line] = now.Add(10 * time.Second) // the player tries again
				}
			}
		}
		for _, lb := range []uint32{1, 2} {
			if !ev.reports(ev.at(), lb) {
				ev.came[lb] = nil // the server was not there
				for line, on := range ev.on {
					if on == lb {
						delete(ev.on, line)
					}
				}
				continue
			}
			rep := uplink.Report{LB: lb, Protocol: uplink.ProtocolVersion, TellsArrivals: true, Arrivals: ev.came[lb], Host: &uplink.HostLoad{}}
			ev.came[lb] = nil
			for n, net := range ev.nets {
				for i := range net.viewers {
					if l := ev.line(n, i); ev.on[l] == lb {
						rep.Sessions = append(rep.Sessions, uplink.ReportSession{Line: l, IP: simIP(n, i).String()})
					}
				}
			}
			e.live[lb].rep, e.live[lb].repAt = rep, now
			e.reachSeen(lb, rep, 0, now)
		}
		keep := e.tokens[:0]
		for _, t := range e.tokens {
			if now.Sub(t.at) < grantWindow {
				keep = append(keep, t)
			}
		}
		e.tokens = keep
		e.reachRecord(e.reachSample(now))
		if now.Unix()%60 != 0 {
			continue
		}
		r := &e.reach
		r.mu.Lock()
		r.reachClose(now)
		r.grow(r.pending)
		r.pending = nil
		out := r.look(now, ev.conf, map[uint32]string{1: "one", 2: "two"})
		r.mu.Unlock()
		for _, f := range out.opened {
			f.id = int64(len(ev.log) + 1)
			ev.log = append(ev.log, fmt.Sprintf("%d %s at %d", f.key.net.asn, f.state, f.key.lb))
			ev.found = append(ev.found, f.row())
		}
		for _, x := range out.ended {
			ev.log = append(ev.log, fmt.Sprintf("%d over at %d: %s", x.f.key.net.asn, x.f.key.lb, x.why))
		}
	}
}

func (ev *evening) want(what string, log ...string) {
	ev.t.Helper()
	slices.Sort(ev.log)
	slices.Sort(log)
	if !slices.Equal(ev.log, log) {
		ev.t.Fatalf("%s (after %s): %q, want %q", what, ev.at(), ev.log, log)
	}
	ev.log = nil
}

// three networks as on an evening: two large ones, a small one.
func usualNets() []simNet {
	return []simNet{{64500, "ES", 120, 4 * time.Minute}, {64501, "DE", 150, 4 * time.Minute}, {64502, "FR", 40, 4 * time.Minute}}
}

// some: a share of pct percent of the starts has fate f, the others arrive.
func (ev *evening) some(pct int, f simStart) simStart {
	if ev.rnd.Intn(100) < pct {
		return f
	}
	return arrives
}

func TestEveningNormal(t *testing.T) {
	ev := newEvening(t, usualNets()...)
	// one start in fifty never arrives (somebody's own connection)
	ev.fate = func(time.Duration, simNet, uint32) simStart { return ev.some(2, lost) }
	ev.run(5 * time.Hour)
	ev.want("a normal evening")
	b := ev.e.reach.base[reachPairKey{1, netKey{64500, "ES"}}]
	if b.sent < 500 || float64(b.arrived) < 0.97*float64(b.sent) {
		t.Fatalf("the base: %+v", b)
	}
}

// Network 64500 stops arriving at server 1 after two hours, its viewers on
// server 2 and every other network go on, and it comes back.
func TestEveningNetworkStops(t *testing.T) {
	ev := newEvening(t, usualNets()...)
	from, to := 2*time.Hour+5*time.Minute, 4*time.Hour
	ev.fate = func(at time.Duration, n simNet, lb uint32) simStart {
		if at >= from && at < to && n.asn == 64500 && lb == 1 {
			return lost
		}
		return ev.some(2, lost)
	}
	ev.run(from)
	ev.want("before")
	ev.run(15 * time.Minute)
	// "gone" from the start: the starts of before in the window do not count
	if len(ev.found) != 1 || ev.found[0].State != ReachGone || ev.found[0].ASN != 64500 || ev.found[0].Server != 1 || ev.found[0].Country != "ES" {
		t.Fatalf("found: %+v", ev.found)
	}
	f := ev.found[0]
	began := ev.start.Add(from)
	if d := f.Since.Sub(began); d < -time.Minute || d > 3*time.Minute {
		t.Errorf("since %s of the beginning", d)
	}
	if took := f.FoundAt.Sub(began); took > 9*time.Minute {
		t.Errorf("found after %s", took)
	}
	ev.log, ev.found = nil, nil
	ev.run(20 * time.Minute)
	open := ev.e.reach.finds.open[reachPairKey{1, netKey{64500, "ES"}}]
	if open == nil || open.state != ReachGone || len(open.lines) < 55 {
		t.Fatalf("while it lasts: %+v", open)
	}
	if len(open.others) != 1 || open.others[0].Server != 2 || open.others[0].Arrived*10 < open.others[0].Sent*9 {
		t.Errorf("the other server: %+v", open.others)
	}
	// what the alert thresholds see of it
	ev.e.reach.finds.loaded, open.id = true, 1
	var facts events.Facts
	ev.e.reachFacts(&facts, map[uint32]string{1: "edge"})
	if x := facts.Reach; !facts.ReachRead || len(x) != 1 || x[0].Whose != "1/64500/ES" || x[0].Server != "edge" || x[0].Network != "Example Net 64500 (ES)" || !x[0].Gone || x[0].Lines != len(open.lines) || !x[0].Since.Equal(f.Since) {
		t.Errorf("for the alert: %+v", facts)
	}
	// hours of it do not become the usual
	ev.run(to - ev.at())
	ev.want("while it lasts")
	if b := ev.e.reach.base[reachPairKey{1, netKey{64500, "ES"}}]; float64(b.arrived) < 0.9*float64(b.sent) {
		t.Errorf("the usual took the finding in: %+v", b)
	}
	ev.run(30 * time.Minute)
	ev.want("it came back", "64500 over at 1: recovered")
	facts = events.Facts{}
	if ev.e.reachFacts(&facts, nil); len(facts.Reach) != 0 || facts.ReachEnds["1/64500/ES"] != "recovered" {
		t.Errorf("for the alert's end: %+v", facts)
	}
}

// Of ten viewers seven do not arrive: worse, not gone.
func TestEveningWorse(t *testing.T) {
	ev := newEvening(t, usualNets()...)
	ev.fate = func(at time.Duration, n simNet, lb uint32) simStart {
		if at >= 2*time.Hour && n.asn == 64500 && lb == 1 && ev.viewer/2%10 < 7 {
			return lost
		}
		return arrives
	}
	ev.run(3 * time.Hour)
	f := ev.e.reach.finds.open[reachPairKey{1, netKey{64500, "ES"}}]
	if f == nil || len(ev.found) != 1 || f.state != ReachWorse {
		t.Fatalf("worse: %+v, %v", f, ev.log)
	}
}

// A server is down for everybody: first only its port, with its reports
// still coming, then all of it.
func TestEveningServerDown(t *testing.T) {
	for _, reports := range []bool{true, false} {
		ev := newEvening(t, usualNets()...)
		ev.fate = func(at time.Duration, _ simNet, lb uint32) simStart {
			if at >= 2*time.Hour && lb == 1 {
				return lost
			}
			return arrives
		}
		ev.reports = func(at time.Duration, lb uint32) bool { return reports || lb != 1 || at < 2*time.Hour }
		ev.run(4 * time.Hour)
		ev.want(fmt.Sprintf("down for everybody, reports %v", reports))
	}
}

// An update restarts a server: a minute without it, twice.
func TestEveningUpdate(t *testing.T) {
	ev := newEvening(t, usualNets()...)
	away := func(at time.Duration) bool {
		return at >= 2*time.Hour && at < 2*time.Hour+70*time.Second || at >= 2*time.Hour+10*time.Minute && at < 2*time.Hour+11*time.Minute
	}
	ev.fate = func(at time.Duration, _ simNet, lb uint32) simStart {
		if lb == 1 && away(at) {
			return lost
		}
		return arrives
	}
	ev.reports = func(at time.Duration, lb uint32) bool { return lb != 1 || !away(at) }
	ev.run(4 * time.Hour)
	ev.want("an update")
}

// The apps of one network ask for the address and do not follow it, then
// play; and some ask only.
func TestEveningProbes(t *testing.T) {
	ev := newEvening(t, usualNets()...)
	ev.fate = func(at time.Duration, n simNet, _ uint32) simStart {
		if at >= 2*time.Hour && n.asn == 64500 { // a new version of the app is out
			return ev.some(60, probe)
		}
		return arrives
	}
	ev.run(4 * time.Hour)
	ev.want("apps that look and leave")
}

// At night three viewers are left of a network, and none of them arrives.
func TestEveningNight(t *testing.T) {
	ev := newEvening(t, simNet{64500, "ES", 6, 4 * time.Minute}, simNet{64501, "DE", 150, 4 * time.Minute})
	ev.fate = func(at time.Duration, n simNet, lb uint32) simStart {
		if at >= 2*time.Hour && n.asn == 64500 && lb == 1 {
			return lost
		}
		return arrives
	}
	ev.run(5 * time.Hour)
	ev.want("three viewers at night")
}

// A network that always arrives badly is not new.
func TestEveningAlwaysBad(t *testing.T) {
	ev := newEvening(t, usualNets()...)
	ev.fate = func(_ time.Duration, n simNet, _ uint32) simStart {
		if n.asn == 64500 {
			return ev.some(70, lost)
		}
		return arrives
	}
	ev.run(5 * time.Hour)
	ev.want("always bad")
}

// A finding nobody is sent for any more ends quietly, one that is switched
// off at once, one whose server is removed without a word.
func TestEveningEnds(t *testing.T) {
	begin := func() *evening {
		ev := newEvening(t, usualNets()...)
		ev.fate = func(at time.Duration, n simNet, lb uint32) simStart {
			if at >= 2*time.Hour && n.asn == 64500 && lb == 1 {
				return lost
			}
			return arrives
		}
		ev.run(150 * time.Minute)
		if len(ev.e.reach.finds.open) != 1 {
			t.Fatal("no finding")
		}
		ev.log = nil
		return ev
	}
	ev := begin()
	ev.nets[0].viewers = 0
	ev.run(65 * time.Minute)
	ev.want("nobody, not for long enough")
	ev.run(15 * time.Minute)
	ev.want("nobody for an hour", "64500 over at 1: quiet")
	ev = begin()
	ev.conf.On = false
	ev.run(2 * time.Minute)
	ev.want("switched off", "64500 over at 1: off")
	ev = begin()
	out := ev.e.reach.look(ev.now, ev.conf, map[uint32]string{2: "two"})
	if len(out.ended) != 1 || out.ended[0].why != "" {
		t.Fatalf("a removed server: %+v", out)
	}
}

// What becomes of a token: what counts as a start, what as an arrival.
func TestReachFate(t *testing.T) {
	e := pickRig(t)
	e.o.Country = func(string) string { return "DE" }
	e.o.ASN = func(string) (int64, string) { return 64500, "Example Net" }
	now := time.Unix(1_800_000_000, 0)
	tok := func(line, nonce uint64, lb uint32, at time.Duration) issued {
		return issued{line: line, ch: 1, nonce: nonce, lb: lb, ip: simIP(0, int(line)), at: now.Add(at)}
	}
	asked := tok(7, 7, 1, 0)
	asked.asked = true
	e.tokens = []issued{
		tok(1, 1, 1, 0), tok(2, 2, 1, 0), // arrives; does not
		tok(3, 3, 1, 0), tok(3, 33, 1, 10*time.Second), // looked first, then played
		tok(4, 4, 1, 0), // never came, and watches there
		tok(5, 5, 2, 0), // a server whose agent does not tell
		tok(PreviewLine, 6, 1, 0), asked,
		tok(8, 8, 1, 0), tok(8, 88, 1, 5*time.Second), // the player tries twice
	}
	for s := 0; s <= 60; s += 5 {
		at := now.Add(time.Duration(s) * time.Second)
		for _, lb := range []uint32{1, 2} {
			rep := uplink.Report{LB: lb, TellsArrivals: lb == 1, Sessions: []uplink.ReportSession{{Line: 4, IP: simIP(0, 4).String()}}}
			switch {
			case lb == 1 && s == 5:
				rep.Arrivals = []uplink.Arrival{{Nonce: 1, MS: 300}}
			case lb == 1 && s == 15:
				rep.Arrivals = []uplink.Arrival{{Nonce: 33, MS: 100}, {Nonce: 1, MS: 300}}
			}
			e.live[lb].rep, e.live[lb].repAt = rep, at
			e.reachSeen(lb, rep, 50*time.Millisecond, at)
		}
		if s == 30 { // a mark on the token changes nothing
			e.tokens[0].spent, e.tokens[0].agent = true, "player"
		}
		e.reachRecord(e.reachSample(at))
	}
	r := &e.reach
	p := r.pairs[reachPairKey{1, netKey{64500, "DE"}}]
	if p == nil || len(r.pairs) != 1 || len(p.open) != 1 {
		t.Fatalf("pairs: %+v", r.pairs)
	}
	if q := p.open[0]; q.sent != 4 || q.arrived != 2 || q.delayMS != 350+150 {
		t.Fatalf("the quarter: %+v", q)
	}
	if w, _ := p.window(now.Unix(), 0); w != (reachWin{4, 2}) {
		t.Fatalf("window: %+v", w)
	}
	if len(r.toks) != 0 {
		t.Fatalf("tokens left: %d", len(r.toks))
	}
	// a server that was silent in a token's life: nobody can tell
	now = now.Add(5 * time.Minute)
	e.tokens = []issued{tok(20, 20, 1, 0)}
	for _, s := range []int{0, 5, 30, 35, 40, 50, 60} {
		at := now.Add(time.Duration(s) * time.Second)
		rep := uplink.Report{LB: 1, TellsArrivals: true}
		e.live[1].rep, e.live[1].repAt = rep, at
		e.reachSeen(1, rep, 0, at)
		e.reachRecord(e.reachSample(at))
	}
	if w, _ := p.window(now.Unix(), 0); w.sent != 0 {
		t.Fatal("judged over a gap in the reports")
	}
}

func TestReachBound(t *testing.T) {
	q := time.Unix(1_800_000_000, 0)
	var rows []reachRow
	for i := 1; i <= 2000; i++ {
		rows = append(rows, reachRow{Server: 1, ASN: int64(i), Country: "DE", Quarter: q, Sent: i % 500, Arrived: i % 500})
	}
	rows = append(rows, reachRow{Server: 1, ASN: 5000, Country: "DE", Quarter: q, Sent: 1, Held: true})
	total := 0
	for _, r := range rows {
		total += r.Sent
	}
	out := reachBound(slices.Clone(rows))
	got := 0
	for _, r := range out {
		got += r.Sent
	}
	if len(out) != reachRowTop+2 || got != total || !slices.ContainsFunc(out, func(r reachRow) bool { return r.ASN == 5000 }) {
		t.Fatalf("%d rows, %d of %d lines", len(out), got, total)
	}
	// two lines are too few for a row of their own
	if out := reachBound([]reachRow{{Server: 1, ASN: 1, Country: "DE", Quarter: q, Sent: 2}}); len(out) != 1 || out[0].ASN != 0 || out[0].Country != "" {
		t.Fatalf("a small network: %+v", out)
	}
}

// Sixty networks of all sizes on an evening on which every network has
// viewers with trouble of their own: nobody is a finding.
func TestEveningManyNetworks(t *testing.T) {
	var nets []simNet
	for i := range 60 {
		nets = append(nets, simNet{asn: int64(64500 + i), cc: "DE", viewers: 5 + i, zap: 5 * time.Minute})
	}
	ev := newEvening(t, nets...)
	bad := map[string]bool{}
	ev.fate = func(at time.Duration, n simNet, _ uint32) simStart {
		// one viewer in twelve cannot connect for a quarter of an hour
		k := fmt.Sprint(n.asn, ev.viewer, at/(15*time.Minute))
		if _, ok := bad[k]; !ok {
			bad[k] = ev.rnd.Intn(12) == 0
		}
		if bad[k] {
			return lost
		}
		return arrives
	}
	ev.run(6 * time.Hour)
	ev.want("sixty networks")
}

// A check of many networks, or somebody's page, holds the watch's lock for a
// while: a server's report, the sample and a channel start go on.
func TestReachLockHoldsNoStart(t *testing.T) {
	ev := newEvening(t, usualNets()...)
	ev.run(10 * time.Minute)
	e := ev.e
	e.reach.mu.Lock()
	defer e.reach.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.onReport(uplink.Report{LB: 1, At: time.Now(), Protocol: uplink.ProtocolVersion, TellsArrivals: true, Arrivals: []uplink.Arrival{{Nonce: 1, MS: 100}}, Host: &uplink.HostLoad{}})
		e.mu.Lock()
		e.reachSample(ev.now.Add(time.Minute))
		e.reach.forget(1, 1)
		e.mu.Unlock()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine waits for the watch's lock")
	}
}
