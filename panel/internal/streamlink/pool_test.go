package streamlink

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func TestRewriteLogin(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"http://p.example:8080/live/line1/pw1/42.ts", "http://p.example:8080/live/acc%2F2/p@ss/42.ts"},
		{"http://p.example/live/line1/pw1/42.m3u8", "http://p.example/live/acc%2F2/p@ss/42.m3u8"},
		{"http://p.example/line1/pw1/42", "http://p.example/acc%2F2/p@ss/42"},
		{"https://p.example/play/get.php?username=line1&password=pw1&stream=4", "https://p.example/play/get.php?password=p%40ss&stream=4&username=acc%2F2"},
		{"http://p.example/hls/ch1/index.m3u8", ""},   // three segments, not the line's login
		{"http://p.example/live/other/pw9/42.ts", ""}, // another line's login
		{"http://p.example/get.php?username=line1&password=x", ""},
		{"http://p.example/live/42.ts", ""},
		{"rtsp://p.example:554/cam", ""},
	} {
		got, ok := rewriteLogin(c.in, "line1", "pw1", "acc/2", "p@ss")
		if c.want == "" {
			if ok {
				t.Errorf("%s: rewritten to %s, want none", c.in, got)
			}
			continue
		}
		if !ok || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.in, got, ok, c.want)
		}
	}
	for raw, want := range map[string]string{
		"http://p.example/get.php?username=line1&password=pw1&type=m3u_plus": "line1 pw1",
		"http://p.example/playlist/line1/pw1/m3u_plus":                       "line1 pw1",
		"http://p.example/list.m3u":                                          " ",
	} {
		u, p, _ := xtreamLogin(raw)
		if u+" "+p != want {
			t.Errorf("login of %s: %q %q", raw, u, p)
		}
	}
}

// poolEngine is an engine with one provider (1) of two accounts of one
// connection each (its line and account 7), channels c1–c3 on it and one
// server that has reported.
func poolEngine() *Engine {
	now := time.Now()
	e := &Engine{log: slog.New(slog.NewTextHandler(io.Discard, nil)), live: map[uint32]*lbLive{},
		elsewhere: map[int64]int{}, slots: map[slotKey]*poolSlot{}, released: map[slotKey]time.Time{}, slotAcct: map[string]int64{}, poolSince: now.Add(-time.Minute),
		chanInfo: map[string]liveChannel{}, chanSrc: map[string][]uplink.Source{}}
	e.pools = map[int64]*provPool{1: {accounts: []poolAccount{{max: 1}, {id: 7, user: "acc7", pass: "pw7", max: 1}}, lineUser: "line", linePass: "pw"}}
	for _, ch := range []string{"c1", "c2", "c3"} {
		e.chanSrc[ch] = []uplink.Source{{URL: "http://p.example/live/line/pw/" + ch + ".ts", Provider: 1, Pool: true}}
	}
	e.servers = map[uint32]Server{5: {Status: StatusActive}}
	e.live[5] = &lbLive{carry: map[string]bool{"c1": true, "c2": true, "c3": true}, connected: true, repAt: now, rep: uplink.Report{Protocol: poolProtocol}}
	return e
}

func slotReq(ch string) uplink.SlotRequest {
	return uplink.SlotRequest{Holder: ch + "/1", Channel: ch, Provider: 1, URL: "http://p.example/live/line/pw/" + ch + ".ts"}
}

// TestSlotRace: three starts at once for two connections: two get one,
// each on another account, the third is refused; asking again keeps the
// account; a release lets the next one in.
func TestSlotRace(t *testing.T) {
	e := poolEngine()
	var wg sync.WaitGroup
	got := make([]uplink.SlotGrant, 3)
	errs := make([]error, 3)
	for i, ch := range []string{"c1", "c2", "c3"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = e.onSlot(5, slotReq(ch))
		}()
	}
	wg.Wait()
	granted, accts := 0, map[int64]bool{}
	for i := range got {
		switch {
		case errs[i] == nil:
			granted++
			accts[got[i].Account] = true
			if got[i].Account == 7 && !strings.Contains(got[i].URL, "/live/acc7/pw7/") {
				t.Fatalf("account 7's URL: %s", got[i].URL)
			}
			if got[i].Account == 0 && strings.Contains(got[i].URL, "acc7") {
				t.Fatalf("the line's URL: %s", got[i].URL)
			}
		case !errors.Is(errs[i], uplink.ErrSlotFull):
			t.Fatalf("start %d: %v", i, errs[i])
		}
	}
	if granted != 2 || len(accts) != 2 {
		t.Fatalf("granted %d on %v", granted, accts)
	}
	names := []string{"c1", "c2", "c3"}
	refused := -1
	for i := range errs {
		if errs[i] != nil {
			refused = i
		}
	}
	if !e.poolFull(int64(refused+1), time.Now()) {
		t.Fatal("the panel lets a viewer start the refused channel")
	}
	// asking again: the same account
	other := (refused + 1) % 3
	again, err := e.onSlot(5, slotReq(names[other]))
	if err != nil || again.Account != got[other].Account {
		t.Fatalf("asked again: %+v %v, had %+v", again, err, got[other])
	}
	// a release lets the refused one in, on the freed account
	if _, err := e.onSlot(5, uplink.SlotRequest{Holder: names[other] + "/1", Provider: 1, Release: true}); err != nil {
		t.Fatal(err)
	}
	if e.poolFull(int64(refused+1), time.Now()) {
		t.Fatal("the panel refuses a channel with a free account")
	}
	g, err := e.onSlot(5, slotReq(names[refused]))
	if err != nil || g.Account != got[other].Account {
		t.Fatalf("after the release: %+v %v", g, err)
	}
}

// TestSlotReturn: a channel on its backup asks for a second connection to
// try its main source beside it: granted while one is free, refused
// without one, given back on its own; no other second holder is taken.
func TestSlotReturn(t *testing.T) {
	e := poolEngine()
	ret := slotReq("c1")
	ret.Holder += "/return"
	if _, err := e.onSlot(5, slotReq("c1")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.onSlot(5, ret); err != nil {
		t.Fatalf("a free connection: %v", err)
	}
	if len(e.slots) != 2 {
		t.Fatalf("%d connections counted, want 2", len(e.slots))
	}
	e.slotReport(5, uplink.Report{Protocol: poolProtocol, Slots: []uplink.SlotHeld{{Holder: "c1/1", Provider: 1, Account: e.slots[slotKey{5, "c1/1"}].acct},
		{Holder: "c1/1/return", Provider: 1, Account: e.slots[slotKey{5, "c1/1/return"}].acct}}}, time.Now().Add(slotGrace+time.Second))
	if len(e.slots) != 2 {
		t.Fatal("a reported connection was freed")
	}
	rel := ret
	rel.Release = true
	if _, err := e.onSlot(5, rel); err != nil || len(e.slots) != 1 {
		t.Fatalf("released: %v, %d left", err, len(e.slots))
	}
	if _, err := e.onSlot(5, slotReq("c2")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.onSlot(5, ret); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatalf("no free connection: %v", err)
	}
	other := slotReq("c1")
	other.Holder += "/other"
	if _, err := e.onSlot(5, other); err == nil {
		t.Fatal("an unknown holder was granted")
	}
}

// TestSlotReports: a slot the server's report leaves out is free after the
// grace; one Main does not know (Main restarted) counts; a server gone for
// slotGone frees its slots; a server that has not reported since Main
// started holds grants back.
func TestSlotReports(t *testing.T) {
	e := poolEngine()
	now := time.Now()
	if _, err := e.onSlot(5, slotReq("c1")); err != nil {
		t.Fatal(err)
	}
	e.slotReport(5, uplink.Report{Protocol: poolProtocol}, now)
	if len(e.slots) != 1 {
		t.Fatal("a fresh slot freed before its grace")
	}
	e.slotReport(5, uplink.Report{Protocol: poolProtocol}, now.Add(slotGrace+time.Second))
	if len(e.slots) != 0 {
		t.Fatal("a slot the report leaves out is still counted")
	}
	// a report built before a release does not bring the slot back
	if _, err := e.onSlot(5, slotReq("c1")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.onSlot(5, uplink.SlotRequest{Holder: "c1/1", Provider: 1, Release: true}); err != nil {
		t.Fatal(err)
	}
	e.slotReport(5, uplink.Report{Protocol: poolProtocol, Slots: []uplink.SlotHeld{{Holder: "c1/1", Provider: 1}}}, now)
	if len(e.slots) != 0 {
		t.Fatal("a released slot came back from an older report")
	}
	e.slotReport(5, uplink.Report{Protocol: poolProtocol, Slots: []uplink.SlotHeld{{Holder: "c2/1", Provider: 1, Account: 7}}}, now)
	if s := e.slots[slotKey{5, "c2/1"}]; s != nil {
		t.Fatalf("unissued slot counted: %+v", s)
	}
	if g, err := e.onSlot(5, slotReq("c3")); err != nil || g.Account != 0 {
		t.Fatalf("next start: %+v %v", g, err)
	}
	e.live[5].repAt = now.Add(-slotGone - time.Second)
	e.slotTick(now)
	if len(e.slots) != 0 {
		t.Fatalf("slots of a server gone: %d", len(e.slots))
	}
	e.live[6] = &lbLive{connected: true} // connected, no report since Main started
	if _, err := e.onSlot(5, slotReq("c1")); !errors.Is(err, errPoolNotReady) {
		t.Fatalf("a grant before every server reported: %v", err)
	}
}

// TestPoolElsewhere: the connections the provider's own check counts on the
// line beyond the servers' slots are taken off the line (as 1.x did); a
// check from before Main started is not used.
func TestPoolElsewhere(t *testing.T) {
	e := poolEngine()
	if _, err := e.onSlot(5, slotReq("c1")); err != nil {
		t.Fatal(err)
	}
	line := poolAccount{max: 3}
	fresh := &provPool{accounts: []poolAccount{line}, acctOK: true, acctActive: 2, acctAt: time.Now()}
	provMax := map[int64]int{}
	e.pools[1].accounts[0].max = 3
	e.slots[slotKey{5, "c1/1"}].acct = 0
	e.applyPools(map[int64]*provPool{1: fresh}, provMax)
	if e.elsewhere[1] != 1 || provMax[1] != 2 {
		t.Fatalf("elsewhere %d, total %d", e.elsewhere[1], provMax[1])
	}
	old := &provPool{accounts: []poolAccount{line}, acctOK: true, acctActive: 3, acctAt: e.poolSince.Add(-time.Hour)}
	e.applyPools(map[int64]*provPool{1: old}, provMax)
	if _, ok := e.elsewhere[1]; ok || provMax[1] != 3 {
		t.Fatalf("a check from before the start: elsewhere %v, total %d", e.elsewhere, provMax[1])
	}
}

// TestSlotAfterReturn: a channel that came back to its main source holds its
// second holder only; the server's next process asks for the first. It gets
// the connection the channel has, also when every account is full, and a
// late report of the previous process changes nothing.
func TestSlotAfterReturn(t *testing.T) {
	e := poolEngine()
	ret := slotReq("c1")
	ret.Holder += "/return"
	if _, err := e.onSlot(5, slotReq("c1")); err != nil {
		t.Fatal(err)
	}
	was, err := e.onSlot(5, ret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.onSlot(5, uplink.SlotRequest{Holder: "c1/1", Provider: 1, Release: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.onSlot(5, slotReq("c2")); err != nil { // both accounts are in use now
		t.Fatal(err)
	}
	got, err := e.onSlot(5, slotReq("c1"))
	if err != nil || got != was {
		t.Fatalf("the new process: %+v %v, the channel had %+v", got, err, was)
	}
	if len(e.slots) != 2 || e.slots[slotKey{5, "c1/1"}] == nil {
		t.Fatalf("%d connections counted, want 2", len(e.slots))
	}
	now := time.Now()
	e.slotReport(5, uplink.Report{Protocol: poolProtocol, Slots: []uplink.SlotHeld{{Holder: "c1/1/return", Provider: 1, Account: was.Account}}}, now)
	if len(e.live[5].awaitingRelease) != 0 || e.slots[slotKey{5, "c1/1"}] == nil {
		t.Fatalf("a report of the previous process: %+v", e.live[5].awaitingRelease)
	}
	// the channel's second holder is still one of its own
	if _, err := e.onSlot(5, ret); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatalf("a second connection with every account full: %v", err)
	}
}
