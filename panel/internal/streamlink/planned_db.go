package streamlink

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const planCols = `p.id, p.stream_id, COALESCE(s.name, p.channel_name), p.rule_id, p.library_id, p.title, p.year, p.season, p.episode, p.sub_title,
	p.guide_title, p.guide_start, p.starts_at, p.ends_at, p.pre_min, p.post_min, p.viewers_first, p.state, p.error, p.error_arg,
	p.server_id, p.server_name, p.missing_sec, p.file_id, p.began_at, p.finished_at, p.removed_at, p.created_by, p.created_at,
	(SELECT f.item_id FROM engine_vod_files f WHERE f.id = p.file_id AND f.state = 'ready')`

const planFrom = ` FROM planned_recordings p LEFT JOIN streams s ON s.id = p.stream_id `

func scanPlan(row pgx.Row) (plannedRec, error) {
	var p plannedRec
	var srv *int32
	err := row.Scan(&p.ID, &p.StreamID, &p.Channel, &p.RuleID, &p.LibraryID, &p.Title, &p.Year, &p.Season, &p.Episode, &p.SubTitle,
		&p.GuideTitle, &p.GuideStart, &p.Start, &p.End, &p.Pre, &p.Post, &p.ViewersFirst, &p.State, &p.Error, &p.ErrorArg,
		&srv, &p.ServerName, &p.Missing, &p.FileID, &p.BeganAt, &p.FinishedAt, &p.RemovedAt, &p.CreatedBy, &p.CreatedAt, &p.ItemID)
	if srv != nil {
		id := uint32(*srv)
		p.Server = &id
	}
	p.Warnings = []planWarning{}
	return p, err
}

func (d db) plans(ctx context.Context, where string, args ...any) ([]plannedRec, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+planCols+planFrom+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []plannedRec{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// openPlans is the plans that are not over, the first first.
func (d db) openPlans(ctx context.Context) ([]plannedRec, error) {
	return d.plans(ctx, `WHERE p.state IN ('planned', 'recording', 'saving') ORDER BY p.starts_at, p.id`)
}

// recordingPlans is the plans that record now (Build).
func (d db) recordingPlans(ctx context.Context) ([]plannedRec, error) {
	return d.plans(ctx, `WHERE p.state = 'recording'`)
}

func (d db) plan(ctx context.Context, id int64) (plannedRec, error) {
	p, err := scanPlan(d.pool.QueryRow(ctx, `SELECT `+planCols+planFrom+`WHERE p.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errNotFound
	}
	return p, err
}

func (d db) addPlan(ctx context.Context, p plannedRec) (int64, error) {
	var id int64
	err := d.pool.QueryRow(ctx, `INSERT INTO planned_recordings (stream_id, channel_name, rule_id, library_id, title, year, season, episode, sub_title,
		guide_title, guide_start, starts_at, ends_at, pre_min, post_min, viewers_first, created_by)
		VALUES ($1, COALESCE((SELECT name FROM streams WHERE id = $1), ''), $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16) RETURNING id`,
		p.StreamID, p.RuleID, p.LibraryID, p.Title, p.Year, p.Season, p.Episode, p.SubTitle, p.GuideTitle, p.GuideStart, p.Start, p.End,
		p.Pre, p.Post, p.ViewersFirst, p.CreatedBy).Scan(&id)
	return id, err
}

// savePlan writes what the engine and the editor change of a plan.
func (d db) savePlan(ctx context.Context, p plannedRec) error {
	var srv *int32
	if p.Server != nil {
		v := int32(*p.Server)
		srv = &v
	}
	_, err := d.pool.Exec(ctx, `UPDATE planned_recordings SET library_id = $2, title = $3, year = $4, season = $5, episode = $6, sub_title = $7,
		guide_title = $8, guide_start = $9, starts_at = $10, ends_at = $11, pre_min = $12, post_min = $13, viewers_first = $14, state = $15,
		error = $16, error_arg = $17, server_id = $18, server_name = $19, missing_sec = $20, file_id = $21, began_at = $22, finished_at = $23,
		removed_at = $24, channel_name = COALESCE((SELECT name FROM streams WHERE id = stream_id), channel_name) WHERE id = $1`,
		p.ID, p.LibraryID, p.Title, p.Year, p.Season, p.Episode, p.SubTitle, p.GuideTitle, p.GuideStart, p.Start, p.End, p.Pre, p.Post,
		p.ViewersFirst, p.State, p.Error, p.ErrorArg, srv, p.ServerName, p.Missing, p.FileID, p.BeganAt, p.FinishedAt, p.RemovedAt)
	return err
}

func (d db) deletePlan(ctx context.Context, id int64) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM planned_recordings WHERE id = $1`, id)
	return err
}

// planChannels is the channels of plans as the database has them.
func (d db) planChannels(ctx context.Context, ids []int64) (map[int64]planChannel, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, name, enabled, stopped_at IS NOT NULL, stream_type = 'live', engine_options, source_url,
		COALESCE(provider_id, 0), archive_days FROM streams WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]planChannel{}
	for rows.Next() {
		var id int64
		var c planChannel
		if err := rows.Scan(&id, &c.Name, &c.Enabled, &c.Stopped, &c.Live, &c.Opts, &c.Source, &c.Provider, &c.Days); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}

// guideOf is channel id's guide between from and to, in the channel's time
// (its EPG offset applied); nil: the channel has no guide.
func (d db) guideOf(ctx context.Context, id int64, from, to time.Time) ([]store.EPGProgramme, error) {
	var guide string
	var offset int
	err := d.pool.QueryRow(ctx, `SELECT COALESCE(epg_channel_id, ''), epg_offset FROM streams WHERE id = $1`, id).Scan(&guide, &offset)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && guide == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	shift := time.Duration(offset) * time.Minute
	list, err := store.New(d.pool).Programmes(ctx, []string{guide}, from.Add(-shift), to.Add(-shift), 0)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Start, list[i].Stop = list[i].Start.Add(shift), list[i].Stop.Add(shift)
	}
	if list == nil {
		list = []store.EPGProgramme{}
	}
	return list, nil
}

const ruleCols = `r.id, r.stream_id, s.name, r.guide_title, r.weekdays, r.from_minute, r.to_minute, r.only_new, r.library_id, r.title, r.season,
	r.pre_min, r.post_min, r.viewers_first, r.keep, r.keep_n, r.created_by, r.created_at`

func scanRule(row pgx.Row) (recRule, error) {
	var r recRule
	err := row.Scan(&r.ID, &r.StreamID, &r.Channel, &r.GuideTitle, &r.Weekdays, &r.FromMinute, &r.ToMinute, &r.OnlyNew, &r.LibraryID, &r.Title,
		&r.Season, &r.Pre, &r.Post, &r.ViewersFirst, &r.Keep, &r.KeepN, &r.CreatedBy, &r.CreatedAt)
	if r.Weekdays == nil {
		r.Weekdays = []int16{}
	}
	return r, err
}

func (d db) rules(ctx context.Context) ([]recRule, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+ruleCols+` FROM recording_rules r JOIN streams s ON s.id = r.stream_id ORDER BY r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []recRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d db) rule(ctx context.Context, id int64) (recRule, error) {
	r, err := scanRule(d.pool.QueryRow(ctx, `SELECT `+ruleCols+` FROM recording_rules r JOIN streams s ON s.id = r.stream_id WHERE r.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, errNotFound
	}
	return r, err
}

// saveRule adds rule r (ID 0) or changes it.
func (d db) saveRule(ctx context.Context, r recRule) (int64, error) {
	if r.Weekdays == nil {
		r.Weekdays = []int16{}
	}
	if r.ID == 0 {
		err := d.pool.QueryRow(ctx, `INSERT INTO recording_rules (stream_id, guide_title, weekdays, from_minute, to_minute, only_new, library_id, title,
			season, pre_min, post_min, viewers_first, keep, keep_n, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			RETURNING id`, r.StreamID, r.GuideTitle, r.Weekdays, r.FromMinute, r.ToMinute, r.OnlyNew, r.LibraryID, r.Title, r.Season, r.Pre, r.Post,
			r.ViewersFirst, r.Keep, r.KeepN, r.CreatedBy).Scan(&r.ID)
		return r.ID, err
	}
	tag, err := d.pool.Exec(ctx, `UPDATE recording_rules SET guide_title = $2, weekdays = $3, from_minute = $4, to_minute = $5, only_new = $6,
		library_id = $7, title = $8, season = $9, pre_min = $10, post_min = $11, viewers_first = $12, keep = $13, keep_n = $14 WHERE id = $1`,
		r.ID, r.GuideTitle, r.Weekdays, r.FromMinute, r.ToMinute, r.OnlyNew, r.LibraryID, r.Title, r.Season, r.Pre, r.Post, r.ViewersFirst, r.Keep, r.KeepN)
	if err == nil && tag.RowsAffected() == 0 {
		err = errNotFound
	}
	return r.ID, err
}

// deleteRule removes rule id and its plans that have not begun; what it
// recorded stays.
func (d db) deleteRule(ctx context.Context, id int64) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM planned_recordings WHERE rule_id = $1 AND state IN ('planned', 'cancelled')`, id); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM recording_rules WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return tx.Commit(ctx)
}
