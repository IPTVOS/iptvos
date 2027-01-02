package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The panel takes subtitles by itself: for new titles of the chosen libraries
// (off until turned on) and for what was asked for a whole season. One queue,
// worked off a few at a time; it stops while the account has nothing left and
// keeps its own daily budget for what nobody asked by hand.

const (
	seenKey  = "opensubtitles_seen" // titles ready up to then were looked at
	perRound = 10                   // downloads in one round (a minute)
)

// Wake starts a round soon.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run works the queue until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		if err := s.Round(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("log.subtitles_round_failed", "error", err.Error())
		}
	}
}

// Round queues the new titles and takes what is due. One round at a time,
// also with two panel processes on one database (the other one's round is
// left to it).
func (s *Service) Round(ctx context.Context) error {
	if !s.roundMu.TryLock() {
		return nil
	}
	defer s.roundMu.Unlock()
	cfg, st, err := s.config(ctx)
	if err != nil || !cfg.connected() {
		return err
	}
	if st.AutoPausedUntil != nil && time.Now().Before(*st.AutoPausedUntil) {
		return nil // stopped after failures in a row: nothing is asked of the service
	}
	if cfg.Auto {
		if err := s.queueNew(ctx, cfg); err != nil {
			return err
		}
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM subtitle_downloads WHERE at < now() - interval '7 days'`)
	_, _ = s.pool.Exec(ctx, `DELETE FROM subtitle_links WHERE asked_at < now() - interval '30 days'`)
	var due int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_wants WHERE next_at <= now() AND (manual OR $1)`, cfg.Auto).Scan(&due); err != nil || due == 0 {
		return err
	}
	_, err = s.locked(ctx, lockRound, false, func() error { return s.work(ctx) })
	return err
}

type want struct {
	item, episode int64
	lang          string
	manual        bool
	tries         int
	bad           []int64
	pending       int64
}

// work takes what is due (under the round's lock).
func (s *Service) work(ctx context.Context) error {
	cfg, st, err := s.config(ctx)
	if err != nil || !cfg.connected() {
		return err
	}
	if st.AutoPausedUntil != nil && time.Now().Before(*st.AutoPausedUntil) {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT item_id, episode_id, lang, manual, tries, bad_files, pending FROM subtitle_wants
		WHERE next_at <= now() AND (manual OR $1) ORDER BY pending = 0, manual DESC, next_at, item_id, episode_id LIMIT 50`, cfg.Auto)
	if err != nil {
		return err
	}
	var due []want
	for rows.Next() {
		var w want
		if err := rows.Scan(&w.item, &w.episode, &w.lang, &w.manual, &w.tries, &w.bad, &w.pending); err != nil {
			rows.Close()
			return err
		}
		due = append(due, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(due) == 0 {
		return err
	}
	if st.Remaining < 0 || (st.ResetAt != nil && time.Now().After(*st.ResetAt)) {
		// what is left is not known, or the service's day is over: it is
		// asked (which costs nothing) before anything is taken
		err := s.call(ctx, func(c *opensubtitles.Client, sess opensubtitles.Session) error {
			a, err := c.User(ctx, sess)
			if err != nil {
				return err
			}
			return s.left(ctx, a.Allowed, a.Remaining, time.Time{}, a)
		})
		if err != nil {
			if quiet(err) != nil {
				s.failed(ctx, "service", err)
			}
			return nil
		}
	}
	taken := 0
	for _, w := range due {
		if ctx.Err() != nil || taken >= perRound {
			break
		}
		asked, stop, err := s.one(ctx, w)
		if asked {
			taken++
		}
		if err != nil {
			return err
		}
		if stop {
			break
		}
	}
	return nil
}

func (s *Service) drop(ctx context.Context, w want) {
	_, _ = s.pool.Exec(ctx, `DELETE FROM subtitle_wants WHERE item_id = $1 AND episode_id = $2 AND lang = $3`, w.item, w.episode, w.lang)
}

// later sets a want aside for gap: why is shown with it; bad is a file of
// the service that is not asked for again, pending one whose link is read
// again.
func (s *Service) later(ctx context.Context, w want, gap time.Duration, why string, bad, pending int64) {
	if bad > 0 && !slices.Contains(w.bad, bad) {
		w.bad = append(w.bad, bad)
	}
	_, _ = s.pool.Exec(ctx, `UPDATE subtitle_wants SET tries = tries + 1, next_at = now() + $4::interval, last_error = $5, bad_files = $6, pending = $7
		WHERE item_id = $1 AND episode_id = $2 AND lang = $3`, w.item, w.episode, w.lang, strconv.Itoa(int(gap.Seconds()))+" seconds", why, w.bad, pending)
}

// failed counts something that went wrong while the panel worked by itself.
// From maxFails in a row on it stops for autoPause and says so: whatever the
// fault is, it must not use up the account's allowance. It returns whether it
// stopped.
func (s *Service) failed(ctx context.Context, why string, err error) bool {
	var until *time.Time
	st, _ := s.update(ctx, func(st *state) {
		if st.Fails++; st.Fails >= maxFails {
			at := time.Now().Add(autoPause)
			st.AutoPausedUntil, st.AutoPauseWhy, until = &at, why, &at
		}
	})
	if until == nil {
		return false
	}
	detail := ""
	if err != nil {
		detail = err.Error()
	}
	s.log.Warn("log.subtitles_paused", "failures", strconv.Itoa(st.Fails), "hours", strconv.Itoa(int(autoPause.Hours())), "error", detail)
	details, _ := json.Marshal(map[string]any{"failures": st.Fails, "until": until.UTC().Format(time.RFC3339), "reason": why})
	_ = s.st.InsertAudit(ctx, store.AuditEntry{Actor: "system", Role: "system", Action: "integrations.opensubtitles_paused", TargetType: "settings",
		TargetName: "OpenSubtitles", Status: 200, Details: details})
	return true
}

// errGap is how long a want waits after the service failed for it.
func errGap(tries int) time.Duration { return min(time.Hour<<min(tries, 5), 24*time.Hour) }

// one works on one want. asked: a download was asked for; stop: the round
// ends (nothing left, a pause, or too much went wrong).
func (s *Service) one(ctx context.Context, w want) (asked, stop bool, err error) {
	cfg, st, err := s.config(ctx) // what the last download left
	if err != nil {
		return false, true, err
	}
	t, err := s.title(ctx, w.item, w.episode)
	if err != nil || (t.Own == 0 && !w.manual) || t.Files == 0 {
		s.drop(ctx, w) // gone, or nothing of ours to put it into
		return false, false, nil
	}
	if miss, err := s.missing(ctx, w.item, w.episode, t, []string{w.lang}); err != nil {
		return false, true, err
	} else if len(miss) == 0 {
		s.drop(ctx, w)
		return false, false, nil
	}
	var hit opensubtitles.Hit
	if w.pending > 0 { // asked for before: its link is read again, nothing new is asked
		var raw []byte
		if err := s.pool.QueryRow(ctx, `SELECT hit FROM subtitle_links WHERE file_id = $1`, w.pending).Scan(&raw); err != nil || json.Unmarshal(raw, &hit) != nil || hit.FileID != w.pending {
			s.later(ctx, w, s.gaps[min(w.tries, len(s.gaps)-1)], "file_link", w.pending, 0)
			return false, false, nil
		}
	} else {
		if st.Remaining <= 0 {
			return false, true, nil // nothing left, or not known: until the service says otherwise
		}
		if !w.manual {
			auto, keep := budget(cfg, st.Limit)
			var used int
			if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_downloads WHERE auto AND counted AND at > now() - interval '24 hours'`).Scan(&used); err != nil {
				return false, true, err
			}
			if used >= auto || st.Remaining <= keep {
				return false, false, nil // the day's own budget is used, or the rest is kept for use by hand
			}
		}
		hits, err := s.search(ctx, w.item, w.episode, w.lang, cfg.Machine, true)
		switch {
		case errors.Is(err, ErrNoIDs):
			s.later(ctx, w, s.gaps[min(w.tries, len(s.gaps)-1)], "no_ids", 0, 0)
			return false, false, nil
		case err != nil && quiet(err) == nil:
			return false, true, nil
		case err != nil:
			s.later(ctx, w, errGap(w.tries), "service", 0, 0)
			return false, s.failed(ctx, "service", err), nil
		}
		hits = slices.DeleteFunc(hits, func(h opensubtitles.Hit) bool {
			return slices.Contains(w.bad, h.FileID) || h.Language != w.lang || h.Forced
		})
		if len(hits) == 0 {
			s.later(ctx, w, s.gaps[min(w.tries, len(s.gaps)-1)], "", 0, 0)
			return false, false, nil
		}
		hit = hits[0]
	}
	x, asked, err := s.take(ctx, w.item, w.episode, hit, "", !w.manual, false)
	var bad *BadFileError
	var link *LinkError
	switch {
	case err == nil:
	case errors.As(err, &bad): // another file may do, an hour later
		s.later(ctx, w, time.Hour, "file_"+bad.Reason, hit.FileID, 0)
		return asked, s.failed(ctx, "file", err), nil
	case errors.As(err, &link) && !link.Gone: // the link is read again, with growing gaps while it is good
		s.later(ctx, w, max(10*time.Minute, link.Age), "file_link", 0, hit.FileID)
		return asked, s.failed(ctx, "link", err), nil
	case errors.As(err, &link): // it never came: this file is not asked for again
		s.later(ctx, w, s.gaps[min(w.tries, len(s.gaps)-1)], "file_link", hit.FileID, 0)
		return asked, false, nil
	case quiet(err) == nil:
		return asked, true, nil
	case errors.Is(err, ErrTooMany):
		s.drop(ctx, w)
		return asked, false, nil
	default:
		// a request that got no link: whether the service counted it is not
		// known, so the panel does not ask for this file by itself again
		again := int64(0)
		if asked {
			again = hit.FileID
		}
		s.later(ctx, w, errGap(w.tries), "service", again, 0)
		return asked, s.failed(ctx, "service", err), nil
	}
	_, _ = s.update(ctx, func(st *state) { st.Fails = 0 })
	details, _ := json.Marshal(map[string]any{"language": x.Lang, "episode_id": x.EpisodeID, "release": x.Release, "by_itself": !w.manual})
	_ = s.st.InsertAudit(ctx, store.AuditEntry{Actor: "system", Role: "system", Action: "titles.subtitles_take", TargetType: "titles",
		TargetID: strconv.FormatInt(w.item, 10), TargetName: t.Name, Status: 200, Details: details})
	return asked, false, nil
}

// quiet: the service asked to wait, or the account has nothing left; the
// queue goes on later and nothing is wrong.
func quiet(err error) error {
	var re *opensubtitles.RateError
	var qe *opensubtitles.QuotaError
	if errors.As(err, &re) || errors.As(err, &qe) {
		return nil
	}
	return err
}

// queueNew puts the titles of the chosen libraries whose file became ready
// since the last look into the queue, for the wanted languages they lack.
func (s *Service) queueNew(ctx context.Context, cfg Config) error {
	if len(cfg.Languages) == 0 || len(cfg.Libraries) == 0 {
		return nil
	}
	seen, err := s.st.Setting(ctx, seenKey, "")
	if err != nil {
		return err
	}
	from, err := time.Parse(time.RFC3339, cfg.AutoSince)
	if err != nil {
		from = time.Now().UTC()
	}
	if t, err := time.Parse(time.RFC3339Nano, seen); err == nil && t.After(from) {
		from = t
	}
	// a file's tracks come a moment after it is ready: it is looked at then
	rows, err := s.pool.Query(ctx, `SELECT ev.item_id, COALESCE(ev.episode_id, 0), ev.ready_at FROM engine_vod_files ev JOIN vod_items i ON i.id = ev.item_id
		WHERE ev.state = 'ready' AND ev.ready_at > $1 AND ev.ready_at < now() - interval '2 minutes' AND i.library_id = ANY($2)
		ORDER BY ev.ready_at LIMIT 200`, from, cfg.Libraries)
	if err != nil {
		return err
	}
	type file struct {
		item, episode int64
		at            time.Time
	}
	var files []file
	for rows.Next() {
		var f file
		if err := rows.Scan(&f.item, &f.episode, &f.at); err != nil {
			rows.Close()
			return err
		}
		files = append(files, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(files) == 0 {
		return err
	}
	for _, f := range files {
		t, err := s.title(ctx, f.item, f.episode)
		if err != nil {
			continue // a series' file without an episode, or deleted meanwhile
		}
		miss, err := s.missing(ctx, f.item, f.episode, t, cfg.Languages)
		if err != nil {
			return err
		}
		for _, l := range miss {
			if _, err := s.pool.Exec(ctx, `INSERT INTO subtitle_wants (item_id, episode_id, lang) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, f.item, f.episode, l); err != nil {
				return err
			}
		}
	}
	return s.st.SetSetting(ctx, seenKey, files[len(files)-1].at.UTC().Format(time.RFC3339Nano))
}
