package pace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// an 8 Mbit/s film of two hours
var film = Title{Size: 7200 << 20, DurationMS: 7200_000}

const mib = 1 << 20

func times(n int) func() int { return func() int { return n } }

func begin(l *limiter, mult int, length int64, now time.Time) bool {
	return l.begin(film.Rate(), mult, "s", length, now)
}

// read takes n bytes in pieces of 64 KiB the way an answer is written and
// returns how long it had to wait for them, moving the clock on by it.
func read(l *limiter, n int, short bool, now *time.Time) time.Duration {
	var waited time.Duration
	for n > 0 {
		c := min(n, 64<<10)
		d := l.take(c, 4, short, false, *now)
		*now = now.Add(d)
		waited += d
		n -= c
	}
	return waited
}

func TestFastStartThenTheRate(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	begin(l, 4, -1, now)
	if d := read(l, StartSeconds*mib, false, &now); d != 0 {
		t.Fatalf("the first three minutes of film waited %v", d)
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
	begin(l, 4, -1, now)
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
	begin(l, 4, -1, now)
	read(l, 400*mib, false, &now)
	l.end("s")
	now = now.Add(time.Hour)
	begin(l, 4, -1, now)
	if d := read(l, StartSeconds*mib, false, &now); d != 0 {
		t.Fatalf("after an hour's pause: waited %v", d)
	}
}

// Every new request starts at once and gets six seconds of film, sixty
// times in a row and once a second after that: holding the skip key down is
// as fast as without a pace. A program that asks for piece after piece gains
// six seconds of film a second by it and no more.
func TestSkips(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	begin(l, 4, -1, now)
	read(l, 400*mib, false, &now) // empty
	for i := 0; i < seekStock; i++ {
		l.end("s")
		begin(l, 4, -1, now)
		if d := read(l, SeekSeconds*mib, false, &now); d != 0 {
			t.Fatalf("skip %d waited %v", i, d)
		}
	}
	// the stock is used up: the first bytes still go out at once
	l.end("s")
	begin(l, 4, -1, now)
	if d := l.take(64<<10, 4, false, true, now); d != 0 {
		t.Fatalf("the first bytes of a request waited %v", d)
	}
	if d := read(l, 4*mib, false, &now); d < 900*time.Millisecond {
		t.Fatalf("a skip beyond the stock waited only %v for 4 MiB", d)
	}
	// twelve skips a second apart, the player reading all it can get in
	// between on a line of 100 Mbit/s: the picture (2.5 s of film) never waits
	now = now.Add(time.Minute)
	for i := 0; i < 12; i++ {
		l.end("s")
		begin(l, 4, -1, now)
		start, got, first := now, 0, true
		for now.Sub(start) < time.Second {
			d := l.take(64<<10, 4, false, first, now)
			if first = false; got < 5*mib/2 && d > 0 {
				t.Fatalf("skip %d: waited %v after %d bytes", i, d, got)
			}
			got += 64 << 10
			now = now.Add(max(d, 5*time.Millisecond)) // 64 KiB take 5 ms on the line
		}
	}
	// in pieces for ten minutes: the multiple and the skips' six seconds
	start, got := now, 0
	for now.Sub(start) < 10*time.Minute {
		l.end("s")
		begin(l, 4, -1, now)
		l.take(64<<10, 4, false, true, now)
		read(l, 8*mib-64<<10, false, &now)
		got += 8 * mib
	}
	if rate := float64(got) / now.Sub(start).Seconds() / mib; rate > 4+SeekSeconds+0.5 {
		t.Fatalf("in pieces: %.2f MiB/s, more than the rate and the skips allow", rate)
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
	begin(a, 4, -1, now)
	read(a, StartSeconds*mib, false, &now)
	begin(b, 4, 2*mib, now) // a second connection of the same session: a skip's six seconds
	read(b, SeekSeconds*mib, false, &now)
	if d := read(b, 40*mib, false, &now); d < 9*time.Second {
		t.Fatalf("the second connection got a budget of its own: waited %v", d)
	}
}

// Two sessions on one budget are two viewers: it fills twice as fast.
func TestTwoViewers(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	l.begin(film.Rate(), 4, "a", -1, now)
	l.begin(film.Rate(), 4, "b", -1, now)
	read(l, 2*StartSeconds*mib, false, &now)
	if d := read(l, 80*mib, false, &now); d < 9*time.Second || d > 11*time.Second {
		t.Fatalf("80 MiB for two viewers at 4 MiB/s each took %v", d)
	}
	l.end("b")
	if d := read(l, 40*mib, false, &now); d < 9*time.Second || d > 11*time.Second {
		t.Fatalf("40 MiB for the one that stayed took %v", d)
	}
}

// A short answer is not held back on an empty budget, but a file cannot be
// fetched in short answers.
func TestShortAnswers(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &limiter{}
	begin(l, 4, -1, now)
	read(l, 400*mib, false, &now) // empty
	if short := begin(l, 4, 512<<10, now); !short {
		t.Fatal("512 KiB is short")
	}
	if d := read(l, 512<<10, true, &now); d != 0 {
		t.Fatalf("an index read waited %v", d)
	}
	start := now
	for i := 0; i < 600; i++ {
		begin(l, 4, mib, now)
		read(l, mib, true, &now)
	}
	if rate := 600 / now.Sub(start).Seconds(); rate > 4.5 {
		t.Fatalf("in short answers: %.2f MiB/s", rate)
	}
}

// In doubt a title is not paced: no size, no length, or a bitrate no film has.
func TestRateOfATitle(t *testing.T) {
	if got := film.Rate(); got != mib {
		t.Errorf("8 Mbit/s: %v", got)
	}
	for name, title := range map[string]Title{
		"nothing known":          {},
		"no length":              {Size: 4 << 30},
		"no size":                {DurationMS: 7200_000},
		"0.2 Mbit/s":             {Size: 100 << 20, DurationMS: 3600_000},
		"a length far too short": {Size: 40 << 30, DurationMS: 600_000},
	} {
		if got := title.Rate(); got != 0 {
			t.Errorf("%s: paced at %v", name, got)
		}
	}
}

func TestViewer(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.7":          "203.0.113.7",
		"::ffff:203.0.113.7":   "203.0.113.7",
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::",
		"2001:db8:1:2:bbbb::9": "2001:db8:1:2::",
		"2001:db8:1:3:bbbb::9": "2001:db8:1:3::",
	} {
		if got := Viewer(netip.MustParseAddr(in)); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// Budgets that are full again are dropped: the set holds the viewers of the
// last minutes, not every one there ever was.
func TestSetForgets(t *testing.T) {
	now := time.Unix(1000, 0)
	var s Set
	for i := 0; i < 1000; i++ {
		l := s.get(strconv.Itoa(i), now)
		begin(l, 4, -1, now)
		l.take(10*mib, 4, false, false, now)
		if i > 0 {
			l.end("s")
		}
	}
	if s.Len() != 1000 {
		t.Fatalf("len %d", s.Len())
	}
	s.get("new", now.Add(10*time.Minute))
	if s.Len() != 2 { // the new one and the one somebody still reads on
		t.Fatalf("after ten minutes: %d budgets", s.Len())
	}
}

// failing is an answer whose viewer is gone.
type failing struct{ *httptest.ResponseRecorder }

func (failing) Write(b []byte) (int, error) { return 0, errors.New("gone") }

// nowhere is an answer that keeps nothing: the tests below measure waits, not
// how fast the machine copies half a gigabyte.
type nowhere struct{ h http.Header }

func (n nowhere) Header() http.Header         { return n.h }
func (n nowhere) WriteHeader(int)             {}
func (n nowhere) Write(b []byte) (int, error) { return len(b), nil }

// The writer on a real answer: nothing is held back without a multiple or
// for a title of unknown bitrate, an error's text is short, a wait ends with
// the request, what never went out is given back.
func TestWriter(t *testing.T) {
	var s Set
	thin := Title{Size: 120 << 20, DurationMS: 60_000} // 2 MiB/s of film
	for name, w := range map[string]*Writer{
		"no multiple":     s.Writer(context.Background(), nowhere{http.Header{}}, "k", "s", thin, times(0)),
		"no setting":      s.Writer(context.Background(), nowhere{http.Header{}}, "k", "s", thin, nil),
		"unknown bitrate": s.Writer(context.Background(), nowhere{http.Header{}}, "k", "s", Title{Size: 120 << 20}, times(3)),
	} {
		start := time.Now()
		if _, err := w.Write(make([]byte, 512<<20)); err != nil || s.Len() != 0 || time.Since(start) > 20*time.Second { // held back it takes more than a minute
			t.Fatalf("%s: %v, %d budgets, %v", name, err, s.Len(), time.Since(start))
		}
		w.End()
	}

	// the size and the length come with the source's answer
	w := s.Writer(context.Background(), nowhere{http.Header{}}, "k", "s", Title{}, times(3))
	w.SetSize(120 << 20)
	w.SetDuration(60_000) // 360 MiB at once, then 6 MiB/s
	var sent int64
	w.Sent = func(off int64, n int) {
		if off != sent {
			t.Fatalf("offset %d after %d bytes", off, sent)
		}
		sent += int64(n)
	}
	start := time.Now()
	piece := make([]byte, mib)
	for i := 0; i < 363; i++ {
		if _, err := w.Write(piece); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 400*time.Millisecond || d > 20*time.Second {
		t.Fatalf("3 MiB over the start at 6 MiB/s took %v", d)
	}
	if sent != 363*mib {
		t.Fatalf("told %d", sent)
	}

	// an error's text on the empty budget
	rec := httptest.NewRecorder()
	e := s.Writer(context.Background(), rec, "k", "s", thin, times(3))
	e.WriteHeader(http.StatusBadGateway)
	start = time.Now()
	if _, err := e.Write([]byte("source unavailable")); err != nil || time.Since(start) > 100*time.Millisecond {
		t.Fatalf("an error waited: %v, %v", err, time.Since(start))
	}

	// a Range answer says where in the file it is
	rec = httptest.NewRecorder()
	p := s.Writer(context.Background(), rec, "other", "s", thin, times(3))
	p.Header().Set("Content-Range", "bytes 1048576-2097151/125829120")
	p.WriteHeader(http.StatusPartialContent)
	p.Sent = func(off int64, n int) {
		if off != mib || n != 10 {
			t.Fatalf("a range's bytes: %d, %d", off, n)
		}
	}
	_, _ = p.Write(make([]byte, 10))
	p.End()

	// a viewer that goes away while its answer waits
	ctx, cancel := context.WithCancel(context.Background())
	g := s.Writer(ctx, nowhere{http.Header{}}, "k", "s", thin, times(3))
	time.AfterFunc(50*time.Millisecond, cancel)
	start = time.Now()
	var err error
	for err == nil && time.Since(start) < 5*time.Second {
		_, err = g.Write(make([]byte, 8*mib))
	}
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("the wait did not end with the request: %v after %v", err, time.Since(start))
	}
	g.End()
	w.End()
	e.End()

	// bytes that never went out are not counted
	var s2 Set
	f := s2.Writer(context.Background(), failing{httptest.NewRecorder()}, "k", "s", thin, times(3))
	for i := 0; i < 400; i++ {
		_, _ = f.Write(make([]byte, mib))
	}
	f.End()
	if l := s2.get("k", time.Now()); !l.idle(time.Now()) {
		t.Fatalf("a viewer that got nothing owes %v bytes", l.start()-l.tokens)
	}
}

// Switching the pace off, or raising it, reaches an answer on its way.
func TestSettingReachesARunningAnswer(t *testing.T) {
	var s Set
	var mult atomic.Int32
	mult.Store(3)
	thin := Title{Size: 120 << 20, DurationMS: 960_000} // 1 Mbit/s: 32 MiB at once, then 3 × 125 kB/s
	w := s.Writer(context.Background(), nowhere{http.Header{}}, "k", "s", thin, func() int { return int(mult.Load()) })
	defer w.End()
	if _, err := w.Write(make([]byte, 32*mib)); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { mult.Store(0) })
	start := time.Now()
	for i := 0; i < 64; i++ { // 64 MiB: three minutes at the pace
		if _, err := w.Write(make([]byte, mib)); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("switched off after 0.3 s, the answer went on waiting: %v", d)
	}
}

// Over TLS and HTTP/2 a paced answer arrives whole, Range requests included.
func TestWriterOverHTTP2(t *testing.T) {
	var s Set
	data := make([]byte, 34*mib)
	for i := range data {
		data[i] = byte(i >> 12)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 200 s of film in 34 MiB (1.4 Mbit/s): 32 MiB at once (more than StartSeconds of it), then ten times its bitrate
		pw := s.Writer(r.Context(), w, "viewer", "s", Title{Size: int64(len(data)), DurationMS: 200_000}, times(10))
		defer pw.End()
		http.ServeContent(pw, r, "film.mp4", time.Unix(1, 0), bytes.NewReader(data))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	start := time.Now()
	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.ProtoMajor != 2 || !bytes.Equal(got, data) {
		t.Fatalf("HTTP/%d: %d bytes, %v", resp.ProtoMajor, len(got), err)
	}
	if d := time.Since(start); d < time.Second {
		t.Fatalf("2 MiB over the start at 1.7 MiB/s came in %v", d)
	}
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Range", "bytes=1048576-1049599")
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(got, data[1048576:1049600]) {
		t.Fatalf("a short range: %d, %d bytes", resp.StatusCode, len(got))
	}
}
