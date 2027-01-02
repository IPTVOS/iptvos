package store

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// EPGWindow asks for the listings of one guide channel (an EPG id of the
// sources) between From and To.
type EPGWindow struct {
	ID       string
	From, To time.Time
	// Langs: the languages its texts are wanted in, the first that a
	// programme has ("de,en"; "" = the programme's first title).
	Langs string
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
		SELECT n, id, lo, hi, langs, source_id, shift, ` + guideFrom + `
		FROM (SELECT w.n, w.id, w.lo, w.hi, w.langs, c.source_id, s.priority, make_interval(mins => s.time_offset) AS shift,
				(SELECT max(stop) FROM (SELECT p.stop FROM epg_programmes p WHERE p.source_id = c.source_id AND p.channel_id = c.channel_id ORDER BY p.start DESC LIMIT 10) l)
					+ make_interval(mins => s.time_offset) AS until
			FROM unnest($1::text[], $2::timestamptz[], $3::timestamptz[], $4::text[]) WITH ORDINALITY AS w(id, lo, hi, langs, n)
			JOIN epg_channels c ON c.channel_id = w.id JOIN epg_sources s ON s.id = c.source_id AND s.enabled) x
	)`

// guideFrom is where a source of x takes over within its window n: the end of
// what the sources before it list.
const guideFrom = `COALESCE(max(until) OVER (PARTITION BY n ORDER BY priority, source_id
			ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), '-infinity') AS from_`

func guideArgs(ws []EPGWindow) []any {
	ids, lo, hi, langs := make([]string, len(ws)), make([]time.Time, len(ws)), make([]time.Time, len(ws)), make([]string, len(ws))
	for i, w := range ws {
		ids[i], lo[i], hi[i], langs[i] = w.ID, w.From, w.To, w.Langs
	}
	return []any{ids, lo, hi, langs}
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
		// the texts of a programme in the window's languages, where it has them: only asked for when a window names one
		texts, join := `p.title, p.sub_title, p.description`, ``
		if slices.ContainsFunc(part, func(w EPGWindow) bool { return w.Langs != "" }) {
			// all three from one language: a title in one and a description in another would not be one programme
			texts = `COALESCE(t.title, p.title), CASE WHEN t.title IS NULL THEN p.sub_title ELSE t.sub_title END, CASE WHEN t.title IS NULL THEN p.description ELSE t.description END`
			join = ` LEFT JOIN LATERAL (` + textInLangs + `) t ON b.langs <> ''`
		}
		rows, err := g.tx.Query(ctx, guideBest+` SELECT b.n, greatest(p.start + b.shift, b.from_), p.stop + b.shift, `+texts+`, p.category
			FROM best b JOIN epg_programmes p ON p.source_id = b.source_id AND p.channel_id = b.id AND p.stop + b.shift > greatest(b.lo, b.from_) AND p.start + b.shift < b.hi`+join+`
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

// textInLangs: the texts of programme p in the first of the languages
// b.langs ("de,en") it has a title in. They are taken together: where that
// language has no description the programme has none, not another language's.
const textInLangs = `SELECT t.title, t.sub_title, t.description FROM epg_programme_texts t
	WHERE t.source_id = p.source_id AND t.channel_id = p.channel_id AND t.start = p.start AND t.lang = ANY(string_to_array(b.langs, ',')) AND t.title <> ''
	ORDER BY array_position(string_to_array(b.langs, ','), t.lang) LIMIT 1`

// TranslateProgrammes puts the texts of list (what Programmes returned for
// ids between from and to) into the languages wanted for each id (langs, as
// EPGWindow.Langs), where a programme has them. A panel that keeps no
// language never gets here.
func (s *Store) TranslateProgrammes(ctx context.Context, list []EPGProgramme, ids, langs []string, from, to time.Time) error {
	rows, err := s.pool.Query(ctx, programmesBest+`
		) SELECT p.channel_id, greatest(p.start + b.shift, b.from_), t.title, t.sub_title, t.description
		FROM (SELECT x.*, w.langs FROM best x JOIN unnest($1::text[], $4::text[]) w(id, langs) ON w.id = x.channel_id AND w.langs <> '') b
		JOIN epg_programmes p ON p.source_id = b.source_id AND p.channel_id = b.channel_id
			AND p.stop + b.shift > greatest($2, b.from_) AND p.start + b.shift < $3
		JOIN LATERAL (`+textInLangs+`) t ON true`, ids, from, to, langs)
	if err != nil {
		return err
	}
	type slot struct {
		id string
		at int64
	}
	found := map[slot]EPGText{}
	var id string
	var at time.Time
	var t EPGText
	if _, err := pgx.ForEachRow(rows, []any{&id, &at, &t.Title, &t.SubTitle, &t.Description}, func() error {
		found[slot{id, at.UnixNano()}] = t
		return nil
	}); err != nil || len(found) == 0 {
		return err
	}
	for i := range list {
		p := &list[i]
		t, ok := found[slot{p.ChannelID, p.Start.UnixNano()}]
		if !ok {
			continue
		}
		p.Title, p.SubTitle, p.Description = t.Title, t.SubTitle, t.Description // together (textInLangs)
	}
	return nil
}

// GuideView is how the guide of one guide id is shown to viewers, as its
// channel and the channel's category say.
type GuideView struct {
	// Language: the language its texts are wanted in ("" = the first title).
	Language string
	// Fill: a channel without a guide gets a placeholder programme in blocks
	// of this many hours (0 = none), titled FillText ("" = Name; {channel}
	// stands for Name, the channel's name).
	Fill     int
	FillText string
	Name     string
}

// NoGuidePrefix begins the guide id players get for a channel without an EPG
// id whose category fills the guide with a placeholder ("noguide.<id>").
const NoGuidePrefix = "noguide."

// Title is the title of the placeholder programme.
func (v GuideView) Title() string {
	if strings.TrimSpace(v.FillText) == "" {
		return v.Name
	}
	return strings.ReplaceAll(v.FillText, "{channel}", v.Name)
}

type guideViews struct {
	mu      sync.Mutex
	m       map[string]GuideView
	gen     uint64
	expires time.Time
}

// GuideViews returns the guide ids that have a language or a placeholder
// (most panels: none), from a cache that goes with the channel lists'. The
// map is shared and must not be changed. Where channels share a guide id, the
// first one that says something counts.
func (s *Store) GuideViews(ctx context.Context) (map[string]GuideView, error) {
	c := s.views
	gen := s.lists.gen.Load()
	c.mu.Lock()
	if c.m != nil && c.gen == gen && time.Now().Before(c.expires) {
		m := c.m
		c.mu.Unlock()
		return m, nil
	}
	c.mu.Unlock()
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name, s.epg_channel_id, COALESCE(NULLIF(s.epg_language, ''), c.epg_language, ''), COALESCE(c.epg_fill, 0), COALESCE(c.epg_fill_text, '')
		FROM streams s LEFT JOIN categories c ON c.id = s.category_id
		WHERE s.stream_type = 'live' AND (s.epg_language <> '' OR c.epg_language <> '' OR c.epg_fill > 0) ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	m := map[string]GuideView{}
	var id int64
	var key string
	var v GuideView
	if _, err := pgx.ForEachRow(rows, []any{&id, &v.Name, &key, &v.Language, &v.Fill, &v.FillText}, func() error {
		if key == "" {
			if v.Fill == 0 {
				return nil
			}
			key = NoGuidePrefix + strconv.FormatInt(id, 10)
		}
		had, ok := m[key]
		if !ok {
			m[key] = v
			return nil
		}
		if had.Language == "" {
			had.Language = v.Language
		}
		if had.Fill == 0 {
			had.Fill, had.FillText, had.Name = v.Fill, v.FillText, v.Name
		}
		m[key] = had
		return nil
	}); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.m, c.gen, c.expires = m, gen, time.Now().Add(30*time.Second)
	c.mu.Unlock()
	return m, nil
}
