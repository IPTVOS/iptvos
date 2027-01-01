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
		{"a paced copy: three times the bitrate on one screen", Copy{Titles: 12, Film: 24 * h, Span: 8 * h, Screens: 1}, true},
		{"a family: four screens, films all day", Copy{Titles: 40, Film: 80 * h, Span: 23 * h, Screens: 4}, false},
		{"a series marathon", Copy{Titles: 30, Film: 11 * h, Span: 12 * h, Screens: 1}, false},
		{"a marathon at double speed", Copy{Titles: 40, Film: 14 * h, Span: 7 * h, Screens: 1}, false},
		{"a player that loads whole episodes ahead, one evening", Copy{Titles: 12, Film: 5 * h, Span: 20 * time.Minute, Screens: 1}, false},
		{"nine films at once", Copy{Titles: 9, Film: 18 * h, Span: h, Screens: 1}, false},
		{"four screens that each fetch at three times the bitrate", Copy{Titles: 50, Film: 100 * h, Span: 9 * h, Screens: 4}, true},
		{"a line without a limit counts as eight screens", Copy{Titles: 20, Film: 40 * h, Span: 3 * h, Screens: 0}, false},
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

func TestScoreCopy(t *testing.T) {
	home := store.LineIPRow{IP: "84.1.1.1", Country: "DE", UserAgent: "TiviMate/5.1"}
	score, reasons := Score(Signals{IPs: []store.LineIPRow{home}, Copy: Copy{Titles: 41, Film: 63 * time.Hour, Span: 5 * time.Hour, Screens: 2}}, hosting)
	if score != 60 || len(reasons) != 1 || reasons[0].Key != "library" || reasons[0].Detail != "41 titles, 63 h of film in 5 h" {
		t.Fatalf("%d %+v", score, reasons)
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
		f.Observe(fmt.Sprint("1/p", i), now, 5, i, 0, 3*mib, 900*mib)
	}
	// a viewer: a film grows over two reports, then an episode the panel passes on
	f.Observe("1/a", now, 7, 100, 0, 20*mib, 900*mib)
	f.Observe("1/a", now, 7, 100, 0, 50*mib, 900*mib)
	f.Observe("1/a", now, 7, 100, 0, 50*mib, 900*mib) // nothing new
	for i := 0; i < 40; i++ {
		f.Add(7, 0, 300, mib, 400*mib)
	}
	// a session that began before this process: what it had is counted already
	f.Observe("1/old", now.Add(-time.Hour), 8, 200, 0, 700*mib, 900*mib)
	f.Observe("1/old", now.Add(-time.Hour), 8, 200, 0, 760*mib, 900*mib)
	// a staff preview and a channel are nobody's film
	f.Observe("1/x", now, 0, 100, 0, 500*mib, 900*mib)
	f.Observe("1/y", now, 7, 0, 0, 500*mib, 0)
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
	// once counted, a title's next bytes go on whatever their number
	st.got = nil
	now = now.Add(time.Minute)
	f.Observe("1/a", now, 7, 100, 0, 51*mib, 900*mib)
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
	f.Observe("1/a", started, 7, 100, 0, 51*mib, 900*mib)
	f.Observe("1/a", started, 7, 100, 0, 91*mib, 900*mib)
	if err := f.Flush(ctx); err != nil || len(st.got) != 1 || st.got[0].Bytes != 40*mib {
		t.Fatalf("after a pause: %v %+v", err, st.got)
	}
}

// The counts in Redis: they add up over flushes (and so over a restart of
// the panel), and a title from before the window is forgotten.
func TestFetchedInRedis(t *testing.T) {
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(1_800_000_000, 0)
	add := func(title string, bytes, size int64, at time.Time) {
		t.Helper()
		if err := c.AddFetched(ctx, []cache.Fetched{{Line: 7, Title: title, Bytes: bytes, Size: size, First: at, Last: at}}); err != nil {
			t.Fatal(err)
		}
	}
	add("m1", 100, 1000, t0)
	add("m1", 800, 0, t0.Add(time.Hour)) // another flush; its size was said before
	add("e2", 50, 500, t0.Add(-30*time.Hour))
	got, err := c.FetchedSince(ctx, []int64{7, 8}, t0.Add(-24*time.Hour))
	if err != nil || len(got) != 1 || len(got[7]) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	if f := got[7][0]; f.Title != "m1" || f.Bytes != 900 || f.Size != 1000 || !f.First.Equal(t0) || !f.Last.Equal(t0.Add(time.Hour)) {
		t.Fatalf("%+v", f)
	}
	add("e2", 70, 500, t0) // started anew: the old count is gone
	got, _ = c.FetchedSince(ctx, []int64{7}, t0.Add(-24*time.Hour))
	for _, f := range got[7] {
		if f.Title == "e2" && (f.Bytes != 70 || !f.First.Equal(t0)) {
			t.Fatalf("an old title came back: %+v", f)
		}
	}
	if len(got[7]) != 2 {
		t.Fatalf("%+v", got[7])
	}
}
