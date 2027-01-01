package streamhealth

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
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
)

// IdleEngine checks a channel on its stream server (package streamlink).
type IdleEngine interface {
	CheckIdle(ctx context.Context, id int64) (streamlink.IdleCheck, bool)
}

// RoomFunc is how many connections provider id has free (limited false: it
// has no limit).
type RoomFunc func(ctx context.Context, id int64) (free int, limited bool, err error)

// RunIdle checks the channels nobody watches until ctx ends.
func (s *Service) RunIdle(ctx context.Context, e IdleEngine, room RoomFunc) {
	var failed []string // not told yet
	var told time.Time
	for {
		if h := s.set.Get().HealthCheckHours; h > 0 {
			failed = append(failed, s.checkIdle(ctx, e, room, time.Duration(h)*time.Hour)...)
			if len(failed) > 0 && time.Since(told) >= idleNotice {
				s.notifyIdle(failed)
				failed, told = nil, time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(idleLook):
		}
	}
}

func (s *Service) notifyIdle(failed []string) {
	names := strings.Join(failed[:min(len(failed), idleNames)], ", ")
	if len(failed) > idleNames {
		names += " …"
	}
	s.notify.Notify(notify.Event{Type: notify.TypeStream, Level: notify.LevelWarning, Key: "notify.stream_checks_failed",
		Args: map[string]string{"n": strconv.Itoa(len(failed)), "streams": names}, Link: "/channels?health=dead", Dedupe: "stream_checks", Window: idleNotice})
}

// checkIdle checks the channels that are due once and returns the names of
// those that stopped working. A channel that cannot be checked now is due
// again at the next look.
func (s *Service) checkIdle(ctx context.Context, e IdleEngine, room RoomFunc, every time.Duration) (failed []string) {
	due, err := s.st.DueChecks(ctx, time.Now().Add(-every))
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("log.stream_health_failed", "error", err.Error())
		}
		return nil
	}
	var mu sync.Mutex
	busy := map[int64]bool{}   // providers a check reads from
	noRoom := map[int64]bool{} // and those without a free connection: not again in this look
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
					full := s.noRoom(ctx, room, c.Providers)
					down := full == 0 && s.checkOne(ctx, e, c)
					mu.Lock()
					for _, p := range c.Providers {
						delete(busy, p)
					}
					if full != 0 {
						noRoom[full] = true
					}
					if down {
						failed = append(failed, c.Name)
					}
					mu.Unlock()
					if full != 0 {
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
	return failed
}

// noRoom is the first of the providers a check would take the last free
// connection of (0: none).
func (s *Service) noRoom(ctx context.Context, room RoomFunc, providers []int64) int64 {
	for _, p := range providers {
		if free, limited, err := room(ctx, p); err != nil || limited && free < idleSpare {
			return p
		}
	}
	return 0
}

// checkOne checks a channel and tells whether it stopped working since it was
// last seen.
func (s *Service) checkOne(ctx context.Context, e IdleEngine, c store.DueCheck) bool {
	res, done := e.CheckIdle(ctx, c.ID)
	if !done {
		return false
	}
	if !res.OK {
		s.Record(ctx, c.ID, false, res.Error)
		return !c.Dead
	}
	status := "ok"
	if res.Source > 0 {
		status = "backup"
	}
	s.works(ctx, []int64{c.ID}, status, true)
	return false
}
