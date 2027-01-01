package streamhealth

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// Checks of the channels nobody watches (Settings › Streaming, off unless
// turned on): each is started briefly when it neither played nor was checked
// for the chosen time. What they find is marked like a manual check; the team
// hears of the channels that stopped working in one message, never by one
// each: a provider that is away would send hundreds.

const (
	idleLook    = 10 * time.Minute // between two looks for channels that are due
	idleWorkers = 4                // checks at a time, one per provider
	idlePause   = 2 * time.Second  // between two checks of a worker
	// idleSpare is how many connections a provider must have free: the
	// check's and one for a viewer who comes meanwhile.
	idleSpare  = 2
	idleNotice = 6 * time.Hour // between two messages
	idleNames  = 5             // channels named in one
	// idleGather: with a round still going, the first finding waits this long
	// for others to go into the same message.
	idleGather = time.Hour
	// idleAgain: a channel whose check said nothing waits this long.
	idleAgain = time.Hour
	// idleLag: a provider's count may still have a channel for this long after
	// its check (the servers report every five seconds).
	idleLag = 15 * time.Second
)

// IdleEngine checks a channel on its stream server (package streamlink).
type IdleEngine interface {
	CheckIdle(ctx context.Context, id int64) (streamlink.IdleCheck, bool)
}

// RoomFunc is how many connections provider id has free for channel ch
// (limited false: it has no limit).
type RoomFunc func(ctx context.Context, id, ch int64) (free int, limited bool, err error)

// RunIdle checks the channels nobody watches until ctx ends.
func (s *Service) RunIdle(ctx context.Context, e IdleEngine, room RoomFunc) {
	var round atomic.Bool
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { // beside the rounds: one may take hours
		var told time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(idleLook):
			}
			if s.set.Get().HealthCheckHours > 0 && time.Since(told) >= idleNotice && s.tellIdle(ctx, round.Load()) {
				told = time.Now()
			}
		}
	})
	for {
		if h := s.set.Get().HealthCheckHours; h > 0 {
			round.Store(true)
			s.checkIdle(ctx, e, room, time.Duration(h)*time.Hour)
			round.Store(false)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(idleLook):
		}
	}
}

// tellIdle sends the message about the channels the checks found broken, if
// there are any it is time for. They stand in the database: a restart loses
// none.
func (s *Service) tellIdle(ctx context.Context, round bool) bool {
	failed, err := s.st.FailedChecks(ctx)
	if err != nil || len(failed) == 0 || round && time.Since(failed[0].At) < idleGather {
		return false
	}
	var named []string
	ids := make([]int64, len(failed))
	for i, f := range failed {
		if ids[i] = f.ID; i < idleNames {
			named = append(named, f.Name)
		}
	}
	if s.st.ChecksTold(ctx, ids) != nil {
		return false // again at the next look, not twice
	}
	names := strings.Join(named, ", ")
	if len(failed) > idleNames {
		names += " …"
	}
	// "names", not "streams": this is no event of one channel, which the
	// stream report would take in (notify, channelEvent)
	s.notify.Notify(notify.Event{Type: notify.TypeStream, Level: notify.LevelWarning, Key: "notify.stream_checks_failed",
		Args: map[string]string{"n": strconv.Itoa(len(failed)), "names": names}, Link: "/channels?health=dead"})
	return true
}

// checkIdle checks the channels that are due once. A channel that cannot be
// checked now is due again at the next look, one whose check said nothing
// after idleAgain.
func (s *Service) checkIdle(ctx context.Context, e IdleEngine, room RoomFunc, every time.Duration) {
	due, err := s.st.DueChecks(ctx, time.Now().Add(-every), 0)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("log.stream_health_failed", "error", err.Error())
		}
		return
	}
	if s.idleWait == nil {
		s.idleWait = map[int64]time.Time{}
	}
	now := time.Now()
	maps.DeleteFunc(s.idleWait, func(_ int64, until time.Time) bool { return now.After(until) })
	due = slices.DeleteFunc(due, func(c store.DueCheck) bool { return !s.idleWait[c.ID].IsZero() })
	var mu sync.Mutex
	ended := map[int64]time.Time{} // providers: their last check
	busy := map[int64]bool{}       // providers a check reads from
	noRoom := map[int64]bool{}     // and those without a free connection: not again in this look
	next := func() (c store.DueCheck, ok, wait bool) {
		mu.Lock()
		defer mu.Unlock()
		kept := due[:0:0]
		for i, d := range due {
			switch {
			case slices.ContainsFunc(d.Providers, func(p int64) bool { return noRoom[p] }):
			case slices.ContainsFunc(d.Providers, func(p int64) bool { return busy[p] }):
				kept = append(kept, d)
			default:
				for _, p := range d.Providers {
					busy[p] = true
				}
				due = append(kept, due[i+1:]...)
				return d, true, false
			}
		}
		due = kept
		return c, false, len(kept) > 0
	}
	var wg sync.WaitGroup
	for range idleWorkers {
		wg.Go(func() {
			for ctx.Err() == nil && s.set.Get().HealthCheckHours > 0 {
				c, ok, wait := next()
				if !ok && !wait {
					return
				}
				if ok {
					full := s.noRoom(ctx, room, c)
					if full != 0 {
						mu.Lock()
						lag := time.Since(ended[full]) < idleLag
						mu.Unlock()
						if lag { // the count may still have the channel just checked
							select {
							case <-ctx.Done():
							case <-time.After(s.idleSettle):
							}
							full = s.noRoom(ctx, room, c)
						}
					}
					asked, said, limit := false, true, false
					if full == 0 {
						asked, said, limit = s.checkOne(ctx, e, c, every)
					}
					mu.Lock()
					for _, p := range c.Providers {
						delete(busy, p)
						if asked {
							ended[p] = time.Now()
						}
						if limit {
							noRoom[p] = true
						}
					}
					if full != 0 {
						noRoom[full] = true
					}
					if !said {
						s.idleWait[c.ID] = time.Now().Add(idleAgain)
					}
					mu.Unlock()
					if !asked {
						continue
					}
				}
				select {
				case <-ctx.Done():
				case <-time.After(s.idlePause):
				}
			}
		})
	}
	wg.Wait()
}

// noRoom is the first of channel c's providers a check would take the last
// free connection of (0: none).
func (s *Service) noRoom(ctx context.Context, room RoomFunc, c store.DueCheck) int64 {
	for _, p := range c.Providers {
		if free, limited, err := room(ctx, p, c.ID); err != nil || limited && free < idleSpare {
			return p
		}
	}
	return 0
}

// checkOne checks a channel. asked: it was started; said: the check said
// something about it; limit: its provider had no connection to give or wants
// fewer requests. A round may take hours: a channel that was watched, changed
// or switched off since it began is left alone.
func (s *Service) checkOne(ctx context.Context, e IdleEngine, c store.DueCheck, every time.Duration) (asked, said, limit bool) {
	now, err := s.st.DueChecks(ctx, time.Now().Add(-every), c.ID)
	if err != nil || len(now) == 0 || !slices.Equal(now[0].Providers, c.Providers) {
		return false, true, false
	}
	began := time.Now()
	res, done := e.CheckIdle(ctx, c.ID)
	if !done {
		return res.Busy || time.Since(began) > time.Second, false, res.Busy
	}
	if !res.OK {
		s.Record(ctx, c.ID, false, res.Error)
		if !now[0].Dead {
			_ = s.st.CheckFailed(ctx, c.ID)
		}
		return true, true, false
	}
	status := "ok"
	if res.Source > 0 {
		status = "backup"
	}
	s.works(ctx, []int64{c.ID}, status, true)
	return true, true, false
}
