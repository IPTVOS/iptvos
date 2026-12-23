package ctl

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestMove: iptvos move start sends the passphrase from the environment
// (never an argument), prints the code once and, when the backup is made,
// the new server's command; move finish sends the code from the
// environment.
func TestMove(t *testing.T) {
	var polls atomic.Int32
	var gotPass, gotCode string
	mux := http.NewServeMux()
	j := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /api/admin/move", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		gotPass = in["passphrase"]
		w.WriteHeader(201)
		j(w, map[string]any{"code": "ABCD-EFGH-IJKL-MNOP-QRST-UVWX", "move": map[string]any{"new_address": in["new_address"], "backup": "iptvos-20261219-100000-manual.iptvos-backup"}})
	})
	mux.HandleFunc("GET /api/admin/move", func(w http.ResponseWriter, r *http.Request) {
		a := map[string]any{"source": true, "release_token": true, "backup_dir": "/var/lib/iptvos/core/backups",
			"move": map[string]any{"state": "prepared", "new_address": "203.0.113.5", "backup": "iptvos-20261219-100000-manual.iptvos-backup", "expires_at": time.Now().Add(time.Hour)}}
		if polls.Add(1) > 1 {
			a["backup_file"] = map[string]any{"name": "iptvos-20261219-100000-manual.iptvos-backup", "size": 2048}
		}
		j(w, a)
	})
	mux.HandleFunc("POST /api/admin/move/claim", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		gotCode = in["code"]
		j(w, map[string]int{"told": 2, "servers": 3})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	var out bytes.Buffer
	c := &Ctl{Base: srv.URL, Token: "t", Out: &out, Client: srv.Client(), Now: time.Now, Loc: time.UTC}

	if err := c.Run(context.Background(), []string{"move", "start", "203.0.113.5"}); err == nil || !strings.Contains(err.Error(), "passphrase") {
		t.Fatalf("start without a passphrase: %v", err)
	}
	t.Setenv(EnvMovePassphrase, "a long backup passphrase")
	moveWait = time.Millisecond
	if err := c.Run(context.Background(), []string{"move", "start", "203.0.113.5"}); err != nil {
		t.Fatal(err)
	}
	if gotPass != "a long backup passphrase" {
		t.Fatalf("passphrase sent: %q", gotPass)
	}
	s := out.String()
	for _, want := range []string{"ABCD-EFGH-IJKL-MNOP-QRST-UVWX", "not shown again",
		"--ip 203.0.113.5 --restore /root/iptvos-20261219-100000-manual.iptvos-backup --release-token-file /root/release-token",
		"/etc/iptvos/release-token", "sudo iptvos move finish"} {
		if !strings.Contains(s, want) {
			t.Errorf("output lacks %q:\n%s", want, s)
		}
	}
	if strings.Count(s, "ABCD-EFGH") != 1 || strings.Contains(s, "a long backup passphrase") {
		t.Fatalf("a secret printed more than once:\n%s", s)
	}
	out.Reset()
	if err := c.Run(context.Background(), []string{"move", "finish"}); err == nil {
		t.Fatal("finish without a code")
	}
	t.Setenv(EnvMoveCode, " abcd-efgh-ijkl-mnop-qrst-uvwx\n")
	if err := c.Run(context.Background(), []string{"move", "finish"}); err != nil {
		t.Fatal(err)
	}
	if gotCode != "abcd-efgh-ijkl-mnop-qrst-uvwx" || !strings.Contains(out.String(), "2 of 3") {
		t.Fatalf("finish: code %q, %s", gotCode, out.String())
	}
	if InstallCommand("new.example.com", "b.iptvos-backup", false) != "curl -fsSL "+InstallURL+" | sudo bash -s -- --ip new.example.com --restore /root/b.iptvos-backup" {
		t.Fatal("install command without the token")
	}
}
