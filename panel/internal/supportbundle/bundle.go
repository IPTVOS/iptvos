// Package supportbundle makes the file an operator hands to support: the
// versions, the settings without anything secret, the servers' states, the
// last events and log lines, the database's migration level and how much of
// everything there is. The panel sends it nowhere: the operator downloads it
// and decides who gets it. Secrets, the customers' names and e-mail
// addresses, the lines' and providers' access data and every network
// address are removed or replaced by placeholders (Sanitizer) before
// anything is put into the file.
package supportbundle

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/settings"
)

// File is one file of the bundle.
type File struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// LogLine is a log line to put in.
type LogLine struct {
	At    time.Time
	Level string
	Text  string
}

// Opener opens what the panel keeps sealed (secure.Box).
type Opener interface {
	Open(sealed string) (string, error)
}

// Source is everything a bundle is made of.
type Source struct {
	Pool    *pgxpool.Pool
	Box     Opener // to know the sealed access data it must not let through; nil: only what is stored plain
	Key     []byte // for the placeholders
	Version string
	Now     time.Time
	// Servers: the stream servers' states as JSON-ready values, without
	// addresses (nil: none). Events: the last events. PanelLog and
	// ServerLogs: the last log lines (by server name).
	Servers    func(ctx context.Context) (any, error)
	Events     func(ctx context.Context) (any, error)
	PanelLog   func() []LogLine
	ServerLogs func(ctx context.Context) map[string][]LogLine
}

// NotIncluded stands for a setting's value that stays in the panel.
const NotIncluded = "[not included]"

const readme = `IPTV OS support bundle

This file was made by the panel on request of its owner. The panel sent it
nowhere: whoever holds it got it from the owner.

What is in it
  versions.json   the panel's version, the database's, each stream server's agent
  database.json   the migration level and the size of the largest tables
  counts.json     how many lines, channels, titles, providers and so on exist
  settings.json   the panel's switches and numbers
  servers.json    each stream server's state and load
  events.json     the last events of the channels and servers
  logs/           the last log lines of the panel and of each stream server

What is not in it
  No password, token, key or certificate. No customer's name or e-mail
  address. No line's user name or password, no login of a provider or source,
  no address of a box: where one stood, a placeholder stands
  ("line-3fa2b1c9"), the same for the same value, or "[removed]".
  No network address and no host name, neither this panel's nor a source's:
  each is a placeholder ("ip-5c01d2aa", "host-77b0c3e1"). Only the names of
  public services stay:
  %s.
  A setting that holds a name, an address, a path or a text reads
  "[not included]".

What you should know
  The names given to channels, providers and stream servers are in it. So are
  error texts as they were logged, without what is listed above. The panel
  cannot know a name or an address somebody typed into a free text: look
  through the files before you hand them on.
`

// Build makes the bundle's files.
func Build(ctx context.Context, src Source) ([]File, *Sanitizer, error) {
	if src.Now.IsZero() {
		src.Now = time.Now()
	}
	san := NewSanitizer(src.Key)
	if err := src.learn(ctx, san); err != nil {
		return nil, nil, err
	}
	var files []File
	// clean: own texts of the panel (names of tables, numbers) are not searched for
	// what it knows: a line may be called "users"
	add := func(name string, v any, clean func(any) any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var plain any
		if err := json.Unmarshal(b, &plain); err != nil {
			return err
		}
		out, err := json.MarshalIndent(clean(plain), "", "  ")
		if err != nil {
			return err
		}
		files = append(files, File{Name: name, Text: string(out) + "\n"})
		return nil
	}
	files = append(files, File{Name: "README.txt", Text: fmt.Sprintf(readme, strings.Join(PublicHosts, ", "))})

	versions, err := src.versions(ctx)
	if err != nil {
		return nil, nil, err
	}
	var servers any
	if src.Servers != nil {
		if servers, err = src.Servers(ctx); err != nil {
			return nil, nil, err
		}
	}
	if err := add("versions.json", versions, san.Value); err != nil {
		return nil, nil, err
	}
	dbInfo, err := src.database(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := add("database.json", dbInfo, san.PlainValue); err != nil {
		return nil, nil, err
	}
	counts, err := src.counts(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := add("counts.json", counts, san.PlainValue); err != nil {
		return nil, nil, err
	}
	set, err := src.settings(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := add("settings.json", set, san.PlainValue); err != nil {
		return nil, nil, err
	}
	if servers == nil {
		servers = []any{}
	}
	if err := add("servers.json", servers, san.Value); err != nil {
		return nil, nil, err
	}
	var evs any = []any{}
	if src.Events != nil {
		if evs, err = src.Events(ctx); err != nil {
			return nil, nil, err
		}
	}
	if err := add("events.json", evs, san.Value); err != nil {
		return nil, nil, err
	}
	logFile := func(name string, lines []LogLine) {
		var sb strings.Builder
		for _, l := range lines {
			fmt.Fprintf(&sb, "%s %-5s %s\n", l.At.UTC().Format("2006-01-02T15:04:05Z"), l.Level, strings.ReplaceAll(san.Text(l.Text), "\n", " "))
		}
		files = append(files, File{Name: name, Text: sb.String()})
	}
	if src.PanelLog != nil {
		logFile("logs/panel.log", src.PanelLog())
	}
	if src.ServerLogs != nil {
		logs := src.ServerLogs(ctx)
		names := make([]string, 0, len(logs))
		for n := range logs {
			names = append(names, n)
		}
		sort.Strings(names)
		for i, n := range names {
			// a server's name may be anything: the file is numbered, the name stands inside
			lines := append([]LogLine{{At: src.Now, Level: "info", Text: "log of stream server " + n}}, logs[n]...)
			logFile(fmt.Sprintf("logs/server-%d.log", i+1), lines)
		}
	}
	return files, san, nil
}

// Zip packs the files.
func Zip(files []File, at time.Time) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: at})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(f.Text)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// learn reads the access data the panel knows, so that none of it passes
// even where no rule would spot it (a user name in a log line).
func (src Source) learn(ctx context.Context, san *Sanitizer) error {
	open := func(sealed string) string {
		if src.Box == nil || sealed == "" {
			return ""
		}
		plain, err := src.Box.Open(sealed)
		if err != nil {
			return ""
		}
		return plain
	}
	each := func(sql string, f func(vals []string)) error {
		rows, err := src.Pool.Query(ctx, sql)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			raw, err := rows.Values()
			if err != nil {
				return err
			}
			vals := make([]string, len(raw))
			for i, v := range raw {
				if s, ok := v.(string); ok {
					vals[i] = s
				}
			}
			f(vals)
		}
		return rows.Err()
	}
	line := func(v string) { san.Add("line", v) }
	source := func(v string) { san.AddURL("provider", v) }
	customer := func(v string) { san.Add("customer", v) }
	// what a path to a file of a source ends with says nothing: a library has a few logins and many titles
	lastOff := func(col string) string { return `regexp_replace(` + col + `, '/[^/?]*(\?.*)?$', '/1.ts\1')` }
	steps := []struct {
		sql string
		f   []func(string) // one per column
	}{
		{`SELECT username, COALESCE(password_enc, ''), COALESCE(portal_token, '') FROM users`, []func(string){line, func(v string) { line(open(v)) }, line}},
		{`SELECT email, name, COALESCE(news_token, '') FROM customers`, []func(string){customer, customer, customer}},
		{`SELECT DISTINCT email, COALESCE(mac, '') FROM orders`, []func(string){customer, func(v string) { san.Add("box", v) }}},
		{`SELECT ref FROM orders`, []func(string){func(v string) { san.Add("order", v) }}},
		{`SELECT DISTINCT COALESCE(requester_email, ''), COALESCE(requester_name, '') FROM tickets`, []func(string){customer, customer}},
		{`SELECT COALESCE(reply_token, '') FROM tickets`, []func(string){customer}},
		{`SELECT username, email, company, COALESCE(dns, '') FROM admins`, []func(string){func(v string) { san.Add("account", v) }, func(v string) { san.Add("account", v) }, func(v string) { san.Add("account", v) }, san.AddHost}},
		{`SELECT url_enc, COALESCE(proxy_enc, ''), host FROM providers`, []func(string){func(v string) { source(open(v)) }, func(v string) { source(open(v)) }, san.AddHost}},
		{`SELECT username, password_enc FROM provider_accounts`, []func(string){func(v string) { san.Add("provider", v) }, func(v string) { san.Add("provider", open(v)) }}},
		{`SELECT DISTINCT ` + lastOff("source_url") + ` FROM streams WHERE source_url LIKE '%://%'`, []func(string){source}},
		{`SELECT DISTINCT ` + lastOff("source_url") + ` FROM stream_sources WHERE source_url LIKE '%://%'`, []func(string){source}},
		{`SELECT DISTINCT ` + lastOff("source_url") + ` FROM vod_files WHERE source_url LIKE '%://%'`, []func(string){source}},
		{`SELECT DISTINCT playlist_url FROM vod_files WHERE playlist_url LIKE '%://%'`, []func(string){source}},
		{`SELECT url FROM epg_sources`, []func(string){source}},
		{`SELECT url, stream_key_enc FROM engine_channel_pushes`, []func(string){func(v string) { san.AddURL("push", v) }, func(v string) { san.Add("push", open(v)) }}},
		{`SELECT key_enc, passphrase_enc FROM engine_channel_ingest`, []func(string){func(v string) { san.Add("encoder", open(v)) }, func(v string) { san.Add("encoder", open(v)) }}},
		{`SELECT device_id, mac, serial FROM stb_devices`, []func(string){func(v string) { san.Add("box", v) }, func(v string) { san.Add("box", v) }, func(v string) { san.Add("box", v) }}},
		// the panel's own servers and addresses
		{`SELECT play_url, ssh_host, relay_addr FROM engine_servers`, []func(string){san.AddHost, san.AddHost, san.AddHost}},
		{`SELECT url FROM engine_play_addresses`, []func(string){san.AddHost}},
		{`SELECT api_url, public_url, stream_url, ssh_host FROM nodes`, []func(string){san.AddHost, san.AddHost, san.AddHost, san.AddHost}},
		{`SELECT host FROM domains`, []func(string){san.AddHost}},
		{`SELECT ssh_host, public_ip FROM ha_peers`, []func(string){san.AddHost, san.AddHost}},
		{`SELECT ssh_host, endpoint, agent_url FROM vpn_servers`, []func(string){san.AddHost, san.AddHost, san.AddHost}},
		{`SELECT url, secret_enc FROM webhooks`, []func(string){func(v string) { san.AddURL("webhook", v) }, func(v string) { san.Add("webhook", open(v)) }}},
		{`SELECT config_enc FROM notify_channels`, []func(string){func(v string) {
			var conf map[string]any
			_ = json.Unmarshal([]byte(open(v)), &conf)
			for _, x := range conf {
				if t, ok := x.(string); ok {
					san.AddURL("notify", t)
					san.Add("notify", t)
				}
			}
		}}},
	}
	for _, st := range steps {
		if err := each(st.sql, func(v []string) {
			for i, f := range st.f {
				f(v[i])
			}
		}); err != nil {
			return fmt.Errorf("%s: %w", st.sql, err)
		}
	}
	// the settings that name the panel, its paths and addresses, or hold a secret
	return each(`SELECT key, value FROM settings WHERE length(value) BETWEEN 3 AND 300`, func(v []string) {
		if settings.Shareable(v[0], v[1]) || strings.ContainsAny(v[1], "{[") {
			return
		}
		san.AddURL("setting", v[1])
		if settingRe.MatchString(v[0]) {
			san.Add("setting", v[1])
		} else if strings.HasSuffix(v[0], "_host") {
			san.AddHost(v[1])
		}
	})
}

var settingRe = regexp.MustCompile(`(?:^|_)(?:name|path|secret|token|key|password|pass|user|username|email|from|to|enc)$`)

func (src Source) versions(ctx context.Context) (map[string]any, error) {
	var pg string
	if err := src.Pool.QueryRow(ctx, `SHOW server_version`).Scan(&pg); err != nil {
		return nil, err
	}
	out := map[string]any{"made_at": src.Now.UTC().Format(time.RFC3339), "panel": src.Version, "go": runtime.Version(),
		"os": runtime.GOOS, "arch": runtime.GOARCH, "cpus": runtime.NumCPU(), "database": pg}
	rows, err := src.Pool.Query(ctx, `SELECT name, role, status, agent_version, protocol FROM engine_servers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agents := []map[string]any{}
	for rows.Next() {
		var name, role, status, version string
		var proto int
		if err := rows.Scan(&name, &role, &status, &version, &proto); err != nil {
			return nil, err
		}
		agents = append(agents, map[string]any{"server": name, "role": role, "status": status, "agent": version, "protocol": proto})
	}
	out["stream_servers"] = agents
	return out, rows.Err()
}

func (src Source) database(ctx context.Context) (map[string]any, error) {
	var level string
	var applied int
	var size int64
	if err := src.Pool.QueryRow(ctx, `SELECT COALESCE(max(version), ''), count(*), pg_database_size(current_database()) FROM schema_migrations`).Scan(&level, &applied, &size); err != nil {
		return nil, err
	}
	rows, err := src.Pool.Query(ctx, `SELECT c.relname, GREATEST(c.reltuples, 0)::bigint, pg_total_relation_size(c.oid)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind = 'r' ORDER BY 3 DESC LIMIT 30`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := []map[string]any{}
	for rows.Next() {
		var name string
		var n, bytes int64
		if err := rows.Scan(&name, &n, &bytes); err != nil {
			return nil, err
		}
		tables = append(tables, map[string]any{"table": name, "rows_estimate": n, "bytes": bytes})
	}
	return map[string]any{"migration_level": level, "migrations_applied": applied, "bytes": size, "largest_tables": tables}, rows.Err()
}

// countSQL: how much of everything there is. Numbers only.
var countSQL = []struct{ name, sql string }{
	{"lines", `SELECT count(*) FROM users`},
	{"lines_active", `SELECT count(*) FROM users WHERE status = 'active' AND (exp_date IS NULL OR exp_date > now())`},
	{"customers", `SELECT count(*) FROM customers`},
	{"accounts", `SELECT count(*) FROM admins`},
	{"channels", `SELECT count(*) FROM streams WHERE stream_type = 'live'`},
	{"channels_enabled", `SELECT count(*) FROM streams WHERE stream_type = 'live' AND enabled`},
	{"vod_streams", `SELECT count(*) FROM streams WHERE stream_type = 'vod'`},
	{"providers", `SELECT count(*) FROM providers`},
	{"categories", `SELECT count(*) FROM categories`},
	{"bouquets", `SELECT count(*) FROM bouquets`},
	{"stream_servers", `SELECT count(*) FROM engine_servers`},
	{"events", `SELECT count(*) FROM stream_events`},
	{"events_open", `SELECT count(*) FROM stream_events WHERE open`},
}

func (src Source) counts(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	for _, c := range countSQL {
		var n int64
		if err := src.Pool.QueryRow(ctx, c.sql).Scan(&n); err != nil {
			return nil, fmt.Errorf("count %s: %w", c.name, err)
		}
		out[c.name] = n
	}
	return out, nil
}

func (src Source) settings(ctx context.Context) (map[string]string, error) {
	rows, err := src.Pool.Query(ctx, `SELECT key, value FROM settings ORDER BY key`)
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
		if !settings.Shareable(k, v) {
			v = NotIncluded
		}
		out[k] = v
	}
	return out, rows.Err()
}
