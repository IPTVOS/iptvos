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
  address. No line's user name or password, no provider's login: where one
  stood, a placeholder stands ("line-3fa2b1c9"), the same for the same value.
  No network address: each is a placeholder ("ip-5c01d2aa"). A setting that
  holds a name, an address, a path or a text reads "[not included]".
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
	add := func(name string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var plain any
		if err := json.Unmarshal(b, &plain); err != nil {
			return err
		}
		out, err := json.MarshalIndent(san.Value(plain), "", "  ")
		if err != nil {
			return err
		}
		files = append(files, File{Name: name, Text: string(out) + "\n"})
		return nil
	}
	files = append(files, File{Name: "README.txt", Text: readme})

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
	if err := add("versions.json", versions); err != nil {
		return nil, nil, err
	}
	dbInfo, err := src.database(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := add("database.json", dbInfo); err != nil {
		return nil, nil, err
	}
	counts, err := src.counts(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := add("counts.json", counts); err != nil {
		return nil, nil, err
	}
	set, err := src.settings(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := add("settings.json", set); err != nil {
		return nil, nil, err
	}
	if servers == nil {
		servers = []any{}
	}
	if err := add("servers.json", servers); err != nil {
		return nil, nil, err
	}
	var evs any = []any{}
	if src.Events != nil {
		if evs, err = src.Events(ctx); err != nil {
			return nil, nil, err
		}
	}
	if err := add("events.json", evs); err != nil {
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
	steps := []struct {
		sql string
		f   func(v []string)
	}{
		{`SELECT username, COALESCE(password_enc, '') FROM users`, func(v []string) {
			san.Add("line", v[0])
			san.Add("line", open(v[1]))
		}},
		{`SELECT email, name FROM customers`, func(v []string) {
			san.Add("customer", v[0])
			san.Add("customer", v[1])
		}},
		{`SELECT username, email FROM admins`, func(v []string) {
			san.Add("account", v[0])
			san.Add("account", v[1])
		}},
		{`SELECT url_enc, COALESCE(proxy_enc, '') FROM providers`, func(v []string) {
			san.AddURL("provider", open(v[0]))
			san.AddURL("provider", open(v[1]))
		}},
		{`SELECT username, password_enc FROM provider_accounts`, func(v []string) {
			san.Add("provider", v[0])
			san.Add("provider", open(v[1]))
		}},
		{`SELECT DISTINCT source_url FROM streams WHERE source_url LIKE '%://%'`, func(v []string) { san.AddURL("provider", v[0]) }},
		{`SELECT mac FROM stb_devices`, func(v []string) {
			san.Add("box", strings.ToUpper(v[0]))
			san.Add("box", strings.ToLower(v[0]))
		}},
	}
	for _, st := range steps {
		if err := each(st.sql, st.f); err != nil {
			return err
		}
	}
	return nil
}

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
