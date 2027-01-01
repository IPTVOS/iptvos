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
	base  int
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

func (f *fakeStore) RefusalHourRows(context.Context, time.Time) (int, error) { return f.base, nil }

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
	l := New(st, fakeGeo{}, nil)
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
// counted per reason, without line and address, and nothing is lost.
func TestHourCap(t *testing.T) {
	st := &fakeStore{}
	l := New(st, nil, nil)
	at := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return at }
	const extra = 2500
	for i := range MaxPerHour + extra {
		l.Add("unknown_line", 0, fmt.Sprintf("2001:db8::%x", i))
	}
	l.Add("unknown_line", 0, "2001:db8::1") // a row of the hour is still counted as itself
	l.Add("expired", 9, "192.0.2.9")        // over the cap: its reason only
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
	if r := st.rows[fmt.Sprintf("%d unknown_line 0 2001:db8::1", hour)]; r.Hits != 2 {
		t.Errorf("a known row: %+v", r)
	}
	if st.hits() != MaxPerHour+extra+2 {
		t.Errorf("hits: %d", st.hits())
	}
	for _, n := range st.calls {
		if n > batch {
			t.Errorf("a statement of %d rows", n)
		}
	}
	// the next hour starts again
	at = at.Add(time.Hour)
	l.Add("expired", 9, "192.0.2.9")
	l.Flush(context.Background())
	if r := st.rows[fmt.Sprintf("%d expired 9 192.0.2.9", at.Unix())]; r.Hits != 1 {
		t.Errorf("next hour: %+v", r)
	}
}

// Rows the hour had before a restart count towards its cap.
func TestCapAfterRestart(t *testing.T) {
	st := &fakeStore{base: MaxPerHour - 1}
	l := New(st, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()
	for l.baseRows() == 0 {
		time.Sleep(time.Millisecond)
	}
	l.Add("expired", 1, "192.0.2.1")
	l.Add("expired", 2, "192.0.2.2")
	cancel()
	<-done // the last flush
	if len(st.rows) != 2 || st.hits() != 2 {
		t.Fatalf("rows: %+v", st.rows)
	}
	n := 0
	for _, r := range st.rows {
		if r.Line == 0 {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d rows over the cap, want 1", n)
	}
}

// While the database is away nothing piles up.
func TestFailedWriteIsDropped(t *testing.T) {
	st := &fakeStore{err: errors.New("down")}
	l := New(st, nil, nil)
	l.Add("expired", 1, "192.0.2.1")
	l.Flush(context.Background())
	l.mu.Lock()
	n := len(l.pending)
	l.mu.Unlock()
	if n != 0 {
		t.Errorf("%d counts kept", n)
	}
}

func TestLongAddress(t *testing.T) {
	st := &fakeStore{}
	l := New(st, nil, nil)
	long := make([]byte, 500)
	for i := range long {
		long[i] = 'a'
	}
	l.Add("expired", 1, string(long))
	l.Add("", 1, "192.0.2.1") // no reason: nothing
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
