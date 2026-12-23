package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// fakeMain answers slot requests for one provider of n connections.
type fakeMain struct {
	mu       sync.Mutex
	n        int
	held     map[string]bool
	asks     int
	releases []string
}

func (m *fakeMain) ask(_ context.Context, req uplink.SlotRequest) (uplink.SlotGrant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if req.Release {
		delete(m.held, req.Holder)
		m.releases = append(m.releases, req.Holder)
		return uplink.SlotGrant{}, nil
	}
	m.asks++
	if !m.held[req.Holder] && len(m.held) >= m.n {
		return uplink.SlotGrant{}, uplink.ErrSlotFull
	}
	m.held[req.Holder] = true
	return uplink.SlotGrant{Account: 7, URL: strings.Replace(req.URL, "/line/pw/", "/acc7/pw7/", 1)}, nil
}

func (m *fakeMain) holding() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.held)
}

// TestSlots (#119): a channel's sessions share its slot (one request), the
// slot lingers after its last session and goes back at once when the
// channel stops; every Direct Stream viewer holds its own; a refusal is
// "provider full"; an unpooled source needs none.
func TestSlots(t *testing.T) {
	a := New(Config{}, channel.Timing{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(a.Close)
	m := &fakeMain{n: 2, held: map[string]bool{}}
	a.slots.ask, a.slots.linger = m.ask, 200*time.Millisecond
	src := func(n string) source.Spec { return source.Spec{URL: "http://p.example/live/line/pw/" + n + ".ts"} }
	a.ApplyChannels([]channel.Config{
		{ID: "c1", Num: 1, Sources: []source.Spec{src("1")}, Providers: []int64{3}, Pools: []bool{true}},
		{ID: "c2", Num: 2, Sources: []source.Spec{src("2")}, Providers: []int64{3}, Pools: []bool{true}},
		{ID: "c3", Num: 3, Sources: []source.Spec{src("3")}, Providers: []int64{3}},
	})
	ctx := context.Background()

	s1, rel1, err := a.openSlot(ctx, "c1", src("1"), "")
	if err != nil || s1.URL != "http://p.example/live/acc7/pw7/1.ts" {
		t.Fatalf("first session: %+v %v", s1, err)
	}
	_, rel1b, err := a.openSlot(ctx, "c1", src("1"), "")
	if err != nil || m.asks != 1 {
		t.Fatalf("second session: %v, %d requests", err, m.asks)
	}
	if rep := a.slotReport(); len(rep) != 1 || rep[0].Holder != "c1/3" || rep[0].Account != 7 || rep[0].Provider != 3 {
		t.Fatalf("report %+v", rep)
	}
	// a Direct Stream viewer holds its own: the provider is full now
	_, relV, err := a.openSlot(ctx, "c2", src("2"), "sess1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.openSlot(ctx, "c2", src("2"), ""); !errors.Is(err, errSlotFull) || !a.slotRefused("c2") {
		t.Fatalf("over the provider's connections: %v", err)
	}
	relV(true)
	waitUntil(t, "the viewer's slot back", 5*time.Second, func() bool { return m.holding() == 1 })
	// the last session ends: the slot lingers, then goes back
	rel1(false)
	rel1b(false)
	if m.holding() != 1 {
		t.Fatal("the slot went back at once")
	}
	waitUntil(t, "the slot back after its linger", 5*time.Second, func() bool { return m.holding() == 0 && len(a.slotReport()) == 0 })
	// the channel stops: back at once
	_, rel, err := a.openSlot(ctx, "c1", src("1"), "")
	if err != nil {
		t.Fatal(err)
	}
	rel(true)
	waitUntil(t, "the slot back when the channel stops", 5*time.Second, func() bool { return m.holding() == 0 })
	// an unpooled source: no request
	asks := m.asks
	if s, rel, err := a.openSlot(ctx, "c3", src("3"), ""); err != nil || s.URL != src("3").URL || m.asks != asks {
		t.Fatalf("unpooled: %+v %v", s, err)
	} else {
		rel(true)
	}
}

func TestScrubSlot(t *testing.T) {
	granted, sent := "http://p.example/live/acc7/pw7/1.ts", "http://p.example/live/line/pw/1.ts"
	for _, msg := range []string{
		`Get "` + granted + `": connection refused`,
		`Get "http://cdn.example/hls/acc7/pw7/seg-9.ts": EOF`, // a redirect's or a segment's URL
		`Server returned 403 for acc7 (password pw7)`,         // FFmpeg naming the login itself
	} {
		err := scrubSlot(&source.Error{Kind: source.KindTransient, Err: errors.New(msg)}, granted, sent)
		var se *source.Error
		if !errors.As(err, &se) || se.Kind != source.KindTransient || strings.Contains(err.Error(), "pw7") || strings.Contains(err.Error(), "acc7") {
			t.Fatalf("scrubbed %q: %v", msg, err)
		}
	}
	if err := errors.New("x"); scrubSlot(err, sent, sent) != err {
		t.Fatal("the line's own URL changed the error")
	}
	// empty and very short parts are never replaced (they would garble the text)
	for _, c := range [][2]string{
		{"http://p.example/live/ab/x/1.ts", "http://p.example/live/line/pw/1.ts"}, // a 2- and a 1-character login
		{"http://p.example//acc7/1.ts", "http://p.example/line//1.ts"},            // empty segments
		{"http://p.example/get.php?username=&password=", "http://p.example/get.php?username=u&password=p"},
	} {
		got := scrubSlot(errors.New("could not load the playlist: EOF"), c[0], c[1]).Error()
		if got != "could not load the playlist: EOF" {
			t.Fatalf("%s: %q", c[0], got)
		}
	}
	if got := loginParts("http://p.example/live/ab/x/1.ts", "http://p.example/live/line/pw/1.ts"); len(got) != 0 {
		t.Fatalf("short parts: %v", got)
	}
}

// TestSlotsChannelEnded: a stopped channel's slot goes back, also one
// still in use (with its last release), but not a Direct Stream viewer's.
func TestSlotsChannelEnded(t *testing.T) {
	a := New(Config{}, channel.Timing{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(a.Close)
	m := &fakeMain{n: 3, held: map[string]bool{}}
	a.slots.ask, a.slots.linger = m.ask, time.Hour
	src := source.Spec{URL: "http://p.example/live/line/pw/1.ts"}
	a.ApplyChannels([]channel.Config{{ID: "c1", Num: 1, Sources: []source.Spec{src}, Providers: []int64{3}, Pools: []bool{true}}})
	ctx := context.Background()
	_, rel, _ := a.openSlot(ctx, "c1", src, "")
	_, relV, _ := a.openSlot(ctx, "c1", src, "v1")
	a.slotsChannelEnded("c1")
	if m.holding() != 2 {
		t.Fatal("a slot in use went back")
	}
	rel(false)
	waitUntil(t, "the channel's slot back with its last release", 5*time.Second, func() bool { return m.holding() == 1 })
	relV(true)
	waitUntil(t, "the viewer's slot back", 5*time.Second, func() bool { return m.holding() == 0 })
}
