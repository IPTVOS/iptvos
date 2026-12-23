package streamlink

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// series builds a server's minutes [cur-75, cur) from per-minute
// functions: viewers by group, and starts and failures by group. Each
// failure comes from its own address (failIP overrides it).
func series(cur int64, viewers func(m int64) map[string]float64, starts func(m int64) map[string][2]int) *reachSrv {
	return seriesIPs(cur, viewers, starts, nil)
}

func seriesIPs(cur int64, viewers func(m int64) map[string]float64, starts func(m int64) map[string][2]int, failIP func(m int64, i int) string) *reachSrv {
	s := &reachSrv{samples: map[int64]int{}, groups: map[string]map[int64]*reachMin{}, names: map[string]string{}}
	addFails := func(x *reachMin, m int64, n int) {
		for i := 0; i < n; i++ {
			ip := fmt.Sprintf("ip-%d-%d", m, i)
			if failIP != nil {
				ip = failIP(m, i)
			}
			if x.failIPs == nil {
				x.failIPs = map[string]struct{}{}
			}
			x.failIPs[ip] = struct{}{}
		}
	}
	for m := cur - reachKeep; m < cur; m++ {
		s.samples[m] = 6 // six samples a minute
		total := 0.0
		for g, v := range viewers(m) {
			s.min(g, m).viewers = v * 6
			if g[0] == 'c' { // everyone counts once: by country
				total += v
			}
		}
		s.min("*", m).viewers = total * 6
		if starts != nil {
			for g, sf := range starts(m) {
				x := s.min(g, m)
				x.starts, x.fails = sf[0], sf[1]
				addFails(x, m, sf[1])
				if g[0] == 'c' {
					a := s.min("*", m)
					a.starts += sf[0]
					a.fails += sf[1]
					addFails(a, m, sf[1])
				}
			}
		}
	}
	return s
}

func TestReachDrop(t *testing.T) {
	const cur = 100000
	c := DefaultReach
	steady := func(m int64) map[string]float64 {
		return map[string]float64{"c:DE": 120, "c:TR": 80, "a:3320": 100, "a:9121": 70}
	}
	// Germany's viewers fall to 3 in the last five minutes, Turkey stays: DE and its network
	block := func(m int64) map[string]float64 {
		v := steady(m)
		if m >= cur-reachRecent {
			v["c:DE"], v["a:3320"] = 3, 2
		}
		return v
	}
	got := reachFind(1, series(cur, block, nil), cur, c)
	if len(got) != 2 || got[0].Group != "a:3320" || got[1].Group != "c:DE" || got[1].Kind != "drop" || got[1].Now != 3 || got[1].Before != 120 {
		t.Fatalf("block: %+v", got)
	}
	// the evening: everyone falls alike – no finding
	evening := func(m int64) map[string]float64 {
		v := steady(m)
		if m >= cur-reachRecent {
			for k := range v {
				v[k] = 2
			}
		}
		return v
	}
	if got := reachFind(1, series(cur, evening, nil), cur, c); len(got) != 0 {
		t.Fatalf("everyone falls: %+v", got)
	}
	// steady: nothing
	if got := reachFind(1, series(cur, steady, nil), cur, c); len(got) != 0 {
		t.Fatalf("steady: %+v", got)
	}
	// a small group (under MinViewers) is not watched for a drop
	small := func(m int64) map[string]float64 {
		v := map[string]float64{"c:DE": 120, "c:NL": 10}
		if m >= cur-reachRecent {
			v["c:NL"] = 0
		}
		return v
	}
	if got := reachFind(1, series(cur, small, nil), cur, c); len(got) != 0 {
		t.Fatalf("small group: %+v", got)
	}
	// half gone is not "near zero" at 90 %
	half := func(m int64) map[string]float64 {
		v := steady(m)
		if m >= cur-reachRecent {
			v["c:DE"] = 60
		}
		return v
	}
	if got := reachFind(1, series(cur, half, nil), cur, c); len(got) != 0 {
		t.Fatalf("half: %+v", got)
	}
	// a server seen for too short a time (a panel restart): no baseline, no finding
	s := series(cur, block, nil)
	for m := int64(cur - reachKeep); m < cur-reachBaseTo-reachBaseMin+5; m++ {
		delete(s.samples, m)
	}
	if got := reachFind(1, s, cur, c); len(got) != 0 {
		t.Fatalf("short baseline: %+v", got)
	}
	// only one country on the server: the others cannot "stay", so no drop
	alone := func(m int64) map[string]float64 {
		v := map[string]float64{"c:DE": 120}
		if m >= cur-reachRecent {
			v["c:DE"] = 0
		}
		return v
	}
	if got := reachFind(1, series(cur, alone, nil), cur, c); len(got) != 0 {
		t.Fatalf("one country: %+v", got)
	}
}

func TestReachFailedStarts(t *testing.T) {
	const cur = 100000
	c := DefaultReach
	viewers := func(m int64) map[string]float64 { return map[string]float64{"c:DE": 50, "c:TR": 50} }
	// TR's starts fail from ten minutes ago on (3 of 3 a minute), DE's work
	jump := func(m int64) map[string][2]int {
		if m >= cur-reachFailWin {
			return map[string][2]int{"c:TR": {3, 3}, "c:DE": {3, 0}}
		}
		return map[string][2]int{"c:TR": {3, 0}, "c:DE": {3, 0}}
	}
	got := reachFind(2, series(cur, viewers, jump), cur, c)
	if len(got) != 1 || got[0].Group != "c:TR" || got[0].Kind != "fail" || got[0].Starts != 30 || got[0].Fails != 30 || got[0].Before != 0 {
		t.Fatalf("jump: %+v", got)
	}
	// they failed as much before: not new
	always := func(m int64) map[string][2]int { return map[string][2]int{"c:TR": {3, 3}, "c:DE": {3, 0}} }
	if got := reachFind(2, series(cur, viewers, always), cur, c); len(got) != 0 {
		t.Fatalf("always failing: %+v", got)
	}
	// everyone's starts fail: the server, not one country
	all := func(m int64) map[string][2]int {
		if m >= cur-reachFailWin {
			return map[string][2]int{"c:TR": {3, 3}, "c:DE": {3, 3}}
		}
		return map[string][2]int{"c:TR": {3, 0}, "c:DE": {3, 0}}
	}
	if got := reachFind(2, series(cur, viewers, all), cur, c); len(got) != 0 {
		t.Fatalf("everyone fails: %+v", got)
	}
	// too few starts to judge
	few := func(m int64) map[string][2]int {
		if m == cur-1 {
			return map[string][2]int{"c:TR": {20, 20}, "c:DE": {30, 0}}
		}
		return nil
	}
	if got := reachFind(2, series(cur, viewers, few), cur, c); len(got) != 0 {
		t.Fatalf("few starts: %+v", got)
	}
	// a lower threshold catches 40 %
	part := func(m int64) map[string][2]int {
		if m >= cur-reachFailWin {
			return map[string][2]int{"c:TR": {5, 2}, "c:DE": {3, 0}}
		}
		return map[string][2]int{"c:TR": {3, 0}, "c:DE": {3, 0}}
	}
	if got := reachFind(2, series(cur, viewers, part), cur, c); len(got) != 0 {
		t.Fatalf("40 %% at 50 %%: %+v", got)
	}
	c.FailPct = 40
	if got := reachFind(2, series(cur, viewers, part), cur, c); len(got) != 1 || got[0].Fails != 20 || got[0].Starts != 50 {
		t.Fatalf("40 %% at 40 %%: %+v", got)
	}
}

// H2: a household zapping through channels on a flaky line fails many
// starts from one address; that is not its network failing.
func TestReachZappingHousehold(t *testing.T) {
	const cur = 100000
	viewers := func(m int64) map[string]float64 { return map[string]float64{"c:DE": 50, "c:TR": 50} }
	zap := func(m int64) map[string][2]int {
		if m >= cur-reachFailWin {
			return map[string][2]int{"c:TR": {4, 4}, "a:9121": {4, 4}, "c:DE": {3, 0}}
		}
		return map[string][2]int{"c:TR": {1, 0}, "c:DE": {3, 0}}
	}
	one := func(m int64, i int) string { return "198.51.100.7" }
	if got := reachFind(2, seriesIPs(cur, viewers, zap, one), cur, DefaultReach); len(got) != 0 {
		t.Fatalf("one household: %+v", got)
	}
	// the same from many addresses is a finding
	if got := reachFind(2, seriesIPs(cur, viewers, zap, nil), cur, DefaultReach); len(got) != 2 {
		t.Fatalf("many addresses: %+v", got)
	}
}

// H2: a small network fails from three addresses: under MinIPs (5); a
// lower setting catches it.
func TestReachSmallNetwork(t *testing.T) {
	const cur = 100000
	viewers := func(m int64) map[string]float64 { return map[string]float64{"c:DE": 50} }
	small := func(m int64) map[string][2]int {
		if m >= cur-reachFailWin {
			return map[string][2]int{"a:64500": {3, 3}, "c:DE": {6, 3}}
		}
		return map[string][2]int{"a:64500": {3, 0}, "c:DE": {6, 0}}
	}
	three := func(m int64, i int) string { return fmt.Sprintf("192.0.2.%d", 1+int(m)%3) }
	if got := reachFind(2, seriesIPs(cur, viewers, small, three), cur, DefaultReach); len(got) != 0 {
		t.Fatalf("three addresses: %+v", got)
	}
	c := DefaultReach
	c.MinIPs = 3
	if got := reachFind(2, seriesIPs(cur, viewers, small, three), cur, c); len(got) != 1 || got[0].Group != "a:64500" {
		t.Fatalf("MinIPs 3: %+v", got)
	}
}

// H2: the whole server is out and nearly all its viewers come from one
// country: the country's failures are the server's, not a block.
func TestReachWholeServerOutage(t *testing.T) {
	const cur = 100000
	viewers := func(m int64) map[string]float64 { return map[string]float64{"c:DE": 200, "c:NL": 2} }
	out := func(m int64) map[string][2]int {
		if m >= cur-reachFailWin {
			sf := map[string][2]int{"c:DE": {6, 6}}
			if m%4 == 0 {
				sf["c:NL"] = [2]int{1, 1}
			}
			return sf
		}
		return map[string][2]int{"c:DE": {6, 0}}
	}
	if got := reachFind(2, series(cur, viewers, out), cur, DefaultReach); len(got) != 0 {
		t.Fatalf("outage with one dominant country: %+v", got)
	}
}

// H2: a server whose reports went stale is not judged (its viewers seem
// gone, its starts seem failed).
func TestReachStale(t *testing.T) {
	const cur = 100000
	viewers := func(m int64) map[string]float64 {
		if m >= cur-reachRecent {
			return map[string]float64{"c:DE": 0, "c:TR": 80}
		}
		return map[string]float64{"c:DE": 120, "c:TR": 80}
	}
	jump := func(m int64) map[string][2]int {
		if m >= cur-reachFailWin {
			return map[string][2]int{"c:TR": {3, 3}, "c:DE": {3, 0}}
		}
		return map[string][2]int{"c:TR": {3, 0}, "c:DE": {3, 0}}
	}
	if got := reachFind(2, series(cur, viewers, jump), cur, DefaultReach); len(got) != 2 {
		t.Fatalf("fresh: %+v", got)
	}
	s := series(cur, viewers, jump)
	delete(s.samples, cur-1)
	delete(s.samples, cur-2)
	if got := reachFind(2, s, cur, DefaultReach); len(got) != 0 {
		t.Fatalf("stale: %+v", got)
	}
}

// TestReachSample: the viewers of the reports and the tokens' fate, by
// country and network; a session seen in any report counts, a server
// without a fresh report does not count its tokens.
func TestReachSample(t *testing.T) {
	e := pickRig(t)
	e.o.Country = func(ip string) string {
		if ip == "198.51.100.1" || ip == "198.51.100.2" {
			return "TR"
		}
		return "DE"
	}
	lookups := 0
	e.o.ASN = func(ip string) (int64, string) {
		lookups++
		if ip == "198.51.100.1" || ip == "198.51.100.2" {
			return 9121, "Example Telecom"
		}
		return 3320, "Other Net"
	}
	now := time.Unix(6_000_000, 0)
	e.live[1].repAt = now
	e.live[1].rep.Sessions = []uplink.ReportSession{{Line: 1, IP: "192.0.2.1", Started: now}, {Line: 2, IP: "198.51.100.1", Started: now}}
	e.live[2].connected = false // away: its tokens cannot be judged
	// tokens for server 1: one viewer arrives (a short session, seen in
	// one report between two samples), one never does
	e.tokens = []issued{
		{line: 3, ch: 1, lb: 1, ip: netip.MustParseAddr("192.0.2.9"), at: now},
		{line: 4, ch: 1, lb: 1, ip: netip.MustParseAddr("198.51.100.2"), at: now},
		{line: 5, ch: 1, lb: 2, ip: netip.MustParseAddr("192.0.2.5"), at: now},
		{line: PreviewLine, ch: 1, lb: 1, ip: netip.MustParseAddr("192.0.2.8"), at: now}, // staff preview: not counted
	}
	e.reachRecord(e.reachSample(now))
	zap := append(slices.Clone(e.live[1].rep.Sessions), uplink.ReportSession{Line: 3, IP: "192.0.2.9", Started: now.Add(time.Second)})
	e.reachSeen(1, zap, now.Add(3*time.Second)) // gone again by the next sample
	e.live[1].repAt = now.Add(10 * time.Second)
	e.reachRecord(e.reachSample(now.Add(10 * time.Second)))
	end := now.Add(access.TokenTTL + reachGrace + 5*time.Second)
	e.live[1].repAt = end
	e.reachRecord(e.reachSample(end)) // the tokens are over: counted
	s := e.reach.srv[1]
	m := now.Unix() / 60
	if s == nil || s.samples[m] < 2 {
		t.Fatalf("samples: %+v", s)
	}
	if de, tr := s.groups["c:DE"][m], s.groups["c:TR"][m]; de == nil || tr == nil || de.starts != 1 || de.fails != 0 || tr.starts != 1 || tr.fails != 1 {
		t.Fatalf("starts: DE %+v TR %+v", de, tr)
	}
	if tr := s.groups["c:TR"][m]; len(tr.failIPs) != 1 {
		t.Fatalf("failed addresses: %v", tr.failIPs)
	}
	if a := s.groups["a:9121"][m]; a == nil || a.fails != 1 || s.names["a:9121"] != "Example Telecom" {
		t.Fatalf("network: %+v %v", a, s.names)
	}
	if all := s.groups["*"][m]; all == nil || all.starts != 2 || all.viewers != 3*2 { // three samples of 2 viewers in this minute
		t.Fatalf("everyone: %+v", all)
	}
	if s2 := e.reach.srv[2]; s2 != nil {
		t.Fatalf("server away counted: %+v", s2.groups)
	}
	if len(e.reach.toks) != 0 {
		t.Fatalf("tokens left: %d", len(e.reach.toks))
	}
	// each address is looked up once (the cache)
	if lookups != 4 {
		t.Errorf("lookups: %d", lookups)
	}
}

// L8: the GeoIP cache drops its older generation, not what was used lately.
func TestReachGeoCache(t *testing.T) {
	var g reachGeo
	g.put("hot", [3]string{"DE"})
	for i := 0; i < reachGeoGen-1; i++ {
		g.put(fmt.Sprint("a", i), [3]string{})
	}
	g.put("x", [3]string{}) // the first generation is full: it becomes the older one
	if v, ok := g.get("hot"); !ok || v[0] != "DE" {
		t.Fatal("hot address lost at the turn")
	}
	for i := 0; i < reachGeoGen; i++ {
		g.put(fmt.Sprint("b", i), [3]string{})
	}
	if _, ok := g.get("a5"); ok {
		t.Error("an address unused for two generations is kept")
	}
	if len(g.cur)+len(g.prev) > 2*reachGeoGen {
		t.Errorf("cache grows: %d", len(g.cur)+len(g.prev))
	}
}

func TestReachSettingsValid(t *testing.T) {
	if !DefaultReach.valid() {
		t.Fatal("default")
	}
	for _, c := range []ReachSettings{
		{MinViewers: 4, DropPct: 90, MinStarts: 10, FailPct: 50, MinIPs: 5},
		{MinViewers: 20, DropPct: 49, MinStarts: 10, FailPct: 50, MinIPs: 5},
		{MinViewers: 20, DropPct: 90, MinStarts: 4, FailPct: 50, MinIPs: 5},
		{MinViewers: 20, DropPct: 90, MinStarts: 10, FailPct: 101, MinIPs: 5},
		{MinViewers: 20, DropPct: 90, MinStarts: 10, FailPct: 50, MinIPs: 0},
		{MinViewers: 20, DropPct: 90, MinStarts: 10, FailPct: 50, MinIPs: 51},
	} {
		if c.valid() {
			t.Errorf("%+v valid", c)
		}
	}
}
