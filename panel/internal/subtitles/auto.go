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

// Round queues the new titles and takes what is due. One round at a time.
func (s *Service) Round(ctx context.Context) error {
	cfg, _, err := s.config(ctx)
	if err != nil || !cfg.connected() {
		return err
	}
	if cfg.Auto {
		if err := s.queueNew(ctx, cfg); err != nil {
			return err
		}
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM subtitle_downloads WHERE at < now() - interval '7 days'`)
	type want struct {
		item, episode int64
		lang          string
		manual        bool
		tries         int
		bad           []int64
	}
	rows, err := s.pool.Query(ctx, `SELECT item_id, episode_id, lang, manual, tries, bad_files FROM subtitle_wants
		WHERE next_at <= now() AND (manual OR $1) ORDER BY manual DESC, next_at, item_id, episode_id LIMIT 50`, cfg.Auto)
	if err != nil {
		return err
	}
	var due []want
	for rows.Next() {
		var w want
		if err := rows.Scan(&w.item, &w.episode, &w.lang, &w.manual, &w.tries, &w.bad); err != nil {
			rows.Close()
			return err
		}
		due = append(due, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	drop := func(w want) {
		_, _ = s.pool.Exec(ctx, `DELETE FROM subtitle_wants WHERE item_id = $1 AND episode_id = $2 AND lang = $3`, w.item, w.episode, w.lang)
	}
	later := func(w want, why string, bad int64) {
		gap := s.gaps[min(w.tries, len(s.gaps)-1)]
		if bad > 0 {
			w.bad = append(w.bad, bad)
			gap = time.Hour // another file may do
		}
		_, _ = s.pool.Exec(ctx, `UPDATE subtitle_wants SET tries = tries + 1, next_at = now() + $4::interval, last_error = $5, bad_files = $6
			WHERE item_id = $1 AND episode_id = $2 AND lang = $3`, w.item, w.episode, w.lang, strconv.Itoa(int(gap.Seconds()))+" seconds", why, w.bad)
	}
	taken := 0
	for _, w := range due {
		if ctx.Err() != nil || taken >= perRound {
			break
		}
		cfg, st, err := s.config(ctx) // what the last download left
		if err != nil {
			return err
		}
		if st.ResetAt != nil && time.Now().After(*st.ResetAt) {
			st.Remaining, st.ResetAt = -1, nil // a new day at the service
			_ = s.save(ctx, stateKey, st)
		}
		if st.Remaining == 0 {
			break // nothing left: until the limit is back
		}
		if !w.manual {
			auto, keep := budget(cfg, st.Limit)
			var used int
			if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_downloads WHERE auto AND at > now() - interval '24 hours'`).Scan(&used); err != nil {
				return err
			}
			if used >= auto || (st.Remaining >= 0 && st.Remaining <= keep) {
				continue // the day's own budget is used, or the rest is kept for use by hand
			}
		}
		t, err := s.title(ctx, w.item, w.episode)
		if err != nil || (t.Own == 0 && !w.manual) || t.Files == 0 {
			drop(w) // gone, or nothing of ours to put it into
			continue
		}
		if miss, err := s.missing(ctx, w.item, w.episode, t, []string{w.lang}); err != nil {
			return err
		} else if len(miss) == 0 {
			drop(w)
			continue
		}
		hits, err := s.Search(ctx, w.item, w.episode, w.lang, cfg.Machine)
		if errors.Is(err, ErrNoIDs) {
			later(w, "no_ids", 0)
			continue
		}
		if err != nil {
			return quiet(err)
		}
		hits = slices.DeleteFunc(hits, func(h opensubtitles.Hit) bool { return slices.Contains(w.bad, h.FileID) || h.Language != w.lang })
		if len(hits) == 0 {
			later(w, "", 0)
			continue
		}
		x, err := s.take(ctx, w.item, w.episode, hits[0], "", !w.manual)
		var bad *BadFileError
		if errors.As(err, &bad) {
			taken++
			later(w, "file_"+bad.Reason, hits[0].FileID)
			continue
		}
		if err != nil {
			return quiet(err)
		}
		taken++
		details, _ := json.Marshal(map[string]any{"language": x.Lang, "episode_id": x.EpisodeID, "release": x.Release, "by_itself": !w.manual})
		_ = s.st.InsertAudit(ctx, store.AuditEntry{Actor: "system", Role: "system", Action: "titles.subtitles_take", TargetType: "titles",
			TargetID: strconv.FormatInt(w.item, 10), TargetName: t.Name, Status: 200, Details: details})
	}
	return nil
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
