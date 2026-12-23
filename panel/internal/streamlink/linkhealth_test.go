package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestLinkFlaps (#188): drops of a control stream in the last hour; three
// make a warning the health watcher alarms; older ones fall out.
func TestLinkFlaps(t *testing.T) {
	now := time.Now()
	l := &lbLive{connected: true, upSince: now.Add(-time.Minute), repAt: now.Add(-2 * time.Second),
		rep: uplink.Report{Relays: []uplink.RelayHop{{RTTMillis: 4}, {RTTMillis: 11}}}}
	l.noteDrop(now.Add(-2 * time.Hour)) // out of the window
	l.noteDrop(now.Add(-30 * time.Minute))
	l.noteDrop(now.Add(-10 * time.Minute))
	if is := flapIssueOf(l, now); is != nil {
		t.Fatalf("two drops: %+v", is)
	}
	h := linkHealth(l, now)
	if h.Flaps != 2 || h.UpSince == nil || h.LastContact == nil || h.LastDrop == nil || h.RelayRTTMs == nil || *h.RelayRTTMs != 11 {
		t.Fatalf("health %+v", h)
	}
	l.noteDrop(now.Add(-time.Minute))
	is := flapIssueOf(l, now)
	if is == nil || is.Kind != IssueLinkFlaps || is.Level != "warning" || !is.Alarm || is.Args["value"] != "3" {
		t.Fatalf("three drops: %+v", is)
	}
	if is := flapIssueOf(l, now.Add(31*time.Minute)); is != nil {
		t.Fatalf("an hour later: %+v", is)
	}
	if h := linkHealth(nil, now); h.Flaps != 0 {
		t.Fatalf("no live state: %+v", h)
	}
}

// TestCarried (#188): the channels a server carries in the plans in force
// and its role in each: source, relay of whom, reading the provider after
// it was cut off.
func TestCarried(t *testing.T) {
	e := &Engine{servers: map[uint32]Server{1: {ID: 1, Name: "lb-a"}, 2: {ID: 2, Name: "lb-b"}},
		chanInfo: map[string]liveChannel{"c10": {Name: "Bravo"}, "c11": {Name: "Alpha"}, "c12": {Name: "Charlie"}},
		planView: map[string]*seed.Plan{
			"c10": {Seed: "1", Parent: map[string]string{"1": "", "2": "1"}, Timeshift: "2"},
			"c11": {Seed: "2", Parent: map[string]string{"2": ""}},
			"c12": {Seed: "1", Parent: map[string]string{"1": ""}, Detached: []string{"2"}},
		},
		fellBack: map[string][]uint32{"c12": {2}}}
	got := e.carried(2)
	if len(got) != 3 {
		t.Fatalf("carried %+v", got)
	}
	if c := got[0]; c.Name != "Alpha" || c.Role != CarrySource {
		t.Fatalf("alpha %+v", c)
	}
	if c := got[1]; c.Name != "Bravo" || c.Role != CarryRelay || c.Parent != 1 || c.ParentName != "lb-a" || !c.Timeshift {
		t.Fatalf("bravo %+v", c)
	}
	if c := got[2]; c.Name != "Charlie" || c.Role != CarryFallback {
		t.Fatalf("charlie %+v", c)
	}
	if got := e.carried(1); len(got) != 2 || got[0].Role != CarrySource || got[1].Role != CarrySource {
		t.Fatalf("lb-a %+v", got)
	}
}
