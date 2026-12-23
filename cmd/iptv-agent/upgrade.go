package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
)

// upgradeLinger: after a handover the old process lets the requests it
// still serves (VOD downloads, catch-up and delayed viewers, TLS viewers
// being told to reconnect) finish this long, then ends them.
const upgradeLinger = 60 * time.Second

// executable is this program's path at start: an upgrade starts what is at
// that path then (the package manager has replaced the file).
func executable() string {
	exe, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return strings.TrimSuffix(exe, " (deleted)")
}

// listener is one listening socket with its server; an upgrade hands the
// socket to the new process.
type listener struct {
	name, addr string
	srv        *http.Server
	tls        bool
	unix       bool         // addr is a Unix socket's path (the admin socket, #129)
	ln         net.Listener // the TCP or Unix listener (TLS is layered on in serve)
	handed     *atomic.Bool // the running Serve ends because the socket went to the new process
}

// open takes the socket the old process handed over for the same address,
// or listens.
func (l *listener) open(h *upgrade.Handoff) error {
	if hl := h.Listener(l.name); hl != nil && hl.Addr == l.addr && hl.File != nil {
		ln, err := net.FileListener(hl.File)
		hl.File.Close()
		hl.File = nil
		if err == nil {
			l.ln = ln
			return nil
		}
	}
	if l.unix {
		ln, err := agent.ListenAdmin(l.addr)
		if err != nil {
			return err
		}
		l.ln = ln
		return nil
	}
	ln, err := net.Listen("tcp", l.addr)
	if err != nil {
		return err
	}
	l.ln = ln
	return nil
}

func (l *listener) serve(errc chan<- error) {
	handed := &atomic.Bool{} // per Serve: a rollback starts a new one while the old one may still return
	l.handed = handed
	l.srv.SetKeepAlivesEnabled(true)
	ln := l.ln
	if l.tls {
		ln = tls.NewListener(ln, l.srv.TLSConfig)
	}
	go func() {
		err := l.srv.Serve(ln)
		if handed.Load() {
			return
		}
		errc <- err
	}()
}

// handOff stops accepting and returns a copy of the socket: connections
// waiting in its queue are accepted by the new process.
func (l *listener) handOff() (*os.File, error) {
	f, err := upgrade.File(l.ln)
	if err != nil {
		return nil, err
	}
	l.handed.Store(true)
	l.ln.Close()
	// idle keep-alive connections close, so their clients come back on the
	// socket the new process serves instead of the frozen one
	l.srv.SetKeepAlivesEnabled(false)
	return f, nil
}

// takeBack listens again on the copy kept for a failed upgrade.
func (l *listener) takeBack(h *upgrade.Handoff) error {
	hl := h.Listener(l.name)
	if hl == nil || hl.File == nil {
		return errors.New("no copy of the socket")
	}
	ln, err := net.FileListener(hl.File)
	if err != nil {
		return err
	}
	l.ln = ln
	return nil
}

// adminTarget is where the admin calls of a running agent go: its admin
// socket (#129), and for an agent from before it (the one an update
// replaces) its status listener as a client reaches it from this machine.
type adminTarget struct {
	socket string // "" none
	tcp    string // "" none
}

func adminTargetOf(cfgPath, addr, socket string) (adminTarget, error) {
	t := adminTarget{socket: socket}
	if addr == "" && socket == "" {
		if cfgPath == "" {
			cfgPath = os.Getenv("IPTV_AGENT_CONFIG")
		}
		if cfgPath == "" {
			return t, errors.New("-config, -socket or -addr needed")
		}
		cfg, err := agent.LoadConfig(cfgPath)
		if err != nil {
			return t, err
		}
		t.socket, addr = cfg.AdminSocketPath(), cfg.Listen
	}
	if addr != "" {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return t, err
		}
		if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
			host = "127.0.0.1"
		}
		t.tcp = net.JoinHostPort(host, port)
	}
	return t, nil
}

// adminCall makes an admin call on the agent's admin socket; an agent
// without one (from before #129: no socket there, or nobody listening)
// gets it on its status listener.
func adminCall(method string, t adminTarget, path string, q url.Values, timeout time.Duration) (int, []byte, error) {
	if t.socket != "" {
		tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", t.socket)
		}}
		defer tr.CloseIdleConnections()
		code, b, err := adminDo(&http.Client{Transport: tr, Timeout: timeout}, method, "http://iptv-agent"+path, q)
		// only a socket nobody listens on goes to the status listener:
		// nothing was sent then
		if err == nil || t.tcp == "" || !(errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)) {
			return code, b, err
		}
	}
	if t.tcp == "" {
		return 0, nil, errors.New("no admin socket or status address")
	}
	return adminDo(&http.Client{Timeout: timeout}, method, "http://"+t.tcp+path, q)
}

func adminDo(c *http.Client, method, u string, q url.Values) (int, []byte, error) {
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequest(method, u, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set(agent.AdminHeader, "1") // an agent from before #129 wants it
	resp, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, b, nil
}

// upgradeCmd: iptv-agent upgrade — the running agent hands over to the
// program now at its path and exits; on failure it goes on serving.
func upgradeCmd(args []string) int {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	cfg := fs.String("config", "", "the running agent's config (for its admin socket)")
	socket := fs.String("socket", "", "the running agent's admin socket (instead of -config)")
	addr := fs.String("addr", "", "the status listener of an agent from before the admin socket (instead of -config)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	a, err := adminTargetOf(*cfg, *addr, *socket)
	if err != nil {
		fmt.Fprintln(os.Stderr, "upgrade:", err)
		return 2
	}
	code, body, err := adminCall(http.MethodPost, a, "/admin/upgrade", nil, 3*time.Minute)
	if err != nil {
		fmt.Fprintln(os.Stderr, "upgrade:", err)
		return 1
	}
	if code != http.StatusOK {
		fmt.Fprintf(os.Stderr, "upgrade failed (HTTP %d): %s", code, body)
		return 1
	}
	var res upgrade.Result
	_ = json.Unmarshal(body, &res)
	fmt.Printf("upgraded: the new agent runs as pid %d, version %s\n", res.PID, res.Version)
	return 0
}

// drainCmd: iptv-agent drain — no new viewers; -then restart waits until
// nobody watches (at most -wait) and restarts the agent with new workers
// (a worker update); -off takes viewers again; -status shows the state.
func drainCmd(args []string) int {
	fs := flag.NewFlagSet("drain", flag.ContinueOnError)
	cfg := fs.String("config", "", "the running agent's config (for its admin socket)")
	socket := fs.String("socket", "", "the running agent's admin socket (instead of -config)")
	addr := fs.String("addr", "", "the status listener of an agent from before the admin socket (instead of -config)")
	then := fs.String("then", "none", "none, or restart: when the viewers are gone, restart with new workers")
	wait := fs.Duration("wait", agent.DrainWait, "longest wait for the viewers to leave")
	off := fs.Bool("off", false, "end the drain: take new viewers again")
	status := fs.Bool("status", false, "show the drain state")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	a, err := adminTargetOf(*cfg, *addr, *socket)
	if err != nil {
		fmt.Fprintln(os.Stderr, "drain:", err)
		return 2
	}
	method, q, timeout := http.MethodPost, url.Values{"then": {*then}, "wait": {wait.String()}}, *wait+3*time.Minute
	switch {
	case *status:
		method, q, timeout = http.MethodGet, nil, 10*time.Second
	case *off:
		method, q, timeout = http.MethodDelete, nil, 10*time.Second
	}
	code, body, err := adminCall(method, a, "/admin/drain", q, timeout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "drain:", err)
		return 1
	}
	os.Stdout.Write(body)
	if code != http.StatusOK {
		return 1
	}
	return 0
}
