package streamlink

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/cards"
	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

type noTexts struct{}

func (noTexts) T(_, key string, _ ...string) string { return key }

// A card goes to the servers whose viewers it is for, is counted by what they
// answer, each answer once and only from the server it was sent to; on a
// channel a server cannot copy it is asked for a clip, which the line's next
// address names.
func TestCardsOverTheLink(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	for _, q := range []string{`DELETE FROM cards`, `DELETE FROM card_seen`, `DELETE FROM card_counts`, `DELETE FROM settings WHERE key = 'cards'`} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	sfx := words.Digits(8)
	var lines []int64
	for _, n := range []string{"a", "b", "c", "d"} {
		u, err := st.CreateUser(ctx, store.NewUser{Username: "card" + n + sfx, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1}, nil)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, u.ID)
	}
	c, err := st.SaveCard(ctx, &store.Card{Name: "x", Texts: map[string]string{"en": "Maintenance tonight"}, PerDay: 1, Seconds: 10, Position: "top", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteCard(context.Background(), c.ID) })
	svc := cards.New(st, noTexts{}, nil, func() string { return "en" }, nil)
	set := cards.DefaultSettings()
	set.ClipAtStart = true
	if err := svc.SaveSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM settings WHERE key = 'cards'`) })

	now := time.Now()
	watch := func(line int64, ch uint64) uplink.ReportSession {
		return uplink.ReportSession{Line: uint64(line), Channel: ch, Started: now.Add(-time.Hour)}
	}
	e := &Engine{servers: map[uint32]Server{}, live: map[uint32]*lbLive{}, hub: &uplink.Hub{}}
	e.cardsM = cardMain{svc: svc, seq: 100, pending: map[uint64]cardSent{}}
	for id, l := range map[uint32]*lbLive{
		1: {rep: uplink.Report{Cards: &uplink.CardReport{Can: true}, Sessions: []uplink.ReportSession{watch(lines[0], 10), watch(lines[1], 10)}}},
		2: {rep: uplink.Report{Cards: &uplink.CardReport{Can: true}, Sessions: []uplink.ReportSession{watch(lines[2], 11)}}},
		3: {rep: uplink.Report{Sessions: []uplink.ReportSession{watch(lines[3], 10)}}}, // an agent that does not know cards
	} {
		l.connected, l.repAt = true, now
		e.servers[id], e.live[id] = Server{ID: id, Status: StatusActive}, l
	}
	if can, cannot := e.CardServers(); can != 2 || cannot != 1 {
		t.Errorf("servers that can %d, that cannot %d", can, cannot)
	}
	for i, want := range map[int][2]bool{2: {true, true}, 3: {true, false}} {
		if w, can := e.CardWatching(lines[i]); w != want[0] || can != want[1] {
			t.Errorf("line %d watches %v where a card can show %v, want %v", i, w, can, want)
		}
	}
	if w, can := e.CardWatching(1 << 40); w || can {
		t.Error("a line that watches nothing")
	}
	low := e.live[2].rep.Sessions
	e.live[2].rep.Sessions = []uplink.ReportSession{watch(lines[2], 11)}
	e.live[2].rep.Sessions[0].Quality = "480"
	one0 := e.live[1].rep.Sessions
	e.live[1].rep.Sessions = nil
	if got := e.planCards(ctx, svc, now); len(got) != 0 {
		t.Fatalf("a card for a viewer of a lower quality: %+v", got)
	}
	e.live[1].rep.Sessions, e.live[2].rep.Sessions = one0, low
	msgs := e.planCards(ctx, svc, now)
	if len(msgs) != 2 || len(msgs[1].Shows) != 1 || len(msgs[2].Shows) != 1 {
		t.Fatalf("messages %+v", msgs)
	}
	one, two := msgs[1].Shows[0], msgs[2].Shows[0]
	if !slices.Equal(one.Lines, []uint64{uint64(lines[0]), uint64(lines[1])}) || one.Channel != 10 || one.Position != "top" || one.Seconds != 10 ||
		len(msgs[1].Pictures[one.Picture]) == 0 || one.ID == two.ID || msgs[1].Max != 2 {
		t.Fatalf("show %+v", one)
	}
	if again := e.planCards(ctx, svc, now.Add(5*time.Second)); len(again) != 0 {
		t.Fatalf("sent again before the answer: %+v", again)
	}
	seen := func() int64 {
		v, _, err := st.CardCount(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	shown := uplink.CardResult{ID: one.ID, State: uplink.CardShown, Lines: []uint64{uint64(lines[0]), uint64(lines[3])}}
	e.cardAnswer(ctx, 2, shown, now) // of a show another server was asked for
	if n := seen(); n != 0 {
		t.Fatalf("another server's answer counted %d", n)
	}
	e.cardAnswer(ctx, 1, shown, now)
	e.cardAnswer(ctx, 1, shown, now) // reports repeat their answers
	if n := seen(); n != 1 {
		t.Fatalf("%d lines counted, want 1: the other one was not in the show", n)
	}

	// an announcement that is switched off ends where it runs, told once
	c.Enabled = false
	if _, err := st.SaveCard(ctx, c); err != nil {
		t.Fatal(err)
	}
	svc.Changed()
	off := e.planCards(ctx, svc, now.Add(6*time.Second))
	if len(off) != 1 || !slices.Equal(off[2].Stop, []uint64{two.ID}) || len(off[2].Shows) != 0 {
		t.Fatalf("switched off while server 2 shows it: %+v", off)
	}
	e.cardTick(ctx, svc, now.Add(6*time.Second)) // server 2 has no connection: nothing was sent
	if off = e.planCards(ctx, svc, now.Add(7*time.Second)); len(off) != 1 || !slices.Equal(off[2].Stop, []uint64{two.ID}) {
		t.Fatalf("the message did not go out: %+v", off)
	}
	e.cardsStopped(off[2].Stop)
	if again := e.planCards(ctx, svc, now.Add(7*time.Second)); len(again) != 0 {
		t.Fatalf("told twice: %+v", again)
	}
	c.Enabled = true
	if _, err := st.SaveCard(ctx, c); err != nil {
		t.Fatal(err)
	}
	svc.Changed()

	// server 2 cannot copy its channel
	if got := e.cardBefore(ctx, 2, lines[2], "192.0.2.1", 11); got != "" {
		t.Errorf("a clip nobody made: %q", got)
	}
	e.cardAnswer(ctx, 2, uplink.CardResult{ID: two.ID, State: uplink.CardUnfit, Reason: card.UnfitWeak}, now)
	e.live[1].rep.Sessions = nil
	msgs = e.planCards(ctx, svc, now.Add(10*time.Second))
	if len(msgs) != 1 || len(msgs[2].Shows) != 0 || len(msgs[2].Clips) != 1 || msgs[2].Clips[0].Channel != 11 || len(msgs[2].Pictures[msgs[2].Clips[0].Picture]) == 0 {
		t.Fatalf("the clip: %+v", msgs)
	}
	e.live[2].rep.Cards.Clips = msgs[2].Clips
	if again := e.planCards(ctx, svc, now.Add(15*time.Second)); len(again) != 0 {
		t.Errorf("asked for a clip the server has: %+v", again)
	}
	got := e.cardBefore(ctx, 2, lines[2], "192.0.2.1", 11)
	if name, ok := strings.CutPrefix(got, "&card="); !ok || name != msgs[2].Clips[0].Picture {
		t.Errorf("the address gets %q", got)
	}
	if got := e.cardBefore(ctx, 1, lines[1], "192.0.2.1", 11); got != "" {
		t.Errorf("a server without the clip: %q", got)
	}
}
