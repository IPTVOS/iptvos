package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// liveSource is a source that can be switched off (502) and counts its
// requests and the most connections open at once.
type liveSource struct {
	*httptest.Server
	up        atomic.Bool
	hits      atomic.Int32
	open, max atomic.Int32
	mu        sync.Mutex
	stop      chan struct{}
}

func newLiveSource(t *testing.T, base int64) *liveSource {
	s := &liveSource{stop: make(chan struct{})}
	s.up.Store(true)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		if !s.up.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if n := s.open.Add(1); n > s.max.Load() {
			s.max.Store(n)
		}
		defer s.open.Add(-1)
		s.mu.Lock()
		stop := s.stop
		s.mu.Unlock()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			select {
			case <-stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		tstest.Serve(&tstest.Gen{Base: base}, -1, 4*time.Millisecond)(w, r.WithContext(ctx))
	}))
	t.Cleanup(func() { s.down(); s.Close() })
	return s
}

// down ends the source's connections and refuses new ones.
func (s *liveSource) down() {
	s.up.Store(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.stop)
	s.stop = make(chan struct{})
}

func (s *liveSource) spec() source.Spec { return source.Spec{URL: s.URL} }

func cfgOf(list ...source.Spec) Config { return Config{ID: "t", Sources: list} }

// TestSetSourcesKeepsPlaying: backups added, reordered and removed while the
// main source plays do not touch its connection or the output; the next
// failover uses the new list.
func TestSetSourcesKeepsPlaying(t *testing.T) {
	main, b1, b2 := newLiveSource(t, 1000), newLiveSource(t, 5_000_000), newLiveSource(t, 9_000_000)
	c := Start(context.Background(), cfgOf(main.spec()), fast(), source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan []byte)
	go func() { done <- readFor(t, r, 2500*time.Millisecond) }()
	for _, list := range [][]source.Spec{{main.spec(), b1.spec()}, {main.spec(), b2.spec(), b1.spec()}, {main.spec(), b2.spec()}} {
		if !c.SetSources(cfgOf(list...)) {
			t.Fatal("the playing source is in the list: it must be taken over")
		}
		if got := c.Config().Sources; len(got) != len(list) || len(c.Status().BreakerOpen) != len(list) {
			t.Fatalf("sources %+v", got)
		}
		time.Sleep(150 * time.Millisecond)
	}
	if main.hits.Load() != 1 || b1.hits.Load()+b2.hits.Load() != 0 || c.Status().Joints != 0 || c.Status().ActiveSource != 0 {
		t.Fatalf("the change touched the running source: %d requests, %+v", main.hits.Load(), c.Status())
	}
	main.down()
	waitFor(t, "the new backup", func() bool { return c.Status().ActiveSource == 1 && b2.hits.Load() > 0 })
	if b1.hits.Load() != 0 {
		t.Fatal("a removed backup was used")
	}
	out := <-done
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatalf("the viewer's stream: %v", err)
	}
	if r.Skips != 0 {
		t.Fatalf("the viewer skipped %d times", r.Skips)
	}
}

// TestSetSourcesWhileOnBackup: the playing backup keeps its connection when
// it moves in the list; as the first of the list it is the primary (nothing
// is tried beside it), below a new primary it hands over to that one.
func TestSetSourcesWhileOnBackup(t *testing.T) {
	main, backup, other := newLiveSource(t, 1000), newLiveSource(t, 5_000_000), newLiveSource(t, 9_000_000)
	main.down()
	tm := fast()
	tm.PrimaryRetry, tm.FailStreak = 150*time.Millisecond, 1_000_000
	c := Start(context.Background(), cfgOf(main.spec(), backup.spec()), tm, source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	waitFor(t, "the backup", func() bool { return c.Status().ActiveSource == 1 })
	if st := c.Status(); st.FailedSource != 0 || st.LastFailure == "" {
		t.Fatalf("%+v", st)
	}
	if !c.SetSources(cfgOf(backup.spec(), main.spec())) {
		t.Fatal("reordered: not taken over")
	}
	if st := c.Status(); st.ActiveSource != 0 || st.FailedSource != 1 || st.SourceErrors[1] == "" || st.SourceErrors[0] != "" {
		t.Fatalf("after the reorder the playing source is the first and the failure is the second's: %+v", st)
	}
	time.Sleep(200 * time.Millisecond) // an attempt that was under way
	was := main.hits.Load()
	time.Sleep(500 * time.Millisecond)
	if main.hits.Load() != was || backup.hits.Load() != 1 {
		t.Fatalf("a source was tried beside the playing primary: %d → %d", was, main.hits.Load())
	}
	if !c.SetSources(cfgOf(other.spec(), backup.spec())) {
		t.Fatal("a new primary above the playing source: not taken over")
	}
	if st := c.Status(); st.ActiveSource != 1 || st.LastFailure != "" {
		t.Fatalf("the source that failed is gone from the list: %+v", st)
	}
	waitFor(t, "the new primary", func() bool { return c.Status().ActiveSource == 0 && other.hits.Load() == 1 })
	if backup.hits.Load() != 1 {
		t.Fatalf("the backup was opened %d times", backup.hits.Load())
	}
}

// TestSetSourcesRefused: a list with new sources but without the one being
// read is not taken and nothing changes.
func TestSetSourcesRefused(t *testing.T) {
	main, b, other := newLiveSource(t, 1000), newLiveSource(t, 5000), newLiveSource(t, 9000)
	c := Start(context.Background(), cfgOf(main.spec(), b.spec()), fast(), source.NewReader(), nil)
	defer c.Stop()
	waitFor(t, "the main source", func() bool { return c.Status().ActiveSource == 0 })
	for _, list := range [][]source.Spec{{other.spec()}, {other.spec(), b.spec()}, {}} {
		if c.SetSources(cfgOf(list...)) {
			t.Fatalf("taken over: %+v", list)
		}
	}
	if len(c.Config().Sources) != 2 || c.Status().ActiveSource != 0 {
		t.Fatalf("%+v", c.Status())
	}
	// Direct Source reads the first source only: its backups never matter
	d := Start(context.Background(), Config{ID: "d", Sources: []source.Spec{main.spec(), b.spec()}, Options: Options{DirectSource: true}}, fast(), source.NewReader(), nil)
	defer d.Stop()
	if !d.SetSources(cfgOf(main.spec())) || len(d.Config().Sources) != 1 {
		t.Fatal("a direct source's backup removed: not taken over")
	}
	if d.SetSources(cfgOf(b.spec(), main.spec())) {
		t.Fatal("a direct source's first source changed: taken over")
	}
}

// TestSetSourcesOtherHeaders: another user agent, cookie or header of the
// source being read leaves its connection alone; the next connect uses it.
func TestSetSourcesOtherHeaders(t *testing.T) {
	var mu sync.Mutex
	var agents []string
	cut := make(chan struct{})
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		agents = append(agents, r.UserAgent()+"|"+r.Header.Get("Cookie")+"|"+r.Header.Get("X-Key"))
		mu.Unlock()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			select {
			case <-cut:
				cancel()
			case <-ctx.Done():
			}
		}()
		tstest.Serve(&tstest.Gen{Base: 1000}, -1, 4*time.Millisecond)(w, r.WithContext(ctx))
	}))
	defer src.Close()
	seen := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), agents...) }
	was := source.Spec{URL: src.URL, UserAgent: "Player/1", Headers: map[string]string{"Referer": "http://ref.example/"}}
	c := Start(context.Background(), cfgOf(was), fast(), source.NewReader(), nil)
	defer c.Stop()
	defer c.Hold()()
	waitFor(t, "the source", func() bool { return c.Status().ActiveSource == 0 })
	now := source.Spec{URL: src.URL, UserAgent: "Player/2", Cookie: "a=1", Headers: map[string]string{"X-Key": "k"}}
	if !c.SetSources(cfgOf(now)) || c.Config().Sources[0].UserAgent != "Player/2" {
		t.Fatal("other headers of the playing source: not taken over")
	}
	time.Sleep(300 * time.Millisecond)
	if got := seen(); len(got) != 1 || c.Status().ActiveSource != 0 {
		t.Fatalf("the running connection was touched: %q", got)
	}
	close(cut)
	waitFor(t, "the next connect", func() bool { return len(seen()) > 1 })
	if got := seen()[1]; got != "Player/2|a=1|k" {
		t.Fatalf("the next connect sent %q", got)
	}
}

// TestSetSourcesLeavesPlayingOut: the source being read was taken out of the
// list and the rest stayed (its provider was disabled, the main source was
// removed): the channel goes on with the first that is left, its viewers stay.
func TestSetSourcesLeavesPlayingOut(t *testing.T) {
	main, b1, b2 := newLiveSource(t, 1000), newLiveSource(t, 5_000_000), newLiveSource(t, 9_000_000)
	c := Start(context.Background(), cfgOf(main.spec(), b1.spec(), b2.spec()), fast(), source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan []byte)
	go func() { done <- readFor(t, r, 1500*time.Millisecond) }()
	waitFor(t, "the main source", func() bool { return c.Status().ActiveSource == 0 })
	if !c.SetSources(cfgOf(b1.spec(), b2.spec())) {
		t.Fatal("not taken over")
	}
	waitFor(t, "the first that is left", func() bool { return c.Status().ActiveSource == 0 && b1.hits.Load() == 1 && main.open.Load() == 0 })
	if st := c.Status(); st.Failures != 0 || st.LastFailure != "" || b2.hits.Load() != 0 {
		t.Fatalf("a removed source is no failure: %+v", st)
	}
	if _, err := tstest.Check(<-done, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatalf("the viewer's stream: %v", err)
	}
}

// TestSetSourcesWhileDown: a channel whose every source is down plays a
// backup added now at once, not after the breaker's wait.
func TestSetSourcesWhileDown(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	defer dead.Close()
	b := newLiveSource(t, 1000)
	c := Start(context.Background(), cfgOf(source.Spec{URL: dead.URL}), fast(), source.NewReader(), nil)
	defer c.Stop()
	defer c.Hold()()
	waitFor(t, "the breaker", func() bool { return c.Status().BreakerOpen[0] })
	if !c.SetSources(cfgOf(source.Spec{URL: dead.URL}, b.spec())) {
		t.Fatal("not taken over")
	}
	start := time.Now()
	waitFor(t, "the new backup", func() bool { return c.Status().ActiveSource == 1 })
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("after %v", d)
	}
}

// TestSetSourcesConcurrent: lists that keep changing while sources fail and
// come back never end the channel or mix the sources up (run with -race).
func TestSetSourcesConcurrent(t *testing.T) {
	main, a, b := newLiveSource(t, 1000), newLiveSource(t, 5_000_000), newLiveSource(t, 9_000_000)
	tm := fast()
	tm.PrimaryRetry, tm.FailStreak = 20*time.Millisecond, 1_000_000
	c := Start(context.Background(), cfgOf(main.spec(), a.spec(), b.spec()), tm, source.NewReader(), nil)
	defer c.Stop()
	defer c.Hold()()
	lists := []Config{cfgOf(main.spec(), a.spec(), b.spec()), cfgOf(b.spec(), main.spec(), a.spec()),
		cfgOf(a.spec(), main.spec()), cfgOf(main.spec(), b.spec()), cfgOf(main.spec())}
	end := time.Now().Add(3 * time.Second)
	for i := 0; time.Now().Before(end); i++ {
		c.SetSources(lists[i%len(lists)])
		st := c.Status()
		if n := len(c.Config().Sources); st.ActiveSource >= n+2 {
			t.Fatalf("source %d of %d", st.ActiveSource, n)
		}
		switch i % 40 {
		case 10:
			main.down()
		case 30:
			main.up.Store(true)
		}
		time.Sleep(10 * time.Millisecond)
	}
	main.up.Store(true)
	if !c.SetSources(lists[0]) {
		t.Fatal("the full list holds every source that can play")
	}
	waitFor(t, "a source plays", func() bool { return c.Status().ActiveSource >= 0 })
}

// oneConnection refuses to return to the primary while busy is set, like
// the agent when the provider has no free connection.
type oneConnection struct {
	Runner
	busy    atomic.Bool
	refused atomic.Int32
}

func (o *oneConnection) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	if Returning(ctx) && o.busy.Load() {
		o.refused.Add(1)
		return &source.Error{Kind: source.KindTransient, Err: ErrNoConnection}
	}
	return o.Runner.Run(ctx, spec, stall, sink)
}

// TestReturnWaitsForConnection: without a free provider connection the
// primary is not tried beside the backup, which plays on; when a connection
// is free it comes back as ever, and when the backup ends it is the next
// source tried, before a lower backup.
func TestReturnWaitsForConnection(t *testing.T) {
	setup := func(t *testing.T) (main, b1, b2 *liveSource, o *oneConnection, c *Channel) {
		main, b1, b2 = newLiveSource(t, 1000), newLiveSource(t, 5_000_000), newLiveSource(t, 9_000_000)
		main.down()
		tm := fast()
		tm.PrimaryRetry, tm.FailStreak = 100*time.Millisecond, 1_000_000
		o = &oneConnection{Runner: source.NewReader()}
		o.busy.Store(true)
		c = Start(context.Background(), cfgOf(main.spec(), b1.spec(), b2.spec()), tm, o, nil)
		t.Cleanup(c.Stop)
		t.Cleanup(c.Hold())
		waitFor(t, "the backup", func() bool { return c.Status().ActiveSource == 1 })
		main.up.Store(true)
		was := main.hits.Load()
		waitFor(t, "refused attempts", func() bool { return o.refused.Load() >= 3 })
		if main.hits.Load() != was || c.Status().ActiveSource != 1 || b1.hits.Load() != 1 {
			t.Fatalf("the primary was opened without a connection: %+v", c.Status())
		}
		return
	}
	t.Run("a connection gets free", func(t *testing.T) {
		_, b1, _, o, c := setup(t)
		o.busy.Store(false)
		waitFor(t, "the primary", func() bool { return c.Status().ActiveSource == 0 })
		if b1.hits.Load() != 1 {
			t.Fatal("the backup was cut before the primary was back")
		}
	})
	t.Run("the backup ends", func(t *testing.T) {
		_, b1, b2, _, c := setup(t)
		b1.down()
		waitFor(t, "the primary", func() bool { return c.Status().ActiveSource == 0 })
		if b1.hits.Load() != 1 || b2.hits.Load() != 0 {
			t.Fatalf("the primary was not the next source: backup %d, second backup %d", b1.hits.Load(), b2.hits.Load())
		}
	})
}

// A backup that plays longer than MinPlay but ends more often than every
// PrimaryRetry does not put the primary's next attempt off.
func TestPrimaryTriedWhileBackupKeepsEnding(t *testing.T) {
	primary := newLiveSource(t, 9_000_000)
	primary.up.Store(false)
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 350*time.Millisecond)
		defer cancel()
		tstest.Serve(&tstest.Gen{Base: 100}, -1, 4*time.Millisecond)(w, r.WithContext(ctx))
	}))
	defer backup.Close()
	tm := fast()
	tm.PrimaryRetry = 600 * time.Millisecond
	c := Start(context.Background(), cfgOf(primary.spec(), source.Spec{URL: backup.URL}), tm, source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	waitFor(t, "the backup", func() bool { return c.Status().ActiveSource == 1 })
	primary.up.Store(true)
	waitFor(t, "the primary to come back", func() bool { return c.Status().ActiveSource == 0 })
}

// A running channel takes over whether the backup may be opened early.
func TestSetSourcesRace(t *testing.T) {
	two := []source.Spec{{URL: "http://192.0.2.1/1.ts"}, {URL: "http://192.0.2.1/2.ts"}}
	c := &Channel{cfg: Config{ID: "c1", Sources: two, Race: true}, src: make([]sourceState, 2)}
	c.orig = c.cfg
	if cfg := (Config{ID: "c1", Sources: two}); !c.SetSources(cfg) || c.races() || c.Config().Race {
		t.Error("the early backup stays on")
	}
}
