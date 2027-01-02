package events

import (
	"testing"
	"time"
)

// A network that does not arrive at a server: one message per finding, and
// its end as the facts show it. It is on until somebody switches it off: the
// message it replaces was sent without a threshold.
func TestReachRule(t *testing.T) {
	r := DefaultRules()
	x := ReachFinding{Whose: "4/64500/ES", Server: "edge", Network: "Example Net (ES)", Gone: true, Since: t0.Add(-5 * time.Minute), Lines: 41}
	const key = "/rule:reach:4/64500/ES"
	f := Facts{Now: t0, ReachRead: true, Reach: []ReachFinding{x}}
	expect(t, "nothing changed", walk(&Watcher{}, r, &f, time.Hour), "notify.rule_reach"+key+" ")
	stored := ParseRules(`{"channel_down":{"on":true,"value":3}}`) // saved before there was this threshold
	if !stored.Reach.On || !stored.ChannelDown.On {
		t.Fatalf("stored rules without it: %+v", stored)
	}
	r = ParseRules(`{"reach":{"on":false}}`)
	f.Now = t0
	expect(t, "off", walk(&Watcher{}, r, &f, time.Hour), "")

	r.Reach.On, r.Reach.Only = true, []int{7}
	if r.Check() != nil {
		t.Fatal(r.Check())
	}
	w := &Watcher{}
	f.Now = t0
	got := w.Step(r, f, nil)
	expect(t, "found", got, "notify.rule_reach"+key+" ")
	if a := got[0].Args; a["since"] != t0.Add(-5*time.Minute).Format("15:04") || a["lines"] != "41" || a["network"] != "Example Net (ES)" || a["server"] != "edge" ||
		len(got[0].Only) != 1 || got[0].Link != "/reach" {
		t.Fatalf("%+v", got[0])
	}
	// the numbers go on, and it changes between gone and worse: no news
	f.Reach[0].Lines, f.Reach[0].Gone = 60, false
	expect(t, "while it lasts", walk(w, r, &f, 3*time.Hour), "")
	f.Reach, f.ReachEnds = nil, map[string]string{"4/64500/ES": "recovered"}
	expect(t, "over", walk(w, r, &f, time.Hour), "notify.rule_reach_ok"+key+" ")

	worse := x
	worse.Gone, worse.Since = false, f.Now.Add(-26*time.Hour)
	f.Reach = []ReachFinding{worse}
	f.Now = f.Now.Add(2 * time.Hour)
	got = w.Step(r, f, nil)
	expect(t, "worse", got, "notify.rule_reach_worse"+key+" ")
	if s := got[0].Args["since"]; s != worse.Since.In(f.Now.Location()).Format("2006-01-02 15:04") {
		t.Fatalf("of another day: %q", s)
	}
	f.Reach, f.ReachEnds = nil, map[string]string{"4/64500/ES": "quiet"}
	expect(t, "nobody came any more", walk(w, r, &f, time.Minute), "notify.rule_reach_quiet"+key+" ")
	// switched off on the page, or the server removed: closed without a word
	f.Reach = []ReachFinding{x}
	f.Now = f.Now.Add(2 * time.Hour)
	w.Step(r, f, nil)
	f.Reach, f.ReachEnds = nil, map[string]string{"4/64500/ES": "off"}
	expect(t, "watch off", walk(w, r, &f, time.Minute), "notify.rule_reach_ok"+key+"(silent) ")
	// after a start, until the findings are read: nothing is known
	f.Reach, f.ReachEnds = []ReachFinding{x}, nil
	f.Now = f.Now.Add(2 * time.Hour)
	w.Step(r, f, nil)
	f.Reach, f.ReachRead = nil, false
	expect(t, "not read yet", walk(w, r, &f, 30*time.Minute), "")
}
