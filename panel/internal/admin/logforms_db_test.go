package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/internal/engine/logring"
	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/supportbundle"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// What stands for a value in the product's own paths. No table knows these
// values: only the rules can take them out.
var (
	pathValue = regexp.MustCompile(`\{([a-z_]+)(?:\.\.\.)?\}`)
	routeLine = regexp.MustCompile(`(?:Handle|HandleFunc)\("(?:[A-Z]+ )?(/[^" ]*\{[^" ]*)"`)
	accessOf  = map[string]string{"username": "zqUzer", "user": "zqUzer", "login": "zqUzer", "password": "zqPazz", "pass": "zqPazz",
		"token": "zqTokn", "ref": "zqReff", "code": "zqCode", "sig": "zqSign"}
)

// productPaths reads every path with a login, token or reference in it from
// the source: a route that is added later is tested too.
func productPaths(t *testing.T) []string {
	t.Helper()
	var out []string
	seen := map[string]bool{}
	for _, root := range []string{"..", "../../../internal"} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(p, "tstest") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, m := range routeLine.FindAllStringSubmatch(string(b), -1) {
				access := false
				path := pathValue.ReplaceAllStringFunc(strings.TrimSuffix(m[1], "{$}"), func(w string) string {
					name := pathValue.FindStringSubmatch(w)[1]
					switch v := accessOf[name]; {
					case v != "":
						access = true
						return v
					case name == "file":
						return "12.ts"
					}
					return "7"
				})
				if access && !seen[path] {
					seen[path] = true
					out = append(out, path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// pathForms are the ways such a path gets into a log line.
func pathForms(path string) []string {
	full := "http://zqown.example:8080" + path
	js, _ := json.Marshal(map[string]string{"url": full, "password": "zqPazz"})
	js2, _ := json.Marshal(map[string]string{"body": string(js)})
	slashed := strings.ReplaceAll(string(js), "/", `\/`)
	return []string{
		"GET " + path + " 500", "GET " + path, "path=" + path + ", took 3 ms", `"` + path + `"`, "(" + path + ")",
		strings.TrimPrefix(path, "/") + ": not found",
		"open " + full + ": EOF", "open '" + full + "': EOF", "zqown.example:8080" + path, "203.0.113.5:80" + path, "HTTP:" + strings.TrimPrefix(full, "http:"),
		"open http://zqUzer:zqPazz@zqown.example" + path, "//zqUzer:zqPazz@zqown.example" + path,
		path + "?username=zqUzer&password=zqPazz&pin=zqPazz", full + "?token=zqTokn#zqTokn",
		string(js), string(js2), slashed, "answer " + strconv.Quote(slashed),
		"bad " + url.QueryEscape(full), "bad " + url.QueryEscape(url.QueryEscape(full)), "bad " + url.PathEscape(path),
		strings.Repeat("x ", logsafe.MaxLine/2-len(path)/2) + full, strings.Repeat("x ", 2*logsafe.MaxLine-len(path)/2) + path,
	}
}

// Every address of the product that carries access data, in every form it
// may take, through a log into the Logs page and the finished bundle.
func TestNoAccessDataInLogsAndBundle(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	h.cfg.SessionTTL = time.Hour
	if h.guard, err = adminauth.New(h.cfg, h.st, c, h.b, h.log, nil); err != nil {
		t.Fatal(err)
	}
	if h.secretBox, err = secure.NewBox(h.cfg.SecretKey); err != nil {
		t.Fatal(err)
	}
	paths := productPaths(t)
	if len(paths) < 20 {
		t.Fatalf("only %d paths found in the source: %v", len(paths), paths)
	}
	paths = append(paths, "/s/zqTokn/c/", "/s/zqTokn/portal.php", "/s/zqTokn/server/load.php", // read by hand, not by the mux
		"/timeshift/zqUzer/zqPazz/60/2026-01-01:10-00/12.ts", "/zqPazz/zqUzer/123456.m3u8", "/live/zqPazz", "?streamid=zqTokn&passphrase=zqPazz&latency=200000") // an encoder's address
	var lines []logring.Line
	note := func(log func(*slog.Logger)) {
		ring := logring.New(4)
		log(slog.New(logring.Handler(slog.NewTextHandler(io.Discard, nil), ring)))
		lines = append(lines, ring.Read(logring.Filter{})...)
	}
	for _, p := range paths {
		for _, f := range pathForms(p) {
			note(func(l *slog.Logger) { l.Info(f) })
			note(func(l *slog.Logger) { l.Warn("request failed", "detail", f) })
			note(func(l *slog.Logger) {
				l.Error("request failed", "err", fmt.Errorf("second try: %w", &url.Error{Op: "Get", URL: f, Err: errors.New("EOF")}))
			})
		}
	}
	rules := len(lines)
	secrets := []string{"zquzer", "zqpazz", "zqtokn", "zqreff", "zqcode", "zqsign"}

	// what the panel's tables know, in prose no rule can read
	known := map[string]string{"portal token": "Zqportal71Token", "line": "zqline name", "line pw": "zq&line;pw 9", "src user": "zqsrcuser5", "src pw": "zqsrcpw6", "src host": "zqfeed.example",
		"backup user": "zqbakuser5", "backup pw": "zqbakpw6", "film pw": "zqfilmpw7", "guide pw": "zqguidepw8", "encoder key": "zqenckey3", "encoder pw": "zqencpass4", "own host": "zqpanelhost.example", "admin path": "zq-door-77"}
	box := h.secretBox
	sfx := words.Digits(6)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.st.Pool().Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	undo := func() {
		for _, q := range []string{`DELETE FROM users WHERE username IN ('zqline name', 'users', 'port')`, `DELETE FROM streams WHERE stream_slug LIKE 'zqforms%'`, `DELETE FROM epg_sources WHERE name = 'zqforms'`,
			`DELETE FROM settings WHERE key IN ('panel_url', 'admin_path')`, `DELETE FROM stream_events WHERE detail LIKE 'zqforms%'`} {
			_, _ = h.st.Pool().Exec(ctx, q)
		}
	}
	undo()
	t.Cleanup(undo)
	exec(`INSERT INTO users (username, password, password_enc, kind, portal_token) VALUES ($1, 'x', $2, 'mag', $3)`, known["line"], box.Seal(known["line pw"]), known["portal token"])
	exec(`INSERT INTO users (username, password, password_enc) VALUES ('users', 'x', $1), ('port', 'x', $2)`, box.Seal("8080"), box.Seal("timeout"))
	exec(`INSERT INTO streams (name, stream_slug, source_url) VALUES ('Zq', 'zqforms', $1)`, "http://"+known["src host"]+":8080/live/"+known["src user"]+"/"+known["src pw"]+"/5.ts")
	exec(`INSERT INTO stream_sources (stream_id, source_url, sort_order) SELECT id, $1, 1 FROM streams WHERE stream_slug = 'zqforms'`,
		"http://"+known["src host"]+"/"+known["backup user"]+"/"+known["backup pw"]+"/6.ts")
	exec(`INSERT INTO engine_channel_ingest (stream_id, key_enc, passphrase_enc) SELECT id, $1, $2 FROM streams WHERE stream_slug = 'zqforms'`, box.Seal(known["encoder key"]), box.Seal(known["encoder pw"]))
	exec(`INSERT INTO epg_sources (name, url) VALUES ('zqforms', $1)`, "http://"+known["src host"]+"/xmltv.php?username=g&password="+known["guide pw"])
	exec(`INSERT INTO settings (key, value) VALUES ('panel_url', $1), ('admin_path', $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, "https://"+known["own host"], known["admin path"])
	delete(known, "film pw") // needs a title; the same step as the backup sources
	prose := []string{}
	for what, v := range known {
		prose = append(prose, "the "+what+" was "+v+" then", "("+strings.ToUpper(v)+")", "x="+url.PathEscape(v)+"!", "tried "+url.QueryEscape(v))
	}
	for _, p := range prose {
		lines = append(lines, logring.Line{At: time.Now(), Level: "info", Text: p})
	}
	lines = append(lines, logring.Line{At: time.Now(), Level: "info", Text: "table users on port 8080: timeout"},
		logring.Line{At: time.Now(), Level: "info", Text: "lookup " + known["src host"] + ": no such host, api.telegram.org answers, dial tcp zqother.example:443, file 12.ts context.Canceled"})
	exec(`INSERT INTO stream_events (kind, severity, detail, first_at, last_at, open) VALUES ('down', 'critical', $1, now(), now(), true)`,
		"zqforms "+known["backup user"]+" http:\\/\\/"+known["src host"]+"\\/"+known["backup user"]+"\\/"+known["backup pw"]+"\\/6.ts from ::ffff:198.51.100.23")

	check := func(where, text string, more ...string) {
		t.Helper()
		low, n := strings.ToLower(text), 0
		for _, s := range append(append([]string{}, secrets...), more...) {
			if i := strings.Index(low, strings.ToLower(s)); i >= 0 {
				if n++; n > 5 {
					return
				}
				t.Errorf("%s carries %s: …%q…", where, s, text[max(0, i-150):min(len(text), i+60)])
			}
		}
	}

	// the Logs page, as the owner, as a viewer and as staff for the servers alone
	mux := http.NewServeMux()
	h.registerServerLogs(mux)
	for as, role := range map[string]string{"owner": "owner", "viewer": "viewer", "servers": "staff"} {
		a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: "zf" + as + sfx, Email: "zf" + as + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		if role == "staff" {
			if err := h.st.SetAdminPermissions(ctx, a.ID, map[string]string{"servers": "read"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.KVSet(ctx, "as:"+secure.HashToken("zf"+as+sfx), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		for from := 0; from < rules; from += logring.MaxRead {
			h.logRing = logring.New(0)
			for _, l := range lines[from:min(rules, from+logring.MaxRead)] {
				h.logRing.Add(l.At, l.Level, l.Text)
			}
			r := httptest.NewRequest("GET", "/api/admin/server-logs?source=panel", nil)
			r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: "zf" + as + sfx})
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			var page struct{ Lines []struct{ Text string } }
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Lines) != min(rules-from, logring.MaxRead) {
				t.Fatalf("%s: %d %v, %d lines", as, w.Code, err, len(page.Lines))
			}
			var all strings.Builder
			for _, l := range page.Lines {
				all.WriteString(l.Text + "\n")
			}
			check("the Logs page for "+as, all.String())
		}
	}

	// the bundle, with the same lines as the panel's log and a server's
	src := h.bundleSource()
	entries := make([]supportbundle.LogLine, len(lines))
	for i, l := range lines {
		entries[i] = supportbundle.LogLine{At: l.At, Level: l.Level, Text: l.Text}
	}
	src.PanelLog = func() []supportbundle.LogLine { return entries }
	src.ServerLogs = func(context.Context) map[string][]supportbundle.LogLine {
		return map[string][]supportbundle.LogLine{"edge": entries[rules:]}
	}
	files, _, err := supportbundle.Build(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	more := []string{"zqown.example", "zqother.example", "198.51.100.23", "203.0.113.5"}
	for _, v := range known {
		more = append(more, v, url.PathEscape(v), url.QueryEscape(v))
	}
	text := map[string]string{}
	for _, f := range files {
		check("the bundle's "+f.Name, f.Text, more...)
		text[f.Name] = f.Text
	}
	// and it can still be read: a line called "users" and a password "8080" change no table and no port
	if !strings.Contains(text["database.json"], `"users"`) || !strings.Contains(text["logs/panel.log"], "table users on port 8080: timeout") {
		t.Error("common words were replaced")
	}
	for _, want := range []string{"lookup host-", "api.telegram.org answers", "dial tcp host-", ":443, file 12.ts context.Canceled"} {
		if !strings.Contains(text["logs/server-1.log"], want) {
			t.Errorf("the server's log lacks %q", want)
		}
	}
	if os.Getenv("IPTVOS_BUNDLE_SHOW") != "" {
		t.Log(text["logs/server-1.log"], text["events.json"], text["README.txt"])
	}
	t.Logf("%d paths, %d lines", len(paths), len(lines))
}
