package pace

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// an 8 Mbit/s film of two hours
var film = Title{Multiple: 4, Size: 7200 << 20, DurationMS: 7200_000}

const mib = 1 << 20

// read takes n bytes in pieces of 64 KiB the way an answer is written and
// returns how long it had to wait for them, moving the clock on by it.
func read(l *limiter, n int, short bool, now *time.Time) time.Duration {
	var waited time.Duration
	for n > 0 {
		c := min(n, 64<<10)
		d := l.take(c, short, *now)
		*now = now.Add(d)
		waited += d
		n -= c
	}
	return waited
}

func TestFastStartThenTheRate(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	l.begin(film, -1, now)
	if d := read(l, 60*mib, false, &now); d != 0 {
		t.Fatalf("the first 60 s of film waited %v", d)
	}
	// the rest comes at four times the film's bitrate: 4 MiB/s
	d := read(l, 400*mib, false, &now)
	if d < 99*time.Second || d > 101*time.Second {
		t.Fatalf("400 MiB at 4 MiB/s took %v", d)
	}
}

// A player that reads at the film's own speed never waits, whatever the
// film's length.
func TestAPlayerNeverWaits(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	l.begin(film, -1, now)
	read(l, 50*mib, false, &now) // its buffer
	for i := 0; i < 7200; i++ {
		now = now.Add(time.Second)
		if d := read(l, mib, false, &now); d != 0 {
			t.Fatalf("second %d: waited %v", i, d)
		}
	}
}

// After a pause the budget is full again: the film goes on as it started.
func TestPauseFillsTheBudget(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	l.begin(film, -1, now)
	read(l, 200*mib, false, &now)
	now = now.Add(time.Hour)
	l.begin(film, -1, now)
	if d := read(l, 60*mib, false, &now); d != 0 {
		t.Fatalf("after an hour's pause: waited %v", d)
	}
}

// A seek on an empty budget gets 20 s of film at once; a program that asks
// for piece after piece gets three of them and then one every 30 s.
func TestSeeks(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	l.begin(film, -1, now)
	read(l, 100*mib, false, &now) // empty
	for i := 0; i < seekStock; i++ {
		l.begin(film, -1, now)
		if d := read(l, 20*mib, false, &now); d != 0 {
			t.Fatalf("seek %d waited %v", i, d)
		}
	}
	l.begin(film, -1, now)
	if d := read(l, 20*mib, false, &now); d < 4*time.Second {
		t.Fatalf("the fourth piece in a row waited only %v", d)
	}
	// in pieces, a file comes at most half a film's bitrate faster
	start := now
	var got int
	for now.Sub(start) < 10*time.Minute {
		l.begin(film, -1, now)
		read(l, 8*mib, false, &now)
		got += 8 * mib
	}
	if rate := float64(got) / now.Sub(start).Seconds() / mib; rate > 4.75 {
		t.Fatalf("in pieces: %.2f MiB/s, more than the rate and the seeks allow", rate)
	}
}

// Several connections of one viewer share the budget.
func TestConnectionsShare(t *testing.T) {
	now := time.Unix(1000, 0)
	var s Set
	a, b := s.get("line/title/ip", now), s.get("line/title/ip", now)
	if a != b || s.get("line/other/ip", now) == a {
		t.Fatal("one budget per viewer and title")
	}
	a.begin(film, -1, now)
	read(a, 60*mib, false, &now)
	b.begin(film, 2*mib, now) // the first seek credit
	read(b, 20*mib, false, &now)
	if d := read(b, 40*mib, false, &now); d < 9*time.Second {
		t.Fatalf("the second connection got a budget of its own: waited %v", d)
	}
}

// A short answer is not held back on an empty budget, but a file cannot be
// fetched in short answers.
func TestShortAnswers(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	l.begin(film, -1, now)
	read(l, 100*mib, false, &now) // empty
	if short := l.begin(film, 512<<10, now); !short {
		t.Fatal("512 KiB is short")
	}
	if d := read(l, 512<<10, true, &now); d != 0 {
		t.Fatalf("an index read waited %v", d)
	}
	start := now
	for i := 0; i < 600; i++ {
		l.begin(film, mib, now)
		read(l, mib, true, &now)
	}
	if rate := 600 / now.Sub(start).Seconds(); rate > 4.5 {
		t.Fatalf("in short answers: %.2f MiB/s", rate)
	}
}

func TestRateOfATitle(t *testing.T) {
	if got := (Title{}).film(); got != UnknownBitrate {
		t.Errorf("unknown: %v", got)
	}
	if got := (Title{Size: 100 << 20, DurationMS: 3600_000}).film(); got != MinBitrate {
		t.Errorf("a thin film: %v", got)
	}
	if got := film.film(); got != mib {
		t.Errorf("8 Mbit/s: %v", got)
	}
}

// Budgets that are full again are dropped: the set holds the viewers of the
// last minutes, not every one there ever was.
func TestSetForgets(t *testing.T) {
	now := time.Unix(1000, 0)
	var s Set
	for i := 0; i < 1000; i++ {
		l := s.get(strconv.Itoa(i), now)
		l.begin(film, -1, now)
		l.take(10*mib, false, now)
	}
	if s.Len() != 1000 {
		t.Fatalf("len %d", s.Len())
	}
	s.get("new", now.Add(10*time.Minute))
	if s.Len() != 1 {
		t.Fatalf("after ten minutes: %d budgets", s.Len())
	}
}

// The writer on a real answer: nothing is held back without a multiple, an
// error's text is short, a wait ends with the request.
func TestWriter(t *testing.T) {
	var s Set
	rec := httptest.NewRecorder()
	w := s.Writer(context.Background(), rec, "k", Title{})
	if _, err := w.Write(make([]byte, 64<<20)); err != nil || s.Len() != 0 {
		t.Fatalf("unpaced: %v, %d budgets", err, s.Len())
	}

	thin := Title{Multiple: 3} // unknown: 2 MB/s × 3
	rec = httptest.NewRecorder()
	w = s.Writer(context.Background(), rec, "k", thin)
	w.SetSize(120 << 20)
	w.SetDuration(60_000) // 2 MiB/s of film: 120 MiB at once, then 6 MiB/s
	start := time.Now()
	for i := 0; i < 123; i++ {
		if _, err := w.Write(make([]byte, mib)); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 400*time.Millisecond || d > 3*time.Second {
		t.Fatalf("3 MiB over the start at 6 MiB/s took %v", d)
	}
	if rec.Body.Len() != 123*mib {
		t.Fatalf("wrote %d", rec.Body.Len())
	}

	// an error's text on the empty budget
	rec = httptest.NewRecorder()
	w = s.Writer(context.Background(), rec, "k", thin)
	w.WriteHeader(http.StatusBadGateway)
	start = time.Now()
	if _, err := w.Write([]byte("source unavailable")); err != nil || time.Since(start) > 100*time.Millisecond {
		t.Fatalf("an error waited: %v, %v", err, time.Since(start))
	}

	// a viewer that goes away while its answer waits
	ctx, cancel := context.WithCancel(context.Background())
	w = s.Writer(ctx, httptest.NewRecorder(), "k", thin)
	time.AfterFunc(50*time.Millisecond, cancel)
	start = time.Now()
	var err error
	for err == nil && time.Since(start) < 5*time.Second {
		_, err = w.Write(make([]byte, 8*mib))
	}
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("the wait did not end with the request: %v after %v", err, time.Since(start))
	}
}
