package store

import (
	"context"
	"time"
)

// LineIP is one address a line was used from.
type LineIP struct {
	IP        string    `json:"ip"`
	Country   string    `json:"country"`
	UserAgent string    `json:"user_agent"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Hits      int       `json:"hits"`
}

// TouchLineIP records that a line was used from ip; the first time ever is
// kept on the line itself (users.first_used_at), which outlives this history.
func (s *Store) TouchLineIP(ctx context.Context, userID int64, ip, country, ua string) error {
	_, err := s.pool.Exec(ctx, `WITH first AS (UPDATE users SET first_used_at = now() WHERE id = $1 AND first_used_at IS NULL)
		INSERT INTO line_ips (user_id, ip, country, user_agent) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, ip) DO UPDATE SET last_seen = now(), hits = line_ips.hits + 1,
			country = CASE WHEN EXCLUDED.country <> '' THEN EXCLUDED.country ELSE line_ips.country END,
			user_agent = CASE WHEN EXCLUDED.user_agent <> '' THEN EXCLUDED.user_agent ELSE line_ips.user_agent END`,
		userID, ip, country, CutUTF8(ua, 300))
	return mapErr(err)
}

// LineIPs lists the addresses of a line, most recent first.
func (s *Store) LineIPs(ctx context.Context, userID int64, limit int) ([]LineIP, error) {
	rows, err := s.pool.Query(ctx, `SELECT ip, country, user_agent, first_seen, last_seen, hits FROM line_ips
		WHERE user_id = $1 ORDER BY last_seen DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LineIP{}
	for rows.Next() {
		var l LineIP
		if err := rows.Scan(&l.IP, &l.Country, &l.UserAgent, &l.FirstSeen, &l.LastSeen, &l.Hits); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LineSpread counts the distinct IPs and countries of a line since a time.
func (s *Store) LineSpread(ctx context.Context, userID int64, since time.Time) (ips, countries int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT NULLIF(country, '')) FROM line_ips
		WHERE user_id = $1 AND last_seen >= $2`, userID, since).Scan(&ips, &countries)
	return
}

// LineSpreads returns, per line, the distinct IPs and countries since a time
// (only lines with at least minIPs IPs or minCountries countries).
func (s *Store) LineSpreads(ctx context.Context, since time.Time, minIPs, minCountries int) (map[int64][2]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, count(*), count(DISTINCT NULLIF(country, '')) FROM line_ips
		WHERE last_seen >= $1 GROUP BY user_id
		HAVING count(*) >= $2 OR count(DISTINCT NULLIF(country, '')) >= $3`, since, minIPs, minCountries)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][2]int{}
	for rows.Next() {
		var id int64
		var ips, cs int
		if err := rows.Scan(&id, &ips, &cs); err != nil {
			return nil, err
		}
		out[id] = [2]int{ips, cs}
	}
	return out, rows.Err()
}
