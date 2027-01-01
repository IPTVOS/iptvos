package refusals

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type fakeStore struct {
	rows  map[string]store.Refusal // by hour, reason, line and address
	calls []int                    // rows per statement
	known []store.Refusal          // what the hour has at the start
	err   error
}

func (f *fakeStore) AddRefusals(_ context.Context, rows []store.Refusal) error {
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, len(rows))
	if f.rows == nil {
		f.rows = map[string]store.Refusal{}
	}
	for _, r := range rows {
		k := fmt.Sprintf("%d %s %d %s", r.Hour.Unix(), r.Reason, r.Line, r.IP)
		was := f.rows[k]
		r.Hits += was.Hits
		f.rows[k] = r
	}
	return nil
}

func (f *fakeStore) RefusalHourKeys(context.Context, time.Time) ([]store.Refusal, error) {
	return f.known, nil
}

// opened is a log that counts without a running Run.
func opened(st Store, geo Geo) *Log {
	l := New(st, geo, nil)
	l.state.Store(stateOpen)
	return l
}

func (f *fakeStore) hits() (n int64) {
	for _, r := range f.rows {
		n += r.Hits
	}
	return n
}

type fakeGeo struct{}

func (fakeGeo) Country(string) string     { return "DE" }
func (fakeGeo) ASN(string) (uint, string) { return 64500, "Example Net" }

// A flood from one address is one row with its count, not a row per request.
func TestFloodIsOneRow(t *testing.T) {
	st := &fakeStore{}
	l := opened(st, fakeGeo{})
	at := time.Date(2026, 5, 1, 10, 20, 0, 0, time.UTC)
	l.now = func() time.Time { return at }
	for range 50000 {
		l.Add("wrong_password", 7, "192.0.2.1")
	}
	l.Add("expired", 8, "192.0.2.2")
	l.Flush(context.Background())
	if len(st.rows) != 2 || len(st.calls) != 1 {
		t.Fatalf("rows %d, statements %v", len(st.rows), st.calls)
	}
	r := st.rows[fmt.Sprintf("%d wrong_password 7 192.0.2.1", at.Truncate(time.Hour).Unix())]
	if r.Hits != 50000 || r.ASN != 64500 || r.Country != "DE" || !r.Last.Equal(at) {
		t.Errorf("row: %+v", r)
	}
	l.Flush(context.Background()) // nothing new: no statement
	if len(st.calls) != 1 {
		t.Errorf("an empty flush wrote: %v", st.calls)
	}
}

// An hour never has more than MaxPerHour distinct rows: what comes after is
// counted per reason, without line and address, and nothing is lost. Rows
// without a line leave room for the rows of lines.
func TestHourCap(t *testing.T) {
	st := &fakeStore{}
	l := opened(st, nil)
	at := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return at }
	const extra = 2500
	anon := MaxPerHour - lineReserve
	for i := range anon + extra {
		l.Add("unknown_line", 0, fmt.Sprintf("198.51.%d.%d", i/250, i%250))
	}
	l.Add("unknown_line", 0, "198.51.0.1") // a row of the hour is still counted as itself
	for i := range lineReserve {           // the lines still get their rows
		l.Add("expired", int64(i+1), "192.0.2.9")
	}
	l.Add("expired", 99999, "192.0.2.9") // over the cap: its reason only
	l.Flush(context.Background())
	if len(st.rows) != MaxPerHour+2 {
		t.Errorf("rows: %d, want %d", len(st.rows), MaxPerHour+2)
	}
	hour := at.Unix()
	if r := st.rows[fmt.Sprintf("%d unknown_line 0 ", hour)]; r.Hits != extra {
		t.Errorf("over the cap: %+v", r)
	}
	if r := st.rows[fmt.Sprintf("%d expired 0 ", hour)]; r.Hits != 1 {
		t.Errorf("another reason over the cap: %+v", r)
	}
	if r := st.rows[fmt.Sprintf("%d unknown_line 0 198.51.0.1", hour)]; r.Hits != 2 {
		t.Errorf("a known row: %+v", r)
	}
	if r := st.rows[fmt.Sprintf("%d expired %d 192.0.2.9", hour, lineReserve)]; r.Hits != 1 {
		t.Errorf("a line after the flood: %+v", r)
	}
	if st.hits() != int64(anon+extra+1+lineReserve+1) {
		t.Errorf("hits: %d", st.hits())
	}
	for _, n := range st.calls {
		if n > batch {
			t.Errorf("a statement of %d rows", n)
		}
	}
	// the next hour starts again
	at = at.Add(time.Hour)
	l.Add("expired", 99999, "192.0.2.9")
	l.Flush(context.Background())
	if r := st.rows[fmt.Sprintf("%d expired 99999 192.0.2.9", at.Unix())]; r.Hits != 1 {
		t.Errorf("next hour: %+v", r)
	}
}

// The addresses of one IPv6 /64 are one row: a single subscriber cannot use
// up the hour.
func TestIPv6IsCountedByNetwork(t *testing.T) {
	st := &fakeStore{}
	l := opened(st, fakeGeo{})
	at := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return at }
	for i := range 20000 {
		l.Add("unknown_line", 0, fmt.Sprintf("2001:db8:1:2::%x", i+1))
	}
	l.Add("unknown_line", 0, "2001:db8:1:3::1")
	l.Add("unknown_line", 0, "::ffff:192.0.2.7") // IPv4 in IPv6 clothes is the IPv4 address
	l.Flush(context.Background())
	if len(st.rows) != 3 {
		t.Fatalf("rows: %d", len(st.rows))
	}
	r := st.rows[fmt.Sprintf("%d unknown_line 0 2001:db8:1:2::/64", at.Unix())]
	if r.Hits != 20000 || r.ASN != 64500 || r.Country != "DE" {
		t.Errorf("the /64: %+v", r)
	}
	if _, ok := st.rows[fmt.Sprintf("%d unknown_line 0 192.0.2.7", at.Unix())]; !ok {
		t.Errorf("mapped IPv4: %+v", st.rows)
	}
	if Host("2001:db8:1:2::/64") != "2001:db8:1:2::" || Host("192.0.2.7") != "192.0.2.7" {
		t.Error("Host")
	}
}

// Rows the hour had before a restart count towards its cap once: a row that
// comes again is itself, a new one is over the cap.
func TestCapAfterRestart(t *testing.T) {
	at := time.Now().UTC()
	st := &fakeStore{}
	for i := range MaxPerHour - lineReserve {
		st.known = append(st.known, store.Refusal{Reason: "unknown_line", IP: fmt.Sprintf("198.51.%d.%d", i/250, i%250)})
	}
	for i := range lineReserve - 1 {
		st.known = append(st.known, store.Refusal{Reason: "expired", Line: int64(i + 1), IP: "192.0.2.9"})
	}
	st.known = append(st.known, store.Refusal{Reason: "unknown_line"}) // what was over the cap is no row of its own
	l := New(st, nil, nil)
	l.now = func() time.Time { return at }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()
	for l.state.Load() != stateOpen {
		time.Sleep(time.Millisecond)
	}
	for range 3 { // known rows, again and again: still themselves
		l.Add("unknown_line", 0, "198.51.0.0")
		l.Add("expired", 1, "192.0.2.9")
	}
	l.Add("expired", 70001, "192.0.2.1") // the last free row
	l.Add("expired", 70002, "192.0.2.2") // over the cap
	l.Add("unknown_line", 0, "203.0.113.1")
	cancel()
	<-done // the last flush
	hour := at.Truncate(time.Hour).Unix()
	want := map[string]int64{
		fmt.Sprintf("%d unknown_line 0 198.51.0.0", hour): 3,
		fmt.Sprintf("%d expired 1 192.0.2.9", hour):       3,
		fmt.Sprintf("%d expired 70001 192.0.2.1", hour):   1,
		fmt.Sprintf("%d expired 0 ", hour):                1,
		fmt.Sprintf("%d unknown_line 0 ", hour):           1,
	}
	if len(st.rows) != len(want) {
		t.Fatalf("rows: %+v", st.rows)
	}
	for k, n := range want {
		if st.rows[k].Hits != n {
			t.Errorf("%s: %d hits, want %d", k, st.rows[k].Hits, n)
		}
	}
}

// Nothing is kept when nothing writes: before Run, and after the panel
// moved away or closed.
func TestNothingPilesUpWithoutRun(t *testing.T) {
	st := &fakeStore{}
	l := New(st, nil, nil)
	at := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return at }
	flood := func() {
		for h := range 48 {
			for i := range 12000 {
				l.Add("unknown_line", int64(i%3), fmt.Sprintf("198.%d.%d.%d", h, i/250, i%250))
			}
			at = at.Add(time.Hour)
		}
	}
	flood()
	if n := l.pendingKeys(); n != 0 {
		t.Fatalf("%d keys kept without Run", n)
	}
	// Running, but the writes never come (a database that hangs): bounded.
	l.state.Store(stateOpen)
	flood()
	if n := l.pendingKeys(); n == 0 || n > maxPending+pendingMargin {
		t.Fatalf("%d keys waiting, bound %d", n, maxPending+pendingMargin)
	}
	l.Stop() // moved away
	if n := l.pendingKeys(); n != 0 {
		t.Fatalf("%d keys kept after Stop", n)
	}
	flood()
	l.Flush(context.Background())
	if n := l.pendingKeys(); n != 0 || len(st.rows) != 0 {
		t.Fatalf("after Stop: %d keys, %d rows", n, len(st.rows))
	}
	// Run after Stop does not open it again.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l.Run(ctx)
	l.Add("expired", 1, "192.0.2.1")
	if l.pendingKeys() != 0 {
		t.Error("Run opened a stopped log")
	}
}

// What is refused while the web server shuts down is still written by Close.
func TestCloseWritesTheRest(t *testing.T) {
	st := &fakeStore{}
	l := New(st, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()
	for l.state.Load() != stateOpen {
		time.Sleep(time.Millisecond)
	}
	l.Add("expired", 1, "192.0.2.1")
	cancel()
	<-done
	l.Add("expired", 1, "192.0.2.1") // the server is still answering
	l.Close(context.Background())
	l.Add("expired", 1, "192.0.2.1") // too late
	l.Close(context.Background())
	if st.hits() != 2 || l.pendingKeys() != 0 {
		t.Errorf("hits %d, waiting %d", st.hits(), l.pendingKeys())
	}
}

// While the database is away nothing piles up.
func TestFailedWriteIsDropped(t *testing.T) {
	st := &fakeStore{err: errors.New("down")}
	l := opened(st, nil)
	l.Add("expired", 1, "192.0.2.1")
	l.Flush(context.Background())
	if n := l.pendingKeys(); n != 0 {
		t.Errorf("%d counts kept", n)
	}
}

func TestOddAddresses(t *testing.T) {
	st := &fakeStore{}
	l := opened(st, nil)
	long := make([]byte, 500)
	for i := range long {
		long[i] = 'a'
	}
	l.Add("expired", 1, string(long))
	l.Add("", 1, "192.0.2.1") // no reason: nothing
	l.Add("expired", 1, "")   // no address: a check inside the panel, not a request
	l.Flush(context.Background())
	for _, r := range st.rows {
		if len(r.IP) != maxIP {
			t.Errorf("address of %d bytes", len(r.IP))
		}
	}
	if len(st.rows) != 1 {
		t.Errorf("rows: %d", len(st.rows))
	}
}
