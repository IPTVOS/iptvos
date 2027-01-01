package channel

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// raceRunner refuses the second connection when full, and counts.
type raceRunner struct {
	Runner
	full bool
	open atomic.Int32
	lost atomic.Int32
}

func (r *raceRunner) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	if r.full && Racing(ctx) {
		return &source.Error{Kind: source.KindTransient, Err: ErrNoConnection}
	}
	r.open.Add(1)
	defer r.open.Add(-1)
	err := r.Runner.Run(ctx, spec, stall, sink)
	if errors.Is(context.Cause(ctx), ErrLostRace) {
		r.lost.Add(1)
	}
	return err
}

func TestRace(t *testing.T) {
	t.Parallel()
	after := func(d time.Duration, h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.(http.Flusher).Flush()
			select {
			case <-time.After(d):
				h(w, r)
			case <-r.Context().Done():
			}
		}
	}
	live := func() http.HandlerFunc { return tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond) }
	never := func(w http.ResponseWriter, r *http.Request) { w.(http.Flusher).Flush(); <-r.Context().Done() }
	for _, c := range []struct {
		name         string
		main, backup http.HandlerFunc
		off, full    bool
		plays        int
		within       time.Duration
		backupOpened int32
		lost         int32
	}{
		{name: "both good: the backup is not opened", main: live(), backup: live(), plays: 0, within: 300 * time.Millisecond},
		{name: "silent main", main: never, backup: live(), plays: 1, within: 700 * time.Millisecond, backupOpened: 1, lost: 1},
		{name: "slow main, slower backup", main: after(500*time.Millisecond, live()), backup: after(2*time.Second, live()), plays: 0, within: time.Second, backupOpened: 1, lost: 1},
		{name: "main ends while the backup connects", main: after(400*time.Millisecond, func(http.ResponseWriter, *http.Request) {}), backup: after(500*time.Millisecond, live()), plays: 1, within: 1200 * time.Millisecond, backupOpened: 1},
		{name: "no free connection", main: after(700*time.Millisecond, live()), backup: live(), full: true, plays: 0, within: 1200 * time.Millisecond},
		{name: "off", main: after(700*time.Millisecond, live()), backup: live(), off: true, plays: 0, within: 1200 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			m := httptest.NewServer(c.main)
			defer m.Close()
			b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); c.backup(w, r) }))
			defer b.Close()
			rd := &raceRunner{Runner: source.NewReader(), full: c.full}
			tm := fast()
			tm.RaceAfter, tm.RacePicture, tm.RaceGrace = 200*time.Millisecond, 400*time.Millisecond, 100*time.Millisecond
			ch := Start(context.Background(), Config{ID: "t", Race: !c.off, Sources: []source.Spec{{URL: m.URL}, {URL: b.URL}}}, tm, rd, nil)
			defer ch.Stop()
			began := time.Now()
			_, release, err := ch.Attach(context.Background(), 8*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if d := time.Since(began); d > c.within+500*time.Millisecond {
				t.Errorf("the picture came after %v", d)
			}
			time.Sleep(300 * time.Millisecond) // the other one is closed by then
			if s := ch.Status(); s.ActiveSource != c.plays {
				t.Errorf("source %d plays, want %d", s.ActiveSource, c.plays)
			}
			if hits.Load() != c.backupOpened || rd.open.Load() != 1 || rd.lost.Load() != c.lost {
				t.Errorf("backup opened %d times, %d sources open, %d lost", hits.Load(), rd.open.Load(), rd.lost.Load())
			}
		})
	}
}
