package streamlink

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// Server roles on the Servers page (#65, K-223).
const (
	RoleMain = "main" // the panel's own server: its agent enrolls by itself
	RoleLB   = "lb"   // a load balancer: installed over SSH or with the one-line command
)

// MainEnrollFile is the file in the panel's data dir the host command
// (deploy/panel/iptvos: `iptvos main-enroll`, run by iptvos-main-enroll.path
// when the file appears, and `iptvos agent-sync`) enrolls the agent of the
// panel's own server with: line 1 the enrollment URL on 127.0.0.1, line 2 a one-time
// code. It is there (0600) only while that agent is not enrolled.
const MainEnrollFile = "engine-main.enroll"

// EnsureMain puts the panel's own server on the Servers page ("Main") and,
// while its agent is not enrolled, writes a fresh one-time code for the host
// to enroll it with (the codes live in memory: each start writes a new one).
// Main serves viewers like a load balancer (#69): Caddy on the panel's
// server forwards its play paths to the agent (withDefaults).
func (e *Engine) EnsureMain(ctx context.Context) error {
	s, err := e.d.mainServer(ctx)
	if errors.Is(err, errNotFound) {
		s, err = e.d.createMain(ctx)
	}
	if err != nil {
		return err
	}
	path := filepath.Join(e.o.DataDir, MainEnrollFile)
	if s.CertFP != "" {
		_ = os.Remove(path)
		return e.refresh(ctx)
	}
	if e.ln == nil {
		return errors.New("streamlink: the control port is not open")
	}
	_, port, err := net.SplitHostPort(e.ln.Addr().String())
	if err != nil {
		return err
	}
	code := e.enroll.NewCode(s.ID)
	body := "https://" + net.JoinHostPort("127.0.0.1", port) + "/lb/v1/enroll\n" + code + "\n"
	if err := writeFile0600(path, []byte(body)); err != nil {
		return err
	}
	return e.refresh(ctx)
}

// MainRelayPort is the port of the play listener of Main's agent
// (deploy/panel/iptvos: "play_listen": ":8445"): the relays of the seed tree
// and VOD origin requests between servers come there with mutual TLS, which
// Caddy cannot pass on. Viewers come through Caddy (proxy_listen).
const MainRelayPort = "8445"

// takesPart tells whether a server takes part in the plans and may get
// viewers, the play certificate, recordings and VOD: an active server, Main
// as well as a load balancer, never a proxy server (proxies.go) (the XUI model, #188 as corrected on 19 Dec
// 2026). A server carries a channel exactly when the channel's server list
// names it; there is no switch that takes Main out and no default.
func takesPart(s Server) bool {
	return s.Status == StatusActive && s.Role != RoleProxy // a proxy server carries no channels (#191)
}

// listless is where a channel without a server list ran before the
// owner's correction of #188 (Options.ListlessEverywhere, tests only):
// every load balancer that takes part, else Main. In the panel such a
// channel is "No server" and runs nowhere.
func listless(active []uint32, roles map[uint32]string) []uint32 {
	var out []uint32
	for _, id := range active {
		if roles[id] == RoleLB {
			out = append(out, id)
		}
	}
	if len(out) > 0 {
		return out
	}
	return active
}

// withDefaults fills in what Main has not set (e.mu held): its play address
// is the panel's (PUBLIC_URL, else http:// and the link host), where Caddy
// forwards the agent's paths, once its agent reports the proxy listener and
// while that name does not run through a CDN (behindEdge; Main's play
// address is then set to a name the CDN does not proxy); its relay address is the
// link host (the servers reach the panel there already) and MainRelayPort.
// Without a play address Main takes no viewers.
func (e *Engine) withDefaults(s Server) Server {
	if s.Role != RoleMain {
		return s
	}
	// the default only once its agent says Caddy forwards to it (proxy
	// listener, reported)
	if l := e.live[s.ID]; s.PlayURL == "" && l != nil && l.rep.Proxied {
		if play := e.defaultPlay(); play != "" && !behindEdge(play) {
			s.PlayURL = play
		}
	}
	if host := e.linkHost(); s.RelayAddr == "" && host != "" {
		s.RelayAddr = net.JoinHostPort(host, MainRelayPort)
	}
	return s
}

// linkHost is the link host without its port.
func (e *Engine) linkHost() string {
	host := e.o.LinkHost
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.Trim(host, "[]")
}

// defaultPlay is the panel's own address, where Main's viewers go while it
// has no play address of its own: PUBLIC_URL, else http:// and the link host.
func (e *Engine) defaultPlay() string {
	if u, err := url.Parse(strings.TrimSpace(e.o.PublicURL)); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	if host := e.linkHost(); host != "" {
		return "http://" + hostPort(host, "")
	}
	return ""
}

// behindEdge: viewers of this address come through a CDN. The panel's
// token names the visitor and Main's agent would see the CDN's address
// instead, so such an address is no default for viewers. It goes by the
// panel's own lookup of its names (origin): proxied – yes; found not proxied
// – no, whatever the edge mode; not known – yes only when the operator says
// Main runs behind the CDN (edge mode).
func behindEdge(address string) bool {
	host := address
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		host = u.Host
	}
	switch {
	case clientip.EdgeHost(host):
		return true
	case clientip.DirectHost(host):
		return false
	}
	return clientip.EdgeOn()
}

// hostPort joins host and an optional port (an IPv6 address in brackets).
func hostPort(host, port string) string {
	if port != "" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// writeFile0600 writes a file atomically, readable by the panel's user only.
func writeFile0600(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // gone after the rename
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (d db) mainServer(ctx context.Context) (Server, error) {
	return scanServer(d.pool.QueryRow(ctx, `SELECT `+serverCols+` FROM engine_servers WHERE role = 'main'`))
}

// createMain makes the Main row (a second panel start racing it finds it).
func (d db) createMain(ctx context.Context) (Server, error) {
	s, err := scanServer(d.pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, position) VALUES ('Main', 'main', (SELECT COALESCE(MAX(position), 0) + 1 FROM engine_servers))
		ON CONFLICT DO NOTHING RETURNING `+serverCols))
	if errors.Is(err, errNotFound) || errors.Is(err, pgx.ErrNoRows) {
		return d.mainServer(ctx)
	}
	return s, err
}

// rename changes a server's name (Main and load balancers).
func (d db) rename(ctx context.Context, id uint32, name string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET name = $2 WHERE id = $1`, int32(id), name)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}
