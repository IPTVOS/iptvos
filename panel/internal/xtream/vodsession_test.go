package xtream

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// sessionRig: a line's film sessions without a database. work is what
// vodSession gives a line that lists every work once ("" for any other line).
type sessionRig struct {
	t   *testing.T
	ctx context.Context
	c   *cache.Cache
	h   *Handler
	u   *store.User

	redis *miniredis.Miniredis
}

func newSessionRig(t *testing.T, connections int) *sessionRig {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	c, err := cache.New(ctx, cache.Options{Addr: mr.Addr(), UserTTL: time.Minute, ConnWindow: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	grace := versionLeaveGrace
	versionLeaveGrace = 60 * time.Millisecond
	t.Cleanup(func() { versionLeaveGrace = grace })
	return &sessionRig{t: t, ctx: ctx, c: c, h: &Handler{c: c, auth: &auth.Service{}}, u: &store.User{ID: 7, MaxConnections: connections}, redis: mr}
}

func (r *sessionRig) try(ip, agent string, item int64, work string) (string, error) {
	return r.h.lineSession(r.ctx, r.u, cache.VODSession{UserID: r.u.ID, IP: ip, UserAgent: agent, ItemID: item, Work: work})
}

func (r *sessionRig) play(ip, agent string, item int64, work string) string {
	r.t.Helper()
	tag, err := r.try(ip, agent, item, work)
	if err != nil || tag == "" {
		r.t.Fatal("session:", tag, err)
	}
	return tag
}

func (r *sessionRig) conns() int {
	r.t.Helper()
	n, err := r.c.ActiveConnections(r.ctx, r.u.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return n
}

func (r *sessionRig) alive(tag string) bool {
	_, ok, _ := r.c.VODSessionByTag(r.ctx, tag)
	return ok
}

// request is one request of a player for its session; the returned func ends it.
func (r *sessionRig) request(tag string) func() {
	r.h.readers.add(tag)
	return func() {
		if r.h.readers.done(tag) {
			r.h.relayLeft(tag)
		}
	}
}

// settle waits until a session that was left would have been ended.
func (r *sessionRig) settle() { time.Sleep(4 * versionLeaveGrace) }

const (
	home, away = "203.0.113.5", "198.51.100.9"
	app        = "Player/1"
)

// TestVersionSwitchSession: a viewer who goes to another language of a film
// ends up with one connection; whoever else watches the film on the line – at
// another address, with another player – keeps theirs.
func TestVersionSwitchSession(t *testing.T) {
	r := newSessionRig(t, 5)
	const de, en, fr, other = 11, 12, 13, 20 // three versions of work 3, and another film
	// the film in German, then in English: the player lets go of the German one first
	a := r.play(home, app, de, "3")
	end := r.request(a)
	if again := r.play(home, app, de, "3"); again != a {
		t.Fatal("a seek made a new session")
	}
	end()
	b := r.play(home, app, en, "3")
	endB := r.request(b)
	if !r.alive(a) {
		t.Fatal("the version left was ended at once: a viewer between two requests would lose the place")
	}
	r.settle()
	if r.alive(a) || !r.alive(b) || r.conns() != 1 {
		t.Fatalf("after the change of language: old alive %v, new alive %v, %d connections", r.alive(a), r.alive(b), r.conns())
	}
	// a player that asks for the new language before it lets go of the old one
	n := r.play(home, app, fr, "3")
	endN := r.request(n)
	r.settle()
	if !r.alive(b) || r.conns() != 2 {
		t.Fatalf("while the old request runs: old alive %v, %d connections", r.alive(b), r.conns())
	}
	endB()
	r.settle()
	if r.alive(b) || !r.alive(n) || r.conns() != 1 {
		t.Fatalf("after the old request ended: old alive %v, %d connections", r.alive(b), r.conns())
	}
	// another film is another title: both count, as before
	endN()
	o := r.play(home, app, other, "")
	r.settle()
	if !r.alive(n) || r.conns() != 2 {
		t.Fatalf("another film: %d connections", r.conns())
	}
	_ = r.c.EndVODSession(r.ctx, o)
	// a viewer at another address watches the German version: two viewers
	f := r.play(away, app, de, "3")
	r.settle()
	if !r.alive(n) || !r.alive(f) || r.conns() != 2 {
		t.Fatalf("another address: %d connections", r.conns())
	}
	// another player behind the same address: two viewers
	g := r.play(home, "Other/2", en, "3")
	r.settle()
	if !r.alive(n) || !r.alive(g) || r.conns() != 3 {
		t.Fatalf("another player at the address: %d connections", r.conns())
	}
	// an episode is the same in another version only with its season and number
	e1 := r.play(home, app, 30, "4:1:2")
	e2 := r.play(home, app, 31, "4:1:3")
	r.settle()
	if !r.alive(e1) || !r.alive(e2) {
		t.Fatal("another episode took the place of an episode")
	}
	// the new session was refused (the line is full elsewhere): the old one is not given up for it
	full := newSessionRig(t, 1)
	x := full.play(away, app, de, "3")
	if tag, err := full.try(home, app, en, "3"); !errors.Is(err, auth.ErrMaxConnections) {
		t.Fatal("a second address got onto a line with one connection:", tag, err)
	}
	full.settle()
	if !full.alive(x) || full.conns() != 1 {
		t.Fatal("a session was ended for one that was refused")
	}
}

// TestVersionSwitchFullLine: on a line with one connection the other language
// takes the place of the session before it at once, as any other title from
// the same address does.
func TestVersionSwitchFullLine(t *testing.T) {
	for _, work := range []string{"3", ""} {
		r := newSessionRig(t, 1)
		a := r.play(home, app, 11, work)
		b := r.play(home, app, 12, work)
		if r.alive(a) || !r.alive(b) || r.conns() != 1 {
			t.Fatalf("work %q: old alive %v, new alive %v, %d connections", work, r.alive(a), r.alive(b), r.conns())
		}
	}
}

// TestTwoViewersOneAddress: two screens of one household with the same app
// watch one film in two languages. Neither a seek nor a player that reads in
// ranges may cost one of them the session, and a third device does not get
// in. The same holds for a line that lists every language (work "").
func TestTwoViewersOneAddress(t *testing.T) {
	for _, work := range []string{"3", ""} {
		r := newSessionRig(t, 2)
		a := r.play(home, app, 11, work)
		endA := r.request(a)
		b := r.play(home, app, 12, work)
		endB := r.request(b)
		// the German one seeks: its request ends …
		endA()
		if !r.alive(a) || r.conns() != 2 {
			t.Fatalf("work %q: between two requests of a seek: alive %v, %d connections", work, r.alive(a), r.conns())
		}
		// … a third device elsewhere tries in that moment …
		if tag, err := r.try(away, app, 50, ""); !errors.Is(err, auth.ErrMaxConnections) {
			t.Fatalf("work %q: a third device got in: %q %v", work, tag, err)
		}
		// … and the next request of the seek comes
		if a2 := r.play(home, app, 11, work); a2 != a {
			t.Fatalf("work %q: the seek made a new session", work)
		}
		endA = r.request(a)
		r.settle()
		if !r.alive(a) || !r.alive(b) || r.conns() != 2 {
			t.Fatalf("work %q: after the seek: %v %v, %d connections", work, r.alive(a), r.alive(b), r.conns())
		}
		// the other way round: the English one is between two requests
		endB()
		endB = r.request(b)
		r.settle()
		if !r.alive(a) || !r.alive(b) {
			t.Fatalf("work %q: the later viewer lost the session: %v %v", work, r.alive(a), r.alive(b))
		}
		// players that read in ranges: one short request after the other, on both screens
		for i := 0; i < 6; i++ {
			endA()
			endB()
			time.Sleep(versionLeaveGrace / 3)
			r.play(home, app, 11, work)
			endA = r.request(a)
			r.play(home, app, 12, work)
			endB = r.request(b)
		}
		r.settle()
		if !r.alive(a) || !r.alive(b) || r.conns() != 2 {
			t.Fatalf("work %q: range requests: %v %v, %d connections", work, r.alive(a), r.alive(b), r.conns())
		}
		if tag, err := r.try(away, app, 50, ""); !errors.Is(err, auth.ErrMaxConnections) {
			t.Fatalf("work %q: a third device got in: %q %v", work, tag, err)
		}
	}
}

// placeEngine: the stream engine of a line with a rule. All its connections
// are in use on the stream servers, and the rule lets the next viewer in.
type placeEngine struct {
	fullEngine
	asked, placed int
}

func (e *placeEngine) LineConnectionsElsewhere(int64, string) int { return 1 }
func (e *placeEngine) PanelPlace(_ context.Context, _ int64, maxConn int, _ string) int {
	e.asked++
	return maxConn
}
func (e *placeEngine) PanelPlaced(int64, string)        { e.placed++ }
func (e *placeEngine) LimitReason(int64, string) string { return "" }
func (e *placeEngine) SeenAt(int64, string)             {}

// A viewer who comes back to a film he paused, while another one took the
// line's only connection, gets it by the line's rule like a viewer who
// starts a film: the film's session is kept longer than it counts.
func TestPausedFilmComesBackByTheRule(t *testing.T) {
	r, e := newSessionRig(t, 1), &placeEngine{}
	r.h.SetStreamEngine(e)
	film := r.play("192.0.2.1", "tv", 5, "")
	if err := r.c.EndConnection(r.ctx, r.u.ID, cache.VODMemberPrefix+film+"|192.0.2.1"); err != nil { // not the same as a pause …
		t.Fatal(err)
	}
	if r.alive(film) || r.conns() != 0 {
		t.Fatal("the connection that was ended goes on")
	}
	film = r.play("192.0.2.1", "tv", 5, "")
	r.redis.FastForward(time.Minute) // … in which it stops counting, and is kept
	if r.conns() != 0 || !r.alive(film) {
		t.Fatal("after a pause", r.conns(), r.alive(film))
	}
	if again := r.play("192.0.2.1", "tv", 5, ""); again != film || r.conns() != 1 {
		t.Fatal("the viewer who comes back has no connection", r.conns())
	}
	if e.asked != 3 || e.placed != 3 {
		t.Fatal("the line's rule was not asked", e.asked, e.placed)
	}
}
