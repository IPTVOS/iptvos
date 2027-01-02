package restream

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// What is a copy of the library and what is not.
func TestCopySuspect(t *testing.T) {
	h := time.Hour
	cases := []struct {
		name string
		c    Copy
		want bool
	}{
		{"41 films in five hours on one screen", Copy{Titles: 41, Film: 63 * h, Span: 5 * h, Screens: 1}, true},
		{"a paced copy: three times the bitrate on one screen all day", Copy{Titles: 30, Film: 60 * h, Span: 20 * h, Screens: 1}, true},
		{"four screens that each fetch at three times the bitrate", Copy{Titles: 50, Film: 100 * h, Span: 9 * h, Screens: 4}, true},
		{"a line without a limit that fetches one title after the other", Copy{Titles: 200, Film: 360 * h, Span: 24 * h, AtOnce: 2}, true},
		{"a family: four screens, films all day", Copy{Titles: 40, Film: 80 * h, Span: 23 * h, Screens: 4}, false},
		{"a series marathon", Copy{Titles: 30, Film: 11 * h, Span: 12 * h, Screens: 1}, false},
		{"a marathon at double speed", Copy{Titles: 40, Film: 14 * h, Span: 7 * h, Screens: 1}, false},
		{"a hotel on a line without a limit: twenty rooms watch two films each in four hours", Copy{Titles: 40, Film: 80 * h, Span: 4 * h, AtOnce: 20}, false},
		{"a child goes through thirty episodes of 22 minutes in three hours, the player loads whole files", Copy{Titles: 30, Film: 11 * h, Span: 3 * h, Screens: 1}, false},
		{"fourteen episodes saved in an app for a journey", Copy{Titles: 14, Film: 10*h + 30*time.Minute, Span: h, Screens: 1}, false},
		{"a player that loads whole episodes ahead, one evening", Copy{Titles: 12, Film: 5 * h, Span: 20 * time.Minute, Screens: 1}, false},
		// what the rule does not find (the manual says so)
		{"nine films at once", Copy{Titles: 9, Film: 18 * h, Span: h, Screens: 1}, false},
		{"a copy at twice watching speed, day and night", Copy{Titles: 24, Film: 48 * h, Span: 24 * h, Screens: 1}, false},
		{"nothing", Copy{}, false},
	}
	for _, c := range cases {
		if got := c.c.Suspect(); got != c.want {
			t.Errorf("%s: suspect %v", c.name, got)
		}
	}
	if got := (Copy{Titles: 41, Film: 63*h + 20*time.Minute, Span: 5*h + 10*time.Minute}).detail(); got != "41 titles, 63 h of film in 5 h" {
		t.Errorf("detail: %q", got)
	}
}

// How many titles a line was fetching at the same time.
func TestAtOnce(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	span := func(from, to int) cache.Fetched {
		return cache.Fetched{First: t0.Add(time.Duration(from) * time.Minute), Last: t0.Add(time.Duration(to) * time.Minute)}
	}
	for _, c := range []struct {
		list []cache.Fetched
		want int
	}{
		{nil, 0},
		{[]cache.Fetched{span(0, 90), span(90, 180), span(180, 270)}, 1}, // one after the other
		{[]cache.Fetched{span(0, 90), span(10, 100), span(95, 200), span(20, 30)}, 3},
	} {
		if got := atOnce(c.list); got != c.want {
			t.Errorf("%d spans: %d at once, want %d", len(c.list), got, c.want)
		}
	}
}

// The reason is a hint: alone it lists the line and notifies nobody; with a
// server address it notifies.
func TestScoreCopy(t *testing.T) {
	home := store.LineIPRow{IP: "84.1.1.1", Country: "DE", UserAgent: "TiviMate/5.1"}
	copied := Copy{Titles: 41, Film: 63 * time.Hour, Span: 5 * time.Hour, Screens: 2}
	score, reasons := Score(Signals{IPs: []store.LineIPRow{home}, Copy: copied}, hosting)
	if score != copyPoints || score < listFrom || score >= notifyFrom || len(reasons) != 1 || reasons[0].Key != "library" || reasons[0].Detail != "41 titles, 63 h of film in 5 h" {
		t.Fatalf("%d %+v", score, reasons)
	}
	server := store.LineIPRow{IP: "5.6.7.8", Country: "DE", UserAgent: "TiviMate/5.1"}
	if score, _ := Score(Signals{IPs: []store.LineIPRow{server}, Copy: copied}, hosting); score < notifyFrom {
		t.Fatalf("a copy from a server address: %d", score)
	}
}

type fakeFetchStore struct{ got []cache.Fetched }

func (f *fakeFetchStore) AddFetched(_ context.Context, list []cache.Fetched) error {
	f.got = append(f.got, list...)
	return nil
}
func (f *fakeFetchStore) FetchedSince(context.Context, []int64, time.Time) (map[int64][]cache.Fetched, error) {
	return nil, nil
}

// The count: a stream server's sessions by what they grew, the beginning of
// a film not at all, a session from before a restart only by what comes
// after it, and nothing is kept of what nobody reads any more.
func TestFetches(t *testing.T) {
	ctx := context.Background()
	st := &fakeFetchStore{}
	now := time.Unix(1_800_000_000, 0)
	f := NewFetches(st)
	f.now, f.since = func() time.Time { return now }, now
	const mib = 1 << 20

	// a box that reads the beginning of forty films for its previews
	for i := int64(1); i <= 40; i++ {
		f.Observe(fmt.Sprint("1/p", i), now, 5, i, 0, 3*mib, 900*mib, 0)
	}
	// a viewer: a film grows over two reports, then an episode the panel passes on
	f.Observe("1/a", now, 7, 100, 0, 20*mib, 900*mib, 1)
	f.Observe("1/a", now, 7, 100, 0, 50*mib, 900*mib, 7)
	f.Observe("1/a", now, 7, 100, 0, 50*mib, 900*mib, 7) // nothing new
	for i := 0; i < 40; i++ {
		f.Add(7, 0, 300, mib, 400*mib, 1<<uint(i))
	}
	// a session that began before this process: what it had is counted already
	f.Observe("1/old", now.Add(-time.Hour), 8, 200, 0, 700*mib, 900*mib, 0)
	f.Observe("1/old", now.Add(-time.Hour), 8, 200, 0, 760*mib, 900*mib, 0)
	// a staff preview and a channel are nobody's film
	f.Observe("1/x", now, 0, 100, 0, 500*mib, 900*mib, 0)
	f.Observe("1/y", now, 7, 0, 0, 500*mib, 0, 0)
	if err := f.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	got := map[string]cache.Fetched{}
	for _, x := range st.got {
		got[fmt.Sprint(x.Line, x.Title)] = x
	}
	if len(got) != 3 || got["7m100"].Bytes != 50*mib || got["7m100"].Size != 900*mib || got["7e300"].Bytes != 40*mib || got["8m200"].Bytes != 60*mib {
		t.Fatalf("%+v", got)
	}
	if got["7m100"].Parts != 7 || got["7e300"].Parts != 1<<40-1 {
		t.Fatalf("parts: %b, %b", got["7m100"].Parts, got["7e300"].Parts)
	}
	// once counted, a title's next bytes go on whatever their number
	st.got = nil
	now = now.Add(time.Minute)
	f.Observe("1/a", now, 7, 100, 0, 51*mib, 900*mib, 0)
	if err := f.Flush(ctx); err != nil || len(st.got) != 1 || st.got[0].Bytes != mib {
		t.Fatalf("%v %+v", err, st.got)
	}
	started := now.Add(-time.Minute)
	now = now.Add(fetchIdle + time.Minute)
	if err := f.Flush(ctx); err != nil || len(f.pend) != 0 || len(f.sess) != 0 {
		t.Fatalf("%v: kept %d titles and %d sessions of nobody", err, len(f.pend), len(f.sess))
	}
	// a film that was paused for an hour goes on: its first part is not counted again
	st.got = nil
	now = now.Add(time.Hour)
	f.Observe("1/a", started, 7, 100, 0, 51*mib, 900*mib, 0)
	f.Observe("1/a", started, 7, 100, 0, 91*mib, 900*mib, 0)
	if err := f.Flush(ctx); err != nil || len(st.got) != 1 || st.got[0].Bytes != 40*mib {
		t.Fatalf("after a pause: %v %+v", err, st.got)
	}
}

// The counts in Redis: they add up over flushes (and so over a restart of
// the panel), the parts are joined, a title from before the window is
// forgotten, and a line's hash does not grow without end.
func TestFetchedInRedis(t *testing.T) {
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(1_800_000_000, 0)
	add := func(title string, bytes, size int64, parts uint64, at time.Time) {
		t.Helper()
		if err := c.AddFetched(ctx, []cache.Fetched{{Line: 7, Title: title, Bytes: bytes, Size: size, Parts: parts, First: at, Last: at}}); err != nil {
			t.Fatal(err)
		}
	}
	add("m1", 100, 1000, 0b0011, t0)
	add("m1", 800, 0, 1<<63|0b0110, t0.Add(time.Hour)) // another flush; its size was said before
	add("e2", 50, 500, 1, t0.Add(-30*time.Hour))
	got, err := c.FetchedSince(ctx, []int64{7, 8}, t0.Add(-24*time.Hour))
	if err != nil || len(got) != 1 || len(got[7]) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	if f := got[7][0]; f.Title != "m1" || f.Bytes != 900 || f.Size != 1000 || f.Parts != 1<<63|0b0111 || !f.First.Equal(t0) || !f.Last.Equal(t0.Add(time.Hour)) {
		t.Fatalf("%+v", f)
	}
	add("e2", 70, 500, 2, t0) // started anew: the old count is gone
	got, _ = c.FetchedSince(ctx, []int64{7}, t0.Add(-24*time.Hour))
	for _, f := range got[7] {
		if f.Title == "e2" && (f.Bytes != 70 || f.Parts != 2 || !f.First.Equal(t0)) {
			t.Fatalf("an old title came back: %+v", f)
		}
	}
	if len(got[7]) != 2 {
		t.Fatalf("%+v", got[7])
	}
	// a line that touches a thousand titles in a day: 512 are kept, and those go on counting
	var many []cache.Fetched
	for i := 0; i < 1000; i++ {
		many = append(many, cache.Fetched{Line: 9, Title: fmt.Sprint("m", i), Bytes: 10, Size: 100, First: t0, Last: t0})
	}
	for range 2 {
		if err := c.AddFetched(ctx, many); err != nil {
			t.Fatal(err)
		}
	}
	got, _ = c.FetchedSince(ctx, []int64{9}, t0.Add(-time.Hour))
	if len(got[9]) != 512 {
		t.Fatalf("a line's hash holds %d titles", len(got[9]))
	}
	for _, f := range got[9] {
		if f.Bytes != 20 {
			t.Fatalf("a kept title stopped counting: %+v", f)
		}
	}
}
