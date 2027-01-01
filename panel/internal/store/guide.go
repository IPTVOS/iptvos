package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// EPGWindow asks for the listings of one guide channel (an EPG id of the
// sources) between From and To.
type EPGWindow struct {
	ID       string
	From, To time.Time
}

// EPGRevision changes with everything the sources give: an import, a source
// added, removed, switched, moved in the order or shifted in time.
func (s *Store) EPGRevision(ctx context.Context) (string, error) {
	var rev string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(md5(string_agg(concat_ws(',', id, priority, time_offset, channel_count, programme_count, extract(epoch FROM last_ok_at)), ';' ORDER BY id)), '')
		FROM epg_sources WHERE enabled`).Scan(&rev)
	return rev, err
}

// GuideSnapshot reads listings of many channels as they were at one moment,
// without keeping them (ReadGuide).
type GuideSnapshot struct{ tx pgx.Tx }

// ReadGuide runs f on one state of the guide: an import that ends meanwhile
// is not seen in half of an answer.
func (s *Store) ReadGuide(ctx context.Context, f func(*GuideSnapshot) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return f(&GuideSnapshot{tx})
	})
}

// guideBest: each window (n = its place) with the sources that list it, as
// Programmes chooses them too: the enabled one with the lowest priority number
// that has the id, and after its last programme (from_) the next one. Two
// sources are never mixed over the same time.
const guideBest = `WITH best AS (
		SELECT n, id, lo, hi, source_id, shift, ` + guideFrom + `
		FROM (SELECT w.n, w.id, w.lo, w.hi, c.source_id, s.priority, make_interval(mins => s.time_offset) AS shift,
				(SELECT max(stop) FROM (SELECT p.stop FROM epg_programmes p WHERE p.source_id = c.source_id AND p.channel_id = c.channel_id ORDER BY p.start DESC LIMIT 10) l)
					+ make_interval(mins => s.time_offset) AS until
			FROM unnest($1::text[], $2::timestamptz[], $3::timestamptz[]) WITH ORDINALITY AS w(id, lo, hi, n)
			JOIN epg_channels c ON c.channel_id = w.id JOIN epg_sources s ON s.id = c.source_id AND s.enabled) x
	)`

// guideFrom is where a source of x takes over within its window n: the end of
// what the sources before it list.
const guideFrom = `COALESCE(max(until) OVER (PARTITION BY n ORDER BY priority, source_id
			ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), '-infinity') AS from_`

func guideArgs(ws []EPGWindow) []any {
	ids, lo, hi := make([]string, len(ws)), make([]time.Time, len(ws)), make([]time.Time, len(ws))
	for i, w := range ws {
		ids[i], lo[i], hi[i] = w.ID, w.From, w.To
	}
	return []any{ids, lo, hi}
}

// Listed tells which windows have a programme.
func (g *GuideSnapshot) Listed(ctx context.Context, ws []EPGWindow) ([]bool, error) {
	rows, err := g.tx.Query(ctx, guideBest+` SELECT b.n FROM best b WHERE EXISTS (SELECT 1 FROM epg_programmes p
		WHERE p.source_id = b.source_id AND p.channel_id = b.id AND p.stop + b.shift > greatest(b.lo, b.from_) AND p.start + b.shift < b.hi)`, guideArgs(ws)...)
	if err != nil {
		return nil, err
	}
	out := make([]bool, len(ws))
	var n int
	_, err = pgx.ForEachRow(rows, []any{&n}, func() error { out[n-1] = true; return nil })
	return out, err
}

// guideBatch: how many channels one query lists, so the database sorts a
// few thousand programmes at a time.
const guideBatch = 100

// Each hands over the programmes of the windows, window after window, each in
// the order of time. p is used again for the next one.
func (g *GuideSnapshot) Each(ctx context.Context, ws []EPGWindow, f func(i int, p *EPGProgramme) error) error {
	for at := 0; at < len(ws); at += guideBatch {
		part := ws[at:min(at+guideBatch, len(ws))]
		rows, err := g.tx.Query(ctx, guideBest+` SELECT b.n, greatest(p.start + b.shift, b.from_), p.stop + b.shift, p.title, p.sub_title, p.description, p.category
			FROM best b JOIN epg_programmes p ON p.source_id = b.source_id AND p.channel_id = b.id AND p.stop + b.shift > greatest(b.lo, b.from_) AND p.start + b.shift < b.hi
			ORDER BY b.n, 2`, guideArgs(part)...)
		if err != nil {
			return err
		}
		var n int
		var p EPGProgramme
		if _, err := pgx.ForEachRow(rows, []any{&n, &p.Start, &p.Stop, &p.Title, &p.SubTitle, &p.Description, &p.Category}, func() error {
			p.ChannelID = part[n-1].ID
			return f(at+n-1, &p)
		}); err != nil {
			return err
		}
	}
	return nil
}
