package streamhealth

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// Quality problems of running channels on 2.0 (#131): the stream servers'
// meters read them from every channel's output (frozen picture, no audio or
// silence, loops; internal/engine/channel/quality.go) and send them with
// their reports. Once a minute they are kept here per channel, with the time
// the problem began, and the team is notified as on 1.x: a channel frozen for a minute,
// a channel that looped loopsNotify times in 10 minutes (one notification
// per channel, problem and hour). The status watch (admin) turns lasting
// ones into an incident on the status page.
const (
	loopsNotify   = 3           // loops within the servers' 10 min that are worth a notification
	qualityWindow = time.Hour   // one notification per channel, problem and hour
	lowBitrate    = 200         // kbit/s: below this a channel with video has a low bitrate (as 1.x)
	frozenNotify  = time.Minute // a frozen picture is notified once it lasted this long
)

// QualityOf is a running channel's quality as the channel list shows it:
// silence counts as no audio; low bitrate only for a channel with video
// whose picture is not frozen.
func QualityOf(c streamlink.ChannelLive) store.StreamQuality {
	q := store.StreamQuality{Frozen: c.Quality.Frozen, NoAudio: c.Quality.NoAudio || c.Quality.Silent, Loops: c.Quality.Loops}
	if c.Tracks != nil && c.Tracks.Video != nil && c.InKbps > 0 && c.InKbps < lowBitrate && !q.Frozen {
		q.LowBitrate = true
	}
	return q
}

func hasProblem(q store.StreamQuality) bool {
	return q.Frozen || q.NoAudio || q.Loops > 0 || q.LowBitrate
}

// LiveEngine is the engine's live channel state (package streamlink).
type LiveEngine interface {
	LiveChannels() map[int64]streamlink.ChannelLive
}

// qualityTracker holds the channels with a problem now.
type qualityTracker struct {
	mu      sync.Mutex
	cur     map[int64]store.StreamQuality
	since   map[int64]time.Time // frozen or without sound since (the status page)
	frozen  map[int64]time.Time // frozen since (the notification)
	updates int
}

// update replaces the problems by now's; a channel keeps the start of its
// problem while it has one. It returns the channels frozen for
// frozenNotify and those that loop often enough to notify.
func (t *qualityTracker) update(live map[int64]streamlink.ChannelLive, now time.Time) (frozen, looping []int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next := map[int64]store.StreamQuality{}
	since, froze := map[int64]time.Time{}, map[int64]time.Time{}
	keep := func(m map[int64]time.Time, id int64) time.Time {
		if at, ok := m[id]; ok {
			return at
		}
		return now
	}
	for id, c := range live {
		if !c.Online {
			continue
		}
		q := QualityOf(c)
		if !hasProblem(q) {
			continue
		}
		q.StreamID, q.ProblemSince, q.UpdatedAt = id, now, now
		if p, ok := t.cur[id]; ok {
			q.ProblemSince = p.ProblemSince
		}
		next[id] = q
		if q.Frozen || q.NoAudio {
			since[id] = keep(t.since, id)
		}
		if q.Frozen {
			froze[id] = keep(t.frozen, id)
			if now.Sub(froze[id]) >= frozenNotify {
				frozen = append(frozen, id)
			}
		}
		if q.Loops >= loopsNotify {
			looping = append(looping, id)
		}
	}
	t.cur, t.since, t.frozen = next, since, froze
	t.updates++
	sort.Slice(frozen, func(i, j int) bool { return frozen[i] < frozen[j] })
	sort.Slice(looping, func(i, j int) bool { return looping[i] < looping[j] })
	return frozen, looping
}

// PictureSound is, per running channel whose picture is frozen or that has
// no sound, since when; ready is false until two checks ran (after a panel
// restart the servers' reports come back first).
func (s *Service) PictureSound() (since map[int64]time.Time, ready bool) {
	t := &s.qual
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[int64]time.Time, len(t.since))
	for id, at := range t.since {
		out[id] = at
	}
	return out, t.updates >= 2
}

func (t *qualityTracker) list() []store.StreamQuality {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]store.StreamQuality, 0, len(t.cur))
	for _, q := range t.cur {
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StreamID < out[j].StreamID })
	return out
}

// Quality lists the running channels with a quality problem, as of the
// last minute's check (the admin's stream health, the status watch).
func (s *Service) Quality() []store.StreamQuality { return s.qual.list() }

// checkQuality takes the servers' quality of the running channels and
// notifies frozen and looping channels.
func (s *Service) checkQuality(ctx context.Context) {
	e := s.engine.Load()
	if e == nil {
		return
	}
	le, ok := (*e).(LiveEngine)
	if !ok {
		return
	}
	frozen, looping := s.qual.update(le.LiveChannels(), time.Now())
	for _, id := range frozen {
		s.notifyQuality(ctx, id, "notify.stream_frozen", "stream_frozen", nil)
	}
	cur := map[int64]store.StreamQuality{}
	for _, q := range s.qual.list() {
		cur[q.StreamID] = q
	}
	for _, id := range looping {
		s.notifyQuality(ctx, id, "notify.stream_looping", "stream_looping", map[string]string{"n": strconv.Itoa(cur[id].Loops)})
	}
}

func (s *Service) notifyQuality(ctx context.Context, id int64, key, dedupe string, args map[string]string) {
	if s.notify == nil {
		return
	}
	st, err := s.st.StreamByID(ctx, id)
	if err != nil {
		return
	}
	if args == nil {
		args = map[string]string{}
	}
	args["stream"] = st.Name
	s.notify.Notify(notify.Event{Type: notify.TypeStream, Level: notify.LevelWarning, Key: key, Args: args,
		Link: "/channels/" + strconv.FormatInt(id, 10), Dedupe: dedupe + ":" + strconv.FormatInt(id, 10), Window: qualityWindow})
}
