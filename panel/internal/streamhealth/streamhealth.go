// Package streamhealth keeps a health record per channel – passively, it
// never opens a provider connection on its own:
//
//   - running channels are marked working every minute (from the stream
//     servers' reports, no extra connection),
//   - failed sources the stream servers report are counted,
//   - a channel with many failures within the window is reported unstable,
//   - a manual check of one channel (Live Streams › Check source) is stored
//     as working / not working,
//   - quality problems the stream servers see in running channels (frozen,
//     no audio, looping, low bitrate) are kept per channel and notified
//     (quality.go).
//
// After deadAfter failures in a row a channel counts as not working and the
// team is notified.
package streamhealth

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	deadAfter   = 3
	cycleEvery  = 5 * time.Minute
	runningScan = time.Minute
)

type Service struct {
	st     *store.Store
	set    *settings.Service
	log    *i18n.Logger
	notify *notify.Service

	engine atomic.Pointer[RunningEngine] // the stream engine (#82); nil: nothing runs
	qual   qualityTracker
}

// RunningEngine is the stream engine as the health sees it (package
// streamlink): the running channels come from the stream servers' reports,
// and so do the failures (SourceFailures).
type RunningEngine interface {
	RunningChannels() map[int64]int // channel → the playing source (0 the primary)
}

// SetEngine plugs in the 2.0 engine.
func (s *Service) SetEngine(e RunningEngine) { s.engine.Store(&e) }

func New(st *store.Store, set *settings.Service, log *i18n.Logger) *Service {
	return &Service{st: st, set: set, log: log}
}

func (s *Service) SetNotifier(n *notify.Service) { s.notify = n }

// Run marks running channels and reports unstable ones until ctx ends.
func (s *Service) Run(ctx context.Context) {
	scan := time.NewTicker(runningScan)
	cycle := time.NewTicker(cycleEvery)
	defer scan.Stop()
	defer cycle.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-scan.C:
			s.markRunning(ctx)
			s.checkQuality(ctx)
		case <-cycle.C:
			s.checkUnstable(ctx)
		}
	}
}

// markRunning records every channel that is on air as working.
func (s *Service) markRunning(ctx context.Context) {
	if e := s.engine.Load(); e != nil {
		s.markRunningIDs(ctx, (*e).RunningChannels())
	}
}

// markRunningIDs records the running channels (→ their playing source) as
// working, on a backup when it is not the primary.
func (s *Service) markRunningIDs(ctx context.Context, running map[int64]int) {
	if len(running) == 0 {
		return
	}
	var main, backup []int64
	for id, idx := range running {
		if idx > 0 {
			backup = append(backup, id)
		} else {
			main = append(main, id)
		}
	}
	_ = s.st.HealthOK(ctx, main, "ok", false)
	_ = s.st.HealthOK(ctx, backup, "backup", false)
	// a channel that was down plays again: its incident is over
	for id := range running {
		key := "stream:" + strconv.FormatInt(id, 10)
		if s.notify.HasIncident(key) {
			name := strconv.FormatInt(id, 10)
			if st, err := s.st.StreamByID(ctx, id); err == nil {
				name = st.Slug
			}
			s.notify.Resolve(notify.TypeStream, key, "notify.stream_back", map[string]string{"stream": name}, "/channels/"+strconv.FormatInt(id, 10))
		}
	}
}

// SourceFailures takes n source failures of channel id the 2.0 stream
// servers reported (#82; streamlink.HealthSink).
func (s *Service) SourceFailures(id int64, source, n int, down bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.sourceFailed(ctx, id, source, n, down)
}

// maxFailuresNoted caps the failures noted from one report (a source that
// fails in a fast loop).
const maxFailuresNoted = 10

func (s *Service) sourceFailed(ctx context.Context, id int64, source, n int, down bool) {
	limit := deadAfter
	if down {
		limit = 1
	}
	h, err := s.st.HealthFailed(ctx, id, "ingest failed", false, limit)
	for range min(n, maxFailuresNoted) {
		_ = s.st.RecordFailure(ctx, id, source)
	}
	if err == nil && h != nil && h.Status == "dead" && h.Fails == limit {
		s.notifyDown(ctx, id)
	}
}

// Record stores the result of a manual check: working or not working.
func (s *Service) Record(ctx context.Context, id int64, ok bool, msg string) {
	if ok {
		_ = s.st.HealthOK(ctx, []int64{id}, "ok", true)
		return
	}
	if msg == "" {
		msg = "check failed"
	}
	_, _ = s.st.HealthFailed(ctx, id, msg, true, 1)
}

func (s *Service) notifyDown(ctx context.Context, id int64) {
	if s.notify == nil {
		return
	}
	st, err := s.st.StreamByID(ctx, id)
	if err != nil {
		return
	}
	s.notify.Notify(notify.Event{Type: notify.TypeStream, Level: notify.LevelCritical, Key: "notify.streams_dead",
		Args: map[string]string{"n": "1", "streams": st.Name}, Link: "/channels/" + strconv.FormatInt(id, 10),
		Dedupe: "stream_dead:" + strconv.FormatInt(id, 10), Window: time.Hour,
		Incident: "stream:" + strconv.FormatInt(id, 10), ResolveAfter: 24 * time.Hour})
}

// Window returns the period and the number of failures within it that make
// a channel unstable (settings).
func (s *Service) Window() (time.Duration, int) {
	v := s.set.Get()
	h, n := v.HealthWindowHours, v.HealthUnstableFails
	if h <= 0 {
		h = 6
	}
	if n <= 0 {
		n = 10
	}
	return time.Duration(h) * time.Hour, n
}

// checkUnstable reports channels that failed at least the threshold within
// the window (once per channel and window) and prunes old failures.
func (s *Service) checkUnstable(ctx context.Context) {
	_ = s.st.PruneFailures(ctx, time.Now().Add(-7*24*time.Hour))
	window, limit := s.Window()
	counts, err := s.st.FailureCounts(ctx, time.Now().Add(-window))
	if err != nil {
		return
	}
	for id, n := range counts {
		if n < limit {
			continue
		}
		st, err := s.st.StreamByID(ctx, id)
		if err != nil {
			continue
		}
		s.notify.Notify(notify.Event{Type: notify.TypeStream, Level: notify.LevelWarning, Key: "notify.stream_unstable",
			Args: map[string]string{"stream": st.Name, "n": strconv.Itoa(n), "hours": strconv.Itoa(int(window.Hours()))},
			Link: "/channels/" + strconv.FormatInt(id, 10), Dedupe: "stream_unstable:" + strconv.FormatInt(id, 10), Window: window, ResolveAfter: window + time.Hour})
	}
}
