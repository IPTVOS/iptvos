package admin

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Scheduled automatic restarts (Stream.RestartSchedule): every minute the
// due channels' ingest starts over, exactly like the panel's "restart" –
// on the stream servers that run it, the viewers stay.
// An idle on-demand channel is not started (nothing to restart) but counts
// as done, so it does not fire on every tick. Restarts are spread 2 s apart
// so a provider is not hit with many reconnects at once.

// restartTick is how often the schedules are checked.
const restartTick = time.Minute

// restartWindow: a daily/weekly restart due at HH:MM still runs when the
// check comes a little late (a slow previous round), but not hours later
// (a schedule saved in the afternoon for 03:00 waits for tomorrow).
const restartWindow = 10 * time.Minute

// restartSpacing is the pause between two channels in one round.
const restartSpacing = 2 * time.Second

// RunRestartScheduler restarts the channels whose schedule is due.
func (h *Handler) RunRestartScheduler(ctx context.Context) {
	t := time.NewTicker(restartTick)
	defer t.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now := time.Now()
			h.restartDue(ctx, now, now.Sub(last))
			last = now
		}
	}
}

// restartDue restarts what is due at now; since: the time from the last
// check, which is long after a round of many restarts.
func (h *Handler) restartDue(ctx context.Context, now time.Time, since time.Duration) {
	if h.engine2 == nil {
		return
	}
	list, err := h.st.RestartCandidates(ctx)
	if err != nil {
		h.log.Warn("log.stream_auto_restart_failed", "stream", "-", "error", err.Error())
		return
	}
	loc, window := h.tz(), max(restartWindow, since+restartTick)
	first := true
	for _, c := range list {
		if !restartIsDue(c, now, loc, window) {
			continue
		}
		if !first {
			select {
			case <-ctx.Done():
				return
			case <-time.After(restartSpacing):
			}
		}
		first = false
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		restarted, err := h.restartPath(cctx, "live/"+c.Slug)
		cancel()
		if err != nil {
			h.log.Warn("log.stream_auto_restart_failed", "stream", c.Name, "error", err.Error())
		} else if restarted {
			h.log.Info("log.stream_auto_restart", "stream", c.Name)
		}
		// marked even when idle or failed: the next try is the next due time
		if err := h.st.MarkRestarted(ctx, c.ID, now); err != nil {
			h.log.Warn("log.stream_auto_restart_failed", "stream", c.Name, "error", err.Error())
		}
	}
}

// restartIsDue decides whether the channel's schedule fires at now (loc is
// the panel's timezone for the daily/weekly clock).
//
//   - interval: every_hours after the last automatic restart; the first one
//     every_hours after the schedule was saved.
//   - daily: at HH:MM, once a day.
//   - weekly: at HH:MM on the chosen weekdays, once a day.
//
// A time that has passed counts for the window: restartWindow, or longer when
// the checks were further apart. A channel never restarts twice within the same minute.
func restartIsDue(c store.RestartCandidate, now time.Time, loc *time.Location, window time.Duration) bool {
	if c.LastAt != nil && now.Sub(*c.LastAt) < restartTick {
		return false
	}
	s := c.Schedule
	switch s.Mode {
	case "interval":
		if s.EveryHours < 1 {
			return false
		}
		anchor := c.Since
		if c.LastAt != nil {
			anchor = *c.LastAt
		}
		return !now.Before(anchor.Add(time.Duration(s.EveryHours) * time.Hour))
	case "daily", "weekly":
		hh, mm, ok := s.Clock()
		if !ok {
			return false
		}
		local := now.In(loc)
		for back := range 2 { // today's time, or yesterday's shortly after midnight
			due := time.Date(local.Year(), local.Month(), local.Day()-back, hh, mm, 0, 0, loc)
			if s.Mode == "weekly" && !containsInt(s.Days, isoWeekday(due)) {
				continue
			}
			if now.Before(due) || now.Sub(due) >= window {
				continue
			}
			// not already done at this due time (a late tick after a restart)
			return c.LastAt == nil || c.LastAt.Before(due)
		}
	}
	return false
}

// isoWeekday: Monday = 1 … Sunday = 7.
func isoWeekday(t time.Time) int {
	if wd := int(t.Weekday()); wd == 0 {
		return 7
	} else {
		return wd
	}
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
