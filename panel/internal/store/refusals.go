package store

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Refusal is a count of refused requests within one hour. Line 0: no line;
// IP "": the addresses over the hour's cap.
type Refusal struct {
	Hour    time.Time `json:"hour"`
	Reason  string    `json:"reason"`
	Line    int64     `json:"line_id"`
	IP      string    `json:"ip"`
	ASN     int64     `json:"asn"`
	Country string    `json:"country"`
	Hits    int64     `json:"hits"`
	Last    time.Time `json:"last_at"`
	// filled by Refusals
	Username string `json:"username"` // "": no line, or the line is gone
}

// AddRefusals adds counts to their hours (one statement; every key once).
func (s *Store) AddRefusals(ctx context.Context, rows []Refusal) error {
	if len(rows) == 0 {
		return nil
	}
	n := len(rows)
	hours, reasons, lines, ips := make([]time.Time, n), make([]string, n), make([]int64, n), make([]string, n)
	asns, countries, hits, last := make([]int64, n), make([]string, n), make([]int64, n), make([]time.Time, n)
	for i, r := range rows {
		hours[i], reasons[i], lines[i], ips[i], asns[i], countries[i], hits[i], last[i] = r.Hour, r.Reason, r.Line, r.IP, r.ASN, r.Country, r.Hits, r.Last
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO refusals (hour, reason, user_id, ip, asn, country, hits, last_at)
		SELECT * FROM unnest($1::timestamptz[], $2::text[], $3::bigint[], $4::text[], $5::bigint[], $6::text[], $7::bigint[], $8::timestamptz[])
		ON CONFLICT (hour, reason, user_id, ip) DO UPDATE SET hits = refusals.hits + EXCLUDED.hits,
			last_at = GREATEST(refusals.last_at, EXCLUDED.last_at),
			asn = CASE WHEN EXCLUDED.asn <> 0 THEN EXCLUDED.asn ELSE refusals.asn END,
			country = CASE WHEN EXCLUDED.country <> '' THEN EXCLUDED.country ELSE refusals.country END`,
		hours, reasons, lines, ips, asns, countries, hits, last)
	return mapErr(err)
}

// RefusalFilter narrows the refusals: since a time, one reason ("" = all),
// and a text – "AS<number>" is a network, anything else the start of an
// address or a part of a line's user name. NoNames: for somebody who may not
// read the lines, a text never searches user names.
type RefusalFilter struct {
	Since   time.Time
	Reason  string
	Text    string
	NoNames bool
}

// where builds the condition; reason false leaves the reason out (the tiles
// count every reason).
func (f RefusalFilter) where(reason bool) (string, []any) {
	w, args := "r.hour >= $1", []any{f.Since.UTC().Truncate(time.Hour)}
	if reason && f.Reason != "" {
		args = append(args, f.Reason)
		w += " AND r.reason = $" + strconv.Itoa(len(args))
	}
	if t := strings.TrimSpace(f.Text); t != "" {
		up := strings.ToUpper(t)
		if n, err := strconv.ParseInt(strings.TrimPrefix(up, "AS"), 10, 64); strings.HasPrefix(up, "AS") && err == nil && n > 0 {
			args = append(args, n)
			w += " AND r.asn = $" + strconv.Itoa(len(args))
		} else {
			args = append(args, likeEscape(t))
			p := "$" + strconv.Itoa(len(args))
			if f.NoNames {
				w += " AND r.ip LIKE " + p + " || '%'"
				return w, args
			}
			w += " AND (r.ip LIKE " + p + " || '%' OR r.user_id IN (SELECT id FROM users WHERE username ILIKE '%' || " + p + " || '%'))"
		}
	}
	return w, args
}

// likeEscape takes the meaning from %, _ and \ in a LIKE pattern.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// RefusalReasons: the refused requests per reason (the reason of f is not applied).
func (s *Store) RefusalReasons(ctx context.Context, f RefusalFilter) (map[string]int64, error) {
	w, args := f.where(false)
	rows, err := s.pool.Query(ctx, `SELECT r.reason, sum(r.hits)::bigint FROM refusals r WHERE `+w+` GROUP BY r.reason`, args...)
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

// Refusals lists what was refused, the latest hours first: a row per hour,
// reason, line and address (no sum over the hours: the newest rows come
// straight from the index, however long the time asked for is).
func (s *Store) Refusals(ctx context.Context, f RefusalFilter, limit int) ([]Refusal, error) {
	w, args := f.where(true)
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, `SELECT g.hour, g.reason, g.user_id, g.ip, g.asn, g.country, g.hits, g.last_at, COALESCE(u.username, '')
		FROM (SELECT r.* FROM refusals r WHERE `+w+` ORDER BY r.hour DESC, r.last_at DESC LIMIT $`+strconv.Itoa(len(args))+`) g
		LEFT JOIN users u ON u.id = g.user_id ORDER BY g.hour DESC, g.last_at DESC, g.hits DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Refusal{}
	for rows.Next() {
		var r Refusal
		if err := rows.Scan(&r.Hour, &r.Reason, &r.Line, &r.IP, &r.ASN, &r.Country, &r.Hits, &r.Last, &r.Username); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RefusalTop is an address or a network with its refused requests.
type RefusalTop struct {
	IP      string `json:"ip,omitempty"` // of a network: one of its addresses (its name is looked up from it)
	ASN     int64  `json:"asn"`
	Country string `json:"country,omitempty"`
	Hits    int64  `json:"hits"`
}

// RefusalTopIPs: the addresses with the most refused requests.
func (s *Store) RefusalTopIPs(ctx context.Context, f RefusalFilter, limit int) ([]RefusalTop, error) {
	w, args := f.where(true)
	args = append(args, limit)
	return s.refusalTop(ctx, `SELECT r.ip, max(r.asn), max(r.country), sum(r.hits)::bigint FROM refusals r
		WHERE `+w+` AND r.ip <> '' GROUP BY r.ip ORDER BY sum(r.hits) DESC, r.ip LIMIT $`+strconv.Itoa(len(args)), args)
}

// RefusalTopNetworks: the networks with the most refused requests.
func (s *Store) RefusalTopNetworks(ctx context.Context, f RefusalFilter, limit int) ([]RefusalTop, error) {
	w, args := f.where(true)
	args = append(args, limit)
	return s.refusalTop(ctx, `SELECT min(r.ip), r.asn, '', sum(r.hits)::bigint FROM refusals r
		WHERE `+w+` AND r.asn <> 0 GROUP BY r.asn ORDER BY sum(r.hits) DESC, r.asn LIMIT $`+strconv.Itoa(len(args)), args)
}

func (s *Store) refusalTop(ctx context.Context, q string, args []any) ([]RefusalTop, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RefusalTop{}
	for rows.Next() {
		var t RefusalTop
		if err := rows.Scan(&t.IP, &t.ASN, &t.Country, &t.Hits); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RefusalHourKeys lists the rows of an hour by reason, line and address (the
// cap after a restart; an hour has a bounded number of rows).
func (s *Store) RefusalHourKeys(ctx context.Context, hour time.Time) ([]Refusal, error) {
	rows, err := s.pool.Query(ctx, `SELECT reason, user_id, ip FROM refusals WHERE hour = $1`, hour)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Refusal
	for rows.Next() {
		r := Refusal{Hour: hour}
		if err := rows.Scan(&r.Reason, &r.Line, &r.IP); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RefusalsByNetwork: the refused requests of every network since a time.
func (s *Store) RefusalsByNetwork(ctx context.Context, since time.Time) (map[int64]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT asn, sum(hits)::bigint FROM refusals WHERE hour >= $1 AND asn <> 0 GROUP BY asn`,
		since.UTC().Truncate(time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var a, n int64
		if err := rows.Scan(&a, &n); err != nil {
			return nil, err
		}
		out[a] = n
	}
	return out, rows.Err()
}
