package backup

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestRoundTrip: the panel's database (all migrations, some rows), its
// settings and files go into a backup and come back on a fresh database and
// an empty data folder – every table's content equal, the files equal, the
// settings as they were. Needs pg_dump and pg_restore of the server's major
// version (on the server the installer puts them next to the database).
func TestRoundTrip(t *testing.T) {
	src := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if src == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: src, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pgBin := os.Getenv("PG_BIN_DIR")
	if msg := toolsMatch(ctx, pool, pgBin); msg != "" {
		t.Skip(msg) // a warning in CI: its runner's client is older than the service's server
	}
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO settings (key, value) VALUES ('roundtrip', 'ä – "quoted" \n') ON CONFLICT (key) DO NOTHING`,
		`INSERT INTO settings (key, value) SELECT 'roundtrip_' || g, repeat('x', g) FROM generate_series(1, 300) g ON CONFLICT (key) DO NOTHING`,
		`INSERT INTO stream_events (kind, severity, stream_id, server_id, detail, hits, first_at, last_at, ended_at, open)
			SELECT 'down', 'critical', g, 1, 'timeout "' || g || '"', g, now() - interval '1 day', now(), CASE WHEN g % 2 = 0 THEN now() END, g % 2 = 1 FROM generate_series(1, 2000) g`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	// a fresh database next to the test's own
	dst := fmt.Sprintf("iptvos_restore_%d", os.Getpid())
	if _, err := pool.Exec(ctx, "DROP DATABASE IF EXISTS "+dst); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "CREATE DATABASE "+dst); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP DATABASE IF EXISTS "+dst+" WITH (FORCE)") })
	u, _ := url.Parse(src)
	u.Path = "/" + dst
	dstURL := u.String()

	data := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(data, "storefronts", "shop"), 0o750))
	must(t, os.WriteFile(filepath.Join(data, "storefronts", "shop", "logo.png"), []byte("\x89PNG fake"), 0o640))
	must(t, os.MkdirAll(filepath.Join(data, "xui-imports"), 0o750))
	must(t, os.WriteFile(filepath.Join(data, "xui-imports", "dump.sql"), []byte("passwords"), 0o600))
	must(t, os.MkdirAll(filepath.Join(data, "move"), 0o700)) // the move of Main this server prepared (#147)
	must(t, os.WriteFile(filepath.Join(data, "move", "source"), []byte("move id"), 0o600))

	var file bytes.Buffer
	settings := map[string]string{"SECRET_KEY": "k-0123456789abcdef", "ADMIN_PATH": "x1y2z", "NOT_A_SETTING": "no"}
	if err := Write(ctx, &file, []byte("a long passphrase"), Source{DatabaseURL: src, PgBinDir: pgBin, Settings: settings, DataDir: data, Version: "2.0.0-test"}); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(file.Bytes(), []byte("k-0123456789abcdef")) || bytes.Contains(file.Bytes(), []byte("roundtrip")) {
		t.Fatal("the backup file holds plain text")
	}

	if _, err := Restore(ctx, bytes.NewReader(file.Bytes()), []byte("not the passphrase"), RestoreOptions{DatabaseURL: dstURL, PgBinDir: pgBin}); err == nil {
		t.Fatal("a wrong passphrase restored")
	}
	out := t.TempDir()
	envOut := filepath.Join(out, "settings.env")
	man, err := Restore(ctx, bytes.NewReader(file.Bytes()), []byte("a long passphrase"), RestoreOptions{DatabaseURL: dstURL, PgBinDir: pgBin, SettingsOut: envOut, DataDir: filepath.Join(out, "data")})
	if err != nil {
		t.Fatal(err)
	}
	if man.Version != "2.0.0-test" {
		t.Errorf("manifest version %q", man.Version)
	}
	env, _ := os.ReadFile(envOut)
	if string(env) != "SECRET_KEY=k-0123456789abcdef\nADMIN_PATH=x1y2z\n" {
		t.Errorf("settings: %q", env)
	}
	if b, err := os.ReadFile(filepath.Join(out, "data", "storefronts", "shop", "logo.png")); err != nil || string(b) != "\x89PNG fake" {
		t.Errorf("data file: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(out, "data", "xui-imports")); !os.IsNotExist(err) {
		t.Errorf("xui-imports were backed up")
	}
	if _, err := os.Stat(filepath.Join(out, "data", "move")); !os.IsNotExist(err) {
		t.Errorf("the move marker was backed up: the restored server would take the move's claim")
	}

	pool2, err := pgxpool.New(ctx, dstURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool2.Close()
	a, b := tableDigests(ctx, t, pool), tableDigests(ctx, t, pool2)
	if len(a) < 50 {
		t.Fatalf("only %d tables in the source", len(a))
	}
	// the events come back, the open ones open, and the next one gets a number of its own
	var events, open int
	must(t, pool2.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE open) FROM stream_events`).Scan(&events, &open))
	if events < 2000 || open < 1000 {
		t.Errorf("events after the restore: %d, %d open", events, open)
	}
	if _, err := pool2.Exec(ctx, `INSERT INTO stream_events (kind, severity, first_at, last_at) VALUES ('down', 'critical', now(), now())`); err != nil {
		t.Errorf("a new event after the restore: %v", err)
	}
	for tbl, d := range a {
		if b[tbl] != d {
			t.Errorf("table %s differs after the restore", tbl)
		}
	}
	if len(b) != len(a) {
		t.Errorf("%d tables restored, %d in the source", len(b), len(a))
	}
}

// tableDigests: every table's content as one hash.
func tableDigests(ctx context.Context, t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		must(t, rows.Scan(&n))
		names = append(names, n)
	}
	rows.Close()
	out := map[string]string{}
	for _, n := range names {
		var d string
		q := fmt.Sprintf(`SELECT count(*) || ':' || coalesce(md5(string_agg(t::text, '|' ORDER BY t::text)), '') FROM %q t`, n)
		must(t, pool.QueryRow(ctx, q).Scan(&d))
		out[n] = d
	}
	return out
}

// toolsMatch: "" when pg_dump is there and not older than the server.
func toolsMatch(ctx context.Context, pool *pgxpool.Pool, dir string) string {
	out, err := exec.Command(pgTool(dir, "pg_dump"), "--version").Output()
	if err != nil {
		return "pg_dump is not installed"
	}
	m := regexp.MustCompile(`\s(\d+)`).FindSubmatch(out)
	var server int
	if err := pool.QueryRow(ctx, `SELECT current_setting('server_version_num')::int / 10000`).Scan(&server); err != nil {
		return "server version: " + err.Error()
	}
	if m == nil {
		return "pg_dump version unknown: " + strings.TrimSpace(string(out))
	}
	if c, _ := strconv.Atoi(string(m[1])); c < server {
		return fmt.Sprintf("pg_dump %d is older than the server (%d)", c, server)
	}
	return ""
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
