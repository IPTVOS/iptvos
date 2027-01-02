package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- logo library --------------------------------------------------------------

type Logo struct {
	Path    string `json:"path"`
	Country string `json:"country"`
	Code    string `json:"code"`
	Key     string `json:"-"`
	Name    string `json:"name"`
	Size    int    `json:"size"`
}

// ReplaceLogoIndex swaps the whole library index in one transaction.
func (s *Store) ReplaceLogoIndex(ctx context.Context, logos []Logo) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM logo_library`); err != nil {
		return err
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"logo_library"}, []string{"path", "country", "code", "key", "name", "size"},
		pgx.CopyFromSlice(len(logos), func(i int) ([]any, error) {
			l := logos[i]
			return []any{l.Path, l.Country, l.Code, l.Key, l.Name, l.Size}, nil
		}))
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) LogoCount(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM logo_library`).Scan(&n)
	return n, err
}

func (s *Store) LogoExists(ctx context.Context, path string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM logo_library WHERE path = $1)`, path).Scan(&ok)
	return ok, err
}

func (s *Store) queryLogos(ctx context.Context, sql string, args ...any) ([]Logo, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Logo{}
	for rows.Next() {
		var l Logo
		if err := rows.Scan(&l.Path, &l.Country, &l.Code, &l.Key, &l.Name, &l.Size); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

const logoCols = `SELECT path, country, code, key, name, size FROM logo_library`

// SearchLogos pages through the library (q matches name or path).
func (s *Store) SearchLogos(ctx context.Context, q, country string, limit, offset int) ([]Logo, int, error) {
	var total int
	where := ` WHERE ($1 = '' OR name ILIKE '%' || $1 || '%' OR path ILIKE '%' || $1 || '%') AND ($2 = '' OR country = $2)`
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM logo_library`+where, q, country).Scan(&total); err != nil {
		return nil, 0, err
	}
	list, err := s.queryLogos(ctx, logoCols+where+` ORDER BY name, path LIMIT $3 OFFSET $4`, q, country, limit, offset)
	return list, total, err
}

// LogoCountries lists library folders with their logo count.
func (s *Store) LogoCountries(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT country, count(*) FROM logo_library GROUP BY country`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			return nil, err
		}
		out[c] = n
	}
	return out, rows.Err()
}

// SuggestLogos ranks logos for a channel: exact name key first (same country
// code preferred), then keys starting with or containing it.
func (s *Store) SuggestLogos(ctx context.Context, code, key string, limit int) ([]Logo, error) {
	if key == "" {
		return []Logo{}, nil
	}
	return s.queryLogos(ctx, logoCols+`
		WHERE key = $2 OR key LIKE $2 || '%' OR (length($2) >= 4 AND key LIKE '%' || $2 || '%')
		ORDER BY (key = $2) DESC, (code = $1) DESC, (key LIKE $2 || '%') DESC, length(key), path
		LIMIT $3`, code, key, limit)
}

// AllLogos loads the index (≈11k rows) for bulk matching.
func (s *Store) AllLogos(ctx context.Context) ([]Logo, error) {
	return s.queryLogos(ctx, logoCols)
}

// SetStreamLogos writes many logo URLs at once (id -> url).
func (s *Store) SetStreamLogos(ctx context.Context, logos map[int64]string) error {
	if len(logos) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(logos))
	urls := make([]string, 0, len(logos))
	for id, u := range logos {
		ids = append(ids, id)
		urls = append(urls, u)
	}
	_, err := s.pool.Exec(ctx, `UPDATE streams s SET logo_url = x.u, updated_at = now()
		FROM unnest($1::bigint[], $2::text[]) AS x(id, u) WHERE s.id = x.id`, ids, urls)
	if err == nil {
		s.lists.invalidate()
	}
	return err
}

// SetStreamEPGIDs writes many EPG channel ids at once (id -> tvg-id).
func (s *Store) SetStreamEPGIDs(ctx context.Context, m map[int64]string) error {
	if len(m) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(m))
	vals := make([]string, 0, len(m))
	for id, v := range m {
		ids = append(ids, id)
		vals = append(vals, v)
	}
	_, err := s.pool.Exec(ctx, `UPDATE streams s SET epg_channel_id = x.v, updated_at = now()
		FROM unnest($1::bigint[], $2::text[]) AS x(id, v) WHERE s.id = x.id`, ids, vals)
	if err == nil {
		s.lists.invalidate()
	}
	return err
}

// StreamMeta is the minimal view used by logo / EPG matching.
type StreamMeta struct {
	ID       int64
	Name     string
	Logo     string
	EPGID    string
	EPGHand  bool   // EPGID was chosen by a person
	Category string // name of the primary category ("" = none)
}

// StreamMetas lists the live channels from a source: a 24/7 channel keeps the
// logo and the generated guide its owner gave it.
func (s *Store) StreamMetas(ctx context.Context) ([]StreamMeta, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name, s.logo_url, s.epg_channel_id, s.epg_by_hand, COALESCE(c.name, '')
		FROM streams s LEFT JOIN categories c ON c.id = s.category_id
		WHERE s.stream_type = 'live' AND s.source_url NOT LIKE 'playout:%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StreamMeta
	for rows.Next() {
		var m StreamMeta
		if err := rows.Scan(&m.ID, &m.Name, &m.Logo, &m.EPGID, &m.EPGHand, &m.Category); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---- EPG ------------------------------------------------------------------------

type EPGSource struct {
	ID             int        `json:"id"`
	Name           string     `json:"name"`
	URL            string     `json:"url"`
	Enabled        bool       `json:"enabled"`
	Priority       int        `json:"priority"`
	RefreshHours   int        `json:"refresh_hours"`
	LastFetchedAt  *time.Time `json:"last_fetched_at"`
	LastError      string     `json:"last_error"`
	LastOKAt       *time.Time `json:"last_ok_at"` // when the guide in use was imported (nil = not known, or never)
	ChannelCount   int        `json:"channel_count"`
	ProgrammeCount int        `json:"programme_count"`
	TimeOffset     int        `json:"time_offset"` // minutes added to every listing
	CreatedAt      time.Time  `json:"created_at"`
	// What to look at about the guide's time zone (Zone): "offset" – the
	// source has an offset from when the panel did not read such a zone;
	// "channels" – channels that use the source have one of their own;
	// "unknown" – the panel does not know it, takes its times for UTC, and the
	// source has no offset (others in the guide may be known).
	Zone       string `json:"zone"`
	ZoneNotice string `json:"zone_notice"`
}

const epgSourceCols = `SELECT id, name, url, enabled, priority, refresh_hours, last_fetched_at, last_error,
	channel_count, programme_count, time_offset, created_at, last_ok_at,
	CASE WHEN zone_unknown <> '' AND time_offset = 0 THEN zone_unknown WHEN zone_name <> '' THEN zone_name ELSE zone_unknown END,
	CASE WHEN zone_unknown <> '' AND time_offset = 0 THEN 'unknown'
		WHEN zone_name <> '' AND channels_check AND EXISTS (SELECT 1 FROM streams t WHERE t.epg_offset <> 0 AND epg_sources.id = (` + bestSource + `)) THEN 'channels'
		WHEN zone_name <> '' AND offset_check AND time_offset <> 0 THEN 'offset' ELSE '' END
	FROM epg_sources`

// bestSource is the source the channel t takes its guide from (Programmes).
const bestSource = `SELECT c.source_id FROM epg_channels c JOIN epg_sources b ON b.id = c.source_id AND b.enabled
			WHERE c.channel_id = t.epg_channel_id ORDER BY b.priority, b.id LIMIT 1`

func scanEPGSource(row pgx.Row) (*EPGSource, error) {
	var e EPGSource
	err := row.Scan(&e.ID, &e.Name, &e.URL, &e.Enabled, &e.Priority, &e.RefreshHours, &e.LastFetchedAt, &e.LastError,
		&e.ChannelCount, &e.ProgrammeCount, &e.TimeOffset, &e.CreatedAt, &e.LastOKAt, &e.Zone, &e.ZoneNotice)
	if err != nil {
		return nil, mapErr(err)
	}
	return &e, nil
}

func (s *Store) ListEPGSources(ctx context.Context) ([]EPGSource, error) {
	rows, err := s.pool.Query(ctx, epgSourceCols+` ORDER BY priority, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EPGSource{}
	for rows.Next() {
		e, err := scanEPGSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

func (s *Store) EPGSourceByID(ctx context.Context, id int) (*EPGSource, error) {
	return scanEPGSource(s.pool.QueryRow(ctx, epgSourceCols+` WHERE id = $1`, id))
}

type EPGSourceInput struct {
	Name         *string
	URL          *string
	Enabled      *bool
	Priority     *int
	RefreshHours *int
	TimeOffset   *int
}

func (s *Store) CreateEPGSource(ctx context.Context, in EPGSourceInput) (*EPGSource, error) {
	enabled, prio, refresh := true, 100, 12
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.Priority != nil {
		prio = *in.Priority
	}
	if in.RefreshHours != nil {
		refresh = *in.RefreshHours
	}
	var id int
	if err := s.pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url, enabled, priority, refresh_hours, time_offset)
		VALUES ($1, $2, $3, $4, $5, COALESCE($6, 0)) RETURNING id`, deref(in.Name), deref(in.URL), enabled, prio, refresh, in.TimeOffset).Scan(&id); err != nil {
		return nil, mapErr(err)
	}
	return s.EPGSourceByID(ctx, id)
}

func (s *Store) UpdateEPGSource(ctx context.Context, id int, in EPGSourceInput) (*EPGSource, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE epg_sources SET
		name = COALESCE($2, name), url = COALESCE($3, url), enabled = COALESCE($4, enabled),
		priority = COALESCE($5, priority), refresh_hours = COALESCE($6, refresh_hours),
		time_offset = COALESCE($7, time_offset), 
		offset_check = offset_check AND ($7::int IS NULL OR zone_name = '' AND $7 = time_offset),
		channels_check = channels_check AND ($7::int IS NULL OR zone_name = '')
		WHERE id = $1`, id, in.Name, in.URL, in.Enabled, in.Priority, in.RefreshHours, in.TimeOffset)
	if err != nil {
		return nil, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.EPGSourceByID(ctx, id)
}

func (s *Store) DeleteEPGSource(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM epg_sources WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DueEPGSources returns enabled sources whose refresh interval has passed, and
// those whose last import failed an hour ago or longer (a vendor or a guide
// host that was briefly away must not cost the guide half a day).
// EPGSourceDue makes a source due at the next round of imports.
func (s *Store) EPGSourceDue(ctx context.Context, id int) error {
	_, err := s.pool.Exec(ctx, `UPDATE epg_sources SET last_fetched_at = NULL WHERE id = $1`, id)
	return err
}

func (s *Store) DueEPGSources(ctx context.Context) ([]EPGSource, error) {
	rows, err := s.pool.Query(ctx, epgSourceCols+` WHERE enabled AND
		(last_fetched_at IS NULL OR last_fetched_at < now() - make_interval(hours => refresh_hours)
			OR (last_error <> '' AND last_fetched_at < now() - interval '1 hour'))`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EPGSource
	for rows.Next() {
		e, err := scanEPGSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

func (s *Store) EPGFetchFailed(ctx context.Context, id int, msg string) error {
	_, err := s.pool.Exec(ctx, `UPDATE epg_sources SET last_fetched_at = now(), last_error = $2 WHERE id = $1`, id, msg)
	return err
}

type EPGChannel struct {
	SourceID   int    `json:"source_id"`
	ChannelID  string `json:"channel_id"`
	Name       string `json:"name"`
	Icon       string `json:"icon"`
	SourceName string `json:"source_name,omitempty"`
	Priority   int    `json:"-"`
}

type EPGProgramme struct {
	ChannelID   string    `json:"channel_id"`
	Start       time.Time `json:"start"`
	Stop        time.Time `json:"stop"`
	Title       string    `json:"title"`
	SubTitle    string    `json:"sub_title,omitempty"`
	Description string    `json:"description,omitempty"`
	Category    string    `json:"category,omitempty"`
	// What the guide says about an episode: its season and number (0: it
	// does not say) and whether it is new (EPGNew, EPGRepeat; 0: not said).
	Season  int `json:"season,omitempty"`
	Episode int `json:"episode,omitempty"`
	Shown   int `json:"shown,omitempty"`
	// Open: the guide does not say when it ends. It is stored until the
	// channel's next programme (openUntil at most), without one until Stop.
	Open bool `json:"-"`
	// Texts: its texts in the languages the panel keeps, when the guide
	// gives it in several (an import's; epg_programme_texts).
	Texts []EPGText `json:"-"`
}

// EPGText is a programme's texts in one language (two letters); an empty
// one: the guide has it only in the programme's first language.
type EPGText struct {
	Lang, Title, SubTitle, Description string
}

// EPGProgramme.Shown.
const (
	EPGNew    = 1
	EPGRepeat = 2
)

// openUntil: the longest a programme without an end lasts until the next one.
const openUntil = 6 * time.Hour

// EPGParts takes a guide part by part (ReplaceEPGParts).
type EPGParts struct {
	// Add stores one part. A channel handed over again replaces the one
	// before; of a programme handed over twice (the same channel and start)
	// the first stays.
	Add func([]EPGChannel, []EPGProgramme) error
	// Group runs f and keeps what it added only when f returns nil: a guide
	// of several (a pack's countries) that fails half way leaves nothing
	// behind, and the ones before it stay.
	Group func(f func() error) error
	// Reach gives the end of the last programme of every channel handed over
	// so far that has one after since.
	Reach func(since time.Time) (map[string]time.Time, error)

	// What fill found out about the guide, stored with it: the time zones it
	// names (EPGSource.Zone), and that it is not all of it.
	Zone, UnknownZone string
	Partial           bool
	// Keep tells which channels of the guide before stay, with their
	// programmes, when nothing of them was handed over (nil: none).
	Keep func(channelID string) bool
}

// EPGKeepPast: how far back listings are kept (catch-up reaches 7 days back).
const EPGKeepPast = 7 * 24 * time.Hour

const epgReach = `SELECT channel_id, max(stop) FROM epg_programmes WHERE source_id = $1 GROUP BY channel_id HAVING max(stop) > $2`

// EPGReach gives the end of the last programme of each of a source's channels
// that has one after since, in the source's own times (without its offset).
func (s *Store) EPGReach(ctx context.Context, sourceID int, since time.Time) (map[string]time.Time, error) {
	rows, err := s.pool.Query(ctx, epgReach, sourceID, since)
	return scanReach(rows, err)
}

func scanReach(rows pgx.Rows, err error) (map[string]time.Time, error) {
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	var id string
	var end time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &end}, func() error { out[id] = end; return nil })
	return out, err
}

// ReplaceEPGParts replaces a source's guide with what fill hands over, part
// by part (a few thousand programmes at a time as the guide is read; a pack
// of IPTV OS EPG: country after country), in one transaction: the guide
// before stays readable until every part is in, and stays for good when fill
// fails. Each part goes to the database as it comes, so the memory an import
// needs does not follow the size of the guide. Of the guide before, the
// programmes of a channel that ended before its first new one stay, as far
// back as EPGKeepPast. It returns the channels and programmes of the new one.
func (s *Store) ReplaceEPGParts(ctx context.Context, sourceID int, fill func(*EPGParts) error) (int, int, error) {
	var tx pgx.Tx // the whole replacement
	var in pgx.Tx // where parts go now: tx, or the savepoint of a group
	defer func() {
		if tx != nil {
			_ = tx.Rollback(ctx)
		}
	}()
	nc, np := 0, 0
	grouped := false
	add := func(chans []EPGChannel, progs []EPGProgramme) error {
		if tx == nil { // the first part: only now a connection and the guide before go – not while the first download runs
			t, err := s.pool.Begin(ctx)
			if err != nil {
				return err
			}
			tx, in = t, t
			// what is over now and may not be in the new guide, which often starts today (catch-up reaches back)
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE epg_programmes_past ON COMMIT DROP AS
				SELECT * FROM epg_programmes WHERE source_id = $1 AND stop > now() - $2::interval AND start < now()`, sourceID, EPGKeepPast); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE epg_channels_before ON COMMIT DROP AS SELECT channel_id FROM epg_channels WHERE source_id = $1`, sourceID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM epg_programmes WHERE source_id = $1`, sourceID); err != nil {
				return err
			}
			// the texts in further languages go the same way as their programmes
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE epg_texts_past ON COMMIT DROP AS
				SELECT * FROM epg_programme_texts WHERE source_id = $1 AND start < now()`, sourceID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM epg_programme_texts WHERE source_id = $1`, sourceID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM epg_channels WHERE source_id = $1`, sourceID); err != nil {
				return err
			}
			// programmes go through here: a guide may list one twice (the first counts), and
			// nobody keeps a list of millions of them in memory to know
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE epg_programmes_part (LIKE epg_programmes) ON COMMIT DROP`); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE epg_programmes_open (channel_id text, start timestamptz) ON COMMIT DROP`); err != nil {
				return err
			}
		}
		if grouped && in == tx { // a group's first part: its savepoint, as late as the transaction itself
			sp, err := tx.Begin(ctx)
			if err != nil {
				return err
			}
			in = sp
		}
		if len(chans) > 0 {
			at := make(map[string]int, len(chans)) // a channel twice in one part: the later one
			ids, names, icons := make([]string, 0, len(chans)), make([]string, 0, len(chans)), make([]string, 0, len(chans))
			for _, c := range chans {
				if i, ok := at[c.ChannelID]; ok {
					names[i], icons[i] = c.Name, c.Icon
					continue
				}
				at[c.ChannelID] = len(ids)
				ids, names, icons = append(ids, c.ChannelID), append(names, c.Name), append(icons, c.Icon)
			}
			// one that was there replaces the one before (ParseEach: a channel programmes named first)
			var added int
			if err := in.QueryRow(ctx, `WITH put AS (
					INSERT INTO epg_channels (source_id, channel_id, name, icon)
					SELECT $1, u.id, u.name, u.icon FROM unnest($2::text[], $3::text[], $4::text[]) u(id, name, icon)
					ON CONFLICT (source_id, channel_id) DO UPDATE SET name = EXCLUDED.name, icon = EXCLUDED.icon
					RETURNING (xmax = 0) AS added)
				SELECT count(*) FILTER (WHERE added) FROM put`, sourceID, ids, names, icons).Scan(&added); err != nil {
				return err
			}
			nc += added
		}
		if len(progs) > 0 {
			type slot struct {
				ch string
				at int64
			}
			had := make(map[slot]bool, len(progs)) // listed twice in one part: the first (across parts the database sees to it)
			first := progs[:0]
			for _, p := range progs {
				if k := (slot{p.ChannelID, p.Start.UnixNano()}); !had[k] {
					had[k] = true
					first = append(first, p)
				}
			}
			progs = first
			if _, err := in.CopyFrom(ctx, pgx.Identifier{"epg_programmes_part"},
				[]string{"source_id", "channel_id", "start", "stop", "title", "sub_title", "description", "category", "season", "episode", "shown"},
				pgx.CopyFromSlice(len(progs), func(i int) ([]any, error) {
					p := progs[i]
					return []any{sourceID, p.ChannelID, p.Start, p.Stop, p.Title, p.SubTitle, p.Description, p.Category, p.Season, p.Episode, p.Shown}, nil
				})); err != nil {
				return err
			}
			tag, err := in.Exec(ctx, `INSERT INTO epg_programmes (source_id, channel_id, start, stop, title, sub_title, description, category, season, episode, shown)
				SELECT source_id, channel_id, start, stop, title, sub_title, description, category, season, episode, shown FROM epg_programmes_part
				ON CONFLICT (source_id, channel_id, start) DO NOTHING`)
			if err != nil {
				return err
			}
			np += int(tag.RowsAffected())
			if _, err := in.Exec(ctx, `TRUNCATE epg_programmes_part`); err != nil {
				return err
			}
			var ids []string
			var starts []time.Time
			for _, p := range progs {
				if p.Open {
					ids, starts = append(ids, p.ChannelID), append(starts, p.Start)
				}
			}
			if len(ids) > 0 {
				if _, err := in.Exec(ctx, `INSERT INTO epg_programmes_open SELECT * FROM unnest($1::text[], $2::timestamptz[])`, ids, starts); err != nil {
					return err
				}
			}
			if err := addEPGTexts(ctx, in, sourceID, progs); err != nil {
				return err
			}
		}
		return nil
	}
	group := func(f func() error) error {
		if grouped {
			return errors.New("a group of guide parts inside another")
		}
		grouped = true
		c0, p0 := nc, np
		err := f()
		grouped = false
		if in == tx { // nothing was added
			return err
		}
		sp := in
		in = tx
		if err != nil {
			nc, np = c0, p0
			if rerr := sp.Rollback(ctx); rerr != nil {
				return errors.Join(err, rerr)
			}
			return err
		}
		return sp.Commit(ctx)
	}
	reach := func(since time.Time) (map[string]time.Time, error) {
		if tx == nil {
			return nil, nil
		}
		rows, err := in.Query(ctx, epgReach, sourceID, since)
		return scanReach(rows, err)
	}
	parts := &EPGParts{Add: add, Group: group, Reach: reach}
	if err := fill(parts); err != nil {
		return 0, 0, err
	}
	if tx == nil || nc == 0 { // nothing came: the guide before stays
		return 0, 0, nil
	}
	// a programme without an end runs until the next one, now that every part is in
	if _, err := tx.Exec(ctx, `UPDATE epg_programmes p SET stop = n.next
		FROM (SELECT channel_id, start, lead(start) OVER (PARTITION BY channel_id ORDER BY start) AS next FROM epg_programmes
			WHERE source_id = $1 AND channel_id IN (SELECT channel_id FROM epg_programmes_open)) n
		WHERE p.source_id = $1 AND p.channel_id = n.channel_id AND p.start = n.start AND n.next <= p.start + $2::interval
			AND EXISTS (SELECT 1 FROM epg_programmes_open o WHERE o.channel_id = p.channel_id AND o.start = p.start)`, sourceID, openUntil); err != nil {
		return 0, 0, err
	}
	if parts.Keep != nil {
		c, p, err := s.keepEPG(ctx, tx, sourceID, parts.Keep)
		if err != nil {
			return 0, 0, err
		}
		nc, np = nc+c, np+p
	}
	if err := missingEPGIDs(ctx, tx, sourceID, !parts.Partial); err != nil {
		return 0, 0, err
	}
	// each channel's programmes from before the new guide's first one
	var past int
	if err := tx.QueryRow(ctx, `WITH back AS (INSERT INTO epg_programmes
		SELECT p.* FROM epg_programmes_past p JOIN epg_channels c USING (source_id, channel_id)
		LEFT JOIN (SELECT channel_id, min(start) AS start FROM epg_programmes WHERE source_id = $1 GROUP BY channel_id) n USING (channel_id)
		WHERE n.start IS NULL OR p.stop <= n.start
		ON CONFLICT DO NOTHING RETURNING channel_id, start),
		texts AS (INSERT INTO epg_programme_texts SELECT t.* FROM epg_texts_past t JOIN back USING (channel_id, start) ON CONFLICT DO NOTHING)
		SELECT count(*) FROM back`, sourceID).Scan(&past); err != nil {
		return 0, 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE epg_sources SET last_fetched_at = now(), last_ok_at = now(), last_error = '',
		channel_count = $2, programme_count = $3,
		guide_until = (SELECT max(stop) FROM epg_programmes WHERE source_id = $1),
		zone_name = $4, zone_unknown = $5 WHERE id = $1`, sourceID, nc, np+past, parts.Zone, parts.UnknownZone); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	tx = nil
	return nc, np, nil
}

// keepEPG copies the channels of the guide before that keep names and the new
// one (tx) does not have. Outside of tx the guide before is still there.
func (s *Store) keepEPG(ctx context.Context, tx pgx.Tx, sourceID int, keep func(string) bool) (int, int, error) {
	rows, err := tx.Query(ctx, `SELECT channel_id FROM epg_channels_before b
		WHERE NOT EXISTS (SELECT 1 FROM epg_channels c WHERE c.source_id = $1 AND c.channel_id = b.channel_id)`, sourceID)
	if err != nil {
		return 0, 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, err
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return !keep(id) })
	if len(ids) == 0 {
		return 0, 0, nil
	}
	n := [2]int{}
	for i, t := range []struct{ table, cols, where string }{
		{"epg_channels", "source_id, channel_id, name, icon", ""},
		{"epg_programmes", "source_id, channel_id, start, stop, title, sub_title, description, category, season, episode, shown", " AND stop > now() - make_interval(secs => $3)"},
	} {
		args := []any{sourceID, ids}
		if t.where != "" {
			args = append(args, EPGKeepPast.Seconds())
		}
		old, err := s.pool.Query(ctx, `SELECT `+t.cols+` FROM `+t.table+` WHERE source_id = $1 AND channel_id = ANY($2)`+t.where, args...)
		if err != nil {
			return 0, 0, err
		}
		c, err := tx.CopyFrom(ctx, pgx.Identifier{t.table}, strings.Split(t.cols, ", "), old)
		old.Close()
		if err != nil {
			return 0, 0, err
		}
		n[i] = int(c)
	}
	// and their texts in further languages
	old, err := s.pool.Query(ctx, `SELECT source_id, channel_id, start, lang, title, sub_title, description FROM epg_programme_texts
		WHERE source_id = $1 AND channel_id = ANY($2)`, sourceID, ids)
	if err != nil {
		return 0, 0, err
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"epg_programme_texts"}, []string{"source_id", "channel_id", "start", "lang", "title", "sub_title", "description"}, old)
	old.Close()
	if err != nil {
		return 0, 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM epg_programme_texts t WHERE t.source_id = $1 AND t.channel_id = ANY($2)
		AND NOT EXISTS (SELECT 1 FROM epg_programmes p WHERE p.source_id = t.source_id AND p.channel_id = t.channel_id AND p.start = t.start)`, sourceID, ids); err != nil {
		return 0, 0, err
	}
	return n[0], n[1], nil
}

// addEPGTexts stores the texts in further languages of the programmes of one
// part. Nothing is sent for a guide in one language.
func addEPGTexts(ctx context.Context, tx pgx.Tx, sourceID int, progs []EPGProgramme) error {
	var chans, langs, titles, subs, descs []string
	var starts []time.Time
	for _, p := range progs {
		for _, t := range p.Texts {
			chans, starts, langs = append(chans, p.ChannelID), append(starts, p.Start), append(langs, t.Lang)
			titles, subs, descs = append(titles, t.Title), append(subs, t.SubTitle), append(descs, t.Description)
		}
	}
	if len(chans) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO epg_programme_texts (source_id, channel_id, start, lang, title, sub_title, description)
		SELECT $1, x.* FROM unnest($2::text[], $3::timestamptz[], $4::text[], $5::text[], $6::text[], $7::text[]) x
		ON CONFLICT DO NOTHING`, sourceID, chans, starts, langs, titles, subs, descs)
	return err
}

// missingEPGIDs keeps the ids a source had and has no more, until they are
// missing for 3 days and 3 imports; whole = this import counts as one.
func missingEPGIDs(ctx context.Context, tx pgx.Tx, sourceID int, whole bool) error {
	for _, sql := range []string{
		`DELETE FROM epg_ids_missing m USING epg_channels c WHERE $2::boolean IS NOT NULL AND m.source_id = $1 AND c.source_id = $1 AND c.channel_id = m.channel_id`,
		`UPDATE epg_ids_missing SET imports = imports + 1 WHERE source_id = $1 AND $2`,
		`INSERT INTO epg_ids_missing (source_id, channel_id, imports) SELECT $1, b.channel_id, $2::boolean::int FROM epg_channels_before b
			WHERE NOT EXISTS (SELECT 1 FROM epg_channels c WHERE c.source_id = $1 AND c.channel_id = b.channel_id) ON CONFLICT DO NOTHING`,
		`DELETE FROM epg_ids_missing WHERE source_id = $1 AND $2 AND imports >= 3 AND since < now() - interval '3 days'`,
	} {
		if _, err := tx.Exec(ctx, sql, sourceID, whole); err != nil {
			return err
		}
	}
	return nil
}

// AllEPGChannels returns the channels of enabled sources (best source first).
func (s *Store) AllEPGChannels(ctx context.Context) ([]EPGChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.source_id, c.channel_id, c.name, c.icon, s.name, s.priority
		FROM epg_channels c JOIN epg_sources s ON s.id = c.source_id AND s.enabled
		ORDER BY s.priority, s.id, c.channel_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EPGChannel
	for rows.Next() {
		var c EPGChannel
		if err := rows.Scan(&c.SourceID, &c.ChannelID, &c.Name, &c.Icon, &c.SourceName, &c.Priority); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SearchEPGChannels finds channels by id or name (for the channel picker).
func (s *Store) SearchEPGChannels(ctx context.Context, q string, limit int) ([]EPGChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.source_id, c.channel_id, c.name, c.icon, s.name, s.priority
		FROM epg_channels c JOIN epg_sources s ON s.id = c.source_id AND s.enabled
		WHERE $1 = '' OR c.channel_id ILIKE '%' || $1 || '%' OR c.name ILIKE '%' || $1 || '%'
		ORDER BY (c.name ILIKE $1) DESC, (c.name ILIKE $1 || '%') DESC, s.priority, c.name LIMIT $2`, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EPGChannel{}
	for rows.Next() {
		var c EPGChannel
		if err := rows.Scan(&c.SourceID, &c.ChannelID, &c.Name, &c.Icon, &c.SourceName, &c.Priority); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// programmesBest: the sources of the channel ids $1, as Programmes chooses
// them (the CTE is closed by who uses it).
const programmesBest = `
		WITH best AS (
			SELECT n AS channel_id, source_id, shift, ` + guideFrom + `
			FROM (SELECT c.channel_id AS n, c.source_id, s.priority, make_interval(mins => s.time_offset) AS shift,
					(SELECT max(stop) FROM (SELECT p.stop FROM epg_programmes p WHERE p.source_id = c.source_id AND p.channel_id = c.channel_id ORDER BY p.start DESC LIMIT 10) l)
						+ make_interval(mins => s.time_offset) AS until
				FROM epg_channels c JOIN epg_sources s ON s.id = c.source_id AND s.enabled
				WHERE c.channel_id = ANY($1)) x`

// Programmes returns the listings of the given channel ids between from and
// to, each channel taken from its best (lowest priority) enabled source and,
// after that one's last programme, from the next.
func (s *Store) Programmes(ctx context.Context, channelIDs []string, from, to time.Time, perChannel int) ([]EPGProgramme, error) {
	return s.programmes(ctx, channelIDs, from, to, perChannel, nil)
}

// ProgrammesTitled is Programmes for the programmes with one of the given
// titles only (lower case, trimmed): what planned recordings look for in
// the guides of many channels at once.
func (s *Store) ProgrammesTitled(ctx context.Context, channelIDs, titles []string, from, to time.Time) ([]EPGProgramme, error) {
	if len(titles) == 0 {
		return nil, nil
	}
	return s.programmes(ctx, channelIDs, from, to, 0, titles)
}

func (s *Store) programmes(ctx context.Context, channelIDs []string, from, to time.Time, perChannel int, titles []string) ([]EPGProgramme, error) {
	if len(channelIDs) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, programmesBest+`
		), ranked AS (
			SELECT p.channel_id, greatest(p.start + b.shift, b.from_) AS start, p.stop + b.shift AS stop, p.title, p.sub_title, p.description, p.category,
			       p.season, p.episode, p.shown,
			       row_number() OVER (PARTITION BY p.channel_id ORDER BY greatest(p.start + b.shift, b.from_)) AS n
			FROM epg_programmes p JOIN best b ON b.source_id = p.source_id AND b.channel_id = p.channel_id
			WHERE p.stop + b.shift > greatest($2, b.from_) AND p.start + b.shift < $3 AND ($5::text[] IS NULL OR lower(btrim(p.title)) = ANY($5))
		)
		SELECT channel_id, start, stop, title, sub_title, description, category, season, episode, shown FROM ranked
		WHERE $4 = 0 OR n <= $4 ORDER BY channel_id, start`, channelIDs, from, to, perChannel, titles)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EPGProgramme
	for rows.Next() {
		var p EPGProgramme
		if err := rows.Scan(&p.ChannelID, &p.Start, &p.Stop, &p.Title, &p.SubTitle, &p.Description, &p.Category, &p.Season, &p.Episode, &p.Shown); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AllEPGIDs returns the ids of every source, enabled or not, and those one had
// until lately: a guide without a channel for once does not cost the channel
// its id.
func (s *Store) AllEPGIDs(ctx context.Context) (map[string]bool, error) {
	return s.epgIDs(ctx, `SELECT channel_id FROM epg_channels UNION SELECT channel_id FROM epg_ids_missing`)
}

// KnownEPGIDs returns which of the ids exist in an enabled source.
func (s *Store) KnownEPGIDs(ctx context.Context) (map[string]bool, error) {
	return s.epgIDs(ctx, `SELECT DISTINCT c.channel_id FROM epg_channels c
		JOIN epg_sources s ON s.id = c.source_id AND s.enabled`)
}

func (s *Store) epgIDs(ctx context.Context, sql string) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
