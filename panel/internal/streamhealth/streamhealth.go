// Package streamhealth keeps a health record per channel. It opens no provider
// connection on its own unless the checks of the channels nobody watches are
// turned on (idle.go):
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
// A channel counts as not working when every source of it rests after
// failing, or after deadAfter failures in a row without playing in between.
// Its outage then opens: the team is notified once, whatever failed or was
// checked before, and once more when the channel works again.
package streamhealth

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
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
	notify alert.Notifier

	engine atomic.Pointer[RunningEngine] // the stream engine (#82); nil: nothing runs
	qual   qualityTracker
	hooks  atomic.Pointer[webhooks.Service] // nil: none

	idlePause  time.Duration       // between two checks (idle.go)
	idleSettle time.Duration       // until the servers' reports show that one ended
	idleWait   map[int64]time.Time // channels whose check said nothing: not before

	openLast map[int64]string // channels with an outage at the last look (Run)
}

// SetWebhooks sends channel.down and channel.up with the alarm and the
// all-clear of an outage.
func (s *Service) SetWebhooks(h *webhooks.Service) { s.hooks.Store(h) }

// RunningEngine is the stream engine as the health sees it (package
// streamlink): the running channels come from the stream servers' reports,
// and so do the failures (SourceFailures).
type RunningEngine interface {
	RunningChannels() map[int64]int // channel → the playing source (0 the primary)
}

// SetEngine plugs in the 2.0 engine.
func (s *Service) SetEngine(e RunningEngine) { s.engine.Store(&e) }

func New(st *store.Store, set *settings.Service, log *i18n.Logger) *Service {
	return &Service{st: st, set: set, log: log, notify: (*notify.Service)(nil), idlePause: idlePause, idleSettle: 6 * time.Second}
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
			s.endIdle(ctx)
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

// outageQuiet closes an outage without another failure (nobody watches the
// channel any more), like its incident; its next failure is a new one.
const outageQuiet = 24 * time.Hour

// endIdle closes the outages of channels that are not to run (stopped,
// disabled, their providers disabled, deleted), and the quiet ones.
func (s *Service) endIdle(ctx context.Context) {
	if ids, err := s.st.EndIdleOutages(ctx); err == nil {
		s.allClear(ctx, ids, "notify.stream_off", false)
	}
	if ids, err := s.st.EndQuietOutages(ctx, outageQuiet); err == nil {
		s.allClear(ctx, ids, "notify.stream_off", true)
	}
	if gone, err := s.st.DeletedOutages(ctx); err == nil {
		for id, name := range gone { // only the incident: the webhook goes out once, below
			s.notifyOnlyClear(id, name, "notify.stream_off", false)
		}
	}
	s.hookDeleted(ctx)
}

// hookDeleted sends channel.up for the channels deleted during their outage:
// those that had one at the last look and are no channels any more. (Their
// health record went with them, and an incident exists only without reports.)
func (s *Service) hookDeleted(ctx context.Context) {
	open, err := s.st.OpenOutages(ctx)
	if err != nil {
		return
	}
	var ids []int64
	for id := range s.openLast {
		if _, still := open[id]; !still {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		gone, err := s.st.StreamsGone(ctx, ids)
		if err != nil {
			return // the next look compares with the same channels again
		}
		for _, id := range gone {
			s.hooks.Load().ChannelUp(ctx, id, s.openLast[id], webhooks.ReasonOff)
		}
	}
	s.openLast = open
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
	s.works(ctx, main, "ok", false)
	s.works(ctx, backup, "backup", false)
}

// works records channels as working and sends the all-clear of those that
// were reported down.
func (s *Service) works(ctx context.Context, ids []int64, status string, checked bool) {
	back, err := s.st.HealthOK(ctx, ids, status, checked)
	if err != nil {
		s.log.Warn("log.stream_health_failed", "error", err.Error())
	}
	s.allClear(ctx, back, "notify.stream_back", false)
}

func (s *Service) allClear(ctx context.Context, ids []int64, key string, quiet bool) {
	for _, id := range ids {
		name := strconv.FormatInt(id, 10)
		if st, err := s.st.StreamByID(ctx, id); err == nil {
			name = st.Name
		}
		s.notifyClear(ctx, id, name, key, quiet)
	}
}

func (s *Service) notifyClear(ctx context.Context, id int64, name, key string, quiet bool) {
	reason := webhooks.ReasonPlaying
	if quiet {
		reason = webhooks.ReasonQuiet
	} else if key == "notify.stream_off" {
		reason = webhooks.ReasonOff
	}
	s.hooks.Load().ChannelUp(ctx, id, name, reason)
	s.notifyOnlyClear(id, name, key, quiet)
}

func (s *Service) notifyOnlyClear(id int64, name, key string, quiet bool) {
	s.notify.Notify(notify.Event{Type: notify.TypeStream, Level: notify.LevelResolved, Key: key, Args: map[string]string{"stream": name},
		Link: "/channels/" + strconv.FormatInt(id, 10), Incident: outageKey(id), Repeat: quiet})
}

func outageKey(id int64) string { return "stream:" + strconv.FormatInt(id, 10) }

// ChannelPlays takes that channel id started to play, from source (0 the
// primary), on a stream server (streamlink.HealthSink).
func (s *Service) ChannelPlays(id int64, source int) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.markRunningIDs(ctx, map[int64]int{id: source})
}

// SourceFailures takes n source failures of channel id the 2.0 stream
// servers reported (#82; streamlink.HealthSink).
func (s *Service) SourceFailures(id int64, source, n int, plays, down bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.sourceFailed(ctx, id, source, n, plays, down)
}

// maxFailuresNoted caps the failures noted from one report (a source that
// fails in a fast loop).
const maxFailuresNoted = 10

func (s *Service) sourceFailed(ctx context.Context, id int64, source, n int, plays, down bool) {
	for range min(n, maxFailuresNoted) {
		_ = s.st.RecordFailure(ctx, id, source)
	}
	if plays { // on another source, or on another server
		return
	}
	limit := deadAfter
	if down {
		limit = 0
	}
	h, err := s.st.HealthFailed(ctx, id, "ingest failed", false, n, limit)
	if err != nil {
		s.log.Warn("log.stream_health_failed", "error", err.Error())
		return
	}
	if h.Status != "dead" {
		return
	}
	if down, opened, err := s.st.OpenOutage(ctx, id); err == nil && down {
		s.notifyDown(ctx, id, !opened)
	}
}

// Record stores the result of a manual check: working or not working.
func (s *Service) Record(ctx context.Context, id int64, ok bool, msg string) {
	if ok {
		s.works(ctx, []int64{id}, "ok", true)
		return
	}
	if msg == "" {
		msg = "check failed"
	}
	_, _ = s.st.HealthFailed(ctx, id, msg, true, 1, 1)
}

func (s *Service) notifyDown(ctx context.Context, id int64, repeat bool) {
	st, err := s.st.StreamByID(ctx, id)
	if err != nil {
		return
	}
	if !repeat {
		s.hooks.Load().ChannelDown(ctx, id, st.Name)
	}
	s.notify.Notify(notify.Event{Type: notify.TypeStream, Level: notify.LevelCritical, Key: "notify.streams_dead",
		Args: map[string]string{"n": "1", "streams": st.Name}, Link: "/channels/" + strconv.FormatInt(id, 10),
		Incident: outageKey(id), Repeat: repeat, ResolveAfter: outageQuiet})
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
