package streamlink

// Several play addresses per stream server (#190). A load balancer or a
// proxy server has an ordered list of domains and IP addresses
// (engine_play_addresses, migration 0217); each is enabled or not, has a
// scope and its health (addrhealth.go) and, for a domain, its own
// certificate (addrcert.go). A viewer's redirect takes the address by these
// rules, in order:
//
//  1. the line's reseller (or an account above it) has addresses on the
//     server: ones the operator gave it (a reseller's own domain is a CNAME
//     to Main, owner 20 Dec 2026; it never points at a stream server);
//  2. the viewer's country (GeoIP) has addresses on the server;
//  3. the server's general addresses (no reseller, no country), by its
//     distribution: failover (the first healthy one in order) or
//     round_robin (each healthy one in turn).
//
// An address that is switched off or failing is skipped (its failure is a
// server issue, serverissues.go); a rule without a usable address falls
// through to the next. When nothing is usable the server's first enabled
// general address (play_url) is used as before, so a check that cannot see
// the server never takes all viewers away. Nothing rotates by itself
// (K-252).
//
// engine_servers.play_url stays the first enabled general address of the
// list (relays, the play port check and the certificate for an IP address
// read it; never a reseller's or a country's), kept in step whenever the
// list changes.
//
// Main has the same list (owner, 19 Dec 2026; maindomains.go): Caddy on the
// panel's server answers for its names, over HTTP always and over HTTPS
// once Caddy holds a certificate for the name. Its rows are stored as
// http://name (HTTP always works, #192); a Main row may also serve the
// panels (Panel). Without a list Main's address is the panel's own
// (withDefaults). Every address may do without a certificate (TLS off):
// HTTP only, no ACME attempt.
//
// The list is the operator's alone (PUT …/addresses): resellers add no
// addresses (migration 0223 made their former own domains the operator's
// rows for the same reseller).

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Distributions over a server's general addresses.
const (
	AddrFailover   = "failover"
	AddrRoundRobin = "round_robin"
)

// Address states (PlayAddress.State) and the step that failed.
const (
	AddrPending = "pending" // not checked yet
	AddrOK      = "ok"
	AddrFailed  = "failed"

	StepDNS  = "dns"  // the name does not resolve to the server
	StepPort = "port" // the port does not answer
	StepTLS  = "tls"  // no valid certificate for the name on its TLS port
	StepCert = "cert" // its certificate could not be obtained
)

// Limits.
const (
	maxAddresses     = 50 // per server
	maxAddrCountries = 50
)

// PlayAddress is one play address of a server.
type PlayAddress struct {
	ID         int        `json:"id"`
	ServerID   uint32     `json:"server_id"`
	Position   int        `json:"position"`
	URL        string     `json:"url"` // scheme://host[:port]
	Enabled    bool       `json:"enabled"`
	ResellerID *int64     `json:"reseller_id"`
	Reseller   string     `json:"reseller,omitempty"` // the account's name
	Countries  []string   `json:"countries"`
	State      string     `json:"state"`
	FailedStep string     `json:"failed_step,omitempty"`
	LastError  string     `json:"last_error,omitempty"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	// FailingSince: the first failed check of the current failure.
	FailingSince *time.Time `json:"failing_since,omitempty"`
	// TLS: the address gets a certificate (off: HTTP only, no ACME attempt).
	TLS bool `json:"tls"`
	// Panel: Main only: the admin and reseller panels answer on the name too.
	Panel bool `json:"panel"`
	// Cert: a domain's own certificate (nil: an IP address, or one the play
	// certificate covers).
	Cert *AddrCertView `json:"cert,omitempty"`

	certPEM, keyEnc, certDir, certErr string
	certAt                            *time.Time
}

// AddrCertView is a play address's own certificate.
type AddrCertView struct {
	State     string     `json:"state"` // waiting | ok | failed | play (the play certificate covers it) | off (HTTP only)
	NotAfter  *time.Time `json:"not_after,omitempty"`
	Issuer    string     `json:"issuer,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	At        *time.Time `json:"at,omitempty"`
}

// host is the address's host name or IP (lower case).
func (a PlayAddress) host() string {
	u, err := url.Parse(a.URL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// isDomain: the address is a DNS name (not an IP address).
func (a PlayAddress) isDomain() bool {
	h := a.host()
	_, err := netip.ParseAddr(h)
	return h != "" && err != nil
}

// usable: viewers may be sent to it now. An address that was not checked
// yet counts (it is checked within minutes).
func (a PlayAddress) usable() bool {
	return a.Enabled && (a.State == AddrOK || a.State == AddrPending)
}

func (a PlayAddress) general() bool { return a.ResellerID == nil && len(a.Countries) == 0 }

// ---- the database -----------------------------------------------------------------

const addrCols = `a.id, a.server_id, a.position, a.url, a.enabled, a.reseller_id, COALESCE(ad.username, ''), a.countries,
	a.state, a.failed_step, a.last_error, a.checked_at, a.failing_since, a.cert_pem, a.cert_key_enc, a.cert_dir,
	a.cert_error, a.cert_at, a.tls, a.panel`

const addrFrom = ` FROM engine_play_addresses a LEFT JOIN admins ad ON ad.id = a.reseller_id`

func scanAddr(row pgx.Row) (PlayAddress, error) {
	var a PlayAddress
	var sid int32
	err := row.Scan(&a.ID, &sid, &a.Position, &a.URL, &a.Enabled, &a.ResellerID, &a.Reseller, &a.Countries, &a.State,
		&a.FailedStep, &a.LastError, &a.CheckedAt, &a.FailingSince, &a.certPEM, &a.keyEnc, &a.certDir, &a.certErr, &a.certAt, &a.TLS, &a.Panel)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, errNotFound
	}
	a.ServerID = uint32(sid)
	if a.Countries == nil {
		a.Countries = []string{}
	}
	return a, err
}

// playAddresses is every server's address list, in order.
func (d db) playAddresses(ctx context.Context) (map[uint32][]PlayAddress, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+addrCols+addrFrom+` ORDER BY a.server_id, a.position, a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32][]PlayAddress{}
	for rows.Next() {
		a, err := scanAddr(rows)
		if err != nil {
			return nil, err
		}
		out[a.ServerID] = append(out[a.ServerID], a)
	}
	return out, rows.Err()
}

func (d db) playAddress(ctx context.Context, id int) (PlayAddress, error) {
	return scanAddr(d.pool.QueryRow(ctx, `SELECT `+addrCols+addrFrom+` WHERE a.id = $1`, id))
}

// ensureFirstAddresses gives every load balancer and proxy server with a
// play address but no list its address as the first entry (servers made
// after migration 0217, by every path that sets play_url).
func (d db) ensureFirstAddresses(ctx context.Context) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO engine_play_addresses (server_id, position, url)
		SELECT s.id, 1, rtrim(s.play_url, '/') FROM engine_servers s
		 WHERE s.role <> 'main' AND s.play_url ~ '^https?://[^/?#@]+/?$'
		   AND NOT EXISTS (SELECT 1 FROM engine_play_addresses a WHERE a.server_id = s.id)
		ON CONFLICT DO NOTHING`)
	return err
}

// generalSQL: an address for everyone.
const generalSQL = `reseller_id IS NULL AND cardinality(countries) = 0`

// syncPlayURL makes the server's play_url its first enabled general
// address again (none: unchanged; Main: none, so the panel's own address
// is Main's again, withDefaults).
func syncPlayURL(ctx context.Context, tx pgx.Tx, server uint32) error {
	_, err := tx.Exec(ctx, `UPDATE engine_servers s SET play_url = a.url
		FROM (SELECT url FROM engine_play_addresses WHERE server_id = $1 AND enabled AND `+generalSQL+`
		       ORDER BY position, id LIMIT 1) a
		WHERE s.id = $1 AND s.play_url <> a.url`, int32(server))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE engine_servers SET play_url = '' WHERE id = $1 AND role = 'main' AND play_url <> ''
		AND NOT EXISTS (SELECT 1 FROM engine_play_addresses WHERE server_id = $1 AND enabled AND `+generalSQL+`)`, int32(server))
	return err
}

// firstGeneral is the first enabled general address of a list (play_url).
func firstGeneral(list []PlayAddress) (PlayAddress, bool) {
	for _, a := range list {
		if a.Enabled && a.general() {
			return a, true
		}
	}
	return PlayAddress{}, false
}

// renumber gives a server's addresses positions 1, 2, … in their order.
func renumber(ctx context.Context, tx pgx.Tx, server uint32) error {
	_, err := tx.Exec(ctx, `UPDATE engine_play_addresses a SET position = o.n
		FROM (SELECT id, row_number() OVER (ORDER BY position, id) AS n FROM engine_play_addresses WHERE server_id = $1) o
		WHERE a.id = o.id AND a.position <> o.n`, int32(server))
	return err
}

// addrIn is one address of the operator's list.
type addrIn struct {
	ID         int      `json:"id"` // 0: new
	URL        string   `json:"url"`
	Enabled    bool     `json:"enabled"`
	ResellerID *int64   `json:"reseller_id"`
	Countries  []string `json:"countries"`
	TLS        *bool    `json:"tls"`   // nil: on
	Panel      bool     `json:"panel"` // Main only
}

// tlsOn is the row's certificate setting (on unless switched off).
func (a addrIn) tlsOn() bool { return a.TLS == nil || *a.TLS }

// setAddresses replaces a server's list with in (its order): rows named by
// id keep their health and certificate unless their URL changed; rows not
// in it are removed. The server's play_url becomes the first enabled
// general address.
func (d db) setAddresses(ctx context.Context, server uint32, dist string, in []addrIn) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE engine_servers SET address_distribution = $2 WHERE id = $1`, int32(server), dist)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		keep := []int32{}
		for _, a := range in {
			if a.ID > 0 {
				keep = append(keep, int32(a.ID))
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM engine_play_addresses WHERE server_id = $1 AND NOT (id = ANY($2))`,
			int32(server), keep); err != nil {
			return err
		}
		// park the kept rows' positions first: the order may swap
		if _, err := tx.Exec(ctx, `UPDATE engine_play_addresses SET position = position + 100000 WHERE server_id = $1`, int32(server)); err != nil {
			return err
		}
		for i, a := range in {
			countries := a.Countries
			if countries == nil {
				countries = []string{}
			}
			if a.ID > 0 {
				tag, err := tx.Exec(ctx, `UPDATE engine_play_addresses SET position = $3, enabled = $4, reseller_id = $5, countries = $6,
					url = $7, tls = $8, panel = $9,
					state = CASE WHEN url = $7 THEN state ELSE 'pending' END,
					failed_step = CASE WHEN url = $7 THEN failed_step ELSE '' END,
					last_error = CASE WHEN url = $7 THEN last_error ELSE '' END,
					failing_since = CASE WHEN url = $7 THEN failing_since ELSE NULL END,
					cert_pem = CASE WHEN url = $7 THEN cert_pem ELSE '' END,
					cert_key_enc = CASE WHEN url = $7 THEN cert_key_enc ELSE '' END,
					cert_error = CASE WHEN url = $7 THEN cert_error ELSE '' END,
					cert_at = CASE WHEN url = $7 THEN cert_at ELSE NULL END
					WHERE id = $1 AND server_id = $2`, int32(a.ID), int32(server), i+1, a.Enabled, a.ResellerID, countries, a.URL,
					a.tlsOn(), a.Panel)
				if err != nil {
					return mapAddrErr(err)
				}
				if tag.RowsAffected() == 0 {
					return errBadAddress
				}
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO engine_play_addresses (server_id, position, url, enabled, reseller_id, countries, tls, panel)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, int32(server), i+1, a.URL, a.Enabled, a.ResellerID, countries, a.tlsOn(), a.Panel); err != nil {
				return mapAddrErr(err)
			}
		}
		if err := renumber(ctx, tx, server); err != nil {
			return err
		}
		return syncPlayURL(ctx, tx, server)
	})
}

// deleteAddress removes one address of a server.
func (d db) deleteAddress(ctx context.Context, server uint32, id int) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM engine_play_addresses WHERE id = $1 AND server_id = $2`, id, int32(server))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		if err := renumber(ctx, tx, server); err != nil {
			return err
		}
		return syncPlayURL(ctx, tx, server)
	})
}

// replaceFirstAddress: the server form's play address (PUT …/servers/{id})
// is the list's first general address: an operator's address already in
// the list moves to the top and becomes general and enabled; else it
// replaces the first general address (never a reseller's or a country's),
// or is added first when there is none.
func (d db) replaceFirstAddress(ctx context.Context, server uint32, u string) error {
	if u == "" {
		return nil
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var id int
		err := tx.QueryRow(ctx, `SELECT id FROM engine_play_addresses WHERE server_id = $1 AND lower(url) = lower($2)`,
			int32(server), u).Scan(&id)
		switch {
		case err == nil:
			if _, err := tx.Exec(ctx, `UPDATE engine_play_addresses SET position = 0, enabled = true, reseller_id = NULL, countries = '{}'
				WHERE id = $1`, id); err != nil {
				return err
			}
		case errors.Is(err, pgx.ErrNoRows):
			tag, err := tx.Exec(ctx, `UPDATE engine_play_addresses SET url = $2, enabled = true, state = 'pending', failed_step = '', last_error = '',
				failing_since = NULL, cert_pem = '', cert_key_enc = '', cert_error = '', cert_at = NULL
				WHERE id = (SELECT id FROM engine_play_addresses WHERE server_id = $1 AND `+generalSQL+` ORDER BY position, id LIMIT 1)`,
				int32(server), u)
			if err != nil {
				return mapAddrErr(err)
			}
			if tag.RowsAffected() == 0 {
				if _, err := tx.Exec(ctx, `INSERT INTO engine_play_addresses (server_id, position, url) VALUES ($1, 0, $2)`,
					int32(server), u); err != nil {
					return mapAddrErr(err)
				}
			}
		default:
			return err
		}
		if err := renumber(ctx, tx, server); err != nil {
			return err
		}
		return syncPlayURL(ctx, tx, server)
	})
}

// saveAddrHealth stores a check's outcome.
func (d db) saveAddrHealth(ctx context.Context, id int, state, step, msg string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE engine_play_addresses SET state = $2, failed_step = $3, last_error = $4, checked_at = $5,
		failing_since = CASE WHEN $2 = 'failed' THEN COALESCE(failing_since, $5) ELSE NULL END WHERE id = $1`,
		id, state, step, msg, at)
	return err
}

var (
	errBadAddress   = errors.New("streamlink: bad play address")
	errAddressTaken = errors.New("streamlink: the play address is on this server already")
)

func mapAddrErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "engine_play_addresses_url") {
		return errAddressTaken
	}
	return err
}

// ---- input -------------------------------------------------------------------------

// normAddrURL checks and normalises a play address: http(s), a host (a DNS
// name or an IP address), an optional port, nothing else.
func normAddrURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "" || u.RawQuery != "" ||
		u.Fragment != "" || u.User != nil || len(raw) > 300 {
		return "", errBadAddress
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Zone() != "" {
			return "", errBadAddress
		}
		host = a.Unmap().String()
	} else if !validHost(host) && host != "localhost" {
		return "", errBadAddress
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", errBadAddress
		}
		return u.Scheme + "://" + hostPort(host, p), nil
	}
	return u.Scheme + "://" + hostPort(host, ""), nil
}

// normCountries checks ISO country codes (two letters), upper case, once each.
func normCountries(in []string) ([]string, error) {
	out := []string{}
	for _, c := range in {
		c = strings.ToUpper(strings.TrimSpace(c))
		if len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
			return nil, errBadAddress
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	if len(out) > maxAddrCountries {
		return nil, errBadAddress
	}
	return out, nil
}

// ---- the choice ----------------------------------------------------------------

// viewer is who a play address is chosen for.
type viewerInfo struct {
	line    int64
	ip      netip.Addr
	country string // ISO code from GeoIP ("": unknown)
	hls     bool
}

// viewerOf is line's viewer at ip (e.mu held).
func (e *Engine) viewerOf(line int64, ip netip.Addr, hls bool) viewerInfo {
	v := viewerInfo{line: line, ip: ip, hls: hls}
	if e.o.Country != nil && ip.IsValid() {
		v.country = strings.ToUpper(e.o.Country(ip.String()))
	}
	return v
}

// resellerChain is the line's owner and the accounts above it, nearest
// first (e.mu held; empty: a line of the operator, or unknown yet).
func (e *Engine) resellerChain(line int64) []int64 {
	o, ok := e.lineOwner[line]
	var out []int64
	for ok && o != 0 && len(out) < 64 {
		out = append(out, o)
		o, ok = e.parents[o]
	}
	return out
}

// addressFor is the play address viewer v gets on server id (e.mu held):
// the rules in this file's comment, as stored (playBase applies the
// scheme). "" when the server has no address at all; ok is false when no
// address of the list is usable for v (the fallback: play_url).
func (e *Engine) addressFor(id uint32, v viewerInfo) (string, bool) {
	s := e.servers[id]
	list := e.addrs[id]
	if len(list) == 0 { // Main without a list: the panel's own address (withDefaults)
		return s.PlayURL, s.PlayURL != ""
	}
	pick := func(rule string, match func(PlayAddress) bool) string {
		var ok []PlayAddress
		for _, a := range list {
			if a.usable() && match(a) {
				ok = append(ok, a)
			}
		}
		if len(ok) == 0 {
			return ""
		}
		a := ok[0]
		if s.AddressDist == AddrRoundRobin && len(ok) > 1 {
			k := strconv.FormatUint(uint64(id), 10) + "/" + rule
			n := e.addrRR[k]
			e.addrRR[k] = n + 1
			a = ok[n%uint64(len(ok))]
		}
		return a.URL
	}
	u := ""
	for _, r := range e.resellerChain(v.line) {
		if u = pick("r"+strconv.FormatInt(r, 10), func(a PlayAddress) bool { return a.ResellerID != nil && *a.ResellerID == r }); u != "" {
			break
		}
	}
	if u == "" && v.country != "" {
		u = pick("c"+v.country, func(a PlayAddress) bool { return slices.Contains(a.Countries, v.country) })
	}
	if u == "" {
		u = pick("g", PlayAddress.general)
	}
	if u == "" { // nothing usable: the first enabled general address, as before the list
		return s.PlayURL, false
	}
	return u, true
}

// hasUsableAddress: server id has an address viewers may be sent to now
// (e.mu held; a proxy server without one is skipped, proxies.go).
func (e *Engine) hasUsableAddress(id uint32) bool {
	list := e.addrs[id]
	if len(list) == 0 {
		return e.servers[id].PlayURL != ""
	}
	return slices.ContainsFunc(list, PlayAddress.usable)
}

// playBase is where viewer v plays from on stream server lb (e.mu held):
// through one of its proxy servers (proxies.go, #191), else the server's
// own address; the address chosen, then its scheme (HTTPS or HTTP for the
// request in ctx, playscheme.go, #192) by the server whose address it is.
// ok is false when the server may only be reached through a proxy and none
// can take the viewer.
func (e *Engine) playBase(ctx context.Context, lb uint32, v viewerInfo, now time.Time) (string, bool) {
	if e.proxyReady(lb) {
		for _, p := range e.proxiesFor(lb, v.country) {
			if !e.proxyUsable(p, lb, now) {
				continue
			}
			if base, ok := e.addressFor(p, v); ok && base != "" { // else the next proxy
				return strings.TrimRight(e.withScheme(ctx, p, base), "/") + proxyPath(lb), true
			}
		}
	}
	if !e.mayGoDirect(lb, v.country) {
		return "", false
	}
	base, _ := e.addressFor(lb, v)
	return strings.TrimRight(e.withScheme(ctx, lb, base), "/"), true
}

// proxyPath is the prefix a proxy server forwards to stream server lb under
// (the agent's proxyserver.go).
func proxyPath(lb uint32) string { return "/x/" + strconv.FormatUint(uint64(lb), 10) }

// resellerParents maps every reseller account below another to its parent.
func (d db) resellerParents(ctx context.Context) (map[int64]int64, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, parent_id FROM admins WHERE role = 'reseller' AND parent_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, p int64
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}
