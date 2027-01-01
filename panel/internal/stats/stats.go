// Package stats samples usage every minute (viewers, lines, bandwidth, CPU
// per server, viewers per channel and per movie / series) and stores
// 5-minute aggregates for the statistics page. The viewers and lines count
// every playing connection like the dashboard's "Viewers now": channels
// (24/7 custom channels are channels too), movies and episodes (#446).
package stats

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/sysmon"
)

const (
	sampleEvery = time.Minute
	flushEvery  = 5 // samples per stored row
)

type Service struct {
	st  *store.Store
	c   *cache.Cache
	sys *sysmon.Monitor
	log *i18n.Logger
	tz  func() *time.Location // the panel's timezone (Settings › General)

	vodMinutes, vodPeaks map[int64]int // watch minutes / peak per title in the current window

	// history: whether what each line watches is kept (the setting; nil: no)
	history func() bool

	engine atomic.Pointer[StatEngine] // the stream engine (engine.go); nil: no viewers

	used sync.Map // line id → struct{}: its first use is on record (engine.go, markUsed)
}

func New(st *store.Store, c *cache.Cache, sys *sysmon.Monitor, log *i18n.Logger, tz func() *time.Location) *Service {
	if tz == nil {
		tz = func() *time.Location { return time.UTC }
	}
	return &Service{st: st, c: c, sys: sys, log: log, tz: tz}
}

// SetHistory says whether what the lines watch is kept.
func (s *Service) SetHistory(on func() bool) { s.history = on }

// mainServerHost is the Main server's host this minute: the panel's own machine.
func (s *Service) mainServerHost() sysmon.HostStats {
	return s.sys.Snapshot().Host
}

// acc accumulates one server over a 5-minute window. vod is on the main
// server the viewers on movies and episodes (part of viewers).
type acc struct {
	name                 string
	viewers, lines, vod  int
	txSum, rxSum, cpuSum float64
	n                    int
}

func (a *acc) add(viewers, lines, vod int, tx, rx, cpu float64) {
	a.viewers, a.lines, a.vod = max(a.viewers, viewers), max(a.lines, lines), max(a.vod, vod)
	a.txSum += tx
	a.rxSum += rx
	a.cpuSum += cpu
	a.n++
}

func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(sampleEvery)
	defer t.Stop()
	servers := map[string]*acc{}
	minutes, peaks, starts := map[string]int{}, map[string]int{}, map[string]int{}
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.sample(ctx, servers, minutes, peaks, starts)
		if n++; n < flushEvery {
			continue
		}
		n = 0
		s.flush(ctx, servers, minutes, peaks, starts)
		s.flushVOD(ctx)
		servers = map[string]*acc{}
		minutes, peaks, starts = map[string]int{}, map[string]int{}, map[string]int{}
	}
}

func (s *Service) flush(ctx context.Context, servers map[string]*acc, minutes, peaks, starts map[string]int) {
	now := time.Now().UTC().Truncate(5 * time.Minute)
	rows := make([]store.StatSample, 0, len(servers))
	for key, a := range servers {
		if a.n == 0 {
			continue
		}
		f := float64(a.n)
		rows = append(rows, store.StatSample{T: now, Server: key, Name: a.name, Viewers: a.viewers, Lines: a.lines, VOD: a.vod,
			TxKbps: int(a.txSum / f), RxKbps: int(a.rxSum / f), CPU: a.cpuSum / f})
	}
	if err := s.st.InsertStatSamples(ctx, rows); err != nil {
		s.log.Warn("log.stats_failed", "error", err.Error())
	}
	day := time.Now().In(s.tz())
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	if err := s.st.AddChannelMinutes(ctx, day, minutes, peaks, starts); err != nil {
		s.log.Warn("log.stats_failed", "error", err.Error())
	}
	if err := s.st.AddChannelHour(ctx, time.Now(), minutes, peaks); err != nil {
		s.log.Warn("log.stats_failed", "error", err.Error())
	}
}

// vodThing names a movie ("v:<item>") or an episode ("e:<series>:<episode>")
// for the restream check's minutes: a series watched episode after episode
// is not one stream.
func vodThing(v cache.VODSession) string {
	if v.EpisodeID != 0 {
		return "e:" + strconv.FormatInt(v.ItemID, 10) + ":" + strconv.FormatInt(v.EpisodeID, 10)
	}
	return "v:" + strconv.FormatInt(v.ItemID, 10)
}

// sampleVOD counts a minute for every line watching a library title (an
// episode counts for its series) and keeps the peak of viewers at once.
func (s *Service) sampleVOD(list []cache.VODSession) {
	if s.vodMinutes == nil {
		s.vodMinutes, s.vodPeaks = map[int64]int{}, map[int64]int{}
	}
	now := map[int64]int{}
	for _, v := range list {
		if v.ItemID > 0 {
			now[v.ItemID]++
		}
	}
	for id, n := range now {
		s.vodMinutes[id] += n
		s.vodPeaks[id] = max(s.vodPeaks[id], n)
	}
}

func (s *Service) flushVOD(ctx context.Context) {
	if len(s.vodMinutes) > 0 {
		day := time.Now().In(s.tz())
		day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
		if err := s.st.AddVODMinutes(ctx, day, s.vodMinutes, s.vodPeaks); err != nil {
			s.log.Warn("log.stats_failed", "error", err.Error())
		}
	}
	s.vodMinutes, s.vodPeaks = map[int64]int{}, map[int64]int{}
}
