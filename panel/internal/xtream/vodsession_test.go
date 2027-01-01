package xtream

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestVersionSwitchSession: a viewer who goes to another language of a film
// keeps one connection; whoever else watches the film on the line – at
// another address, with another player, or reading it right now – keeps
// theirs.
func TestVersionSwitchSession(t *testing.T) {
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{c: c}
	u := &store.User{ID: 7, MaxConnections: 5}
	const de, en, fr, other = 11, 12, 13, 20 // three versions of work 3, and another film
	play := func(ip, agent string, item int64, work string) string {
		t.Helper()
		tag, err := h.lineSession(ctx, u, cache.VODSession{UserID: u.ID, IP: ip, UserAgent: agent, ItemID: item, Work: work})
		if err != nil || tag == "" {
			t.Fatal("session:", tag, err)
		}
		return tag
	}
	conns := func() int {
		t.Helper()
		n, err := c.ActiveConnections(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	alive := func(tag string) bool {
		_, ok, _ := c.VODSessionByTag(ctx, tag)
		return ok
	}
	// the film in German, then in English: the German session is the one the viewer left
	a := play("203.0.113.5", "Player/1", de, "3")
	if again := play("203.0.113.5", "Player/1", de, "3"); again != a {
		t.Fatal("a seek made a new session")
	}
	b := play("203.0.113.5", "Player/1", en, "3")
	if alive(a) || !alive(b) || conns() != 1 {
		t.Fatalf("after the change of language: old alive %v, new alive %v, %d connections", alive(a), alive(b), conns())
	}
	// and back again
	a = play("203.0.113.5", "Player/1", de, "3")
	if alive(b) || conns() != 1 {
		t.Fatalf("after the change back: old alive %v, %d connections", alive(b), conns())
	}
	// another film is another title: both count, as before
	o := play("203.0.113.5", "Player/1", other, "")
	if !alive(a) || conns() != 2 {
		t.Fatalf("another film: %d connections", conns())
	}
	_ = c.EndVODSession(ctx, o)
	// a viewer at another address watches the French version: two viewers
	f := play("198.51.100.9", "Player/1", fr, "3")
	if !alive(a) || !alive(f) || conns() != 2 {
		t.Fatalf("another address: %d connections", conns())
	}
	// another player behind the same address: two viewers
	g := play("203.0.113.5", "Other/2", en, "3")
	if !alive(a) || !alive(g) || conns() != 3 {
		t.Fatalf("another player at the address: %d connections", conns())
	}
	_ = c.EndVODSession(ctx, g)
	_ = c.EndVODSession(ctx, f)
	// the same player twice behind one address, one of them reading the film: two viewers
	a = play("203.0.113.5", "Player/1", de, "3")
	h.readers.add(a)
	b = play("203.0.113.5", "Player/1", en, "3")
	if !alive(a) || !alive(b) || conns() != 2 {
		t.Fatalf("a version somebody reads was ended: %v %v, %d connections", alive(a), alive(b), conns())
	}
	h.readers.add(b)
	// the first one seeks (its request ends, the next one comes): both go on
	if h.readers.done(a) {
		h.relayLeft(a)
	}
	a2 := play("203.0.113.5", "Player/1", de, "3")
	if !alive(a2) || !alive(b) || conns() != 2 {
		t.Fatalf("after a seek of one of two viewers: %v %v, %d connections", alive(a2), alive(b), conns())
	}
	_ = c.EndVODSession(ctx, a2)
	if h.readers.done(b) {
		h.relayLeft(b)
	}
	if !alive(b) {
		t.Fatal("a session ended with its last reader though no other version was started")
	}
	// a player that asks for the new language before it lets go of the old one
	h.readers.add(b)
	n := play("203.0.113.5", "Player/1", fr, "3")
	if !alive(b) || conns() != 2 {
		t.Fatalf("while the old request runs: %d connections", conns())
	}
	if h.readers.done(b) {
		h.relayLeft(b)
	}
	if alive(b) || !alive(n) || conns() != 1 {
		t.Fatalf("after the old request ended: old alive %v, %d connections", alive(b), conns())
	}
	// an episode is the same in another version only with its season and number
	e1 := play("203.0.113.5", "Player/1", 30, "4:1:2")
	e2 := play("203.0.113.5", "Player/1", 31, "4:1:3")
	if !alive(e1) || !alive(e2) {
		t.Fatal("another episode took the place of an episode")
	}
}
