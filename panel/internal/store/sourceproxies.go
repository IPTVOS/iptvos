package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// SourceProxy is one of the operator's proxies that sources go out through.
// PasswordEnc is sealed with SECRET_KEY and never leaves the server.
type SourceProxy struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"` // http, https, socks5
	Host           string `json:"host"`
	Port           int    `json:"port"`
	Username       string `json:"username"`
	PasswordEnc    string `json:"-"`
	HasPassword    bool   `json:"has_password"`
	Country        string `json:"country"` // the operator's note
	Enabled        bool   `json:"enabled"`
	MaxConnections int    `json:"max_connections"` // 0: no limit
	// The panel's own last check, from the panel's server.
	CheckedAt   *time.Time `json:"checked_at"`
	CheckOK     *bool      `json:"check_ok"`
	CheckMS     int        `json:"check_ms"`
	CheckError  string     `json:"check_error"` // a srcproxy.Why…, or "exit_unknown"
	ExitIP      string     `json:"exit_ip"`
	ExitCountry string     `json:"exit_country"`
	CreatedAt   time.Time  `json:"created_at"`
}

const sourceProxyCols = `id, name, kind, host, port, username, password_enc, country, enabled, max_connections,
	checked_at, check_ok, check_ms, check_error, exit_ip, exit_country, created_at`

func scanSourceProxy(row interface{ Scan(...any) error }) (*SourceProxy, error) {
	var p SourceProxy
	err := row.Scan(&p.ID, &p.Name, &p.Kind, &p.Host, &p.Port, &p.Username, &p.PasswordEnc, &p.Country, &p.Enabled, &p.MaxConnections,
		&p.CheckedAt, &p.CheckOK, &p.CheckMS, &p.CheckError, &p.ExitIP, &p.ExitCountry, &p.CreatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	p.HasPassword = p.PasswordEnc != ""
	return &p, nil
}

// ListSourceProxies returns every proxy, by name.
func (s *Store) ListSourceProxies(ctx context.Context) ([]SourceProxy, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+sourceProxyCols+` FROM source_proxies ORDER BY lower(name), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceProxy{}
	for rows.Next() {
		p, err := scanSourceProxy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) SourceProxyByID(ctx context.Context, id int64) (*SourceProxy, error) {
	return scanSourceProxy(s.pool.QueryRow(ctx, `SELECT `+sourceProxyCols+` FROM source_proxies WHERE id = $1`, id))
}

// SourceProxyInput is used for create (all fields) and update (nil = unchanged).
type SourceProxyInput struct {
	Name           *string
	Kind           *string
	Host           *string
	Port           *int
	Username       *string
	PasswordEnc    *string
	Country        *string
	Enabled        *bool
	MaxConnections *int
}

// CreateSourceProxy adds a proxy; ErrConflict: the same kind, address and
// user is entered already.
func (s *Store) CreateSourceProxy(ctx context.Context, in SourceProxyInput) (*SourceProxy, error) {
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return scanSourceProxy(s.pool.QueryRow(ctx, `
		INSERT INTO source_proxies (name, kind, host, port, username, password_enc, country, enabled, max_connections)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING `+sourceProxyCols,
		deref(in.Name), deref(in.Kind), deref(in.Host), deref(in.Port), deref(in.Username), deref(in.PasswordEnc),
		deref(in.Country), enabled, deref(in.MaxConnections)))
}

// ErrProxyPassword: a proxy's address was changed without its password. The
// stored one belongs to the proxy at the old address.
var ErrProxyPassword = errors.New("the password must be entered again for another address")

// UpdateSourceProxy changes a proxy. A change of what it is (kind, address,
// login) forgets its last check: that was another proxy's. Another address
// needs the password again (ErrProxyPassword).
func (s *Store) UpdateSourceProxy(ctx context.Context, id int64, in SourceProxyInput) (p *SourceProxy, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		old, err := scanSourceProxy(tx.QueryRow(ctx, `SELECT `+sourceProxyCols+` FROM source_proxies WHERE id = $1 FOR UPDATE`, id))
		if err != nil {
			return err
		}
		moved := (in.Host != nil && !strings.EqualFold(*in.Host, old.Host)) || (in.Port != nil && *in.Port != old.Port)
		if moved && old.HasPassword && in.PasswordEnc == nil {
			return ErrProxyPassword
		}
		p, err = s.updateSourceProxy(ctx, tx, id, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Store) updateSourceProxy(ctx context.Context, tx pgx.Tx, id int64, in SourceProxyInput) (*SourceProxy, error) {
	return scanSourceProxy(tx.QueryRow(ctx, `
		UPDATE source_proxies SET
			name            = COALESCE($2, name),
			kind            = COALESCE($3, kind),
			host            = COALESCE($4, host),
			port            = COALESCE($5, port),
			username        = COALESCE($6, username),
			password_enc    = COALESCE($7, password_enc),
			country         = COALESCE($8, country),
			enabled         = COALESCE($9, enabled),
			max_connections = COALESCE($10, max_connections),
			checked_at      = CASE WHEN $11 THEN NULL ELSE checked_at END,
			check_ok        = CASE WHEN $11 THEN NULL ELSE check_ok END,
			updated_at      = now()
		WHERE id = $1 RETURNING `+sourceProxyCols,
		id, in.Name, in.Kind, in.Host, in.Port, in.Username, in.PasswordEnc, in.Country, in.Enabled, in.MaxConnections,
		in.Kind != nil || in.Host != nil || in.Port != nil || in.Username != nil || in.PasswordEnc != nil))
}

// DeleteSourceProxy removes a proxy: it leaves its groups, and a provider
// that used it alone has no proxy any more.
func (s *Store) DeleteSourceProxy(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM source_proxies WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveSourceProxyCheck stores the panel's check of a proxy.
func (s *Store) SaveSourceProxyCheck(ctx context.Context, id int64, ok bool, ms int, why, exitIP, exitCountry string) error {
	_, err := s.pool.Exec(ctx, `UPDATE source_proxies SET checked_at = now(), check_ok = $2, check_ms = $3, check_error = $4,
		exit_ip = $5, exit_country = $6 WHERE id = $1`, id, ok, ms, why, exitIP, exitCountry)
	return err
}

// ProxyGroup is an ordered or evenly shared list of proxies.
type ProxyGroup struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Mode    string  `json:"mode"`   // ordered, shared
	Direct  bool    `json:"direct"` // read directly when no proxy works
	Proxies []int64 `json:"proxies"`
}

// ListProxyGroups returns every group with its proxies in order.
func (s *Store) ListProxyGroups(ctx context.Context) ([]ProxyGroup, error) {
	rows, err := s.pool.Query(ctx, `SELECT g.id, g.name, g.mode, g.direct,
		COALESCE((SELECT array_agg(m.proxy_id ORDER BY m.position, m.proxy_id) FROM source_proxy_group_members m WHERE m.group_id = g.id), '{}')
		FROM source_proxy_groups g ORDER BY lower(g.name), g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProxyGroup{}
	for rows.Next() {
		var g ProxyGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.Mode, &g.Direct, &g.Proxies); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SaveProxyGroup creates (id 0) or replaces a group with its members.
// ErrConflict: the name is taken; ErrInvalidRef: a proxy does not exist.
func (s *Store) SaveProxyGroup(ctx context.Context, g ProxyGroup) (int64, error) {
	id := g.ID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if id == 0 {
			if err := tx.QueryRow(ctx, `INSERT INTO source_proxy_groups (name, mode, direct) VALUES ($1, $2, $3) RETURNING id`,
				g.Name, g.Mode, g.Direct).Scan(&id); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE source_proxy_groups SET name = $2, mode = $3, direct = $4, updated_at = now() WHERE id = $1`,
				id, g.Name, g.Mode, g.Direct)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return ErrNotFound
			}
			if _, err := tx.Exec(ctx, `DELETE FROM source_proxy_group_members WHERE group_id = $1`, id); err != nil {
				return err
			}
		}
		for i, p := range g.Proxies {
			if _, err := tx.Exec(ctx, `INSERT INTO source_proxy_group_members (group_id, proxy_id, position) VALUES ($1, $2, $3)`, id, p, i+1); err != nil {
				return err
			}
		}
		return nil
	})
	return id, mapErr(err)
}

// DeleteProxyGroup removes a group; its providers have no proxy any more.
func (s *Store) DeleteProxyGroup(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM source_proxy_groups WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ProxyUser is a provider that uses a proxy or a group.
type ProxyUser struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ProxyUsers lists the providers per proxy (alone, not through a group) and
// per group.
func (s *Store) ProxyUsers(ctx context.Context) (byProxy, byGroup map[int64][]ProxyUser, err error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, proxy_id, proxy_group_id FROM providers
		WHERE proxy_id IS NOT NULL OR proxy_group_id IS NOT NULL ORDER BY lower(name), id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byProxy, byGroup = map[int64][]ProxyUser{}, map[int64][]ProxyUser{}
	for rows.Next() {
		var u ProxyUser
		var p, g *int64
		if err := rows.Scan(&u.ID, &u.Name, &p, &g); err != nil {
			return nil, nil, err
		}
		if p != nil {
			byProxy[*p] = append(byProxy[*p], u)
		}
		if g != nil {
			byGroup[*g] = append(byGroup[*g], u)
		}
	}
	return byProxy, byGroup, rows.Err()
}

// SetProviderProxy sets what a provider's sources go out through: a proxy,
// a group, or neither. The single proxy of before (proxy_enc) ends with it.
func (s *Store) SetProviderProxy(ctx context.Context, provider int64, proxy, group *int64) error {
	if proxy != nil && group != nil {
		return ErrInvalid
	}
	tag, err := s.pool.Exec(ctx, `UPDATE providers SET proxy_id = $2, proxy_group_id = $3, proxy_enc = '', updated_at = now() WHERE id = $1`,
		provider, proxy, group)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetProviderGuides notes which guides a provider's playlist names, by the
// hash of their addresses.
func (s *Store) SetProviderGuides(ctx context.Context, id int64, hashes []string) error {
	if hashes == nil {
		hashes = []string{}
	}
	_, err := s.pool.Exec(ctx, `UPDATE providers SET guide_hashes = $2 WHERE id = $1 AND guide_hashes <> $2`, id, hashes)
	return err
}

// ProvidersOfGuide lists the providers whose playlist names the guide with
// this hash.
func (s *Store) ProvidersOfGuide(ctx context.Context, hash string) (map[int64]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM providers WHERE $1 = ANY(guide_hashes)`, hash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// LegacyProxy is a provider that still has the single proxy of before.
type LegacyProxy struct {
	Provider int64
	Name     string
	ProxyEnc string
}

// LegacyProxies lists the providers whose single proxy was not taken over yet.
func (s *Store) LegacyProxies(ctx context.Context) ([]LegacyProxy, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, proxy_enc FROM providers
		WHERE proxy_enc <> '' AND proxy_id IS NULL AND proxy_group_id IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LegacyProxy
	for rows.Next() {
		var l LegacyProxy
		if err := rows.Scan(&l.Provider, &l.Name, &l.ProxyEnc); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// AdoptProxy makes sure the proxy (kind, host, port, username) exists, with
// the given name and sealed password when it is new, and returns its id.
func (s *Store) AdoptProxy(ctx context.Context, name, kind, host string, port int, username, passwordEnc string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO source_proxies (name, kind, host, port, username, password_enc)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (kind, host, port, username) DO UPDATE SET updated_at = source_proxies.updated_at
		RETURNING id`, name, kind, host, port, username, passwordEnc).Scan(&id)
	return id, mapErr(err)
}
