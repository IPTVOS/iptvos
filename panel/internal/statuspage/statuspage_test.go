package statuspage

import (
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The owner's rule (#187): checks every 5 minutes, the team at the first
// failed check, public only after ≥ 10 min and ≥ 3 failed checks, over after
// 2 good checks.
func TestStepThresholds(t *testing.T) {
	r := DefaultRules()
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	var c Comp
	if ch := Step(&c, ResultOK, false, at(0), r); ch.Public() || ch.Alert || c.State != StateOK {
		t.Fatalf("ok: %+v %+v", ch, c)
	}
	ch := Step(&c, ResultDown, false, at(5), r)
	if !ch.Alert || ch.Public() || c.State != StateOK || c.Fails != 1 {
		t.Fatalf("first failed check: the team at once, the page not: %+v %+v", ch, c)
	}
	ch = Step(&c, ResultDown, false, at(10), r)
	if ch.Alert || ch.Public() {
		t.Fatalf("second failed check (5 min): %+v", ch)
	}
	ch = Step(&c, ResultDown, false, at(15), r)
	if !ch.Public() || !ch.Started || c.State != StateOutage {
		t.Fatalf("third failed check, 10 min: public outage: %+v %+v", ch, c)
	}
	ch = Step(&c, ResultOK, false, at(20), r)
	if ch.Public() || ch.Clear || c.State != StateOutage {
		t.Fatalf("one good check is not enough: %+v %+v", ch, c)
	}
	ch = Step(&c, ResultOK, false, at(25), r)
	if !ch.Public() || !ch.Ended || !ch.Clear || c.State != StateOK {
		t.Fatalf("two good checks: over: %+v %+v", ch, c)
	}
}

// Three failed checks a minute apart are not public before the 10 minutes,
// and a short problem never is; one good check starts the count anew.
func TestStepShortProblems(t *testing.T) {
	r := DefaultRules()
	t0 := time.Now()
	var c Comp
	for i := range 5 {
		if ch := Step(&c, ResultDown, false, t0.Add(time.Duration(i)*time.Minute), r); ch.Public() {
			t.Fatalf("check %d after %d min is public", i+1, i)
		}
	}
	if ch := Step(&c, ResultOK, false, t0.Add(5*time.Minute), r); ch.Public() || c.Fails != 0 || c.FailSince != nil {
		t.Fatalf("a good check ends a run that was not public: %+v %+v", ch, c)
	}
	if !c.Alerted {
		t.Fatal("the team's incident stays until two good checks")
	}
	if ch := Step(&c, ResultOK, false, t0.Add(6*time.Minute), r); !ch.Clear || c.Alerted {
		t.Fatalf("second good check clears the team's incident: %+v", ch)
	}
	// the run starts anew: 10 minutes from the new first failure
	for i, min := range []int{10, 15} {
		if ch := Step(&c, ResultDegraded, false, t0.Add(time.Duration(min)*time.Minute), r); ch.Public() {
			t.Fatalf("new run, check %d is public", i+1)
		}
	}
	if ch := Step(&c, ResultDegraded, false, t0.Add(20*time.Minute), r); !ch.Public() || c.State != StateDegraded {
		t.Fatalf("degraded after 10 min and 3 checks: %+v %+v", ch, c)
	}
	if ch := Step(&c, ResultDown, false, t0.Add(25*time.Minute), r); !ch.Public() || ch.Started || c.State != StateOutage {
		t.Fatalf("degraded to outage is a change, not a new start: %+v %+v", ch, c)
	}
}

// A maintenance window: the checks do not count, the page says maintenance,
// a problem from before is not carried over.
func TestStepMaintenance(t *testing.T) {
	r := DefaultRules()
	t0 := time.Now()
	var c Comp
	Step(&c, ResultDown, false, t0, r)
	ch := Step(&c, ResultDown, true, t0.Add(5*time.Minute), r)
	if c.State != StateMaintenance || c.Fails != 0 || !ch.Clear || ch.Alert {
		t.Fatalf("maintenance: %+v %+v", ch, c)
	}
	for i := 1; i < 10; i++ {
		if ch := Step(&c, ResultDown, true, t0.Add(time.Duration(5+5*i)*time.Minute), r); ch.Alert || c.State != StateMaintenance {
			t.Fatalf("a failed check in maintenance alerts: %+v", ch)
		}
	}
	ch = Step(&c, ResultOK, false, t0.Add(time.Hour), r)
	if c.State != StateOK || !ch.Public() || ch.Ended {
		t.Fatalf("after the window: %+v %+v", ch, c)
	}
}

func TestDaysAndUptime(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	end := func(t time.Time) *time.Time { return &t }
	periods := []Period{
		{State: StateOutage, Start: now.Add(-2 * time.Hour), End: end(now.Add(-time.Hour))}, // 60 min today
		{State: StateDegraded, Start: now.AddDate(0, 0, -1), End: end(now.AddDate(0, 0, -1).Add(30 * time.Minute))},
		{State: StateMaintenance, Start: now.AddDate(0, 0, -2), End: end(now.AddDate(0, 0, -2).Add(2 * time.Hour))},
		{State: StateOutage, Start: now.AddDate(0, 0, -200), End: end(now.AddDate(0, 0, -199))}, // before the window
	}
	days, up := Days(periods, 90, now, time.Time{})
	if len(days) != 90 || days[89].Date != "2026-12-19" || days[89].State != StateOutage || days[89].Outage != 60 {
		t.Fatalf("today: %+v", days[89])
	}
	if days[88].State != StateDegraded || days[88].Degraded != 30 || days[87].State != StateMaintenance || days[87].Maintenance != 120 {
		t.Fatalf("yesterday %+v, the day before %+v", days[88], days[87])
	}
	total := now.Sub(time.Date(2026, 9, 21, 0, 0, 0, 0, time.UTC)).Minutes() - 120
	want := 100 * (1 - 60/total)
	if diff := up - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("uptime %.6f, want %.6f (maintenance left out, degraded up)", up, want)
	}
	// a component added an hour ago that was down half of it
	_, up = Days([]Period{{State: StateOutage, Start: now.Add(-30 * time.Minute)}}, 90, now, now.Add(-time.Hour))
	if up < 49.9 || up > 50.1 {
		t.Fatalf("since: %.2f, want 50", up)
	}
}

func TestOverall(t *testing.T) {
	for _, c := range []struct {
		in   []State
		want State
	}{
		{nil, StateOK},
		{[]State{StateOK, StateMaintenance}, StateMaintenance},
		{[]State{StateMaintenance, StateDegraded}, StateDegraded},
		{[]State{StateDegraded, StateMaintenance, StateOutage}, StateOutage},
	} {
		if got := Overall(c.in); got != c.want {
			t.Errorf("%v: %s, want %s", c.in, got, c.want)
		}
	}
}

func TestFeeds(t *testing.T) {
	at := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	f := Feed{Title: "Example TV status", Link: "https://tv.example.com/status", Self: "https://tv.example.com/api/status/feed.atom", Updated: at,
		Items: []Item{{ID: "incident-3", Title: "Playback <Europe 1>", Text: "Slow & partly down", Link: "https://tv.example.com/status", Published: at, Updated: at}}}
	a, err := f.Atom()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<feed xmlns="http://www.w3.org/2005/Atom">`, `<title>Playback &lt;Europe 1&gt;</title>`, `Slow &amp; partly down`, `rel="self"`, `2026-12-19T09:00:00Z`} {
		if !strings.Contains(string(a), want) {
			t.Errorf("atom lacks %q:\n%s", want, a)
		}
	}
	r, err := f.RSS()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<rss version="2.0">`, `<guid isPermaLink="false">https://tv.example.com/status#incident-3</guid>`, `Sat, 19 Dec 2026 09:00:00 +0000`} {
		if !strings.Contains(string(r), want) {
			t.Errorf("rss lacks %q:\n%s", want, r)
		}
	}
}

// The public components: hidden ones and the other view of the servers
// (one row or one each) are left out, a server is "Playback n" unless the
// operator named it, a running window shows maintenance, an announced one is
// listed and one not announced yet is not.
func TestPage(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	t2 := func(lang, key string, args ...string) string {
		if key == "status.c_server" {
			return "Playback " + args[1]
		}
		return strings.TrimPrefix(key, "status.c_")
	}
	comps := []store.StatusComponent{
		{Key: "panel", State: "ok"}, {Key: "servers", State: "degraded"},
		{Key: "server:3", State: "outage"}, {Key: "server:4", State: "ok", PublicName: "Europe 2"},
		{Key: "epg", State: "ok", Hidden: true},
	}
	later := now.Add(time.Hour)
	soon := now.Add(48 * time.Hour)
	in := PageInput{Components: comps, Now: now, Name: func(c store.StatusComponent) string { return Name(t2, c, "en") },
		Maint: []store.Maintenance{
			{ID: 1, Title: "Running", State: "running", StartsAt: now.Add(-time.Minute), EndsAt: later, Components: []string{"server:4"}},
			{ID: 2, Title: "Announced", State: "scheduled", StartsAt: soon, EndsAt: soon.Add(time.Hour)},
			{ID: 3, Title: "Not yet", State: "scheduled", StartsAt: soon, EndsAt: soon.Add(time.Hour), AnnounceFrom: &later},
		}}
	views, maint := Page(in)
	var names []string
	for _, v := range views {
		names = append(names, v.Name+"="+string(v.State))
	}
	if got := strings.Join(names, ","); got != "panel=ok,Playback 3=outage,Europe 2=maintenance" {
		t.Fatalf("one row per server: %s", got)
	}
	if len(maint) != 2 || maint[0].Title != "Running" || maint[1].Title != "Announced" || len(maint[0].Components) != 1 || maint[0].Components[0] != "Europe 2" {
		t.Fatalf("maintenance %+v", maint)
	}
	in.Group = true
	views, _ = Page(in)
	names = names[:0]
	for _, v := range views {
		names = append(names, v.Name)
	}
	if got := strings.Join(names, ","); got != "panel,servers" {
		t.Fatalf("grouped: %s", got)
	}
}
