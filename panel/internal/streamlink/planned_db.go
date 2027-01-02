package streamlink

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const planCols = `p.id, p.stream_id, COALESCE(s.name, p.channel_name), p.rule_id, p.library_id, p.title, p.year, p.season, p.episode, p.sub_title,
	p.guide_title, p.guide_start, p.starts_at, p.ends_at, p.pre_min, p.post_min, p.viewers_first, p.state, p.error, p.error_arg,
	p.server_id, p.server_name, p.missing_sec, p.file_id, p.began_at, p.finished_at, p.removed_at, p.created_by, p.created_at,
	(SELECT f.item_id FROM engine_vod_files f WHERE f.id = p.file_id AND f.state = 'ready'), p.fixed, p.edited, p.expires, p.version`

const planFrom = ` FROM planned_recordings p LEFT JOIN streams s ON s.id = p.stream_id `

func scanPlan(row pgx.Row) (plannedRec, error) {
	var p plannedRec
	var srv *int32
	err := row.Scan(&p.ID, &p.StreamID, &p.Channel, &p.RuleID, &p.LibraryID, &p.Title, &p.Year, &p.Season, &p.Episode, &p.SubTitle,
		&p.GuideTitle, &p.GuideStart, &p.Start, &p.End, &p.Pre, &p.Post, &p.ViewersFirst, &p.State, &p.Error, &p.ErrorArg,
		&srv, &p.ServerName, &p.Missing, &p.FileID, &p.BeganAt, &p.FinishedAt, &p.RemovedAt, &p.CreatedBy, &p.CreatedAt, &p.ItemID,
		&p.Fixed, &p.Edited, &p.Expires, &p.Version)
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

// duePlans is the plans the engine has to look at now: those that record
// or are saved, and those whose time has come.
func (d db) duePlans(ctx context.Context, now time.Time) ([]plannedRec, error) {
	return d.plans(ctx, `WHERE p.state IN ('recording', 'saving') OR p.state = 'planned' AND p.starts_at - make_interval(mins => p.pre_min + 1) <= $1
		ORDER BY p.starts_at, p.id`, now)
}

// recordingPlans is the plans whose recording a server has to keep: those
// that record now and those whose part is not a file yet (Build).
func (d db) recordingPlans(ctx context.Context) ([]plannedRec, error) {
	return d.plans(ctx, `WHERE p.state IN ('recording', 'saving')`)
}

// followingPlans is the plans that follow the guide.
func (d db) followingPlans(ctx context.Context) ([]plannedRec, error) {
	return d.plans(ctx, `WHERE p.state IN ('planned', 'recording') AND NOT p.fixed AND p.guide_title <> '' AND p.guide_start IS NOT NULL AND p.stream_id IS NOT NULL
		ORDER BY p.starts_at, p.id`)
}

func (d db) plan(ctx context.Context, id int64) (plannedRec, error) {
	p, err := scanPlan(d.pool.QueryRow(ctx, `SELECT `+planCols+planFrom+`WHERE p.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errNotFound
	}
	return p, err
}

// addPlan adds plan p. A rule has one plan per programme: the second is not
// added (id 0).
func (d db) addPlan(ctx context.Context, p plannedRec) (int64, error) {
	var id int64
	err := d.pool.QueryRow(ctx, `INSERT INTO planned_recordings (stream_id, channel_name, rule_id, library_id, title, year, season, episode, sub_title,
		guide_title, guide_start, starts_at, ends_at, pre_min, post_min, viewers_first, created_by, fixed)
		VALUES ($1, COALESCE((SELECT name FROM streams WHERE id = $1), ''), $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		ON CONFLICT (rule_id, guide_start) WHERE rule_id IS NOT NULL AND guide_start IS NOT NULL DO NOTHING RETURNING id`,
		p.StreamID, p.RuleID, p.LibraryID, p.Title, p.Year, p.Season, p.Episode, p.SubTitle, p.GuideTitle, p.GuideStart, p.Start, p.End,
		p.Pre, p.Post, p.ViewersFirst, p.CreatedBy, p.Fixed).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// errPlanChanged: the plan or the rule was changed since it was read.
var errPlanChanged = planError(http.StatusConflict, "error.engine_plan_changed")

// savePlan writes what the engine and the editor change of a plan, if
// nobody changed it since it was read (errPlanChanged).
func (d db) savePlan(ctx context.Context, p plannedRec) error {
	var srv *int32
	if p.Server != nil {
		v := int32(*p.Server)
		srv = &v
	}
	tag, err := d.pool.Exec(ctx, `UPDATE planned_recordings SET library_id = $2, title = $3, year = $4, season = $5, episode = $6, sub_title = $7,
		guide_title = $8, guide_start = $9, starts_at = $10, ends_at = $11, pre_min = $12, post_min = $13, viewers_first = $14, state = $15,
		error = $16, error_arg = $17, server_id = $18, server_name = $19, missing_sec = $20, file_id = $21, began_at = $22, finished_at = $23,
		removed_at = $24, fixed = $25, edited = $26, expires = $27, version = version + 1,
		channel_name = COALESCE((SELECT name FROM streams WHERE id = stream_id), channel_name) WHERE id = $1 AND version = $28`,
		p.ID, p.LibraryID, p.Title, p.Year, p.Season, p.Episode, p.SubTitle, p.GuideTitle, p.GuideStart, p.Start, p.End, p.Pre, p.Post,
		p.ViewersFirst, p.State, p.Error, p.ErrorArg, srv, p.ServerName, p.Missing, p.FileID, p.BeganAt, p.FinishedAt, p.RemovedAt,
		p.Fixed, p.Edited, p.Expires, p.Version)
	if err == nil && tag.RowsAffected() == 0 {
		return errPlanChanged
	}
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

// guides is the guide of many channels at once, read once: per channel the
// programmes with one of the titles asked for it (lower case, trimmed)
// between from and to, in the channel's time. A channel without a guide has
// no entry.
func (d db) guides(ctx context.Context, want map[int64]map[string]bool, from, to time.Time) (map[int64][]store.EPGProgramme, error) {
	out := map[int64][]store.EPGProgramme{}
	if len(want) == 0 {
		return out, nil
	}
	ids := make([]int64, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	rows, err := d.pool.Query(ctx, `SELECT id, epg_channel_id, epg_offset FROM streams WHERE id = ANY($1) AND COALESCE(epg_channel_id, '') <> ''`, ids)
	if err != nil {
		return nil, err
	}
	type chanGuide struct {
		id    int64
		shift time.Duration
	}
	by := map[string][]chanGuide{} // guide channel -> the channels that use it
	titles := map[string]bool{}
	var widest time.Duration
	for rows.Next() {
		var id int64
		var guide string
		var offset int
		if err := rows.Scan(&id, &guide, &offset); err != nil {
			rows.Close()
			return nil, err
		}
		c := chanGuide{id, time.Duration(offset) * time.Minute}
		by[guide] = append(by[guide], c)
		out[id] = []store.EPGProgramme{}
		widest = max(widest, c.shift.Abs())
		for t := range want[id] {
			titles[t] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(by) == 0 {
		return out, err
	}
	guideIDs := make([]string, 0, len(by))
	for g := range by {
		guideIDs = append(guideIDs, g)
	}
	list, err := store.New(d.pool).ProgrammesTitled(ctx, guideIDs, slices.Collect(maps.Keys(titles)), from.Add(-widest), to.Add(widest))
	if err != nil {
		return nil, err
	}
	for _, g := range list {
		g.Description = ""
		for _, c := range by[g.ChannelID] {
			if !want[c.id][guideKey(g.Title)] {
				continue
			}
			x := g
			x.Start, x.Stop = g.Start.Add(c.shift), g.Stop.Add(c.shift)
			if x.Stop.After(from) && x.Start.Before(to) {
				out[c.id] = append(out[c.id], x)
			}
		}
	}
	return out, nil
}

// guideKey is a programme's title as plans and rules compare it.
func guideKey(title string) string { return strings.ToLower(strings.TrimSpace(title)) }

const ruleCols = `r.id, r.stream_id, s.name, r.guide_title, r.weekdays, r.from_minute, r.to_minute, r.only_new, r.library_id, r.title, r.season,
	r.pre_min, r.post_min, r.viewers_first, r.keep, r.keep_n, r.created_by, r.created_at, r.keep_since, r.version`

func scanRule(row pgx.Row) (recRule, error) {
	var r recRule
	err := row.Scan(&r.ID, &r.StreamID, &r.Channel, &r.GuideTitle, &r.Weekdays, &r.FromMinute, &r.ToMinute, &r.OnlyNew, &r.LibraryID, &r.Title,
		&r.Season, &r.Pre, &r.Post, &r.ViewersFirst, &r.Keep, &r.KeepN, &r.CreatedBy, &r.CreatedAt, &r.KeepSince, &r.Version)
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

// saveRule adds rule r (ID 0) or changes it, if nobody changed it since it
// was read (errPlanChanged).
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
		library_id = $7, title = $8, season = $9, pre_min = $10, post_min = $11, viewers_first = $12, keep = $13, keep_n = $14,
		keep_since = CASE WHEN keep = $13 AND keep_n = $14 THEN keep_since ELSE now() END, version = version + 1 WHERE id = $1 AND version = $15`,
		r.ID, r.GuideTitle, r.Weekdays, r.FromMinute, r.ToMinute, r.OnlyNew, r.LibraryID, r.Title, r.Season, r.Pre, r.Post, r.ViewersFirst, r.Keep, r.KeepN, r.Version)
	if err == nil && tag.RowsAffected() == 0 {
		err = errPlanChanged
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
