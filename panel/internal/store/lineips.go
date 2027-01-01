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

// TouchLineIP records that a line was used from ip. asn is the address's
// network (nil: not looked up, 0: unknown). The first time ever is kept on
// the line itself (users.first_used_at), which outlives this history.
func (s *Store) TouchLineIP(ctx context.Context, userID int64, ip, country, ua string, asn *int64) error {
	_, err := s.pool.Exec(ctx, `WITH first AS (UPDATE users SET first_used_at = now() WHERE id = $1 AND first_used_at IS NULL)
		INSERT INTO line_ips (user_id, ip, country, user_agent, asn) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, ip) DO UPDATE SET last_seen = now(), hits = line_ips.hits + 1,
			country = CASE WHEN EXCLUDED.country <> '' THEN EXCLUDED.country ELSE line_ips.country END,
			user_agent = CASE WHEN EXCLUDED.user_agent <> '' THEN EXCLUDED.user_agent ELSE line_ips.user_agent END,
			asn = COALESCE(EXCLUDED.asn, line_ips.asn)`,
		userID, ip, country, CutUTF8(ua, 300), asn)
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

// LineNetwork is a network (ASN) lines were used from.
type LineNetwork struct {
	ASN   int64  `json:"asn"`
	IP    string `json:"-"` // one of its addresses (the network's name is looked up from it)
	Lines int    `json:"lines"`
}

// LineNetworks: the networks the most lines were used from since a time.
func (s *Store) LineNetworks(ctx context.Context, since time.Time, limit int) ([]LineNetwork, error) {
	// distinct pairs first: hashed and parallel, where count(DISTINCT) sorts every row
	rows, err := s.pool.Query(ctx, `SELECT asn, min(ip), count(*) FROM
		(SELECT asn, user_id, min(ip) AS ip FROM line_ips WHERE last_seen >= $1 AND asn > 0 GROUP BY asn, user_id) p
		GROUP BY asn ORDER BY count(*) DESC, asn LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LineNetwork{}
	for rows.Next() {
		var n LineNetwork
		if err := rows.Scan(&n.ASN, &n.IP, &n.Lines); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// CountryRule is a country rule to try on the IP history (settings: mode
// allow | block, the countries), with the never-block list that wins over it.
type CountryRule struct {
	Block     bool     // block the listed countries (false: allow only them)
	Countries []string // ISO codes, upper case
	AllowIPs  []string // never blocked: addresses and CIDR networks
	AllowASNs []int64  // never blocked networks
}

// CountryRuleWouldRefuse counts the lines used since a time (active) and
// those of them the rule would have refused from at least one of their
// addresses: lines without countries of their own, from a known country.
func (s *Store) CountryRuleWouldRefuse(ctx context.Context, since time.Time, rule CountryRule) (refused, active int, err error) {
	if rule.AllowIPs == nil {
		rule.AllowIPs = []string{}
	}
	if rule.AllowASNs == nil {
		rule.AllowASNs = []int64{}
	}
	// per line first (hashed), then counted; pg_input_is_valid: an address the
	// database cannot read is not on the never-block list
	err = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE p.refused AND cardinality(u.allowed_countries) = 0), count(*)
		FROM (SELECT l.user_id, bool_or(l.country <> '' AND (l.country = ANY($2)) = $3
				AND (l.asn IS NULL OR l.asn <> ALL($5))
				AND NOT (cardinality($4::text[]) > 0 AND CASE WHEN pg_input_is_valid(l.ip, 'inet') THEN l.ip::inet <<= ANY($4::inet[]) ELSE false END)) AS refused
			FROM line_ips l WHERE l.last_seen >= $1 GROUP BY l.user_id) p
		JOIN users u ON u.id = p.user_id`,
		since, rule.Countries, rule.Block, rule.AllowIPs, rule.AllowASNs).Scan(&refused, &active)
	return
}

// LineIPKey names a row of the IP history.
type LineIPKey struct {
	UserID int64
	IP     string
}

// LineIPsWithoutNetwork lists rows seen since a time whose network was never
// looked up, the longest unseen first, and the time the last of them was
// seen: the next call starts there. Older rows are never shown with a
// network (Security › Networks covers 30 days) and stay as they are.
func (s *Store) LineIPsWithoutNetwork(ctx context.Context, since time.Time, limit int) ([]LineIPKey, time.Time, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, ip, last_seen FROM line_ips WHERE last_seen >= $1 AND asn IS NULL
		ORDER BY last_seen LIMIT $2`, since, limit)
	if err != nil {
		return nil, since, err
	}
	defer rows.Close()
	var out []LineIPKey
	next := since
	for rows.Next() {
		var k LineIPKey
		if err := rows.Scan(&k.UserID, &k.IP, &next); err != nil {
			return nil, since, err
		}
		out = append(out, k)
	}
	return out, next, rows.Err()
}

// SetLineIPNetworks stores the networks of rows that have none yet (asns[i]
// of keys[i]; 0 = unknown) and tells how many it filled.
func (s *Store) SetLineIPNetworks(ctx context.Context, keys []LineIPKey, asns []int64) (int64, error) {
	ids, ips := make([]int64, len(keys)), make([]string, len(keys))
	for i, k := range keys {
		ids[i], ips[i] = k.UserID, k.IP
	}
	tag, err := s.pool.Exec(ctx, `UPDATE line_ips l SET asn = v.asn FROM unnest($1::bigint[], $2::text[], $3::bigint[]) AS v(user_id, ip, asn)
		WHERE l.user_id = v.user_id AND l.ip = v.ip AND l.asn IS NULL`, ids, ips, asns)
	return tag.RowsAffected(), mapErr(err)
}
