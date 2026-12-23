package ctl

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// opsPanel is the panel's API as the remaining #186 commands use it.
type opsPanel struct {
	mu     sync.Mutex
	calls  []string
	bodies map[string]map[string]any
	engine bool // the stream engine is on
}

func (p *opsPanel) handler() http.Handler {
	mux := http.NewServeMux()
	j := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	stopped := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	mux.HandleFunc("GET /api/admin/streams", func(w http.ResponseWriter, r *http.Request) {
		j(w, []map[string]any{
			{"id": 1, "name": "News One", "stream_slug": "news-one", "stream_type": "live", "enabled": true},
			{"id": 2, "name": "Sport Two", "stream_slug": "sport-two", "stream_type": "live", "enabled": true},
			{"id": 3, "name": "Kids", "stream_slug": "kids", "stream_type": "live", "enabled": true, "stopped_at": stopped},
			{"id": 4, "name": "Old", "stream_slug": "old", "stream_type": "live", "enabled": false},
			{"id": 5, "name": "A film", "stream_slug": "a-film", "stream_type": "movie", "enabled": true},
		})
	})
	mux.HandleFunc("GET /api/admin/engine/states", func(w http.ResponseWriter, r *http.Request) {
		if !p.engine {
			http.NotFound(w, r)
			return
		}
		j(w, map[string]any{"channels": map[string]any{
			"1": map[string]any{"id": 1, "state": "running", "viewers": 7},
			"2": map[string]any{"id": 2, "state": "down", "reason": "source_failed", "viewers": 0},
		}})
	})
	mux.HandleFunc("GET /api/admin/engine/channels/no-server", func(w http.ResponseWriter, r *http.Request) {
		if !p.engine {
			http.NotFound(w, r)
			return
		}
		j(w, map[string]any{"ids": []int{2}})
	})
	mux.HandleFunc("POST /api/admin/streams/{id}/control", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		p.mu.Lock()
		p.bodies["control/"+r.PathValue("id")] = in
		p.mu.Unlock()
		w.WriteHeader(202)
		switch in["action"] {
		case "stop":
			j(w, map[string]any{"action": "stop", "disconnected": 3})
		case "restart":
			j(w, map[string]any{"action": "restart", "restarted": true, "kicked": []map[string]any{{"server": 1, "name": "Main"}}})
		default:
			if r.PathValue("id") == "2" {
				j(w, map[string]any{"action": "start", "start": map[string]any{"ok": false, "reason": "warmup_timeout", "detail": "no data", "server_name": "lb-one"}})
				return
			}
			j(w, map[string]any{"action": "start", "start": map[string]any{"ok": true, "server_name": "Main"}})
		}
	})
	mux.HandleFunc("GET /api/admin/connections", func(w http.ResponseWriter, r *http.Request) {
		j(w, []map[string]any{
			{"id": "s1:a", "username": "alice", "stream": "news-one", "stream_name": "News One", "ip": "198.51.100.7", "created": "2026-12-19T11:50:00Z", "bytes": 3 << 20, "server": "Main", "kind": "live"},
			{"id": "s4:b", "username": "alice", "stream": "sport-two", "ip": "198.51.100.8", "created": "2026-12-19T11:00:00Z", "server": "lb-one", "kind": "live"},
			{"id": "s4:c", "username": "bob", "stream": "news-one", "ip": "198.51.100.7", "created": "2026-12-19T10:00:00Z", "server": "lb-one", "kind": "live"},
			{"id": "s4:d", "username": "Bob", "stream": "news-one", "ip": "203.0.113.9", "created": "2026-12-19T10:00:00Z", "server": "lb-one", "kind": "live"},
		})
	})
	mux.HandleFunc("POST /api/admin/connections/{id}/kick", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "s4:c" {
			http.Error(w, `{"error":{"code":"error.not_found","message":"Not found."}}`, 404)
			return
		}
		w.WriteHeader(204)
	})
	exp := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	mux.HandleFunc("GET /api/admin/lines", func(w http.ResponseWriter, r *http.Request) {
		j(w, []map[string]any{
			{"id": 11, "username": "alice", "status": "active", "exp_date": exp, "max_connections": 2, "active_connections": 2, "package_id": 3, "created_at": "2026-11-01T00:00:00Z", "kind": "line"},
			{"id": 12, "username": "Bob", "status": "banned", "max_connections": 1, "created_at": "2026-11-02T00:00:00Z", "kind": "mag"},
		})
	})
	mux.HandleFunc("PATCH /api/admin/lines/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		p.mu.Lock()
		p.bodies["line/"+r.PathValue("id")] = in
		p.mu.Unlock()
		j(w, map[string]any{"id": 11})
	})
	mux.HandleFunc("POST /api/admin/lines/{id}/extend", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		p.mu.Lock()
		p.bodies["extend/"+r.PathValue("id")] = in
		p.mu.Unlock()
		j(w, map[string]any{"id": 11, "username": "alice", "exp_date": "2027-02-09T12:00:00Z"})
	})
	mux.HandleFunc("PATCH /api/admin/settings", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		p.mu.Lock()
		p.bodies["settings"] = in
		p.mu.Unlock()
		j(w, map[string]any{})
	})
	mux.HandleFunc("GET /api/admin/settings", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		path, _ := p.bodies["settings"]["admin_path"].(string)
		p.mu.Unlock()
		j(w, map[string]any{"values": map[string]any{"admin_path": path}, "info": map[string]any{"public_url": "https://tv.example.com"}})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "{}", 401)
			return
		}
		p.mu.Lock()
		p.calls = append(p.calls, r.Method+" "+r.URL.Path)
		p.mu.Unlock()
		mux.ServeHTTP(w, r)
	})
}

func opsRig(t *testing.T) (*Ctl, *opsPanel, *bytes.Buffer) {
	p := &opsPanel{bodies: map[string]map[string]any{}, engine: true}
	srv := httptest.NewServer(p.handler())
	t.Cleanup(srv.Close)
	out := &bytes.Buffer{}
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	return &Ctl{Base: srv.URL, Token: "test-token", Out: out, Client: srv.Client(), Now: func() time.Time { return now }, Loc: time.UTC}, p, out
}

func TestChannels(t *testing.T) {
	c, p, out := opsRig(t)
	if err := run(t, c, "channels"); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{"news-one", "running", "sport-two", "down", "source failed, no stream server", "stopped", "disabled"} {
		if !strings.Contains(s, want) {
			t.Errorf("channels: no %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "a-film") {
		t.Errorf("a movie among the live channels:\n%s", s)
	}
	out.Reset()
	if err := run(t, c, "channels", "--down"); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "sport-two") || strings.Contains(s, "news-one") {
		t.Fatalf("--down:\n%s", s)
	}
	out.Reset()
	c.JSON = true
	if err := run(t, c, "channels", "--no-server"); err != nil {
		t.Fatal(err)
	}
	var list []channelView
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list) != 1 || list[0].Slug != "sport-two" || !list[0].NoServer {
		t.Fatalf("--no-server --json: %v %s", err, out)
	}
	// the engine off: the list without states
	c.JSON = false
	p.engine = false
	out.Reset()
	if err := run(t, c, "channels"); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "the stream engine is off") || !strings.Contains(s, "unknown") {
		t.Fatalf("engine off:\n%s", s)
	}
	if err := run(t, c, "channels", "--nope"); !errors.Is(err, ErrUsage) {
		t.Fatalf("bad flag: %v", err)
	}
}

func TestChannelAction(t *testing.T) {
	c, p, out := opsRig(t)
	if err := run(t, c, "channel", "restart", "news-one"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "news-one restarted on Main") || p.bodies["control/1"]["wait"] != true {
		t.Fatalf("restart: %v\n%s", p.bodies, out)
	}
	out.Reset()
	if err := run(t, c, "channel", "stop", "1"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "3 viewer(s) disconnected") || p.bodies["control/1"]["wait"] != false {
		t.Fatalf("stop: %v\n%s", p.bodies, out)
	}
	out.Reset()
	if err := run(t, c, "channel", "start", "news-one"); err != nil || !strings.Contains(out.String(), "news-one runs on Main") {
		t.Fatalf("start: %v\n%s", err, out)
	}
	if err := run(t, c, "channel", "start", "SPORT-TWO"); err == nil || !strings.Contains(err.Error(), "did not start on lb-one: warmup timeout – no data") {
		t.Fatalf("a failed start: %v", err)
	}
	if err := run(t, c, "channel", "restart", "a-film"); err == nil || !strings.Contains(err.Error(), "no live channel") {
		t.Fatalf("a movie: %v", err)
	}
	for _, bad := range [][]string{{"channel", "pause", "1"}, {"channel", "restart"}} {
		if err := run(t, c, bad...); !errors.Is(err, ErrUsage) {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

func TestConnectionsAndKick(t *testing.T) {
	c, p, out := opsRig(t)
	if err := run(t, c, "connections", "--line", "ALICE", "--server", "main"); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "News One") || strings.Contains(s, "sport-two") || strings.Contains(s, "bob") || !strings.Contains(s, "10 min ago") || !strings.Contains(s, "1 viewer(s) of line alice on main") {
		t.Fatalf("connections:\n%s", s)
	}
	out.Reset()
	if err := run(t, c, "kick", "alice"); err != nil || !strings.Contains(out.String(), "2 connection(s) of alice ended") {
		t.Fatalf("kick a line: %v\n%s", err, out)
	}
	out.Reset()
	// one of the address's connections ended meanwhile (404): not an error
	if err := run(t, c, "kick", "198.51.100.7"); err != nil || !strings.Contains(out.String(), "1 connection(s) from 198.51.100.7 ended") {
		t.Fatalf("kick an address: %v\n%s", err, out)
	}
	if err := run(t, c, "kick", "nobody"); err == nil || !strings.Contains(err.Error(), "no viewer of the line") {
		t.Fatalf("kick nobody: %v", err)
	}
	got := strings.Join(p.calls, "\n")
	for _, want := range []string{"POST /api/admin/connections/s1:a/kick", "POST /api/admin/connections/s4:b/kick", "POST /api/admin/connections/s4:c/kick"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	if err := run(t, c, "connections", "--line"); !errors.Is(err, ErrUsage) {
		t.Fatalf("--line without a name: %v", err)
	}
	// "bob" and "Bob" are two lines: the exact name wins, a name that fits both is refused
	p.calls = nil
	out.Reset()
	if err := run(t, c, "kick", "bob"); err != nil {
		t.Fatalf("kick bob: %v", err)
	}
	if got := strings.Join(p.calls, "\n"); strings.Contains(got, "s4:d") || !strings.Contains(got, "s4:c") {
		t.Fatalf("kick bob reached another line:\n%s", got)
	}
	for _, args := range [][]string{{"kick", "BOB"}, {"connections", "--line", "BOB"}} {
		p.calls = nil
		if err := run(t, c, args...); err == nil || !strings.Contains(err.Error(), "matches several lines (Bob, bob)") {
			t.Fatalf("%v: %v", args, err)
		}
		if strings.Contains(strings.Join(p.calls, "\n"), "/kick") {
			t.Fatalf("%v kicked: %v", args, p.calls)
		}
	}
}

func TestMatchUsername(t *testing.T) {
	for _, tc := range []struct {
		names     []string
		want, got string
		err       bool
	}{
		{[]string{"alice", "Alice"}, "Alice", "Alice", false},
		{[]string{"alice", "bob"}, "ALICE", "alice", false},
		{[]string{"alice", "alice"}, "ALICE", "alice", false},
		{[]string{"alice", "Alice"}, "ALICE", "", true},
		{[]string{"bob"}, "alice", "", false},
	} {
		got, err := matchUsername(tc.names, tc.want)
		if got != tc.got || (err != nil) != tc.err {
			t.Errorf("matchUsername(%v, %q) = %q, %v", tc.names, tc.want, got, err)
		}
	}
}

func TestLine(t *testing.T) {
	c, p, out := opsRig(t)
	if err := run(t, c, "line", "show", "alice"); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "2027-01-10 12:00 (in 22 days)") || !strings.Contains(s, "2 of 2 now") {
		t.Fatalf("show:\n%s", s)
	}
	out.Reset()
	if err := run(t, c, "line", "disable", "alice"); err != nil || p.bodies["line/11"]["status"] != "disabled" {
		t.Fatalf("disable: %v %v", err, p.bodies)
	}
	if err := run(t, c, "line", "enable", "bob"); err != nil || p.bodies["line/12"]["status"] != "active" || !strings.Contains(out.String(), "its ban is lifted") {
		t.Fatalf("enable a banned line (by its name in other case): %v %v\n%s", err, p.bodies, out)
	}
	out.Reset()
	if err := run(t, c, "line", "enable", "alice"); err != nil || !strings.Contains(out.String(), "enabled already") {
		t.Fatalf("enable an active line: %v\n%s", err, out)
	}
	out.Reset()
	if err := run(t, c, "line", "extend", "alice", "30"); err != nil || p.bodies["extend/11"]["days"] != float64(30) || !strings.Contains(out.String(), "until 2027-02-09 12:00") {
		t.Fatalf("extend 30: %v %v\n%s", err, p.bodies, out)
	}
	if err := run(t, c, "line", "extend", "alice"); err != nil || p.bodies["extend/11"]["package_id"] != float64(3) {
		t.Fatalf("extend with its package: %v %v", err, p.bodies)
	}
	if err := run(t, c, "line", "extend", "bob"); err == nil || !strings.Contains(err.Error(), "has no package") {
		t.Fatalf("extend without a package: %v", err)
	}
	if err := run(t, c, "line", "show", "carol"); err == nil || !strings.Contains(err.Error(), "no line") {
		t.Fatalf("unknown line: %v", err)
	}
	for _, bad := range [][]string{{"line", "show"}, {"line", "extend", "alice", "0"}, {"line", "delete", "alice"}, {"line", "show", "alice", "x"}} {
		if err := run(t, c, bad...); !errors.Is(err, ErrUsage) {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

func TestAccessPathRotate(t *testing.T) {
	c, p, out := opsRig(t)
	res := filepath.Join(t.TempDir(), "result")
	t.Setenv(EnvResult, res)
	if err := run(t, c, "access-path", "rotate"); err != nil {
		t.Fatal(err)
	}
	path, _ := p.bodies["settings"]["admin_path"].(string)
	if len(path) != 12 || path[0] < 'a' || path[0] > 'z' || strings.Trim(path, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		t.Fatalf("new path %q", path)
	}
	if !strings.Contains(out.String(), "https://tv.example.com/"+path) || strings.Count(out.String(), path) != 1 {
		t.Fatalf("the new address once:\n%s", out)
	}
	if b, err := os.ReadFile(res); err != nil || strings.TrimSpace(string(b)) != path {
		t.Fatalf("result file: %v %q", err, b)
	}
	if again, _ := randomAccessCode(); again == path {
		t.Fatal("the same path twice")
	}
	if err := run(t, c, "access-path"); !errors.Is(err, ErrUsage) {
		t.Fatalf("no sub-command: %v", err)
	}
}
