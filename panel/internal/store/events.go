package store

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// StreamEvent is a problem of a channel or a server (Streams › Events): one
// row per problem, counted up (Hits) while it comes back. Stream 0: no
// channel (a server's event); Server 0: no server; Provider 0: none.
type StreamEvent struct {
	ID       int64      `json:"id"`
	Kind     string     `json:"kind"`
	Severity string     `json:"severity"`
	Stream   int64      `json:"stream_id"`
	Server   int64      `json:"server_id"`
	Provider int64      `json:"provider_id"`
	Detail   string     `json:"detail"`
	Hits     int        `json:"hits"`
	First    time.Time  `json:"first_at"`
	Last     time.Time  `json:"last_at"`
	Ended    *time.Time `json:"ended_at"`
	Open     bool       `json:"open"`
	// filled by StreamEvents ("": gone, or none)
	StreamName   string `json:"stream_name"`
	ServerName   string `json:"server_name"`
	ProviderName string `json:"provider_name"`
}

// AddStreamEvents writes new events in one statement and sets their ids.
func (s *Store) AddStreamEvents(ctx context.Context, evs []*StreamEvent) error {
	n := len(evs)
	if n == 0 {
		return nil
	}
	kinds, sevs, details := make([]string, n), make([]string, n), make([]string, n)
	streams, servers, provs, hits := make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n)
	first, last, ended, open := make([]time.Time, n), make([]time.Time, n), make([]*time.Time, n), make([]bool, n)
	for i, e := range evs {
		kinds[i], sevs[i], details[i] = e.Kind, e.Severity, CutUTF8(e.Detail, 500)
		streams[i], servers[i], provs[i], hits[i] = e.Stream, e.Server, e.Provider, int64(e.Hits)
		first[i], last[i], ended[i], open[i] = e.First, e.Last, e.Ended, e.Open
	}
	// the ids first: what the INSERT returns is in no promised order
	rows, err := s.pool.Query(ctx, `SELECT nextval('stream_events_id_seq') FROM generate_series(1, $1)`, n)
	if err != nil {
		return err
	}
	ids := make([]int64, 0, n)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO stream_events (id, kind, severity, stream_id, server_id, provider_id, detail, hits, first_at, last_at, ended_at, open)
		SELECT * FROM unnest($1::bigint[], $2::text[], $3::text[], $4::bigint[], $5::int[], $6::bigint[], $7::text[], $8::int[], $9::timestamptz[], $10::timestamptz[], $11::timestamptz[], $12::bool[])`,
		ids, kinds, sevs, streams, servers, provs, details, hits, first, last, ended, open); err != nil {
		return err
	}
	for i, e := range evs {
		e.ID = ids[i]
	}
	return nil
}

// UpdateStreamEvents writes what changed of events that have a row (their
// count, times, state, severity and detail) in one statement. It returns the
// ids that have no row of their own any more (the list was emptied meanwhile).
func (s *Store) UpdateStreamEvents(ctx context.Context, evs []*StreamEvent) (gone []int64, err error) {
	n := len(evs)
	if n == 0 {
		return nil, nil
	}
	ids, hits, sevs, details := make([]int64, n), make([]int64, n), make([]string, n), make([]string, n)
	last, ended, open := make([]time.Time, n), make([]*time.Time, n), make([]bool, n)
	kinds, streams, servers := make([]string, n), make([]int64, n), make([]int64, n)
	for i, e := range evs {
		ids[i], hits[i], sevs[i], details[i], last[i], ended[i], open[i] = e.ID, int64(e.Hits), e.Severity, CutUTF8(e.Detail, 500), e.Last, e.Ended, e.Open
		kinds[i], streams[i], servers[i] = e.Kind, e.Stream, e.Server
	}
	// the row must still be this problem's: after a restored backup the same
	// id can belong to another one, which is then left as it is
	rows, err := s.pool.Query(ctx, `UPDATE stream_events e SET hits = v.hits, severity = v.severity, detail = v.detail, last_at = v.last_at, ended_at = v.ended_at, open = v.open
		FROM unnest($1::bigint[], $2::int[], $3::text[], $4::text[], $5::timestamptz[], $6::timestamptz[], $7::bool[], $8::text[], $9::bigint[], $10::int[])
			AS v(id, hits, severity, detail, last_at, ended_at, open, kind, stream_id, server_id)
		WHERE e.id = v.id AND e.kind = v.kind AND e.stream_id = v.stream_id AND e.server_id = v.server_id RETURNING e.id`,
		ids, hits, sevs, details, last, ended, open, kinds, streams, servers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make(map[int64]bool, n)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		found[id] = true
	}
	for _, id := range ids {
		if !found[id] {
			gone = append(gone, id)
		}
	}
	return gone, rows.Err()
}

// OpenStreamEvents lists the events that are open (the problems there now,
// as the panel last wrote them).
func (s *Store) OpenStreamEvents(ctx context.Context) ([]StreamEvent, error) {
	return s.scanStreamEvents(ctx, `SELECT e.id, e.kind, e.severity, e.stream_id, e.server_id, e.provider_id, e.detail, e.hits, e.first_at, e.last_at, e.ended_at, e.open, '', '', ''
		FROM stream_events e WHERE e.open ORDER BY e.id`)
}

// TrimStreamEvents deletes the oldest closed events beyond keep rows (the
// hard limit, whatever the retention says).
func (s *Store) TrimStreamEvents(ctx context.Context, keep int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM stream_events WHERE NOT open AND id <= (SELECT id FROM stream_events ORDER BY id DESC OFFSET $1 LIMIT 1)`, keep)
	return tag.RowsAffected(), err
}

// StreamEventFilter narrows the events. Zero values do not filter.
type StreamEventFilter struct {
	Since    time.Time // there at this time or later: an open problem always is
	Until    time.Time
	Kind     string
	Severity string
	Server   int64
	Provider int64
	Stream   int64
	Open     bool   // only what is wrong now
	Text     string // a part of the channel's, server's or provider's name, or of the detail
}

func (f StreamEventFilter) where(kind, severity bool) (string, []any) {
	w, args := "true", []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		w += " AND " + strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args)))
	}
	if !f.Since.IsZero() { // what lasts began whenever it did (last_at), and is there now
		add("(e.open OR (NOT e.open AND e.last_at >= ?))", f.Since)
	}
	if !f.Until.IsZero() {
		add("e.last_at < ?", f.Until)
	}
	if kind && f.Kind != "" {
		add("e.kind = ?", f.Kind)
	}
	if severity && f.Severity != "" {
		add("e.severity = ?", f.Severity)
	}
	if f.Server != 0 {
		add("e.server_id = ?", f.Server)
	}
	if f.Provider != 0 {
		add("e.provider_id = ?", f.Provider)
	}
	if f.Stream != 0 {
		add("e.stream_id = ?", f.Stream)
	}
	if f.Open {
		w += " AND e.open"
	}
	if t := strings.TrimSpace(f.Text); t != "" {
		add(`(e.detail ILIKE '%' || ? || '%'
			OR e.stream_id IN (SELECT id FROM streams WHERE name ILIKE '%' || ? || '%')
			OR e.server_id IN (SELECT id FROM engine_servers WHERE name ILIKE '%' || ? || '%')
			OR e.provider_id IN (SELECT id FROM providers WHERE name ILIKE '%' || ? || '%'))`, likeEscape(t))
	}
	return w, args
}

// StreamEvents lists events, what is open first, then the newest, with the
// names of their channel, server and provider.
func (s *Store) StreamEvents(ctx context.Context, f StreamEventFilter, limit int) ([]StreamEvent, error) {
	w, args := f.where(true, true)
	args = append(args, limit)
	return s.scanStreamEvents(ctx, `SELECT g.id, g.kind, g.severity, g.stream_id, g.server_id, g.provider_id, g.detail, g.hits, g.first_at, g.last_at, g.ended_at, g.open,
			COALESCE(st.name, ''), COALESCE(sv.name, ''), COALESCE(p.name, '')
		FROM (SELECT e.* FROM stream_events e WHERE `+w+` ORDER BY e.open DESC, e.last_at DESC, e.id DESC LIMIT $`+strconv.Itoa(len(args))+`) g
		LEFT JOIN streams st ON st.id = g.stream_id
		LEFT JOIN engine_servers sv ON sv.id = g.server_id
		LEFT JOIN providers p ON p.id = g.provider_id
		ORDER BY g.open DESC, g.last_at DESC, g.id DESC`, args...)
}

func (s *Store) scanStreamEvents(ctx context.Context, sql string, args ...any) ([]StreamEvent, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StreamEvent{}
	for rows.Next() {
		var e StreamEvent
		if err := rows.Scan(&e.ID, &e.Kind, &e.Severity, &e.Stream, &e.Server, &e.Provider, &e.Detail, &e.Hits, &e.First, &e.Last, &e.Ended, &e.Open,
			&e.StreamName, &e.ServerName, &e.ProviderName); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// StreamEventCounts counts the events of f per severity and per kind (each
// without its own filter, for the page's tiles and its kind menu).
func (s *Store) StreamEventCounts(ctx context.Context, f StreamEventFilter) (severity, kind map[string]int64, err error) {
	count := func(col, w string, args []any) (map[string]int64, error) {
		rows, err := s.pool.Query(ctx, `SELECT e.`+col+`, count(*) FROM stream_events e WHERE `+w+` GROUP BY 1`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string]int64{}
		for rows.Next() {
			var k string
			var n int64
			if err := rows.Scan(&k, &n); err != nil {
				return nil, err
			}
			out[k] = n
		}
		return out, rows.Err()
	}
	w, args := f.where(true, false)
	if severity, err = count("severity", w, args); err != nil {
		return nil, nil, err
	}
	w, args = f.where(false, true)
	kind, err = count("kind", w, args)
	return severity, kind, err
}

// ProviderNames returns every provider's name by id.
func (s *Store) ProviderNames(ctx context.Context) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM providers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// StreamEventNames lists the servers and providers by id with their names
// (for the page's filters).
func (s *Store) StreamEventNames(ctx context.Context) (servers, providers map[int64]string, err error) {
	read := func(sql string) (map[int64]string, error) {
		rows, err := s.pool.Query(ctx, sql)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[int64]string{}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return nil, err
			}
			out[id] = name
		}
		return out, rows.Err()
	}
	if servers, err = read(`SELECT id, name FROM engine_servers`); err != nil {
		return nil, nil, err
	}
	providers, err = read(`SELECT id, name FROM providers`)
	return servers, providers, err
}
