package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// RestartSchedule is when a channel's ingest is restarted automatically
// (admin.RunRestartScheduler). Mode "" or "off" = never.
type RestartSchedule struct {
	Mode       string `json:"mode"`                  // off | interval | daily | weekly
	EveryHours int    `json:"every_hours,omitempty"` // interval: 1–168
	Time       string `json:"time,omitempty"`        // daily, weekly: "HH:MM" in the panel's timezone
	Days       []int  `json:"days,omitempty"`        // weekly: ISO weekdays, 1 = Monday … 7 = Sunday
}

// Off reports whether the schedule does nothing.
func (r RestartSchedule) Off() bool { return r.Mode == "" || r.Mode == "off" }

// Validate checks the schedule and normalises it (sorted unique days, the
// time as HH:MM, nothing but the mode when off).
func (r *RestartSchedule) Validate() error {
	switch r.Mode {
	case "", "off":
		*r = RestartSchedule{Mode: "off"}
		return nil
	case "interval":
		if r.EveryHours < 1 || r.EveryHours > 168 {
			return errors.New("restart_schedule.every_hours must be 1-168")
		}
		*r = RestartSchedule{Mode: "interval", EveryHours: r.EveryHours}
		return nil
	case "daily", "weekly":
		h, m, ok := r.Clock()
		if !ok {
			return errors.New("restart_schedule.time must be HH:MM")
		}
		out := RestartSchedule{Mode: r.Mode, Time: fmt.Sprintf("%02d:%02d", h, m)}
		if r.Mode == "weekly" {
			seen := map[int]bool{}
			for _, d := range r.Days {
				if d < 1 || d > 7 {
					return errors.New("restart_schedule.days must be 1 (Monday) to 7 (Sunday)")
				}
				if !seen[d] {
					seen[d] = true
					out.Days = append(out.Days, d)
				}
			}
			if len(out.Days) == 0 {
				return errors.New("restart_schedule.days: pick at least one weekday")
			}
			sort.Ints(out.Days)
		}
		*r = out
		return nil
	}
	return errors.New("restart_schedule.mode must be off, interval, daily or weekly")
}

// Clock parses Time ("HH:MM").
func (r RestartSchedule) Clock() (h, m int, ok bool) {
	if len(r.Time) != 5 || r.Time[2] != ':' {
		return 0, 0, false
	}
	if _, err := fmt.Sscanf(r.Time, "%02d:%02d", &h, &m); err != nil {
		return 0, 0, false
	}
	return h, m, h >= 0 && h < 24 && m >= 0 && m < 60
}

// RestartCandidate is a channel with an active restart schedule.
type RestartCandidate struct {
	ID       int64
	Name     string
	Slug     string
	Schedule RestartSchedule
	// Since: when the schedule was last saved (the channel's last edit) –
	// the first interval counts from here. LastAt: the last automatic restart.
	Since  time.Time
	LastAt *time.Time
}

// RestartCandidates lists the enabled live channels with a restart schedule (a stopped one is not restarted).
func (s *Store) RestartCandidates(ctx context.Context) ([]RestartCandidate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, stream_slug, restart_schedule, updated_at, restart_last_at
		  FROM streams
		 WHERE enabled AND stopped_at IS NULL AND stream_type = 'live'
		   AND COALESCE(restart_schedule->>'mode', 'off') NOT IN ('off', '')
		 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RestartCandidate{}
	for rows.Next() {
		var c RestartCandidate
		if err := rows.Scan(&c.ID, &c.Name, &c.Slug, &c.Schedule, &c.Since, &c.LastAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MarkRestarted records an automatic restart.
func (s *Store) MarkRestarted(ctx context.Context, id int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE streams SET restart_last_at = $2 WHERE id = $1`, id, at)
	return err
}
