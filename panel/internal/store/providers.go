package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

// Provider is an upstream M3U line. URLEnc / ProxyEnc are sealed with
// SECRET_KEY and never leave the server.
type Provider struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	URLEnc         string     `json:"-"`
	Host           string     `json:"host"`
	MaxConnections int        `json:"max_connections"`
	EnforceLimit   bool       `json:"enforce_limit"`
	UserAgent      string     `json:"user_agent"`
	ProxyEnc       string     `json:"-"`
	HasProxy       bool       `json:"has_proxy"`
	ProxyID        *int64     `json:"proxy_id"`       // the proxy its sources go out through, or
	ProxyGroupID   *int64     `json:"proxy_group_id"` // the group of proxies (0334)
	Enabled        bool       `json:"enabled"`
	Notes          string     `json:"notes"`
	EntryCount     int        `json:"entry_count"`
	EntryLive      int        `json:"entry_live"`   // by kind, as of the last download
	EntryMovies    int        `json:"entry_movies"` // (0 until the first one after 0146)
	EntrySeries    int        `json:"entry_series"`
	LastFetchedAt  *time.Time `json:"last_fetched_at"`
	LastError      string     `json:"last_error"`
	CreatedAt      time.Time  `json:"created_at"`
	StreamCount    int        `json:"stream_count"`  // channels fed by this provider
	MissingCount   int        `json:"missing_count"` // channels whose entry left the playlist
	// Account is what the provider's own panel reports about the line
	// (Xtream Codes player_api user_info), as of the last check.
	Account ProviderAccount `json:"account"`
	// LastDiff: what changed in the playlist at the last reload (see
	// package provider, Diff); nil until two reloads were compared.
	LastDiff   json.RawMessage `json:"last_diff"`
	LastDiffAt *time.Time      `json:"last_diff_at"`
	// ImportMapping: the groups' category / bouquet choices of the last
	// import from this provider; the review preselects them next time.
	ImportMapping json.RawMessage `json:"import_mapping"`
	// AutoAdd: new entries of the imported groups are added every day, up to
	// AutoAddLimit at once (more wait for a person); AutoAddResult is the last run.
	AutoAdd       bool                `json:"auto_add"`
	AutoAddLimit  int                 `json:"auto_add_limit"`
	AutoAddMode   string              `json:"auto_add_mode"` // the new live channels' mode (runmode.go)
	AutoAddResult *ProviderAutoResult `json:"auto_add_result"`
}

// ProviderAccount is the provider line's account as its panel reports it.
type ProviderAccount struct {
	Supported      bool       `json:"supported"` // the line is an Xtream Codes one
	Auth           bool       `json:"auth"`      // the provider accepts the login
	Status         string     `json:"status"`    // Active, Banned, Disabled, Expired …
	MaxConnections int        `json:"max_connections"`
	ActiveCons     int        `json:"active_cons"` // open on the line, all its users
	ExpDate        *time.Time `json:"exp_date"`    // nil = unlimited or unknown
	Unlimited      bool       `json:"unlimited"`
	IsTrial        bool       `json:"is_trial"`
	CheckedAt      *time.Time `json:"checked_at"`
	Error          string     `json:"error"`
}

const providerCols = `p.id, p.name, p.url_enc, p.host, p.max_connections, p.enforce_limit, p.user_agent, p.proxy_enc,
	p.enabled, p.notes, p.entry_count, p.entry_live, p.entry_movies, p.entry_series, p.last_fetched_at, p.last_error, p.created_at,
	(SELECT count(*) FROM streams s WHERE s.provider_id = p.id),
	(SELECT count(*) FROM streams s WHERE s.provider_id = p.id AND s.source_missing_at IS NOT NULL),
	p.acct_supported, p.acct_auth, p.acct_status, p.acct_max_connections, p.acct_active_cons, p.acct_exp_date,
	p.acct_unlimited, p.acct_is_trial, p.acct_checked_at, p.acct_error, p.last_diff, p.last_diff_at, p.import_mapping,
	p.auto_add, p.auto_add_limit, p.auto_add_mode, p.auto_add_result, p.proxy_id, p.proxy_group_id`

func scanProvider(row interface{ Scan(...any) error }) (*Provider, error) {
	var p Provider
	var diff, mapping, auto []byte
	a := &p.Account
	err := row.Scan(&p.ID, &p.Name, &p.URLEnc, &p.Host, &p.MaxConnections, &p.EnforceLimit, &p.UserAgent, &p.ProxyEnc,
		&p.Enabled, &p.Notes, &p.EntryCount, &p.EntryLive, &p.EntryMovies, &p.EntrySeries, &p.LastFetchedAt, &p.LastError, &p.CreatedAt, &p.StreamCount, &p.MissingCount,
		&a.Supported, &a.Auth, &a.Status, &a.MaxConnections, &a.ActiveCons, &a.ExpDate, &a.Unlimited, &a.IsTrial, &a.CheckedAt, &a.Error,
		&diff, &p.LastDiffAt, &mapping, &p.AutoAdd, &p.AutoAddLimit, &p.AutoAddMode, &auto, &p.ProxyID, &p.ProxyGroupID)
	if err != nil {
		return nil, mapErr(err)
	}
	p.HasProxy = p.ProxyEnc != "" || p.ProxyID != nil || p.ProxyGroupID != nil
	if len(diff) > 0 {
		p.LastDiff = json.RawMessage(diff)
	}
	if len(auto) > 0 {
		_ = json.Unmarshal(auto, &p.AutoAddResult)
	}
	if len(mapping) > 0 {
		p.ImportMapping = json.RawMessage(mapping)
	}
	return &p, nil
}

func (s *Store) ListProviders(ctx context.Context) ([]Provider, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+providerCols+` FROM providers p ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) ProviderByID(ctx context.Context, id int64) (*Provider, error) {
	return scanProvider(s.pool.QueryRow(ctx, `SELECT `+providerCols+` FROM providers p WHERE p.id = $1`, id))
}

// ProviderInput is used for create (all fields) and update (nil = unchanged).
type ProviderInput struct {
	Name           *string
	URLEnc         *string
	Host           *string
	MaxConnections *int
	EnforceLimit   *bool
	UserAgent      *string
	ProxyEnc       *string
	Enabled        *bool
	Notes          *string
	AutoAdd        *bool   // update only
	AutoAddLimit   *int    // update only
	AutoAddMode    *string // update only
	// SetProxy: ProxyID or ProxyGroupID (or neither) replace what the
	// sources go out through; the single proxy of before ends with it.
	SetProxy     bool
	ProxyID      *int64
	ProxyGroupID *int64
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func (s *Store) CreateProvider(ctx context.Context, in ProviderInput) (*Provider, error) {
	maxConn, enforce, enabled := 1, true, true
	if in.MaxConnections != nil {
		maxConn = *in.MaxConnections
	}
	if in.EnforceLimit != nil {
		enforce = *in.EnforceLimit
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO providers (name, url_enc, host, max_connections, enforce_limit, user_agent, proxy_enc, enabled, notes, proxy_id, proxy_group_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		deref(in.Name), deref(in.URLEnc), deref(in.Host), maxConn, enforce, deref(in.UserAgent),
		deref(in.ProxyEnc), enabled, deref(in.Notes), in.ProxyID, in.ProxyGroupID).Scan(&id)
	if err != nil {
		return nil, mapErr(err)
	}
	return s.ProviderByID(ctx, id)
}

func (s *Store) UpdateProvider(ctx context.Context, id int64, in ProviderInput) (*Provider, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE providers SET
			name            = COALESCE($2, name),
			url_enc         = COALESCE($3, url_enc),
			host            = COALESCE($4, host),
			max_connections = COALESCE($5, max_connections),
			enforce_limit   = COALESCE($6, enforce_limit),
			user_agent      = COALESCE($7, user_agent),
			proxy_enc       = CASE WHEN $13 THEN '' ELSE COALESCE($8, proxy_enc) END,
			proxy_id        = CASE WHEN $13 THEN $14 ELSE proxy_id END,
			proxy_group_id  = CASE WHEN $13 THEN $15 ELSE proxy_group_id END,
			enabled         = COALESCE($9, enabled),
			notes           = COALESCE($10, notes),
			auto_add        = COALESCE($11, auto_add),
			auto_add_limit  = COALESCE($12, auto_add_limit),
			auto_add_mode   = COALESCE($16, auto_add_mode),
			updated_at      = now()
		WHERE id = $1`,
		id, in.Name, in.URLEnc, in.Host, in.MaxConnections, in.EnforceLimit, in.UserAgent, in.ProxyEnc, in.Enabled, in.Notes, in.AutoAdd, in.AutoAddLimit,
		in.SetProxy, in.ProxyID, in.ProxyGroupID, in.AutoAddMode)
	if err != nil {
		return nil, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.ProviderByID(ctx, id)
}

func (s *Store) DeleteProvider(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM providers WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.lists.invalidate()
	return nil
}

// EntryCounts is a playlist counted by kind; the total is the three summed.
type EntryCounts struct {
	Live, Movies, Series int
}

// ProviderFetched records the outcome of a playlist download. A failed
// download keeps the counts of the last good one.
func (s *Store) ProviderFetched(ctx context.Context, id int64, n EntryCounts, fetchErr string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE providers SET last_fetched_at = now(), last_error = $5,
			entry_count  = CASE WHEN $5 = '' THEN $2::int + $3::int + $4::int ELSE entry_count END,
			entry_live   = CASE WHEN $5 = '' THEN $2::int ELSE entry_live END,
			entry_movies = CASE WHEN $5 = '' THEN $3 ELSE entry_movies END,
			entry_series = CASE WHEN $5 = '' THEN $4 ELSE entry_series END
		WHERE id = $1`, id, n.Live, n.Movies, n.Series, fetchErr)
	return err
}

// LinkProviderStreams assigns streams whose source URL appears in the
// provider's playlist (and that have no provider yet) to that provider.
func (s *Store) LinkProviderStreams(ctx context.Context, id int64, urls []string) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE streams SET provider_id = $1
		WHERE provider_id IS NULL AND source_url = ANY($2)`, id, urls)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() > 0 {
		s.lists.invalidate()
	}
	return tag.RowsAffected(), nil
}

// StreamRef is a minimal stream reference used for matching.
type StreamRef struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Slug       string `json:"stream_slug"`
	SourceURL  string `json:"-"`
	ProviderID *int64 `json:"provider_id"`
}

func (s *Store) StreamRefs(ctx context.Context) ([]StreamRef, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, stream_slug, source_url, provider_id FROM streams`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StreamRef
	for rows.Next() {
		var r StreamRef
		if err := rows.Scan(&r.ID, &r.Name, &r.Slug, &r.SourceURL, &r.ProviderID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ProviderOfSlugs maps stream slugs to their provider (only streams with one).
func (s *Store) ProviderOfSlugs(ctx context.Context, slugs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(slugs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT stream_slug, provider_id FROM streams
		WHERE provider_id IS NOT NULL AND stream_slug = ANY($1)`, slugs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug string
		var id int64
		if err := rows.Scan(&slug, &id); err != nil {
			return nil, err
		}
		out[slug] = id
	}
	return out, rows.Err()
}

// StreamByID returns one stream (enabled or not).
func (s *Store) StreamByID(ctx context.Context, id int64) (*Stream, error) {
	return scanStream(s.pool.QueryRow(ctx, streamSelect+` WHERE s.id = $1`, id))
}

// UniqueSlug returns base, or base-2, base-3 … when the slug is taken.
func (s *Store) UniqueSlug(ctx context.Context, base string) (string, error) {
	if base == "" {
		base = "stream"
	}
	for i := 1; i < 1000; i++ {
		slug := base
		if i > 1 {
			suffix := "-" + strconv.Itoa(i)
			if len(slug)+len(suffix) > 64 {
				slug = slug[:64-len(suffix)]
			}
			slug += suffix
		}
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM streams WHERE stream_slug = $1)`, slug).Scan(&exists); err != nil {
			return "", err
		}
		if !exists {
			return slug, nil
		}
	}
	return base + "-" + strconv.Itoa(int(time.Now().Unix()%100000)), nil
}

// AllSettings returns every key/value pair of the settings table.
func (s *Store) AllSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// SetProviderMaxConnections stores the limit the provider itself reports.
func (s *Store) SetProviderMaxConnections(ctx context.Context, id int64, n int) error {
	_, err := s.pool.Exec(ctx, `UPDATE providers SET max_connections = $2 WHERE id = $1`, id, n)
	return err
}

// SaveProviderAccount records the account state the provider reported.
func (s *Store) SaveProviderAccount(ctx context.Context, id int64, a ProviderAccount) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE providers SET acct_supported = $2, acct_auth = $3, acct_status = $4, acct_max_connections = $5,
			acct_active_cons = $6, acct_exp_date = $7, acct_unlimited = $8, acct_is_trial = $9, acct_checked_at = $10, acct_error = $11
		WHERE id = $1`,
		id, a.Supported, a.Auth, a.Status, a.MaxConnections, a.ActiveCons, a.ExpDate, a.Unlimited, a.IsTrial, a.CheckedAt, a.Error)
	return err
}

// SnapshotEntry is one playlist entry as kept between two reloads: a hash of
// the URL (never the URL itself: it holds the credentials), name and group.
type SnapshotEntry struct {
	Key   string `json:"k"`
	Name  string `json:"n"`
	Group string `json:"g"`
}

// ProviderSnapshot returns the playlist as of the last reload (ok = false:
// none recorded yet).
func (s *Store) ProviderSnapshot(ctx context.Context, id int64) (entries []SnapshotEntry, takenAt time.Time, ok bool, err error) {
	var raw []byte
	err = s.pool.QueryRow(ctx, `SELECT entries, taken_at FROM provider_snapshots WHERE provider_id = $1`, id).Scan(&raw, &takenAt)
	if err != nil {
		if mapErr(err) == ErrNotFound {
			return nil, time.Time{}, false, nil
		}
		return nil, time.Time{}, false, err
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, time.Time{}, false, err
	}
	return entries, takenAt, true, nil
}

// SaveProviderSnapshot replaces the snapshot and, when diff is not nil,
// records it as the provider's last diff.
func (s *Store) SaveProviderSnapshot(ctx context.Context, id int64, entries []SnapshotEntry, diff []byte) error {
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO provider_snapshots (provider_id, entries, taken_at) VALUES ($1, $2::jsonb, now())
		ON CONFLICT (provider_id) DO UPDATE SET entries = EXCLUDED.entries, taken_at = now()`, id, string(raw)); err != nil {
		return err
	}
	if diff != nil {
		if _, err := tx.Exec(ctx, `UPDATE providers SET last_diff = $2::jsonb, last_diff_at = now() WHERE id = $1`, id, string(diff)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ShortList is how many of the links a provider listed before are still in
// its playlist (by URL, or by stream under another address).
type ShortList struct {
	Known, Listed int
	Missing       map[int64]bool // the links (their rows) a Short playlist did not have
}

// Short: the playlist lists less than half of them. One such download does
// not say that the others are gone: the provider may have sent a part.
func (l ShortList) Short() bool { return l.Listed*2 < l.Known }

// confirm says which of the missing links count as gone: all of them; when
// this playlist or the one before (before: its Missing) is Short, only those
// neither has – two half lists may each be another half. The ones of a Short
// playlist are kept in Missing for the next download.
func (l *ShortList) confirm(missing []int64, before map[int64]bool) []int64 {
	short := l.Short()
	if !short && before == nil {
		return missing
	}
	if short {
		l.Missing = make(map[int64]bool, len(missing))
	}
	var out []int64
	for _, id := range missing {
		if short {
			l.Missing[id] = true
		}
		if before[id] {
			out = append(out, id)
		}
	}
	return out
}

// MarkMissingSources flags the provider's channels whose source URL is not
// among the playlist's URLs (source_missing_at, kept from the first time)
// and clears the flag of those that are back. It returns the channels newly
// flagged by this call: around a playlist that is Short only those two
// downloads in a row did not have (before: the ShortList.Missing of the last one).
func (s *Store) MarkMissingSources(ctx context.Context, providerID int64, urls []string, before map[int64]bool) ([]StreamRef, ShortList, error) {
	var list ShortList
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, list, err
	}
	defer tx.Rollback(ctx)
	have := make(map[string]bool, len(urls))
	for _, u := range urls {
		have[u] = true
		if k := sourceKey(u); k != "" {
			have[k] = true
		}
	}
	known, err := tx.Query(ctx, `SELECT id, source_url FROM streams WHERE provider_id = $1 AND source_missing_at IS NULL`, providerID)
	if err != nil {
		return nil, list, err
	}
	exact := make(map[string]bool, len(urls))
	for _, u := range urls {
		exact[u] = true
	}
	var ids []int64 // not listed under their URL
	for known.Next() {
		var id int64
		var u string
		if err := known.Scan(&id, &u); err != nil {
			known.Close()
			return nil, list, err
		}
		list.Known++
		if have[u] || have[sourceKey(u)] {
			list.Listed++
		}
		if !exact[u] {
			ids = append(ids, id)
		}
	}
	known.Close()
	if err := known.Err(); err != nil {
		return nil, list, err
	}
	if _, err := tx.Exec(ctx, `UPDATE streams SET source_missing_at = NULL
		WHERE provider_id = $1 AND source_missing_at IS NOT NULL AND source_url = ANY($2)`, providerID, urls); err != nil {
		return nil, list, err
	}
	ids = list.confirm(ids, before)
	rows, err := tx.Query(ctx, `UPDATE streams SET source_missing_at = now()
		WHERE provider_id = $1 AND source_missing_at IS NULL AND id = ANY($2)
		RETURNING id, name, stream_slug`, providerID, ids)
	if err != nil {
		return nil, list, err
	}
	out := []StreamRef{}
	for rows.Next() {
		r := StreamRef{ProviderID: &providerID}
		if err := rows.Scan(&r.ID, &r.Name, &r.Slug); err != nil {
			rows.Close()
			return nil, list, err
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, list, err
	}
	return out, list, tx.Commit(ctx)
}

// MissingSource is a channel whose provider entry left the playlist.
type MissingSource struct {
	ID      int64     `json:"id"`
	Name    string    `json:"name"`
	Slug    string    `json:"stream_slug"`
	Enabled bool      `json:"enabled"`
	Since   time.Time `json:"since"`
}

// MissingSources lists the flagged channels per provider (all providers when id = 0).
func (s *Store) MissingSources(ctx context.Context, providerID int64) (map[int64][]MissingSource, error) {
	rows, err := s.pool.Query(ctx, `SELECT provider_id, id, name, stream_slug, enabled, source_missing_at FROM streams
		WHERE source_missing_at IS NOT NULL AND provider_id IS NOT NULL AND ($1 = 0 OR provider_id = $1)
		ORDER BY source_missing_at DESC, name`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]MissingSource{}
	for rows.Next() {
		var pid int64
		var m MissingSource
		if err := rows.Scan(&pid, &m.ID, &m.Name, &m.Slug, &m.Enabled, &m.Since); err != nil {
			return nil, err
		}
		out[pid] = append(out[pid], m)
	}
	return out, rows.Err()
}

// ClearSourceMissing removes the flag (the channel got another source).
func (s *Store) ClearSourceMissing(ctx context.Context, streamID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE streams SET source_missing_at = NULL WHERE id = $1`, streamID)
	return err
}

// SetProviderImportMapping remembers the review choices of an import.
func (s *Store) SetProviderImportMapping(ctx context.Context, id int64, mapping []byte) error {
	_, err := s.pool.Exec(ctx, `UPDATE providers SET import_mapping = $2::jsonb WHERE id = $1`, id, string(mapping))
	return err
}
