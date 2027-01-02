package cards

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

type words5 struct{}

func (words5) T(lang, key string, args ...string) string {
	return lang + ":" + key + ":" + args[1]
}

type env struct {
	*testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	st      *store.Store
	svc     *Service
	sfx     string
	allowed map[int64]bool
	pkg     int
}

func newEnv(t *testing.T) *env {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DELETE FROM cards`, `DELETE FROM card_seen`, `DELETE FROM card_counts`, `DELETE FROM card_reminders`,
		`DELETE FROM card_reminder_off`, `DELETE FROM settings WHERE key = 'cards'`} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{T: t, ctx: ctx, pool: pool, st: store.New(pool), sfx: words.Digits(8), allowed: map[int64]bool{}}
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, enabled) VALUES ($1, 30, 1, 0, true) RETURNING id`,
		"cards"+e.sfx).Scan(&e.pkg); err != nil {
		t.Fatal(err)
	}
	e.svc = New(e.st, words5{}, nil, func() string { return "en" }, func(_ context.Context, id int64) bool { return e.allowed[id] })
	return e
}

// line makes a line that ends in the given time (0: never).
func (e *env) line(name string, ends time.Duration, change func(*store.NewUser)) int64 {
	e.Helper()
	nu := store.NewUser{Username: name + e.sfx, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1, PackageID: &e.pkg}
	if ends > 0 {
		exp := time.Now().Add(ends)
		nu.ExpDate = &exp
	}
	if change != nil {
		change(&nu)
	}
	kind := nu.Kind
	nu.Kind = ""
	u, err := e.st.CreateUser(e.ctx, nu, nil)
	if err != nil {
		e.Fatal(err)
	}
	if kind != "" { // a restream line needs more than these tests do
		if _, err := e.pool.Exec(e.ctx, `UPDATE users SET kind = $2, package_id = NULL WHERE id = $1`, u.ID, kind); err != nil {
			e.Fatal(err)
		}
	}
	return u.ID
}

func (e *env) reseller(name string) int64 {
	e.Helper()
	a, err := e.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name + e.sfx, Email: name + e.sfx + "@example.com", PasswordHash: "x", Role: store.RoleReseller, Lang: "en"})
	if err != nil {
		e.Fatal(err)
	}
	return a.ID
}

func (e *env) settings(change func(*Settings)) {
	e.Helper()
	set := DefaultSettings()
	change(&set)
	if err := e.svc.SaveSettings(e.ctx, set); err != nil {
		e.Fatal(err)
	}
}

func (e *env) card(c store.Card) int64 {
	e.Helper()
	if c.PerDay == 0 {
		c.PerDay = 1
	}
	c.Seconds, c.Position, c.Enabled = 10, "bottom", true
	out, err := e.st.SaveCard(e.ctx, &c)
	if err != nil {
		e.Fatal(err)
	}
	e.svc.Changed()
	return out.ID
}

func (e *env) counts(cardID int64) (viewers, shows int64) {
	e.Helper()
	v, s, err := e.st.CardCount(e.ctx, cardID)
	if err != nil {
		e.Fatal(err)
	}
	return v, s
}

func watching(server uint32, channel int64, since time.Time, lines ...int64) []Viewer {
	var out []Viewer
	for _, l := range lines {
		out = append(out, Viewer{Server: server, Line: l, Channel: channel, Started: since})
	}
	return out
}

// The reminder goes to lines that end on one of the chosen days, once a day,
// with nothing of the line in it; not to restream lines, test lines (unless
// switched on), lines that do not end, ended lines, or lines, packages and
// resellers it is switched off for. Nothing is shown before it is switched on.
func TestReminder(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	res, resOff := e.reseller("own"), e.reseller("off")
	day := 24 * time.Hour
	three := e.line("three", 3*day-time.Hour, nil)
	three2 := e.line("threeb", 2*day+time.Hour, func(u *store.NewUser) { u.LangPreference = "de" })
	five := e.line("five", 5*day-time.Hour, nil)
	never := e.line("never", 0, nil)
	trial := e.line("trial", 3*day-time.Hour, func(u *store.NewUser) { u.IsTrial = true })
	restream := e.line("restream", 3*day-time.Hour, func(u *store.NewUser) { u.Kind = "restream" })
	banned := e.line("banned", 3*day-time.Hour, func(u *store.NewUser) { u.Status = "banned" })
	offLine := e.line("offline", 3*day-time.Hour, nil)
	ofRes := e.line("ofres", 3*day-time.Hour, func(u *store.NewUser) { u.OwnerID = &res })
	ofOff := e.line("ofoff", 3*day-time.Hour, func(u *store.NewUser) { u.OwnerID = &resOff })
	all := []int64{three, three2, five, never, trial, restream, banned, offLine, ofRes, ofOff}
	viewers := watching(1, 10, now.Add(-time.Minute), all...)
	free := map[uint32]int{1: 4}

	if e.svc.Active(e.ctx, now) || len(plan(e.ctx, e.svc, now, viewers, free)) != 0 {
		t.Fatal("cards are shown before anything is switched on")
	}
	if err := e.st.SetCardReminderOff(e.ctx, "line", []int64{offLine}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetCardReminderOff(e.ctx, "reseller", []int64{resOff}); err != nil {
		t.Fatal(err)
	}
	e.settings(func(s *Settings) {
		s.Reminder.Enabled, s.Reminder.URL, s.Reminder.URLForResellers = true, "example.com/renew", true
	})

	shows := plan(e.ctx, e.svc, now, viewers, free)
	// one picture per language: English for three and ofRes, German for three2
	if len(shows) != 1 || !slices.Equal(shows[0].Lines, []int64{three, ofRes}) || shows[0].Card != ReminderCard || len(shows[0].PNG) == 0 || len(shows[0].PNG) > card.MaxPNG {
		t.Fatalf("first round: %s", brief(shows))
	}
	// the server showed it to one of the two, and names a line the show was not for
	e.svc.Result(e.ctx, shows[0], Shown, "", false, []int64{three, never}, now)
	if v, s := e.counts(ReminderCard); v != 1 || s != 1 {
		t.Errorf("counted %d viewers, %d shows, want 1 and 1", v, s)
	}
	// the channel's next copy comes a while later, for the biggest group left
	if again := plan(e.ctx, e.svc, now.Add(time.Minute), viewers, free); len(again) != 0 {
		t.Fatalf("a second copy of the channel a minute later: %s", brief(again))
	}
	later := now.Add(channelEvery + time.Second)
	shows = plan(e.ctx, e.svc, later, viewers, free)
	if len(shows) != 1 || len(shows[0].Lines) != 1 {
		t.Fatalf("second round: %s", brief(shows))
	}
	e.svc.Result(e.ctx, shows[0], Busy, "", false, nil, later) // no room: nothing counted, the line comes again
	if v, _ := e.counts(ReminderCard); v != 1 {
		t.Errorf("a show the server had no room for was counted: %d", v)
	}
	seenBy := map[int64]bool{three: true}
	at := later
	for range 6 {
		at = at.Add(channelEvery + time.Second)
		for _, sh := range plan(e.ctx, e.svc, at, viewers, free) {
			for _, l := range sh.Lines {
				if seenBy[l] {
					t.Errorf("line %d gets the reminder twice on a day", l)
				}
				seenBy[l] = true
			}
			e.svc.Result(e.ctx, sh, Shown, "", false, sh.Lines, at)
		}
	}
	if len(seenBy) != 3 || !seenBy[three2] || !seenBy[ofRes] {
		t.Errorf("the reminder reached %v, want the three lines that end in three days", seenBy)
	}
	// a new run of the panel knows what was seen today
	fresh := New(e.st, words5{}, nil, func() string { return "en" }, nil)
	if shows := plan(e.ctx, fresh, at.Add(time.Hour), viewers, free); len(shows) != 0 {
		t.Errorf("after a restart the reminder is shown again: %s", brief(shows))
	}
	// test lines when the operator wants them
	e.settings(func(s *Settings) { s.Reminder.Enabled, s.Reminder.Trials = true, true })
	shows = plan(e.ctx, e.svc, at.Add(time.Hour), viewers, free)
	if len(shows) != 1 || !slices.Equal(shows[0].Lines, []int64{trial}) {
		t.Errorf("with test lines on: %s", brief(shows))
	}
}

// A reseller's own text and address replace the operator's for its lines
// while its account has the right, and its lines share a picture of their own.
func TestResellerReminder(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	res := e.reseller("own")
	mine := e.line("mine", 24*time.Hour-time.Minute, func(u *store.NewUser) { u.OwnerID = &res })
	other := e.line("other", 24*time.Hour-time.Minute, nil)
	e.settings(func(s *Settings) { s.Reminder.Enabled, s.Reminder.Texts["en"] = true, "Ends in {days} days" })
	if err := e.st.SetCardOwnReminder(e.ctx, res, store.CardOwnReminder{Texts: map[string]string{"en": "Renew with us"}, URL: "example.org"}); err != nil {
		t.Fatal(err)
	}
	e.svc.Changed()
	viewers := watching(1, 10, now.Add(-time.Minute), mine, other)
	if shows := plan(e.ctx, e.svc, now, viewers, map[uint32]int{1: 4}); len(shows) != 1 || len(shows[0].Lines) != 2 {
		t.Fatalf("without the right the reseller's lines get the operator's card: %s", brief(shows))
	}
	e.allowed[res] = true
	e2 := New(e.st, words5{}, nil, func() string { return "en" }, func(_ context.Context, id int64) bool { return e.allowed[id] })
	svc := e2
	svc.reload(e.ctx, now)
	svc.know(e.ctx, []int64{mine, other}, now, lineKeep)
	svc.mu.Lock()
	defer svc.mu.Unlock()
	lm, lo := svc.lines[mine], svc.lines[other]
	a, b := svc.dueFor(&lm, Where{}, now, false), svc.dueFor(&lo, Where{}, now, false)
	if a == nil || a.text != "Renew with us" || a.address != "example.org" {
		t.Errorf("the reseller's line: %+v", a)
	}
	if b == nil || b.text != "Ends in 1 days" || b.address != "" {
		t.Errorf("the operator's line: %+v", b)
	}
	if a != nil && b != nil && a.key() == b.key() {
		t.Error("two texts share a picture")
	}
}

// Announcements: by audience, so many times a day, in the line's language;
// a player that draws cards itself gets the text and is not moved by the
// servers; "Show on a line now" ignores audience and count and is not counted.
func TestAnnouncements(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	en := e.line("en", 0, nil)
	de := e.line("de", 0, func(u *store.NewUser) { u.LangPreference = "de" })
	tr := e.line("tr", 0, func(u *store.NewUser) { u.LangPreference = "tr" })
	player := e.line("player", 0, nil)
	restream := e.line("restream", 0, func(u *store.NewUser) { u.Kind = "restream" })
	soon, past := now.Add(48*time.Hour), now.Add(-time.Hour)
	e.card(store.Card{Name: "later", Texts: map[string]string{"en": "Later"}, StartsAt: &soon})
	e.card(store.Card{Name: "over", Texts: map[string]string{"en": "Over"}, EndsAt: &past})
	id := e.card(store.Card{Name: "tonight", Texts: map[string]string{"en": "Maintenance tonight", "de": "Wartung heute Nacht"}, PerDay: 2,
		Audience: store.CardAudience{Channels: []int64{10}}})
	free := map[uint32]int{1: 1, 2: 1}
	viewers := append(watching(1, 10, now.Add(-time.Minute), en, de, tr, restream), watching(1, 11, now.Add(-time.Minute), player)...)
	viewers = append(viewers, watching(2, 10, now.Add(-time.Second), player)...) // too new on the channel

	// the player on channel 11 is not in the audience; on channel 10 it is
	if c := e.svc.ForPlayer(e.ctx, player, Where{Channel: 11}, now); c != nil {
		t.Errorf("a card outside its audience: %+v", c)
	}
	if c := e.svc.ForPlayer(e.ctx, player, Where{Channel: 10}, now); c == nil || c.Text != "Maintenance tonight" || c.ID != id || c.Seconds != 10 {
		t.Fatalf("the player's card: %+v", c)
	}
	if c := e.svc.ForPlayer(e.ctx, player, Where{Channel: 10}, now.Add(time.Minute)); c != nil {
		t.Errorf("the same card a minute later: %+v", c)
	}
	shows := plan(e.ctx, e.svc, now, viewers, free)
	// server 1 has room for one copy: the English text (en and tr, who has no Turkish text) before the German
	if len(shows) != 1 || !slices.Equal(shows[0].Lines, []int64{en, tr}) || shows[0].Server != 1 || shows[0].Channel != 10 {
		t.Fatalf("shows: %s", brief(shows))
	}
	e.svc.Result(e.ctx, shows[0], Shown, "", false, shows[0].Lines, now)
	if v, s := e.counts(id); v != 3 || s != 3 {
		t.Errorf("counted %d viewers and %d shows, want 3 and 3", v, s)
	}
	// the second time that day comes hours later, a third never
	if shows := plan(e.ctx, e.svc, now.Add(time.Hour), watching(1, 10, now, en), free); len(shows) != 0 {
		t.Errorf("twice a day, an hour apart: %s", brief(shows))
	}
	at := now.Add(7 * time.Hour)
	if at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		shows = plan(e.ctx, e.svc, at, watching(1, 10, now, en), free)
		if len(shows) != 1 {
			t.Fatalf("the second time of the day: %s", brief(shows))
		}
		e.svc.Result(e.ctx, shows[0], Shown, "", false, shows[0].Lines, at)
		if shows := plan(e.ctx, e.svc, at.Add(7*time.Hour), watching(1, 10, now, en), free); len(shows) != 0 && at.Add(7*time.Hour).Format(time.DateOnly) == now.Format(time.DateOnly) {
			t.Errorf("a third time: %s", brief(shows))
		}
	}
	// "Show on a line now": at once, whatever was seen, not counted
	before, _ := e.counts(id)
	e.svc.Force(en, id, now)
	shows = plan(e.ctx, e.svc, now.Add(time.Second), watching(1, 12, now, en), free)
	if len(shows) != 1 || !shows[0].Forced || shows[0].Channel != 12 {
		t.Fatalf("forced: %s", brief(shows))
	}
	e.svc.Result(e.ctx, shows[0], Shown, "", false, shows[0].Lines, now.Add(time.Second))
	if after, _ := e.counts(id); after != before {
		t.Errorf("a card the operator asked to see was counted: %d → %d", before, after)
	}
	if shows := plan(e.ctx, e.svc, now.Add(2*time.Second), watching(1, 12, now, en), free); len(shows) != 0 {
		t.Errorf("forced twice: %s", brief(shows))
	}
	// a deleted card takes its counts along; restream lines never got one
	if err := e.st.DeleteCard(e.ctx, id); err != nil {
		t.Fatal(err)
	}
	if v, s := e.counts(id); v != 0 || s != 0 {
		t.Errorf("counts of a deleted card: %d %d", v, s)
	}
}

// brief names shows without their pictures.
func brief(shows []Show) string {
	out := ""
	for _, s := range shows {
		out += fmt.Sprintf("[server %d channel %d card %d lines %v forced %v] ", s.Server, s.Channel, s.Card, s.Lines, s.Forced)
	}
	return out
}

// plan is Plan without the clips.
func plan(ctx context.Context, s *Service, now time.Time, viewers []Viewer, free map[uint32]int) []Show {
	shows, _ := s.Plan(ctx, now, viewers, free)
	return shows
}

// A channel a server cannot copy: where the operator allows it the server is
// asked for a clip, and the line gets it at its next start of the channel,
// counted once; a player that connects twice gets it again.
func TestClipBeforeTheChannel(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	line := e.line("one", 0, nil)
	other := e.line("two", 0, nil)
	restream := e.line("restream", 0, func(u *store.NewUser) { u.Kind = "restream" })
	id := e.card(store.Card{Name: "x", Texts: map[string]string{"en": "Maintenance tonight"}})
	free := map[uint32]int{1: 2}
	viewers := watching(1, 10, now.Add(-time.Minute), line, restream)
	have := func(names ...string) func(string) bool {
		return func(p string) bool { return slices.Contains(names, p) }
	}
	at := Where{Server: 1, Channel: 10}
	for _, on := range []bool{false, true} {
		e.settings(func(s *Settings) { s.ClipAtStart = on })
		e.svc.mu.Lock()
		e.svc.slot, e.svc.unfit = map[place]time.Time{}, map[place]time.Time{}
		e.svc.mu.Unlock()
		shows, clips := e.svc.Plan(e.ctx, now, viewers, free)
		if len(shows) != 1 || len(clips) != 0 {
			t.Fatalf("before the server answered: %s, %d clips", brief(shows), len(clips))
		}
		e.svc.Result(e.ctx, shows[0], Unfit, "", true, nil, now)
		shows, clips = e.svc.Plan(e.ctx, now.Add(5*time.Second), viewers, free)
		if want := map[bool]int{true: 1}[on]; len(shows) != 0 || len(clips) != want {
			t.Fatalf("clips allowed %v: %s, %d clips", on, brief(shows), len(clips))
		}
		if !on {
			if p := e.svc.ClipFor(e.ctx, line, at, func(string) bool { return true }, now); p != "" {
				t.Fatal("a clip although the operator did not allow it")
			}
			continue
		}
		pic := clips[0].Picture
		if clips[0].Server != 1 || clips[0].Channel != 10 || len(clips[0].PNG) == 0 {
			t.Fatalf("clip %+v", clips[0])
		}
		start := now.Add(time.Minute)
		if p := e.svc.ClipFor(e.ctx, line, at, have(), start); p != "" {
			t.Error("a clip the server does not have")
		}
		if p := e.svc.ClipFor(e.ctx, restream, at, have(pic), start); p != "" {
			t.Error("a restream line got a card")
		}
		if p := e.svc.ClipFor(e.ctx, line, at, have(pic), start); p != pic {
			t.Fatalf("at the start of the channel: %q", p)
		}
		if p := e.svc.ClipFor(e.ctx, line, at, have(pic), start.Add(2*time.Second)); p != pic {
			t.Error("the player's second connection gets none")
		}
		if p := e.svc.ClipFor(e.ctx, line, at, have(pic), start.Add(time.Minute)); p != "" {
			t.Error("the clip came twice")
		}
		if p := e.svc.ClipFor(e.ctx, other, Where{Server: 1, Channel: 11}, have(), start); p != "" {
			t.Error("another channel")
		}
	}
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) { // it is counted beside the start
		if v, s := e.counts(id); v == 1 && s == 1 {
			break
		} else if time.Now().After(end) {
			t.Fatalf("counted %d and %d, want 1 and 1", v, s)
		}
	}
}

// A line that was renewed meanwhile is not told that it ends.
func TestRenewedLine(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	line := e.line("one", 3*24*time.Hour-time.Hour, nil)
	e.settings(func(s *Settings) { s.Reminder.Enabled = true })
	e.svc.know(e.ctx, []int64{line}, now, lineKeep)
	e.svc.mu.Lock()
	l := e.svc.lines[line]
	l.FetchedAt = now.Add(-2 * time.Minute)
	e.svc.lines[line] = l
	e.svc.mu.Unlock()
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET exp_date = exp_date + interval '30 days' WHERE id = $1`, line); err != nil {
		t.Fatal(err)
	}
	if shows := plan(e.ctx, e.svc, now, watching(1, 10, now.Add(-time.Minute), line), map[uint32]int{1: 2}); len(shows) != 0 {
		t.Errorf("a renewed line: %s", brief(shows))
	}
}
