package streamlink

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Server is a stream server (an agent in LB mode) as the panel keeps it.
type Server struct {
	ID              uint32     `json:"id"`
	Name            string     `json:"name"`
	PlayURL         string     `json:"play_url"`
	RelayAddr       string     `json:"relay_addr"` // host:port of its relay listener ("": from the play address)
	Capacity        int        `json:"capacity"`
	Status          string     `json:"status"` // pending | active | cancelled
	CertFP          string     `json:"-"`
	HMACEnc         string     `json:"-"`
	EnrolledAt      *time.Time `json:"enrolled_at"`
	CreatedAt       time.Time  `json:"created_at"`
	LastReportAt    *time.Time `json:"last_report_at"`
	AgentVersion    string     `json:"agent_version"`
	Protocol        int        `json:"protocol"`
	Viewers         int        `json:"viewers"`
	Sessions        int        `json:"sessions"`
	ChannelsRunning int        `json:"channels_running"`
	Draining        bool       `json:"draining"`
	// One Servers page (#65): "main" (the panel's own server) or "lb"; the
	// SSH address of an LB installed over SSH and its pinned host key.
	Role       string `json:"role"`
	SSHHost    string `json:"ssh_host"`
	SSHPort    int    `json:"ssh_port"`
	SSHHostKey string `json:"-"`
	// SSHPinned: its SSH host key is saved; without one "Update agent" takes
	// the key on first use or checks the fingerprint it is given (install.go).
	// SSHKeyFirstUse: the saved key was taken on first use, not checked
	// against a fingerprint.
	SSHPinned      bool `json:"ssh_pinned"`
	SSHKeyFirstUse bool `json:"ssh_key_first_use"`
	// The server page (#145): its bandwidth limit and its network card's
	// speed in Mbit/s (0: not set), and the operator's drain (it takes no
	// new viewers; its viewers stay).
	MaxMbps int  `json:"max_mbps"`
	NICMbps int  `json:"nic_mbps"`
	Drain   bool `json:"drain"`
	// AddressDist (#190): how viewers spread over its general play
	// addresses: failover (the first healthy one in order) or round_robin.
	AddressDist string `json:"address_distribution"`
	// ProxyDirect (#191): viewers may come to it directly when none of
	// its proxy servers can take them.
	ProxyDirect bool `json:"proxy_direct"`
	// Which viewers it prefers (prefer.go): "" everybody, "prefer" or
	// "only" those from the countries and networks (ASN).
	PreferMode      string   `json:"prefer_mode"`
	PreferCountries []string `json:"prefer_countries"`
	PreferASNs      []int64  `json:"prefer_asns"`
}

// Server states.
const (
	StatusPending   = "pending"   // made, waiting for its enrollment
	StatusActive    = "active"    // enrolled: its certificate is allowed
	StatusCancelled = "cancelled" // "cancel server": its certificate is refused
)

var errNotFound = errors.New("streamlink: no such server")

type db struct{ pool *pgxpool.Pool }

const serverCols = `id, name, play_url, relay_addr, capacity, status, cert_fp, hmac_key_enc, enrolled_at, created_at, last_report_at,
	agent_version, protocol, viewers, sessions, channels_running, draining, role, ssh_host, ssh_port, ssh_host_key, ssh_key_first_use,
	max_mbps, nic_mbps, drain, address_distribution, proxy_direct,
	prefer_mode, prefer_countries, prefer_asns`

func scanServer(row pgx.Row) (Server, error) {
	var s Server
	var id int32
	err := row.Scan(&id, &s.Name, &s.PlayURL, &s.RelayAddr, &s.Capacity, &s.Status, &s.CertFP, &s.HMACEnc, &s.EnrolledAt, &s.CreatedAt,
		&s.LastReportAt, &s.AgentVersion, &s.Protocol, &s.Viewers, &s.Sessions, &s.ChannelsRunning, &s.Draining,
		&s.Role, &s.SSHHost, &s.SSHPort, &s.SSHHostKey, &s.SSHKeyFirstUse, &s.MaxMbps, &s.NICMbps, &s.Drain,
		&s.AddressDist, &s.ProxyDirect, &s.PreferMode, &s.PreferCountries, &s.PreferASNs)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, errNotFound
	}
	s.ID = uint32(id)
	s.SSHPinned = s.SSHHostKey != ""
	return s, err
}

func (d db) servers(ctx context.Context) ([]Server, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+serverCols+` FROM engine_servers ORDER BY position, role = 'main' DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Server
	for rows.Next() {
		s, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d db) server(ctx context.Context, id uint32) (Server, error) {
	return scanServer(d.pool.QueryRow(ctx, `SELECT `+serverCols+` FROM engine_servers WHERE id = $1`, int32(id)))
}

func (d db) create(ctx context.Context, in serverIn) (Server, error) {
	role := in.Role
	if role == "" {
		role = RoleLB
	}
	return scanServer(d.pool.QueryRow(ctx, `INSERT INTO engine_servers (name, play_url, relay_addr, capacity, role, position)
		VALUES ($1, $2, $3, $4, $5, (SELECT COALESCE(MAX(position), 0) + 1 FROM engine_servers))
		RETURNING `+serverCols, in.Name, in.PlayURL, in.RelayAddr, in.Capacity, role))
}

func (d db) update(ctx context.Context, id uint32, in serverIn) error {
	// max_mbps and nic_mbps stay as they are when the request leaves them out
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET name = $2, play_url = $3, relay_addr = $4, capacity = $5,
		max_mbps = COALESCE($6, max_mbps), nic_mbps = COALESCE($7, nic_mbps) WHERE id = $1`,
		int32(id), in.Name, in.PlayURL, in.RelayAddr, in.Capacity, in.MaxMbps, in.NICMbps)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

// setDrain turns the operator's drain on or off (#145).
func (d db) setDrain(ctx context.Context, id uint32, on bool) error {
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET drain = $2 WHERE id = $1 AND status <> 'cancelled'`, int32(id), on)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

// saveLoad keeps one minute of a server's load (serverload.go).
func (d db) saveLoad(ctx context.Context, id uint32, p LoadPoint) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO engine_server_load (server_id, t, cpu, mem, disk, net_in, net_out, viewers)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8 WHERE EXISTS (SELECT 1 FROM engine_servers WHERE id = $1)
		ON CONFLICT (server_id, t) DO UPDATE SET cpu = EXCLUDED.cpu, mem = EXCLUDED.mem, disk = EXCLUDED.disk,
		net_in = EXCLUDED.net_in, net_out = EXCLUDED.net_out, viewers = EXCLUDED.viewers`,
		int32(id), p.T, p.CPU, p.Mem, p.Disk, p.NetIn, p.NetOut, p.Viewers)
	return err
}

func (d db) pruneLoad(ctx context.Context, before time.Time) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM engine_server_load WHERE t < $1`, before)
	return err
}

// setOrder puts the servers in ids' order (#156), in one transaction; the
// servers not in ids (none when the list sent them all) follow, in their
// old order. A new server is added last (its position is one more than the
// highest, see the inserts).
func (d db) setOrder(ctx context.Context, ids []int32) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE engine_servers s SET position = o.n
			FROM unnest($1::int[]) WITH ORDINALITY AS o(id, n) WHERE s.id = o.id`, ids); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE engine_servers s SET position = $1 + r.n
			FROM (SELECT id, row_number() OVER (ORDER BY position, role = 'main' DESC, id) AS n
			      FROM engine_servers WHERE NOT (id = ANY($2::int[]))) r WHERE s.id = r.id`, len(ids), ids)
		return err
	})
}

// loadSince is every server's load since since, a point per minute (the
// Servers list's sparklines, #156).
func (d db) loadSince(ctx context.Context, since time.Time) (map[uint32][]LoadPoint, error) {
	rows, err := d.pool.Query(ctx, `SELECT server_id, t, cpu, mem, disk, net_in, net_out, viewers FROM engine_server_load
		WHERE t >= $1 ORDER BY server_id, t`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32][]LoadPoint{}
	for rows.Next() {
		var id int32
		var p LoadPoint
		var cpu, mem, disk *float32
		if err := rows.Scan(&id, &p.T, &cpu, &mem, &disk, &p.NetIn, &p.NetOut, &p.Viewers); err != nil {
			return nil, err
		}
		p.CPU, p.Mem, p.Disk = f64(cpu), f64(mem), f64(disk)
		out[uint32(id)] = append(out[uint32(id)], p)
	}
	return out, rows.Err()
}

func (d db) loadHistory(ctx context.Context, id uint32, since time.Time) ([]LoadPoint, error) {
	rows, err := d.pool.Query(ctx, `SELECT t, cpu, mem, disk, net_in, net_out, viewers FROM engine_server_load
		WHERE server_id = $1 AND t >= $2 ORDER BY t`, int32(id), since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LoadPoint{}
	for rows.Next() {
		var p LoadPoint
		var cpu, mem, disk *float32
		if err := rows.Scan(&p.T, &cpu, &mem, &disk, &p.NetIn, &p.NetOut, &p.Viewers); err != nil {
			return nil, err
		}
		p.CPU, p.Mem, p.Disk = f64(cpu), f64(mem), f64(disk)
		out = append(out, p)
	}
	return out, rows.Err()
}

func f64(v *float32) *float64 {
	if v == nil {
		return nil
	}
	x := math.Round(10*float64(*v)) / 10
	return &x
}

// enrolled keeps a new certificate and enrollment key; a cancelled server
// does not enroll again.
func (d db) enrolled(ctx context.Context, id uint32, certFP, hmacEnc string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET status = 'active', cert_fp = $2, hmac_key_enc = $3, enrolled_at = now()
		WHERE id = $1 AND status <> 'cancelled'`, int32(id), certFP, hmacEnc)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

func (d db) cancel(ctx context.Context, id uint32) error {
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET status = 'cancelled' WHERE id = $1 AND role <> 'main'`, int32(id))
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

func (d db) remove(ctx context.Context, id uint32) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM engine_servers WHERE id = $1 AND role <> 'main'`, int32(id))
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

func (d db) saveReport(ctx context.Context, id uint32, at time.Time, r uplink.Report) error {
	proto := r.Protocol
	if proto == 0 {
		proto = 1
	}
	_, err := d.pool.Exec(ctx, `UPDATE engine_servers SET last_report_at = $2, agent_version = $3, protocol = $4, viewers = $5,
		sessions = $6, channels_running = $7, draining = $8 WHERE id = $1`,
		int32(id), at, r.AgentVersion, proto, r.Viewers, len(r.Sessions), r.ChannelsRunning, r.Draining)
	return err
}

// saveRevocations keeps lines revoked at a time (the newest time per line)
// and drops those older than keep: a panel that restarts sends them again to
// the servers that reconnect (loadRevocations, Hub.Hello).
func (d db) saveRevocations(ctx context.Context, lines map[uint64]time.Time, keep time.Duration) error {
	ids := make([]int64, 0, len(lines))
	ats := make([]time.Time, 0, len(lines))
	for ln, at := range lines {
		if ln > math.MaxInt64 {
			continue
		}
		ids = append(ids, int64(ln))
		ats = append(ats, at)
	}
	if len(ids) > 0 {
		if _, err := d.pool.Exec(ctx, `INSERT INTO engine_revocations (line_id, revoked_at)
			SELECT * FROM unnest($1::bigint[], $2::timestamptz[])
			ON CONFLICT (line_id) DO UPDATE SET revoked_at = GREATEST(engine_revocations.revoked_at, EXCLUDED.revoked_at)`, ids, ats); err != nil {
			return err
		}
	}
	_, err := d.pool.Exec(ctx, `DELETE FROM engine_revocations WHERE revoked_at < $1`, time.Now().Add(-keep))
	return err
}

// loadRevocations: the revocations of the last keep.
func (d db) loadRevocations(ctx context.Context, keep time.Duration) (map[uint64]time.Time, error) {
	rows, err := d.pool.Query(ctx, `SELECT line_id, revoked_at FROM engine_revocations WHERE revoked_at >= $1`, time.Now().Add(-keep))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint64]time.Time{}
	for rows.Next() {
		var id int64
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		if id >= 0 {
			out[uint64(id)] = at
		}
	}
	return out, rows.Err()
}

func (d db) setting(ctx context.Context, key, def string) (string, error) {
	var v string
	err := d.pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return def, nil
	}
	return v, err
}

func (d db) setSetting(ctx context.Context, key, value string) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, key, value)
	return err
}

// line is a line as the stream engine needs it.
type line struct {
	ID        int64
	User      string
	PassHash  string // changes with the password
	MaxConn   int    // 0: no limit
	Kind      string
	Expires   *time.Time
	HideAdult bool
	Bouquets  []int  // none: every channel
	VODMode   string // auto | direct | variant (store.VODModes)
	Prefer    uint32 // the stream server its viewers go to first (0: none)
	Rule      string // when all its connections are in use (store.ConnRules)
}

// lines returns the lines that may watch now (not disabled, banned or
// expired); suspended owners are left out by the caller.
func (d db) lines(ctx context.Context) ([]line, map[int64]*int64, error) {
	// restream lines have no connection limit (as on the 1.x path)
	rows, err := d.pool.Query(ctx, `SELECT u.id, u.username, u.password,
		CASE WHEN u.kind = 'restream' THEN 0 ELSE u.max_connections END, u.kind, u.exp_date,
		u.adult_mode = 'hide', u.owner_id,
		COALESCE((SELECT array_agg(ub.bouquet_id ORDER BY ub.bouquet_id) FROM user_bouquets ub WHERE ub.user_id = u.id), '{}'),
		COALESCE(x.ids, '{}'), u.vod_mode, COALESCE(u.prefer_server, 0), u.conn_rule
		FROM users u
		-- the bouquets of the lines' add-ons, read once for all lines: the view
		-- line_bouquets says the same for one line, and costs four times this for all
		LEFT JOIN (SELECT la.user_id, array_agg(DISTINCT pb.bouquet_id) AS ids
		             FROM line_addons la JOIN package_bouquets pb ON pb.package_id = la.addon_id
		            WHERE la.ends_at IS NULL OR la.ends_at > now() GROUP BY la.user_id) x ON x.user_id = u.id
		WHERE u.status NOT IN ('disabled', 'banned') AND (u.exp_date IS NULL OR u.exp_date > now())
		ORDER BY u.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []line
	owners := map[int64]*int64{}
	for rows.Next() {
		var l line
		var owner *int64
		var bq, extra []int32
		var prefer int32
		if err := rows.Scan(&l.ID, &l.User, &l.PassHash, &l.MaxConn, &l.Kind, &l.Expires, &l.HideAdult, &owner, &bq, &extra, &l.VODMode, &prefer, &l.Rule); err != nil {
			return nil, nil, err
		}
		l.Bouquets = watchBouquets(bq, extra)
		l.Prefer = uint32(prefer)
		owners[l.ID] = owner
		out = append(out, l)
	}
	return out, owners, rows.Err()
}

// watchBouquets is what a line may watch: its own bouquets and those of its
// add-ons, sorted. A line without bouquets of its own has every channel, and
// an add-on does not narrow that (the view line_bouquets, migration 0330).
func watchBouquets(own, addons []int32) []int {
	if len(own) == 0 {
		return nil
	}
	out := make([]int, 0, len(own)+len(addons))
	for _, b := range own {
		out = append(out, int(b))
	}
	for _, b := range addons {
		if !slices.Contains(own, b) {
			out = append(out, int(b))
		}
	}
	slices.Sort(out)
	return out
}

// liveChannel is a live channel with its sources.
type liveChannel struct {
	ID        int64
	Source    string
	Backups   []string
	MaxBW     int64             // the main source's hls_max_bandwidth (0: none)
	BackupBW  []int64           // the backups', in their order
	UA        string            // the main source's; "": its provider's
	Referer   string            // the main source's
	Headers   map[string]string // streams.source_headers (Cookie, X-…)
	Adult     bool
	Timeshift bool // it records (catch-up days)
	MaxConn   int  // the connection limit of First (0: unknown or none; Build)
	Name      string
	Rec       recSettings          // catch-up days and Minute Delay (recording.go)
	Plan      plannedNow           // planned recordings that record it now (planned.go)
	Playout   playoutLists         // a custom channel: what each server plays (sources.go)
	Opts      store.ChannelOptions // its settings of plan §8 (#102)
	Provider  int64                // the main source's provider (0: none)
	BackupPrv []int64              // the backups' providers, in their order (0: none)
	First     int64                // the provider of the first source the servers get (Build): a Direct Stream reads it
	Ingest    *uplink.Ingest       // an own encoder: what it must show (ingest.go; nil: none, or not readable)
}

// provider is the provider of source i (0: the main source; 0: none).
func (c liveChannel) provider(i int) int64 {
	if i == 0 {
		return c.Provider
	}
	if i-1 < len(c.BackupPrv) {
		return c.BackupPrv[i-1]
	}
	return 0
}

// maxBandwidth is the hls_max_bandwidth of source i (0: the main source,
// i: backup i).
func (c liveChannel) maxBandwidth(i int) int64 {
	if i == 0 {
		return c.MaxBW
	}
	if i-1 < len(c.BackupBW) {
		return c.BackupBW[i-1]
	}
	return 0
}

// channels returns the enabled live channels that are not stopped, and the
// stopped ones with catch-up: what was recorded of them still plays.
func (d db) channels(ctx context.Context) (list, stopped []liveChannel, err error) {
	rows, err := d.pool.Query(ctx, `SELECT s.id, s.source_url, COALESCE(s.source_user_agent, ''), COALESCE(s.source_referer, ''),
		EXISTS (SELECT 1 FROM stream_categories sc JOIN categories c ON c.id = sc.category_id WHERE sc.stream_id = s.id AND c.is_adult),
		COALESCE((SELECT array_agg(ss.source_url ORDER BY ss.sort_order, ss.id) FROM stream_sources ss WHERE ss.stream_id = s.id), '{}'),
		s.archive_days > 0,
		s.source_headers, s.name, s.archive_days, COALESCE(d.minute_delay, 0), COALESCE(d.delay_fallback, 'live'),
		COALESCE(s.source_hls_max_bandwidth, 0),
		COALESCE((SELECT array_agg(COALESCE(ss.hls_max_bandwidth, 0) ORDER BY ss.sort_order, ss.id) FROM stream_sources ss WHERE ss.stream_id = s.id), '{}'),
		s.engine_options, COALESCE(s.provider_id, 0),
		COALESCE((SELECT array_agg(COALESCE(ss.provider_id, 0) ORDER BY ss.sort_order, ss.id) FROM stream_sources ss WHERE ss.stream_id = s.id), '{}'),
		s.stopped_at IS NOT NULL
		FROM streams s LEFT JOIN engine_channel_delay d ON d.stream_id = s.id WHERE s.enabled AND s.stream_type = 'live' AND (s.stopped_at IS NULL OR s.archive_days > 0) ORDER BY s.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c liveChannel
		var off bool
		if err := rows.Scan(&c.ID, &c.Source, &c.UA, &c.Referer, &c.Adult, &c.Backups, &c.Timeshift, &c.Headers,
			&c.Name, &c.Rec.Days, &c.Rec.Delay, &c.Rec.Fallback, &c.MaxBW, &c.BackupBW, &c.Opts, &c.Provider, &c.BackupPrv, &off); err != nil {
			return nil, nil, err
		}
		if !c.Opts.Recorded() { // Allow Recording off, or a direct source / stream: never recorded
			c.Timeshift, c.Rec.Days = false, 0
		}
		switch {
		case !off:
			list = append(list, c)
		case c.Rec.Days > 0:
			stopped = append(stopped, c)
		}
	}
	return list, stopped, rows.Err()
}

// stoppedChannels is the channels stopped from the panel.
func (d db) stoppedChannels(ctx context.Context) ([]int64, error) {
	rows, err := d.pool.Query(ctx, `SELECT id FROM streams WHERE stopped_at IS NOT NULL AND enabled AND stream_type = 'live'`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// sourceProvider is what a provider says about its sources.
type sourceProvider struct {
	UA      string // the user agent they are read with ("": the servers' own)
	MaxConn int    // its connection limit (0: none)
	Off     bool   // disabled: its sources are not read
	Proxy   string // the HTTP proxy its HTTP(S) sources are read through
	// Via: the proxy entry or group they go out through (sourceproxies.go);
	// Proxy is then the same as a single HTTP proxy, when one says it.
	Via              *srcproxy.Route
	proxyID, groupID *int64
}

// sourceProviders returns every provider's part in its sources; the proxies
// are still sealed.
func (d db) sourceProviders(ctx context.Context) (map[int64]sourceProvider, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, user_agent, max_connections, NOT enabled, proxy_enc, proxy_id, proxy_group_id FROM providers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]sourceProvider{}
	for rows.Next() {
		var id int64
		var p sourceProvider
		if err := rows.Scan(&id, &p.UA, &p.MaxConn, &p.Off, &p.Proxy, &p.proxyID, &p.groupID); err != nil {
			return nil, err
		}
		if p.proxyID != nil || p.groupID != nil {
			p.Proxy = "" // the single proxy of before ended with the choice
		}
		out[id] = p
	}
	return out, rows.Err()
}

// providerLimits maps every provider with a connection limit the panel
// enforces (enforce_limit, as the 1.x ingest) to it.
func (d db) providerLimits(ctx context.Context) (map[int64]int, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, max_connections FROM providers WHERE max_connections > 0 AND enforce_limit`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// bouquetChannels maps each bouquet to its live channels: the ones put in
// it and the ones of its categories.
func (d db) bouquetChannels(ctx context.Context) (map[int][]int64, error) {
	rows, err := d.pool.Query(ctx, `SELECT bs.bouquet_id, bs.stream_id FROM bouquet_streams bs
		UNION SELECT bc.bouquet_id, sc.stream_id FROM bouquet_categories bc JOIN stream_categories sc ON sc.category_id = bc.category_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int][]int64{}
	for rows.Next() {
		var b int
		var s int64
		if err := rows.Scan(&b, &s); err != nil {
			return nil, err
		}
		out[b] = append(out[b], s)
	}
	return out, rows.Err()
}

// sourceHeaders is what of a channel's extra headers (streams.source_headers)
// source u sends: only a source on the main source's host gets them (a
// cookie or token of one provider never goes to another), and only headers
// the source may send (an RTSP source sets some itself).
func sourceHeaders(main, u string, h map[string]string) map[string]string {
	if len(h) == 0 || !store.SameHost(main, u) {
		return nil
	}
	out := map[string]string{}
	for k, v := range h {
		if (source.Spec{URL: u, Headers: map[string]string{k: v}}).Validate() == nil {
			out[k] = v
		}
	}
	return out
}

// chanConf is a channel's server settings (#52): its servers in priority
// order, the source mode, the viewer distribution ("": the engine's
// setting) and the role servers (0: none).
type chanConf struct {
	Mode      seed.SourceMode   `json:"source_mode"`
	Dist      seed.Distribution `json:"distribution"`
	Servers   []chanServer      `json:"servers"`
	Timeshift uint32            `json:"timeshift_server"`
	Thumbnail uint32            `json:"thumbnail_server"`
}

// chanServer is one server of a channel's list.
type chanServer struct {
	ID     uint32 `json:"id"`
	Source bool   `json:"is_source"`
	Parent uint32 `json:"parent"` // 0: the source node
}

// channelConfs returns every channel's settings.
func (d db) channelConfs(ctx context.Context) (map[int64]chanConf, error) {
	return channelConfsOf(ctx, d.pool, nil)
}

// channelConfsOf reads the settings of the channels ids (nil: of every one)
// through q, a pool or a transaction.
func channelConfsOf(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, ids []int64) (map[int64]chanConf, error) {
	out := map[int64]chanConf{}
	rows, err := q.Query(ctx, `SELECT stream_id, source_mode, distribution, COALESCE(timeshift_server, 0), COALESCE(thumbnail_server, 0)
		FROM engine_channels WHERE $1::bigint[] IS NULL OR stream_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var c chanConf
		var mode, dist string
		var ts, th int32
		if err := rows.Scan(&id, &mode, &dist, &ts, &th); err != nil {
			rows.Close()
			return nil, err
		}
		c.Mode, c.Dist, c.Timeshift, c.Thumbnail = seed.SourceMode(mode), seed.Distribution(dist), uint32(ts), uint32(th)
		out[id] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = q.Query(ctx, `SELECT stream_id, server_id, is_source, COALESCE(parent_id, 0) FROM engine_channel_servers
		WHERE $1::bigint[] IS NULL OR stream_id = ANY($1) ORDER BY stream_id, position, server_id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var srv, parent int32
		var src bool
		if err := rows.Scan(&id, &srv, &src, &parent); err != nil {
			return nil, err
		}
		c := out[id]
		c.Servers = append(c.Servers, chanServer{ID: uint32(srv), Source: src, Parent: uint32(parent)})
		out[id] = c
	}
	return out, rows.Err()
}

// setChannelConf replaces a channel's settings; an empty server list
// removes them (the channel runs on every server again). A custom channel
// with fixed times gets no server whose agent cannot play them (oldServers).
func (d db) setChannelConf(ctx context.Context, id int64, c chanConf) error {
	var timed bool
	if err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM playout_items WHERE stream_id = $1 AND at_time <> '')`, id).Scan(&timed); err != nil {
		return err
	}
	if timed {
		ids := make([]int, 0, len(c.Servers))
		for _, s := range c.Servers {
			ids = append(ids, int(s.ID))
		}
		names, err := store.OldPlayoutServers(ctx, d.pool, ids, timetable.Protocol)
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return oldServers(strings.Join(names, ", "))
		}
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := writeChannelConf(ctx, tx, id, c); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// writeChannelConf replaces a channel's settings within tx, unchecked.
func writeChannelConf(ctx context.Context, tx pgx.Tx, id int64, c chanConf) error {
	if _, err := tx.Exec(ctx, `DELETE FROM engine_channels WHERE stream_id = $1`, id); err != nil {
		return err
	}
	if len(c.Servers) > 0 {
		role := func(v uint32) any {
			if v == 0 {
				return nil
			}
			return int32(v)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO engine_channels (stream_id, source_mode, distribution, timeshift_server, thumbnail_server)
			VALUES ($1, $2, $3, $4, $5)`, id, string(c.Mode), string(c.Dist), role(c.Timeshift), role(c.Thumbnail)); err != nil {
			return err
		}
		for i, s := range c.Servers {
			if _, err := tx.Exec(ctx, `INSERT INTO engine_channel_servers (stream_id, server_id, position, is_source, parent_id)
				VALUES ($1, $2, $3, $4, $5)`, id, int32(s.ID), i, s.Source, role(s.Parent)); err != nil {
				return err
			}
		}
	}
	return nil
}

// errConfChanged: a channel's settings are not what the caller read any more.
var errConfChanged = errors.New("streamlink: channel settings changed meanwhile")

// moveChannelConfs replaces the settings of many channels in one step: all of
// them or none. was holds the settings next was worked out from: if one of
// the channels has others by now (somebody edited its servers in between),
// nothing is written (errConfChanged).
func (d db) moveChannelConfs(ctx context.Context, next, was map[int64]chanConf) error {
	ids := make([]int64, 0, len(next))
	for id := range next {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// the rows every writer of a channel's settings replaces first
	if _, err := tx.Exec(ctx, `SELECT 1 FROM engine_channels WHERE stream_id = ANY($1) ORDER BY stream_id FOR UPDATE`, ids); err != nil {
		return err
	}
	now, err := channelConfsOf(ctx, tx, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !reflect.DeepEqual(now[id], was[id]) {
			return errConfChanged
		}
	}
	for _, id := range ids {
		if err := writeChannelConf(ctx, tx, id, next[id]); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// timedChannels are those of the channels ids that are made of files with
// fixed times.
func (d db) timedChannels(ctx context.Context, ids []int64) (map[int64]bool, error) {
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT stream_id FROM playout_items WHERE stream_id = ANY($1) AND at_time <> ''`, ids)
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

// oldServers names servers whose agents cannot play fixed times.
type oldServers string

func (e oldServers) Error() string { return "agents too old for fixed times: " + string(e) }

// liveStream tells whether id is a live channel.
func (d db) liveStream(ctx context.Context, id int64) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM streams WHERE id = $1 AND stream_type = 'live')`, id).Scan(&ok)
	return ok, err
}
