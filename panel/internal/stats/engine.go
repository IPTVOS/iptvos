package stats

import (
	"context"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The statistics (#82): the minute's sample comes from the stream servers'
// reports (sampled every 5 s and aggregated to the minute by the engine);
// the Redis VOD sessions of remote titles the panel relays are added. The rows stay the same: "main" carries every viewer
// and line (the totals read it) with the panel host's traffic, each other
// stream server a row of its own ("engine-<id>") with its viewers and the
// rates its agent reported; the channels' viewer minutes, peaks and starts
// go to the same daily table.

// StatEngine is the 2.0 engine as the statistics see it (package
// streamlink).
type StatEngine interface {
	StatMinute() streamlink.StatMinute
}

// SetEngine plugs in the 2.0 engine.
func (s *Service) SetEngine(e StatEngine) { s.engine.Store(&e) }

// sample takes the engine's minute (none without an engine) and the
// panel host's traffic.
func (s *Service) sample(ctx context.Context, servers map[string]*acc, minutes, peaks, starts map[string]int) {
	var m streamlink.StatMinute
	if ep := s.engine.Load(); ep != nil {
		m = (*ep).StatMinute()
	}
	ids := make([]int64, 0, len(m.Channels))
	for id := range m.Channels {
		ids = append(ids, id)
	}
	slugs, err := s.st.StreamSlugsByID(ctx, ids)
	if err != nil {
		slugs = map[int64]string{}
	}
	unique := map[string][]int64{}
	watching := map[int64][]string{} // what each line plays: the restream check's minutes
	for id, c := range m.Channels {
		slug := slugs[id]
		if slug == "" {
			continue // deleted meanwhile
		}
		minutes[slug] += c.ViewerMinutes
		peaks[slug] = max(peaks[slug], c.Peak)
		starts[slug] += c.Starts
		unique["s:"+slug] = append(unique["s:"+slug], c.Lines...)
		for _, ln := range c.Lines {
			watching[ln] = append(watching[ln], "s:"+slug)
		}
	}
	var vod []cache.VODSession
	for _, w := range m.Watching {
		v := cache.VODSession{UserID: w.Line, ItemID: w.ItemID, EpisodeID: w.EpisodeID}
		vod = append(vod, v)
		watching[w.Line] = append(watching[w.Line], vodThing(v))
	}
	// remote titles the panel relays (Redis sessions) count too
	old := 0
	if list, err := s.c.WatchingVOD(ctx); err == nil {
		old = len(list)
		for _, v := range list {
			vod = append(vod, v)
			if v.UserID != 0 {
				watching[v.UserID] = append(watching[v.UserID], vodThing(v))
			}
		}
	}
	s.startPlayed(ctx, watching)
	s.sampleVOD(vod)
	if s.history != nil && s.history() {
		if err := s.st.AddLineHistory(ctx, time.Now(), watchedNow(m.Channels, vod)); err != nil {
			s.log.Warn("log.stats_failed", "error", err.Error())
		}
	}
	day := time.Now().In(s.tz()).Format("20060102")
	_ = s.c.AddViewers(ctx, day, unique)
	_ = s.c.AddWatchMinutes(ctx, day, watching)

	host := s.mainServerHost()
	main := servers["main"]
	if main == nil {
		main = &acc{name: "Main"}
		servers["main"] = main
	}
	main.add(m.Viewers+old, m.Lines, m.VOD+old, host.NetTxRate*8/1000, host.NetRxRate*8/1000, host.CPUPct)
	for _, sv := range m.Servers {
		if sv.Main { // the panel's own server: its traffic is the host's, in "main"
			continue
		}
		key := "engine-" + strconv.FormatUint(uint64(sv.ID), 10)
		a := servers[key]
		if a == nil {
			a = &acc{}
			servers[key] = a
		}
		a.name = sv.Name
		a.add(sv.Viewers, 0, 0, float64(sv.OutKbps), float64(sv.InKbps), 0)
	}
}

// startPlayed starts the time of the lines made with an activation code that
// play although the panel did not send them there (a stream server lets a line
// in by itself while the panel is away).
func (s *Service) startPlayed(ctx context.Context, watching map[int64][]string) {
	ids := make([]int64, 0, len(watching))
	for id := range watching {
		ids = append(ids, id)
	}
	s.markUsed(ctx, ids)
	started, err := s.st.StartLines(ctx, ids)
	if err != nil {
		s.log.Warn("log.stats_failed", "error", err.Error())
	}
	for i := range started {
		_ = s.c.DropUser(ctx, &started[i])
	}
}

// markUsed notes the first use of the lines that watch (users.first_used_at):
// a line a stream server let in by itself, or a portal app's, leaves no
// address with the panel. One write per line and run of the panel.
func (s *Service) markUsed(ctx context.Context, ids []int64) {
	var fresh []int64
	for _, id := range ids {
		if _, seen := s.used.Load(id); !seen {
			fresh = append(fresh, id)
		}
	}
	if len(fresh) == 0 || s.st.MarkLinesUsed(ctx, fresh) != nil {
		return
	}
	for _, id := range fresh {
		s.used.Store(id, struct{}{})
	}
}

// watchedNow is what the lines watched in the minute (staff previews are no line's).
func watchedNow(channels map[int64]streamlink.StatChannel, vod []cache.VODSession) []store.Watched {
	var out []store.Watched
	for id, c := range channels {
		for _, line := range c.Lines {
			if line > 0 {
				out = append(out, store.Watched{Line: line, StreamID: id})
			}
		}
	}
	for _, v := range vod {
		if v.UserID > 0 && v.ItemID > 0 {
			out = append(out, store.Watched{Line: v.UserID, ItemID: v.ItemID, EpisodeID: v.EpisodeID})
		}
	}
	return out
}
