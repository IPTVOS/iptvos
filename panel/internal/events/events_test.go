package events

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type fakeStore struct {
	rows    map[int64]store.StreamEvent
	next    int64
	adds    int // statements
	updates int
	fail    error
	open    []store.StreamEvent
}

func (f *fakeStore) AddStreamEvents(_ context.Context, evs []*store.StreamEvent) error {
	if f.fail != nil {
		return f.fail
	}
	f.adds++
	for _, e := range evs {
		f.next++
		e.ID = f.next
		f.rows[e.ID] = *e
	}
	return nil
}

func (f *fakeStore) UpdateStreamEvents(_ context.Context, evs []*store.StreamEvent) ([]int64, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	f.updates++
	var gone []int64
	for _, e := range evs {
		if _, ok := f.rows[e.ID]; !ok {
			gone = append(gone, e.ID)
			continue
		}
		f.rows[e.ID] = *e
	}
	return gone, nil
}

func (f *fakeStore) OpenStreamEvents(context.Context) ([]store.StreamEvent, error) {
	return f.open, nil
}
func (f *fakeStore) TrimStreamEvents(context.Context, int) (int64, error) { return 0, nil }

func newTest() (*Recorder, *fakeStore, *time.Time) {
	st := &fakeStore{rows: map[int64]store.StreamEvent{}}
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	r := New(st, nil)
	r.now = func() time.Time { return now }
	return r, st, &now
}

// A channel that flaps is one row whose count goes up; one that comes back
// after a long time is a new row.
func TestFlappingIsOneRow(t *testing.T) {
	r, st, now := newTest()
	ctx := context.Background()
	k := Key{Kind: Down, Stream: 7, Server: 2}
	for i := 0; i < 5; i++ {
		r.Begin(Event{Key: k, Provider: 3, Detail: "connection refused"})
		r.Begin(Event{Key: k}) // said again while it lasts: nothing
		*now = now.Add(time.Minute)
		r.End(k, time.Time{})
		*now = now.Add(time.Minute)
		r.Flush(ctx)
	}
	if len(st.rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(st.rows))
	}
	row := st.rows[1]
	if row.Hits != 5 || row.Open || row.Ended == nil || row.Provider != 3 || row.Severity != Critical {
		t.Fatalf("row = %+v", row)
	}
	if got := row.Last.Sub(row.First); got != 9*time.Minute {
		t.Fatalf("spans %v", got)
	}
	// quiet for longer than Flap: forgotten, and the next time is a new row
	*now = now.Add(Flap + time.Minute)
	r.Flush(ctx)
	if r.tracked() != 0 {
		t.Fatalf("still tracked: %d", r.tracked())
	}
	r.Begin(Event{Key: k})
	r.Flush(ctx)
	if len(st.rows) != 2 || !st.rows[2].Open || st.rows[2].Hits != 1 {
		t.Fatalf("rows = %+v", st.rows)
	}
}

// Nothing changed: nothing is written.
func TestNoWriteWithoutChange(t *testing.T) {
	r, st, _ := newTest()
	ctx := context.Background()
	for i := int64(1); i <= 100; i++ {
		r.Begin(Event{Key: Key{Kind: Backup, Stream: i, Server: 1}})
	}
	r.Flush(ctx)
	if st.adds != 1 || st.updates != 0 {
		t.Fatalf("adds %d updates %d, want one statement", st.adds, st.updates)
	}
	for n := 0; n < 10; n++ { // the servers report the same again and again
		for i := int64(1); i <= 100; i++ {
			r.Begin(Event{Key: Key{Kind: Backup, Stream: i, Server: 1}})
		}
		r.Flush(ctx)
	}
	if st.adds != 1 || st.updates != 0 {
		t.Fatalf("adds %d updates %d after reports without change", st.adds, st.updates)
	}
}

// What the database did not take is written with the next flush.
func TestFailedWriteIsKept(t *testing.T) {
	r, st, _ := newTest()
	ctx := context.Background()
	st.fail = errors.New("no connection")
	r.Begin(Event{Key: Key{Kind: Frozen, Stream: 1, Server: 1}})
	r.Flush(ctx)
	if len(st.rows) != 0 {
		t.Fatal("written although the database failed")
	}
	st.fail = nil
	r.Flush(ctx)
	if len(st.rows) != 1 {
		t.Fatalf("rows = %d", len(st.rows))
	}
}

// Problems open when the panel stopped: one a report shows again keeps its
// row and its start; one no report shows within the grace time is closed.
// Until then none of them counts as there now.
func TestAdoptAfterRestart(t *testing.T) {
	r, st, now := newTest()
	ctx := context.Background()
	began := now.Add(-time.Hour)
	st.rows[1] = store.StreamEvent{ID: 1, Kind: Down, Severity: Critical, Stream: 1, Server: 1, Hits: 2, First: began, Last: began, Open: true}
	st.rows[2] = store.StreamEvent{ID: 2, Kind: Down, Severity: Critical, Stream: 2, Server: 1, Hits: 1, First: began, Last: began, Open: true}
	st.next = 2
	st.open = []store.StreamEvent{st.rows[1], st.rows[2]}
	r.adopt(ctx)
	if n := len(r.Open()); n != 0 {
		t.Fatalf("%d problems count as there before any report", n)
	}
	*now = now.Add(20 * time.Second)
	r.Begin(Event{Key: Key{Kind: Down, Stream: 1, Server: 1}})
	if n := len(r.Open()); n != 1 {
		t.Fatalf("open = %d, want the confirmed one", n)
	}
	r.Flush(ctx)
	if st.rows[1].Hits != 2 || !st.rows[1].Open || !st.rows[2].Open {
		t.Fatalf("changed too early: %+v", st.rows)
	}
	*now = now.Add(adoptGrace)
	r.Flush(ctx)
	if !st.rows[1].Open || st.rows[2].Open || st.rows[2].Ended == nil || len(st.rows) != 2 {
		t.Fatalf("after the grace time: %+v", st.rows)
	}
}

// The list was emptied (or a backup restored): an open problem gets a new
// row, a closed one is not written again.
func TestRowGone(t *testing.T) {
	r, st, now := newTest()
	ctx := context.Background()
	a, b := Key{Kind: Down, Stream: 1, Server: 1}, Key{Kind: Down, Stream: 2, Server: 1}
	r.Begin(Event{Key: a})
	r.Begin(Event{Key: b})
	r.Flush(ctx)
	delete(st.rows, 1)
	delete(st.rows, 2)
	*now = now.Add(time.Minute)
	r.End(a, time.Time{})
	r.Begin(Event{Key: Key{Kind: Down, Stream: 3, Server: 1}})
	r.End(b, time.Time{})
	r.Begin(Event{Key: b})
	r.Flush(ctx)
	r.Flush(ctx)
	var open, closed int
	for _, row := range st.rows {
		if row.Open {
			open++
		} else {
			closed++
		}
	}
	if open != 2 || closed != 0 {
		t.Fatalf("open %d closed %d: %+v", open, closed, st.rows)
	}
}

// A server that went away ends its channels' problems, not its own.
func TestEndServer(t *testing.T) {
	r, st, _ := newTest()
	ctx := context.Background()
	r.Begin(Event{Key: Key{Kind: Down, Stream: 1, Server: 1}})
	r.Begin(Event{Key: Key{Kind: Down, Stream: 1, Server: 2}})
	r.Begin(Event{Key: Key{Kind: ServerAway, Server: 1}})
	r.EndServer(1, time.Time{})
	r.Flush(ctx)
	for _, row := range st.rows {
		want := !(row.Server == 1 && row.Stream != 0)
		if row.Open != want {
			t.Fatalf("%+v: open = %v", row, row.Open)
		}
	}
}

// Moments are counted, and a server's words never carry access data or addresses.
func TestNoteAndDetail(t *testing.T) {
	r, st, _ := newTest()
	ctx := context.Background()
	k := Key{Kind: Restart, Stream: 4, Server: 1}
	r.Note(Event{Key: k, Detail: "http://feed.example/live/someuser/somepass/12.ts from 203.0.113.9: 403"}, 3)
	r.Note(Event{Key: k}, 2)
	r.Flush(ctx)
	row := st.rows[1]
	if row.Hits != 5 || row.Open || row.Severity != Info {
		t.Fatalf("%+v", row)
	}
	for _, bad := range []string{"someuser", "somepass", "203.0.113.9"} {
		if strings.Contains(row.Detail, bad) {
			t.Fatalf("detail keeps %q: %s", bad, row.Detail)
		}
	}
}

// The memory is bounded.
func TestBounded(t *testing.T) {
	r, _, _ := newTest()
	for i := int64(1); i <= maxTracked+50; i++ {
		r.Begin(Event{Key: Key{Kind: Down, Stream: i, Server: 1}})
	}
	if r.tracked() != maxTracked || r.dropped != 50 {
		t.Fatalf("tracked %d dropped %d", r.tracked(), r.dropped)
	}
}

// Begin and Note are called with the stream engine's lock held: they keep the
// detail as it is, and only Flush scrubs it, with no lock held.
func TestDetailIsScrubbedByFlush(t *testing.T) {
	was, calls := clean, 0
	defer func() { clean = was }()
	r, fs, _ := newTest()
	clean = func(s string) string {
		calls++
		if !r.mu.TryLock() {
			t.Error("scrubbed with the lock held")
		} else {
			r.mu.Unlock()
		}
		return was(s)
	}
	r.Begin(Event{Key: Key{Kind: Down, Stream: 1}, Detail: "open http://u:secret7@feed.example/live/u/secret7/1.ts from 192.0.2.7"})
	r.Note(Event{Key: Key{Kind: Restart, Stream: 1}, Detail: "password=secret7"}, 1)
	r.Note(Event{Key: Key{Kind: Restart, Stream: 1}, Detail: "password=secret7"}, 1)
	if calls != 0 {
		t.Fatalf("scrubbed %d times before the flush", calls)
	}
	r.Flush(context.Background())
	if calls != 2 {
		t.Errorf("scrubbed %d times, want once per row", calls)
	}
	if len(fs.rows) != 2 {
		t.Fatalf("%d rows", len(fs.rows))
	}
	for _, row := range fs.rows {
		if strings.Contains(row.Detail, "secret7") || strings.Contains(row.Detail, "192.0.2.7") || row.Detail == "" {
			t.Errorf("written: %q", row.Detail)
		}
	}
}
