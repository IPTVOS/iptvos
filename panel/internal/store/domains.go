package store

import (
	"context"
	"time"
)

// Domain is a host name of the installation and what it is used for.
type Domain struct {
	ID           int64      `json:"id"`
	Host         string     `json:"host"`
	NodeID       *int       `json:"node_id"` // nil = main server
	Roles        []string   `json:"roles"`   // panel | customer | shop | login
	OwnerID      *int64     `json:"owner_id"`
	Enabled      bool       `json:"enabled"`
	Note         string     `json:"note"`
	Status       string     `json:"status"` // "" = not checked yet
	StatusDetail string     `json:"status_detail"`
	CheckedAt    *time.Time `json:"checked_at"`
	CertExpires  *time.Time `json:"cert_expires"`
	CreatedAt    time.Time  `json:"created_at"`
	Fails        int        `json:"fails"` // failed checks in a row
	// DNS record managed through Cloudflare.
	DNSManaged bool   `json:"dns_managed"`
	CFZoneID   string `json:"-"`
	CFRecordID string `json:"-"`
	DNSCreated bool   `json:"-"` // the panel created the record; one it found is not its to delete
	DNSTarget  string `json:"dns_target"`
	DNSError   string `json:"dns_error"`
	// The storefront the domain belongs to (nil = none) and whether it is
	// that storefront's main address.
	StorefrontID *int64 `json:"storefront_id"`
	PrimaryHost  bool   `json:"primary_host"`
}

// HasRole reports whether the domain has role r.
func (d *Domain) HasRole(r string) bool {
	for _, x := range d.Roles {
		if x == r {
			return true
		}
	}
	return false
}

const domainBaseCols = `id, host, node_id, roles, owner_id, enabled, note, status, status_detail, checked_at, cert_expires, created_at, fails, dns_managed, cf_zone_id, cf_record_id, cf_record_created, dns_target, dns_error`

const domainCols = domainBaseCols + `, storefront_id, primary_host`

func (s *Store) ListDomains(ctx context.Context) ([]Domain, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+domainCols+` FROM domains ORDER BY host`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Domain{}
	for rows.Next() {
		var d Domain
		if err := rows.Scan(&d.ID, &d.Host, &d.NodeID, &d.Roles, &d.OwnerID, &d.Enabled, &d.Note, &d.Status, &d.StatusDetail,
			&d.CheckedAt, &d.CertExpires, &d.CreatedAt, &d.Fails, &d.DNSManaged, &d.CFZoneID, &d.CFRecordID, &d.DNSCreated, &d.DNSTarget, &d.DNSError, &d.StorefrontID, &d.PrimaryHost); err != nil {
			return nil, err
		}
		if d.Roles == nil {
			d.Roles = []string{}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SaveDomain creates (id == 0) or changes a domain (host, server, roles, owner, enabled, note).
func (s *Store) SaveDomain(ctx context.Context, id int64, d Domain) (int64, error) {
	if d.Roles == nil {
		d.Roles = []string{}
	}
	if id == 0 {
		err := s.pool.QueryRow(ctx, `INSERT INTO domains (host, node_id, roles, owner_id, enabled, note, dns_managed) VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			d.Host, d.NodeID, d.Roles, d.OwnerID, d.Enabled, d.Note, d.DNSManaged).Scan(&id)
		return id, mapErr(err)
	}
	// A new host or server needs a new check.
	tag, err := s.pool.Exec(ctx, `UPDATE domains SET
			status = CASE WHEN host <> $2 OR node_id IS DISTINCT FROM $3 THEN '' ELSE status END,
			checked_at = CASE WHEN host <> $2 OR node_id IS DISTINCT FROM $3 THEN NULL ELSE checked_at END,
			fails = CASE WHEN host <> $2 OR node_id IS DISTINCT FROM $3 THEN 0 ELSE fails END,
			host = $2, node_id = $3, roles = $4, owner_id = $5, enabled = $6, note = $7, dns_managed = $8
		WHERE id = $1`, id, d.Host, d.NodeID, d.Roles, d.OwnerID, d.Enabled, d.Note, d.DNSManaged)
	if err == nil && tag.RowsAffected() == 0 {
		return 0, ErrNotFound
	}
	return id, mapErr(err)
}

func (s *Store) DeleteDomain(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM domains WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// SetDomainStatus stores the result of a check.
func (s *Store) SetDomainStatus(ctx context.Context, id int64, status, detail string, certExpires *time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE domains SET status = $2, status_detail = $3, cert_expires = COALESCE($4, cert_expires), checked_at = now(),
		fails = CASE WHEN $2 = 'ok' THEN 0 ELSE fails + 1 END WHERE id = $1`, id, status, detail, certExpires)
	return mapErr(err)
}

// SetDomainDNS stores the managed record of a domain (ids "" = none), whether
// the panel created it, and the last error.
func (s *Store) SetDomainDNS(ctx context.Context, id int64, zoneID, recordID string, created bool, target, errMsg string) error {
	_, err := s.pool.Exec(ctx, `UPDATE domains SET cf_zone_id = $2, cf_record_id = $3, cf_record_created = $4, dns_target = $5, dns_error = $6 WHERE id = $1`,
		id, zoneID, recordID, created, target, errMsg)
	return mapErr(err)
}
