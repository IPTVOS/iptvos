package streamlink

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

const filmURL = "http://p.example/movie/line/pw/7.mkv"

// Channels and titles share a provider's connections: poolEngine's provider
// has two, its line's and account 7's.
func TestTitlesTakeProviderConnections(t *testing.T) {
	e := poolEngine()
	now := time.Now()
	num := uint64(100_000_007)
	take := func(lb uint32, session string, line uint64, num uint64) (string, error) {
		_, u, _, err := e.tryTitle(slotKey{lb, titleHolder(1, session)}, 1, titleUse{line: line, ip: "192.0.2.1", num: num}, filmURL, now)
		return u, err
	}
	if _, err := e.onSlot(5, slotReq("c1")); err != nil { // a channel has the line
		t.Fatal(err)
	}
	u, err := take(5, "a", 1, num)
	if err != nil || !strings.Contains(u, "/movie/acc7/pw7/7.mkv") {
		t.Fatalf("%q %v", u, err)
	}
	if again, err := take(5, "a", 1, num); err != nil || again != u || e.ProviderTitles(1) != 1 {
		t.Fatalf("asked again: %q %v", again, err)
	}
	if _, err := take(5, "b", 2, num); !errors.Is(err, uplink.ErrSlotFull) || !e.titlesFull(1, 2, "192.0.2.1", now) {
		t.Fatalf("a third connection: %v", err)
	}
	if _, err := e.onSlot(5, slotReq("c2")); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatalf("a channel over the limit: %v", err)
	}
	// the player opens the title again to seek: the new session takes the place
	if e.titlesFull(1, 1, "192.0.2.1", now) {
		t.Fatal("the viewer's own seek is refused")
	}
	if got, err := take(5, "a2", 1, num); err != nil || got != u || e.ProviderTitles(1) != 1 {
		t.Fatalf("a seek: %q %v", got, err)
	}
	// the server's report keeps it; one that leaves it out frees it
	held := uplink.Report{Protocol: 26, Slots: []uplink.SlotHeld{{Holder: "c1/1", Provider: 1}, {Holder: titleHolder(1, "a2"), Provider: 1, Account: 7}}}
	later := now.Add(slotGrace + time.Second)
	e.slotReport(5, held, later)
	if e.ProviderTitles(1) != 1 {
		t.Fatal("a title the server reads lost its place")
	}
	// over a restart of the panel
	e.o.DataDir = t.TempDir()
	e.o.Box, _ = secure.NewBox("local fixture for checkpoints")
	e.servers[5] = Server{Status: StatusActive, CertFP: "x"}
	e.saveGrants()
	next := poolEngine()
	next.o, next.servers = e.o, e.servers
	next.restoreGrants()
	next.slotReport(5, held, later)
	if next.ProviderTitles(1) != 1 || next.titlesFull(1, 1, "192.0.2.1", now) || !next.titlesFull(1, 2, "192.0.2.1", now) {
		t.Fatal("after a restart")
	}
	held.Slots = held.Slots[:1]
	e.slotReport(5, held, later)
	if e.ProviderTitles(1) != 0 {
		t.Fatal("a title that ended keeps its place")
	}
}

// The panel's own titles: one connection per viewer, kept for a moment
// between two requests, given up for the viewer's next film.
func TestPanelTitles(t *testing.T) {
	e := poolEngine()
	ctx := context.Background()
	open := func(line int64, session string, num uint64) (string, func(), error) {
		src := vodremote.Source{URL: filmURL}
		release, err := e.PanelTitle(ctx, line, "192.0.2.1", session, num, 1, &src)
		return src.URL, release, err
	}
	u1, end1, err := open(1, "a", 7)
	if err != nil || u1 != filmURL {
		t.Fatalf("%q %v", u1, err)
	}
	_, end1b, _ := open(1, "a", 7) // a second request of the same viewer
	u2, end2, err := open(2, "b", 8)
	if err != nil || !strings.Contains(u2, "acc7") || e.ProviderTitles(1) != 2 {
		t.Fatalf("%q %v", u2, err)
	}
	if _, _, err := open(3, "c", 9); !errors.Is(err, ErrProviderFull) {
		t.Fatalf("over the limit: %v", err)
	}
	end1()
	e.slotTick(time.Now().Add(time.Hour))
	if e.ProviderTitles(1) != 2 {
		t.Fatal("a title still read lost its place")
	}
	end1b()
	end2()
	if _, end, err := open(1, "d", 10); err != nil || e.ProviderTitles(1) != 2 {
		t.Fatalf("the viewer's next film: %v", err)
	} else {
		end()
	}
	e.slotTick(time.Now().Add(titleLinger + time.Second))
	if e.ProviderTitles(1) != 0 {
		t.Fatal("ended titles keep their places")
	}
	// a provider without a limit
	src := vodremote.Source{URL: filmURL}
	if _, err := e.PanelTitle(ctx, 1, "192.0.2.1", "x", 1, 2, &src); err != nil || src.URL != filmURL || len(e.slots) != 0 {
		t.Fatal("a provider without a limit takes a slot")
	}
}
