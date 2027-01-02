package supportbundle

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// Known secrets, one per source the bundle reads. None of them may stand
// anywhere in the finished file.
var planted = map[string]string{
	"line user":            "zq-line-user-7731",
	"line password":        "zqLinePass8842",
	"customer e-mail":      "zq.customer@mail.example",
	"customer name":        "Zq Customer Fullname",
	"account name":         "zqstaffaccount",
	"account e-mail":       "zq.staff@mail.example",
	"provider url user":    "zqfeeduser551",
	"provider url pass":    "zqfeedpass662",
	"provider account":     "zqpooluser773",
	"provider account pw":  "zqpoolpass884",
	"provider proxy pass":  "zqproxypass995",
	"source path password": "zqsrcpass116",
	"source path user":     "zqsrcuser227",
	"box":                  "00:1A:79:5E:3C:2B",
	"setting secret":       "zq-setting-secret-338",
	"setting name":         "Zq Panel Name",
	"setting address":      "zq-panel.example.net",
	"unknown setting":      "zq-unknown-setting-value-449",
	"server address":       "203.0.113.77",
	"viewer address":       "198.51.100.23",
	"viewer address v6":    "2001:db8:51::77",
	"token in a log":       "zqtoken5510aabbccddeeff00112233445566",
	"event detail login":   "zqeventpass661",
	"server key":           "zqserverkey772",
	"deleted line's name":  "zqgoneline883", // in no table any more, only in a log line that marked it
}

func TestBundleCarriesNoSecret(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	p := planted
	clean := []string{
		`DELETE FROM stb_devices WHERE mac = '` + p["box"] + `'`,
		`DELETE FROM users WHERE username = '` + p["line user"] + `'`,
		`DELETE FROM customers WHERE email = '` + p["customer e-mail"] + `'`,
		`DELETE FROM admins WHERE username = '` + p["account name"] + `'`,
		`DELETE FROM provider_accounts WHERE username = '` + p["provider account"] + `'`,
		`DELETE FROM providers WHERE name = 'zq-bundle-feed'`,
		`DELETE FROM streams WHERE stream_slug = 'zq-bundle'`,
		`DELETE FROM engine_servers WHERE name = 'zq-bundle-edge'`,
		`DELETE FROM settings WHERE key IN ('server_name', 'panel_url', 'zq_unknown', 'zq_secret_token', 'retain_events_days', 'zq_switch')`,
		`TRUNCATE stream_events RESTART IDENTITY`,
	}
	run := func(list []string) {
		t.Helper()
		for _, q := range list {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	run(clean)
	t.Cleanup(func() { run(clean) })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO users (username, password, password_enc) VALUES ($1, 'x', $2)`, p["line user"], box.Seal(p["line password"]))
	exec(`INSERT INTO stb_devices (user_id, mac) SELECT id, $2 FROM users WHERE username = $1`, p["line user"], p["box"])
	exec(`INSERT INTO customers (email, name, password_hash) VALUES ($1, $2, 'x')`, p["customer e-mail"], p["customer name"])
	exec(`INSERT INTO admins (username, email, password) VALUES ($1, $2, 'x')`, p["account name"], p["account e-mail"])
	exec(`INSERT INTO providers (name, url_enc, proxy_enc) VALUES ('zq-bundle-feed', $1, $2)`,
		box.Seal("http://feed.example:8080/get.php?username="+p["provider url user"]+"&password="+p["provider url pass"]+"&type=m3u_plus"),
		box.Seal("http://proxyuser:"+p["provider proxy pass"]+"@proxy.example:3128"))
	exec(`INSERT INTO provider_accounts (provider_id, username, password_enc) SELECT id, $1, $2 FROM providers WHERE name = 'zq-bundle-feed'`,
		p["provider account"], box.Seal(p["provider account pw"]))
	exec(`INSERT INTO streams (name, stream_slug, source_url) VALUES ('Zq Channel', 'zq-bundle', $1)`,
		"http://feed.example:8080/live/"+p["source path user"]+"/"+p["source path password"]+"/55.ts")
	exec(`INSERT INTO engine_servers (name, play_url, hmac_key_enc, status) VALUES ('zq-bundle-edge', $1, $2, 'active')`, "https://"+p["server address"]+":8443", p["server key"])
	for k, v := range map[string]string{"server_name": p["setting name"], "panel_url": "https://" + p["setting address"], "zq_unknown": p["unknown setting"],
		"zq_secret_token": p["setting secret"], "retain_events_days": "21", "zq_switch": "on"} {
		exec(`INSERT INTO settings (key, value) VALUES ($1, $2)`, k, v)
	}
	// an event whose detail slipped past the recorder's own scrubbing
	exec(`INSERT INTO stream_events (kind, severity, detail, first_at, last_at, open) VALUES ('down', 'critical', $1, now(), now(), true)`,
		"open http://u:"+p["event detail login"]+"@feed.example/x failed for "+p["line user"]+" from "+p["viewer address"])

	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	logLines := []LogLine{
		{At: now, Level: "info", Text: "line " + p["line user"] + " signed in from " + p["viewer address"] + " and " + p["viewer address v6"]},
		{At: now, Level: "warn", Text: "password " + p["line password"] + " of " + p["customer name"] + " <" + p["customer e-mail"] + "> rejected"},
		{At: now, Level: "error", Text: "source http://feed.example:8080/live/" + p["source path user"] + "/" + p["source path password"] + "/55.ts: 403, token=" + p["token in a log"]},
		{At: now, Level: "error", Text: "account " + p["account name"] + " (" + p["account e-mail"] + ") with " + p["provider account"] + ":" + p["provider account pw"] + " via " + p["provider proxy pass"]},
		{At: now, Level: "info", Text: logsafe.MarkNames("Line "+p["deleted line's name"]+" refused: expired", p["deleted line's name"])},
		{At: now, Level: "info", Text: "box " + p["box"] + " / " + strings.ToLower(p["box"]) + " user=" + p["provider url user"] + " pw " + p["provider url pass"] + " key " + p["token in a log"]},
	}
	src := Source{Pool: pool, Box: box, Key: []byte("k"), Version: "2.1.0-test", Now: now,
		Servers: func(context.Context) (any, error) {
			return []map[string]any{{"name": "zq-bundle-edge", "state": "online", "note": "reached at " + p["server address"] + ", last viewer " + p["viewer address"]}}, nil
		},
		Events: func(ctx context.Context) (any, error) {
			rows, err := pool.Query(ctx, `SELECT detail FROM stream_events`)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []map[string]any
			for rows.Next() {
				var d string
				if err := rows.Scan(&d); err != nil {
					return nil, err
				}
				out = append(out, map[string]any{"kind": "down", "detail": d})
			}
			return out, rows.Err()
		},
		PanelLog:   func() []LogLine { return logLines },
		ServerLogs: func(context.Context) map[string][]LogLine { return map[string][]LogLine{"zq-bundle-edge": logLines} },
	}
	files, san, err := Build(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if san.Known < 12 {
		t.Fatalf("the sanitizer knows %d values only", san.Known)
	}
	data, err := Zip(files, now)
	if err != nil {
		t.Fatal(err)
	}

	// the finished file, unpacked as whoever receives it would
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	names := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		names[f.Name] = string(b)
		all.WriteString(f.Name + "\n" + string(b) + "\n")
	}
	for _, want := range []string{"README.txt", "versions.json", "database.json", "counts.json", "settings.json", "servers.json", "events.json", "logs/panel.log", "logs/server-1.log"} {
		if _, ok := names[want]; !ok {
			t.Errorf("the bundle has no %s", want)
		}
	}
	text := all.String()
	if os.Getenv("IPTVOS_BUNDLE_SHOW") != "" {
		t.Log(text)
	}
	lower := strings.ToLower(text)
	for what, secret := range planted {
		if strings.Contains(lower, strings.ToLower(secret)) {
			i := strings.Index(lower, strings.ToLower(secret))
			t.Errorf("the bundle carries the %s: …%s…", what, text[max(0, i-60):min(len(text), i+len(secret)+20)])
		}
	}
	if strings.Contains(text, logsafe.Mark) || !strings.Contains(text, "Line name-") {
		t.Error("a marked name was not replaced by a placeholder")
	}
	if bytes.Contains(data, []byte(planted["line user"])) {
		t.Error("the zip itself carries a secret uncompressed")
	}
	// what it is for is there
	for _, want := range []string{`"panel": "2.1.0-test"`, `"migration_level"`, `"retain_events_days": "21"`, `"zq_switch": "on"`, `"server_name": "[not included]"`,
		`"zq_unknown": "[not included]"`, `"lines"`, "zq-bundle-edge", "signed in from ip-"} {
		if !strings.Contains(text, want) {
			t.Errorf("the bundle lacks %s", want)
		}
	}
	// placeholders are stable: the same line reads the same in the log and in the event
	ph := san.placeholder("line", planted["line user"])
	if strings.Count(text, ph) < 3 {
		t.Errorf("the line's placeholder %s stands %d times", ph, strings.Count(text, ph))
	}
	files2, _, err := Build(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		if files[i].Name == "logs/panel.log" && files[i].Text != files2[i].Text {
			t.Error("two bundles of the same panel use different placeholders")
		}
	}
}
