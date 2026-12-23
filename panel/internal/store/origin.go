package store

import "context"

// ResellerDNSHosts are the host names of the resellers' own DNS.
func (s *Store) ResellerDNSHosts(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT regexp_replace(regexp_replace(lower(dns), '^https?://', ''), '[:/].*$', '')
		FROM admins WHERE dns <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		if h != "" {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}
