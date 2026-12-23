package agent

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
)

// TestAdminClientHelper is the admin client TestAdminPeers starts as
// another user: it makes one call and prints the status (or the error).
func TestAdminClientHelper(t *testing.T) {
	sock := os.Getenv("IPTV_ADMIN_TEST_SOCKET")
	if sock == "" {
		t.Skip("helper")
	}
	c := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	req, _ := http.NewRequest(os.Getenv("IPTV_ADMIN_TEST_METHOD"), "http://agent/admin/drain", nil)
	resp, err := c.Do(req)
	if err != nil {
		fmt.Println("ERR", err)
		return
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	fmt.Println("STATUS", resp.StatusCode)
}

// TestAdminPeers (#129): the admin socket takes calls from root and the
// agent's user only. Another user cannot connect to the socket (0600), and
// even with the socket opened to everyone its calls are refused by the
// peer's credentials. Needs root (it starts clients as other users).
func TestAdminPeers(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: clients run as other users")
	}
	const service, other = 65534, 65533 // the agent's user in this test, and another one
	old := agentUID
	agentUID = func() int { return service }
	t.Cleanup(func() { agentUID = old })

	a := New(Config{}, channel.Timing{}, nil)
	defer a.Close()
	dir, err := os.MkdirTemp("", "ia")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	os.Chmod(dir, 0o755)
	sock := filepath.Join(dir, "rt", "admin.sock")
	ln, err := ListenAdmin(sock)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(sock, service, service); err != nil { // the agent's user owns its socket
		t.Fatal(err)
	}
	os.Chmod(filepath.Dir(sock), 0o711)
	srv := &http.Server{Handler: a.AdminHandler(), ConnContext: AdminConnContext}
	go srv.Serve(ln)
	defer srv.Close()

	// the test binary where other users may run it
	bin := filepath.Join(dir, "agent.test")
	b, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, b, 0o755); err != nil {
		t.Fatal(err)
	}
	call := func(uid int, method string) string {
		cmd := exec.Command(bin, "-test.run=^TestAdminClientHelper$", "-test.v")
		cmd.Dir = "/"
		cmd.Env = append(os.Environ(), "IPTV_ADMIN_TEST_SOCKET="+sock, "IPTV_ADMIN_TEST_METHOD="+method)
		if uid != 0 {
			cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)}}
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("client as %d: %v\n%s", uid, err, out)
		}
		for _, l := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(l, "STATUS ") || strings.HasPrefix(l, "ERR ") {
				return l
			}
		}
		t.Fatalf("client as %d: %s", uid, out)
		return ""
	}
	if got := call(other, "POST"); !strings.Contains(got, "permission denied") {
		t.Fatalf("another user through the 0600 socket: %s", got)
	}
	if got := call(0, "POST"); got != "STATUS 200" {
		t.Fatalf("root: %s", got)
	}
	if got := call(service, "DELETE"); got != "STATUS 200" {
		t.Fatalf("the agent's user: %s", got)
	}
	if on, _ := a.Draining(); on {
		t.Fatal("drain not ended")
	}
	// the socket opened to everyone: the peer's credentials still refuse
	if err := os.Chmod(sock, 0o666); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"POST", "DELETE", "GET"} {
		if got := call(other, m); got != "STATUS 403" {
			t.Fatalf("another user, %s: %s", m, got)
		}
	}
	if on, _ := a.Draining(); on {
		t.Fatal("another user drained the agent")
	}
}
