package cards

import (
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A reseller's customers are never sent to the operator's renewal address,
// whether the reseller wrote a text, an address or nothing, unless the
// operator says so.
func TestResellerAddress(t *testing.T) {
	e := newEnv(t)
	texts := map[string]string{"en": "Renew with Ray: {days}"}
	for _, tc := range []struct {
		name    string
		own     *store.CardOwnReminder
		address string // off
		on      string // with URLForResellers
	}{
		{"nothing", nil, "", "operator.example/renew"},
		{"text", &store.CardOwnReminder{Texts: texts}, "", "operator.example/renew"},
		{"address", &store.CardOwnReminder{URL: "ray.example"}, "ray.example", "ray.example"},
		{"both", &store.CardOwnReminder{Texts: texts, URL: "ray.example"}, "ray.example", "ray.example"},
	} {
		for _, forAll := range []bool{false, true} {
			name := "ra" + tc.name[:2]
			if forAll {
				name += "x"
			}
			res := e.reseller(name)
			e.allowed[res] = true
			if tc.own != nil {
				if err := e.st.SetCardOwnReminder(e.ctx, res, *tc.own); err != nil {
					t.Fatal(err)
				}
			}
			l := e.line(name, 60*time.Hour, func(u *store.NewUser) { u.OwnerID = &res })
			e.settings(func(s *Settings) {
				s.Reminder.Enabled, s.Reminder.URL, s.Reminder.URLForResellers = true, "operator.example/renew", forAll
			})
			want := tc.address
			if forAll {
				want = tc.on
			}
			c := e.svc.ForPlayer(e.ctx, l, Where{Channel: 1}, time.Now())
			if c == nil || c.Address != want {
				t.Errorf("%s, the operator's for all %v: %+v, want the address %q", tc.name, forAll, c, want)
			}
		}
	}
	own := e.line("raop", 60*time.Hour, nil)
	if c := e.svc.ForPlayer(e.ctx, own, Where{Channel: 1}, time.Now()); c == nil || c.Address != "operator.example/renew" {
		t.Errorf("the operator's own line: %+v", c)
	}
}

// The ten minutes between two cards and the day's count hold when the panel
// starts again, also over midnight.
func TestRestart(t *testing.T) {
	e := newEnv(t)
	l := e.line("rs", 0, nil)
	e.card(store.Card{Name: "a", Texts: map[string]string{"en": "one"}, PerDay: 3})
	e.card(store.Card{Name: "b", Texts: map[string]string{"en": "two"}, PerDay: 3})
	y, m, d := time.Now().Date()
	for _, at := range []time.Time{time.Date(y, m, d, 12, 0, 0, 0, time.Local), time.Date(y, m, d+1, 23, 59, 30, 0, time.Local)} {
		got := 0
		for i := range 5 {
			svc := New(e.st, words5{}, nil, func() string { return "en" }, nil) // the panel starts again
			if svc.ForPlayer(e.ctx, l, Where{Channel: 1}, at.Add(time.Duration(i)*20*time.Second)) != nil {
				got++
			}
		}
		if got != 1 {
			t.Errorf("from %v on: %d cards within 80 s, want 1", at.Format(time.TimeOnly), got)
		}
	}
}

// A server too slow for a channel is left alone for a quarter of an hour,
// also when some viewers saw the card before it ended; so is a channel whose
// card nobody was there for twice.
func TestSlowServer(t *testing.T) {
	e := newEnv(t)
	l := e.line("sl", 0, nil)
	e.card(store.Card{Name: "a", Texts: map[string]string{"en": "x"}, PerDay: 24})
	for _, tc := range []struct {
		name, state, reason string
		lines               []int64
		asked               int           // times, before it is left alone
		least, most         time.Duration // of the pause
	}{
		{"slow", Failed, card.Slow, nil, 1, 14 * time.Minute, 16 * time.Minute},
		{"slow after a while", Shown, card.Slow, []int64{-1}, 1, 14 * time.Minute, 16 * time.Minute},
		{"broken", Failed, "ffmpeg", nil, 1, 4 * time.Minute, 6 * time.Minute},
		{"nobody", Nobody, "", nil, 2, 14 * time.Minute, 20 * time.Minute},
	} {
		svc := New(e.st, words5{}, nil, func() string { return "en" }, nil)
		now := time.Now()
		asked, last, pause := 0, now, time.Duration(0)
		for at := now; at.Sub(now) < 40*time.Minute && pause < 4*time.Minute; at = at.Add(5 * time.Second) {
			shows := plan(e.ctx, svc, at, watching(1, 5, now.Add(-time.Hour), l), map[uint32]int{1: 2})
			for _, s := range shows {
				if asked > 0 {
					pause = at.Sub(last)
				}
				if pause < 4*time.Minute {
					asked++
				}
				last = at
				svc.Result(e.ctx, s, tc.state, tc.reason, false, tc.lines, at)
			}
		}
		if asked != tc.asked || pause < tc.least || pause > tc.most {
			t.Errorf("%s: asked %d times and then again after %v", tc.name, asked, pause)
		}
	}
}

// "Show on a line now" is answered: why it cannot be, or that it was. It is not
// asked for again and again where it can never be.
func TestLook(t *testing.T) {
	e := newEnv(t)
	l := e.line("lk", 0, nil)
	id := e.card(store.Card{Name: "a", Texts: map[string]string{"en": "x"}})
	now := time.Now()
	run := func(answer func(Show, time.Time)) (asked, clips int) {
		for at := now; at.Sub(now) < 90*time.Second; at = at.Add(5 * time.Second) {
			shows, cl := e.svc.Plan(e.ctx, at, watching(1, 5, now.Add(-time.Second), l), map[uint32]int{1: 2})
			clips += len(cl)
			for _, s := range shows {
				asked++
				if _, st, _ := e.svc.Look(l, at); st != LookSent {
					t.Errorf("sent, and the state is %q", st)
				}
				answer(s, at)
			}
		}
		return asked, clips
	}
	if _, st, _ := e.svc.Look(l, now); st != LookNone {
		t.Errorf("before: %q", st)
	}
	for _, reason := range []string{card.UnfitRadio, "direct", card.UnfitCodec, card.UnfitKeys} {
		e.svc.Force(l, id, now)
		if c, st, _ := e.svc.Look(l, now); st != LookWaiting || c != id {
			t.Errorf("asked: %q of %d", st, c)
		}
		clip := reason == card.UnfitCodec
		asked, _ := run(func(s Show, at time.Time) { e.svc.Result(e.ctx, s, Unfit, reason, clip, nil, at) })
		if _, st, why := e.svc.Look(l, now.Add(90*time.Second)); asked != 1 || st != LookRefused || why != reason {
			t.Errorf("%s: asked %d times, then %q (%q)", reason, asked, st, why)
		}
	}
	e.settings(func(s *Settings) { s.ClipAtStart = true })
	e.svc.Force(l, id, now)
	if asked, clips := run(func(s Show, at time.Time) { e.svc.Result(e.ctx, s, Unfit, card.UnfitCodec, true, nil, at) }); asked > 1 || clips == 0 {
		t.Errorf("with a clip before the channel: asked %d times, %d clips", asked, clips)
	}
	if _, st, _ := e.svc.Look(l, now.Add(90*time.Second)); st != LookClip {
		t.Errorf("with a clip: %q", st)
	}
	e.svc.Force(l, id, now)
	e.svc.mu.Lock()
	e.svc.unfit = map[place]time.Time{}
	e.svc.mu.Unlock()
	run(func(s Show, at time.Time) { e.svc.Result(e.ctx, s, Shown, "", false, s.Lines, at) })
	if _, st, _ := e.svc.Look(l, now.Add(90*time.Second)); st != LookShown {
		t.Errorf("shown: %q", st)
	}
	e.svc.Force(l, id, now) // nobody watches
	if _, st, why := e.svc.Look(l, now.Add(forcedFor+time.Second)); st != LookRefused || why != "time" {
		t.Errorf("too long: %q (%q)", st, why)
	}
	if v, s := e.counts(id); v != 0 || s != 0 {
		t.Errorf("looks were counted: %d, %d", v, s)
	}
}

// A channel start never waits for pictures that are drawn for others.
func TestStartWhileDrawing(t *testing.T) {
	e := newEnv(t)
	e.settings(func(s *Settings) { s.Reminder.Enabled, s.ClipAtStart = true, true })
	now := time.Now()
	var vs []Viewer
	free := map[uint32]int{}
	for i := range 20 {
		name := "dr" + string(rune('a'+i))
		id := e.reseller(name)
		e.allowed[id] = true
		if err := e.st.SetCardOwnReminder(e.ctx, id, store.CardOwnReminder{Texts: map[string]string{"en": strings.Repeat("Renew ", 20) + string(rune('a'+i))}}); err != nil {
			t.Fatal(err)
		}
		l := e.line(name, 60*time.Hour, func(u *store.NewUser) { u.OwnerID = &id })
		srv := uint32(1 + i/2)
		free[srv] = 2
		vs = append(vs, watching(srv, int64(i+1), now.Add(-time.Hour), l)...)
	}
	e.svc.Changed()
	e.svc.Active(e.ctx, now)
	started := e.line("drz", 0, nil)
	e.svc.ClipFor(e.ctx, started, Where{Server: 1, Channel: 99}, func(string) bool { return false }, now) // known now: no query below
	done := make(chan int)
	t0 := time.Now()
	go func() { s, _ := e.svc.Plan(e.ctx, now, vs, free); done <- len(s) }()
	var worst time.Duration
	for {
		select {
		case n := <-done:
			if n != 20 {
				t.Errorf("%d shows", n)
			}
			t.Logf("20 pictures took %v; a channel start waited %v at most", time.Since(t0).Round(time.Millisecond), worst)
			if worst > 50*time.Millisecond {
				t.Errorf("a channel start waited %v", worst)
			}
			return
		default:
		}
		t1 := time.Now()
		e.svc.ClipFor(e.ctx, started, Where{Server: 1, Channel: 99}, func(string) bool { return false }, now)
		worst = max(worst, time.Since(t1))
		time.Sleep(time.Millisecond)
	}
}

// Two characters the font does not have are written out; a script it does not
// have is named.
func TestSpell(t *testing.T) {
	for in, want := range map[string]string{"₺50": "TL 50", "50₺ / ay": "50 TL / ay", "50 ₺": "50 TL", "STRAẞE": "STRASSE", "ş ğ İ €": "ş ğ İ €"} {
		if got := spell(in); got != want || Missing(in) != "" {
			t.Errorf("%q: %q, missing %q", in, got, Missing(in))
		}
		if _, err := Draw(in, ""); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
	for _, in := range []string{"مرحبا", "שלום"} {
		if Missing(in) == "" {
			t.Errorf("%q can be drawn?", in)
		}
	}
}
