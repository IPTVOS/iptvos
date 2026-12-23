package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
)

// TestAdminCall (#129): the admin calls go to the agent's admin socket; an
// agent from before it (no socket there, or nobody listening on it) gets
// them on its status listener with the admin header.
func TestAdminCall(t *testing.T) {
	dir, err := os.MkdirTemp("", "ia") // short: Unix socket paths have a limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "admin.sock")
	tcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(agent.AdminHeader) != "1" {
			w.WriteHeader(http.StatusForbidden)
		}
		io.WriteString(w, "tcp "+r.Method+" "+r.URL.String())
	}))
	defer tcp.Close()
	cfg := filepath.Join(dir, "agent.json")
	os.WriteFile(cfg, []byte(`{"listen": "`+tcp.Listener.Addr().String()+`", "channels": [], "admin_socket": "`+sock+`"}`), 0o600)
	target, err := adminTargetOf(cfg, "", "")
	if err != nil || target.socket != sock || target.tcp != tcp.Listener.Addr().String() {
		t.Fatalf("%+v %v", target, err)
	}
	call := func() string {
		code, b, err := adminCall(http.MethodPost, target, "/admin/drain", map[string][]string{"then": {"none"}}, 5*time.Second)
		if err != nil || code != 200 {
			t.Fatalf("%d %s %v", code, b, err)
		}
		return string(b)
	}
	if got := call(); got != "tcp POST /admin/drain?then=none" { // no socket: an older agent
		t.Fatal(got)
	}
	ln, err := agent.ListenAdmin(sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "socket "+r.Method+" "+r.URL.String())
	})}
	go srv.Serve(ln)
	if got := call(); got != "socket POST /admin/drain?then=none" {
		t.Fatal(got)
	}
	srv.Close() // a socket nobody listens on (an older agent after a rollback)
	if c, err := net.Dial("unix", sock); err == nil {
		c.Close()
		t.Fatal("still listening")
	}
	if got := call(); got != "tcp POST /admin/drain?then=none" {
		t.Fatal(got)
	}
	// -socket alone: no status listener to fall back to
	if _, _, err := adminCall(http.MethodGet, adminTarget{socket: sock}, "/admin/drain", nil, time.Second); err == nil {
		t.Fatal("no agent: no error")
	}
}
