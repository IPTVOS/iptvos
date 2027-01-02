package streamlink

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// series builds a server's minutes [cur-75, cur) from the viewers by group
// in each.
func series(cur int64, viewers func(m int64) map[string]float64) *reachSrv {
	s := &reachSrv{samples: map[int64]int{}, groups: map[string]map[int64]*reachMin{}, names: map[string]string{}}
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
	got := reachFind(1, series(cur, block), cur, c)
	if len(got) != 2 || got[0].Group != "a:3320" || got[1].Group != "c:DE" || got[1].Now != 3 || got[1].Before != 120 {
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
	if got := reachFind(1, series(cur, evening), cur, c); len(got) != 0 {
		t.Fatalf("everyone falls: %+v", got)
	}
	// steady: nothing
	if got := reachFind(1, series(cur, steady), cur, c); len(got) != 0 {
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
	if got := reachFind(1, series(cur, small), cur, c); len(got) != 0 {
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
	if got := reachFind(1, series(cur, half), cur, c); len(got) != 0 {
		t.Fatalf("half: %+v", got)
	}
	// a server seen for too short a time (a panel restart): no baseline, no finding
	s := series(cur, block)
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
	if got := reachFind(1, series(cur, alone), cur, c); len(got) != 0 {
		t.Fatalf("one country: %+v", got)
	}
}

// H2: a server whose reports went stale is not judged (its viewers seem
// gone).
func TestReachStale(t *testing.T) {
	const cur = 100000
	viewers := func(m int64) map[string]float64 {
		if m >= cur-reachRecent {
			return map[string]float64{"c:DE": 0, "c:TR": 80}
		}
		return map[string]float64{"c:DE": 120, "c:TR": 80}
	}
	if got := reachFind(2, series(cur, viewers), cur, DefaultReach); len(got) != 1 {
		t.Fatalf("fresh: %+v", got)
	}
	s := series(cur, viewers)
	delete(s.samples, cur-1)
	delete(s.samples, cur-2)
	if got := reachFind(2, s, cur, DefaultReach); len(got) != 0 {
		t.Fatalf("stale: %+v", got)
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
		{MinViewers: 4, DropPct: 90, MinSent: 10, FailPct: 50, MinLines: 5},
		{MinViewers: 20, DropPct: 49, MinSent: 10, FailPct: 50, MinLines: 5},
		{MinViewers: 20, DropPct: 90, MinSent: 4, FailPct: 50, MinLines: 5},
		{MinViewers: 20, DropPct: 90, MinSent: 10, FailPct: 101, MinLines: 5},
		{MinViewers: 20, DropPct: 90, MinSent: 10, FailPct: 50, MinLines: 0},
		{MinViewers: 20, DropPct: 90, MinSent: 10, FailPct: 50, MinLines: 51},
	} {
		if c.valid() {
			t.Errorf("%+v valid", c)
		}
	}
}

// A network's drop is left out only while its finding is told by the alert
// threshold; its country's never is: other networks are in it.
func TestReachDropAndFinding(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cur := now.Unix() / 60
	drop := func(m int64) map[string]float64 {
		v := map[string]float64{"c:ES": 120, "c:DE": 600, "a:64500": 60, "a:64501": 60, "a:64502": 600}
		if m >= cur-reachRecent {
			v["c:ES"], v["a:64500"], v["a:64501"] = 0, 0, 0
		}
		return v
	}
	for _, c := range []struct {
		name   string
		alerts func() bool
		want   []string
	}{
		{"the findings are told", func() bool { return true }, []string{"AS64501", "ES"}},
		{"the threshold is off", func() bool { return false }, []string{"AS64500", "AS64501", "ES"}},
		{"nobody tells them", nil, []string{"AS64500", "AS64501", "ES"}},
	} {
		e, log := pickRig(t), &alarms{}
		e.o.Notify, e.o.ReachAlerts = log, c.alerts
		r, conf := &e.reach, DefaultReach
		r.conf, r.srv = &conf, map[uint32]*reachSrv{1: series(cur, drop)}
		k := reachPairKey{1, netKey{64500, "ES"}}
		r.finds = reachFinds{loaded: true, open: map[reachPairKey]*reachOpen{k: {id: 1, key: k, state: ReachGone, checking: true, lastStart: now, lastFresh: now}}}
		e.reachCheck(context.Background(), now)
		var got []string
		for _, ev := range log.evs {
			got = append(got, ev.Args["who"])
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: told of %q, want %q", c.name, got, c.want)
		}
	}
}
