package agent

import (
	"context"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
)

// adminServer serves a's admin calls on a socket of its own, as the
// program does, and returns a client of it.
func adminServer(t *testing.T, a *Agent) *http.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "ia") // short: Unix socket paths have a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "run", "admin.sock")
	ln, err := ListenAdmin(sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: a.AdminHandler(), ConnContext: AdminConnContext}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
}

func TestListenAdmin(t *testing.T) {
	dir, err := os.MkdirTemp("", "ia")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "rt", "admin.sock")
	ln, err := ListenAdmin(sock)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(sock)
	if err != nil || st.Mode()&fs.ModeSocket == 0 || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket: %v %v", st.Mode(), err)
	}
	if st, _ := os.Stat(filepath.Dir(sock)); st.Mode().Perm() != 0o700 {
		t.Fatalf("socket directory: %v", st.Mode())
	}
	ln.Close()
	if _, err := os.Lstat(sock); err != nil {
		t.Fatal("the socket went with the listener (an upgrade hands it over)")
	}
	ln, err = ListenAdmin(sock) // the socket of an earlier run is replaced
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	os.Remove(sock)
	if err := os.WriteFile(sock, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ListenAdmin(sock); err == nil {
		t.Fatal("a file at the socket's path was replaced")
	}
	open := filepath.Join(dir, "open")
	os.Mkdir(open, 0o777)
	os.Chmod(open, 0o777)
	if _, err := ListenAdmin(filepath.Join(open, "admin.sock")); err == nil {
		t.Fatal("a folder others may write to")
	}
	if _, err := ListenAdmin("rel/admin.sock"); err == nil {
		t.Fatal("relative path")
	}
}

func TestAdminSocketPath(t *testing.T) {
	if p := (Config{}).AdminSocketPath(); p != "/run/iptvos/workers/admin.sock" {
		t.Fatal(p)
	}
	c := Config{}
	c.Workers.RuntimeDir = "/run/iptvos-agent/workers"
	if p := c.AdminSocketPath(); p != "/run/iptvos-agent/workers/admin.sock" {
		t.Fatal(p)
	}
	c.AdminSocket = "/run/x.sock"
	if p := c.AdminSocketPath(); p != "/run/x.sock" {
		t.Fatal(p)
	}
}

func TestAdminRefusedWithoutPeer(t *testing.T) {
	a := New(Config{}, channel.Timing{}, nil)
	defer a.Close()
	h := a.AdminHandler()
	for _, ctx := range []context.Context{context.Background(), AdminConnContext(context.Background(), &net.TCPConn{})} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/admin/drain", nil).WithContext(ctx))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("no peer credentials: %d", rec.Code)
		}
	}
}
