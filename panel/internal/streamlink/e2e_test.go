package streamlink

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// rig is the panel in process (database, cache, the Xtream routes, the
// engine with its admin API) and its stream servers.
type rig struct {
	// the next server's max_channels (0: no limit)
	maxChannels int
	t           *testing.T
	ctx         context.Context
	e           *Engine
	st          *store.Store
	box         *secure.Box
	b           *i18n.Bundle
	xc          http.Handler // the panel's player routes
	api         http.Handler // the admin API, without sign-in
	down        *atomic.Bool // the control port refuses streams: the panel is away
	lbs         map[uint32]*testLB
	byHost      map[string]*testLB // play URL host → server
	// setup runs on each agent after EnableLB, before its link starts
	// (recording: record_e2e_test.go)
	setup func(l *testLB, a *agent.Agent)
	// timing is the agents' channel timing (zero: the defaults)
	timing channel.Timing
	// report is how often the agents report (zero: 100 ms)
	report time.Duration
	// the next server's agent version ("": "test-agent") and whether it
	// has an updater's directory (#181, agentupdate_e2e_test.go)
	lbVersion string
	lbUpdater bool
}

type testLB struct {
	r      *rig
	id     uint32
	a      *agent.Agent
	v4, v6 string // host:port of its listeners on 127.0.0.1 and ::1
	relay  string // host:port of its relay listener (mutual TLS)
	state  string
	stop   func()
	vod    *vod.Config // a server with VOD: its part again on a restart
	// version: its agent's version; updDir: its updater's directory ("": none)
	version, updDir string
	maxChannels     int
	relaySrv        *http.Server // its relay listener's server (cutRelay)
}

// cutRelay closes the server's relay listener only: its control stream and
// viewers stay, the servers that relay from it cannot reach it (#188).
func (l *testLB) cutRelay() { l.relaySrv.Close() }

// linkSilence is how long the test agents' control stream may go without a
// message before it counts as dead. Main pings every 100 ms here
// (Options.Ping), but the default, 4 × ReportEvery (400 ms), dropped the
// stream whenever a loaded machine stalled the test that long; the agent
// then waits 1 s, 2 s, 5 s, ... before it connects again, and meanwhile Main
// neither sends viewers to that server nor closes sessions on it (#75).
const linkSilence = 5 * time.Second

// opts change the engine's options before it starts.
func newRig(t *testing.T, opts ...func(*Options)) *rig {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	return newRigOn(t, dbURL, true, opts...)
}

// newRigOn is newRig on the database at dbURL; clean empties its servers
// and engine settings first (a restored database keeps them: move_e2e_test.go).
func newRigOn(t *testing.T, dbURL string, clean bool, opts ...func(*Options)) *rig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	t.Cleanup(cancel) // first: the engine's LISTEN connection goes back before the pool closes
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DELETE FROM engine_servers`, `DELETE FROM settings WHERE key LIKE 'engine_%'`} {
		if !clean {
			break
		}
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	st := store.New(pool)
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	if testing.Verbose() {
		quiet = slog.Default()
	}
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("streamlink e2e test secret key")
	if err != nil {
		t.Fatal(err)
	}
	down := &atomic.Bool{}
	leaseRedis := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { leaseRedis.Close() })
	rel := t.TempDir() // the release files Main keeps for its load balancers (releaseserve.go)
	writeFakeRelease(t, rel, "1.2.3")
	o := Options{Pool: pool, Box: box, DataDir: t.TempDir(), LinkAddr: "127.0.0.1:0", LinkHost: "127.0.0.1", Log: quiet, ReleaseDir: rel,
		Lease: NewRedisLease(leaseRedis),
		Tick:  50 * time.Millisecond, CacheEvery: 200 * time.Millisecond, Ping: 100 * time.Millisecond,
		BridgeUnit: time.Second, // a "minute" of the bridge is a second here
		// the rigs' channels are inserted without a server list and run on
		// every server, as before #188's correction; the tests of "No
		// server" switch it off (noserver_e2e_test.go)
		ListlessEverywhere: true,
		SoftClose:          func(time.Time) time.Time { return time.Now().Add(300 * time.Millisecond) },
		WrapLink: func(h http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if down.Load() && r.URL.Path == "/lb/v1/control" {
					http.Error(w, "away", http.StatusServiceUnavailable)
					return
				}
				h.ServeHTTP(w, r)
			})
		}}
	for _, f := range opts {
		f(&o)
	}
	e, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	e.lag = 300 * time.Millisecond
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h := xtream.New(&config.Config{}, b, i18n.NewLogger(b, "en", quiet), auth.NewService(st, c), st, c, set, nil, nil)
	h.SetStreamEngine(e)
	xc := http.NewServeMux()
	h.Register(xc)
	api := http.NewServeMux()
	pass := func(f http.HandlerFunc) http.HandlerFunc { return f }
	e.Register(api, pass, pass, b)
	return &rig{t: t, ctx: ctx, e: e, st: st, box: box, b: b, xc: xc, api: api, down: down, lbs: map[uint32]*testLB{}, byHost: map[string]*testLB{}}
}

// call runs an admin API request.
func (r *rig) call(method, path string, in, out any) int {
	r.t.Helper()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, httptest.NewRequest(method, path, body))
	if out != nil && w.Code < 300 {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			r.t.Fatalf("%s %s: %v %s", method, path, err, w.Body)
		}
	}
	return w.Code
}

// listen opens a listener; ipv6 ones are skipped where there is no ::1.
func listen(t *testing.T, addr string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("listen %s: %v", addr, err)
	}
	return ln
}

// addServer makes a server on the admin API, runs an agent and enrolls it
// with the command's URL and code.
func (r *rig) addServer(name string) *testLB { return r.addServerAs(name, RoleLB) }

// addServerAs is addServer with the server's role (a proxy server, #191).
func (r *rig) addServerAs(name, role string) *testLB {
	t := r.t
	t.Helper()
	ln4, ln6, lnR := listen(t, "127.0.0.1:0"), listen(t, "[::1]:0"), listen(t, "127.0.0.1:0")
	var out struct {
		Server  Server `json:"server"`
		Code    string `json:"code"`
		Command string `json:"command"`
	}
	if c := r.call("POST", "/api/admin/engine/servers", map[string]any{"name": name, "play_url": "http://" + ln4.Addr().String(),
		"relay_addr": lnR.Addr().String(), "role": role}, &out); c != http.StatusCreated {
		t.Fatalf("create server: %d", c)
	}
	if !strings.Contains(out.Command, "-code "+out.Code) || !strings.Contains(out.Command, r.e.LinkURL()+"/lb/v1/enroll") {
		t.Fatalf("enroll command: %q", out.Command)
	}
	state := t.TempDir()
	id, err := uplink.Enroll(r.ctx, r.e.LinkURL()+"/lb/v1/enroll", out.Code, state)
	if err != nil {
		t.Fatal(err)
	}
	if id.LB != out.Server.ID {
		t.Fatalf("enrolled as %d, made %d", id.LB, out.Server.ID)
	}
	l := &testLB{r: r, maxChannels: r.maxChannels, id: id.LB, v4: ln4.Addr().String(), v6: ln6.Addr().String(), relay: lnR.Addr().String(), state: state,
		version: r.lbVersion}
	if r.lbUpdater {
		l.updDir = filepath.Join(state, "update")
		if err := os.Mkdir(l.updDir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	l.start(ln4, ln6, lnR)
	r.lbs[l.id] = l
	r.byHost[l.v4] = l
	return l
}

// start runs the server's agent in LB mode on the listeners: viewers on
// ln4 and ln6, relays (mutual TLS with its link certificate) on lnR.
func (l *testLB) start(ln4, ln6, lnR net.Listener) {
	t := l.r.t
	id, err := uplink.LoadIdentity(l.state)
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := agent.New(agent.Config{BufferBudgetMB: 256, MaxChannels: l.maxChannels, HLS: agent.HLSConfig{Dir: t.TempDir()},
		Ingest: ingest.Config{SRTListen: "127.0.0.1:0", RTMPListen: "127.0.0.1:0"}}, l.r.timing, quiet)
	if l.vod != nil {
		if err := a.EnableVOD(*l.vod); err != nil {
			t.Fatal(err)
		}
	}
	a.SetRelayIdentity(id.LB, id.TLS, id.CAs)
	lb, err := a.EnableLB(agent.LBOptions{RequirePeerPins: true, Identity: id, CertDir: l.state + "/play", ReportEvery: cmp.Or(l.r.report, 100*time.Millisecond),
		Silence: linkSilence, Tick: 20 * time.Millisecond, Version: cmp.Or(l.version, "test-agent"), UpdateDir: l.updDir, StateDir: l.state,
		Policy: uplink.Policy{Unreachable: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	if l.r.setup != nil {
		l.r.setup(l, a)
	}
	ctx, cancel := context.WithCancel(l.r.ctx)
	srv := &http.Server{Handler: a.Handler()}
	go srv.Serve(ln4)
	go srv.Serve(ln6)
	relay := lb.PlayServer("")
	relay.TLSConfig = a.RelayTLSConfig(relay.TLSConfig)
	go relay.Serve(tls.NewListener(lnR, relay.TLSConfig))
	l.a, l.relaySrv, l.stop = a, relay, sync.OnceFunc(func() { cancel(); srv.Close(); relay.Close(); a.Close() })
	t.Cleanup(l.stop)
	go lb.Run(ctx)
}

// kill stops the server's agent: its control stream, viewers and relays end.
func (l *testLB) kill() { l.stop() }

// restart runs the server's agent again on the same addresses.
func (l *testLB) restart() {
	t := l.r.t
	t.Helper()
	var lns []net.Listener
	for _, a := range []string{l.v4, l.v6, l.relay} {
		var ln net.Listener
		var err error
		for i := 0; i < 50; i++ { // the port was just closed
			if ln, err = net.Listen("tcp", a); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("listen %s again: %v", a, err)
		}
		lns = append(lns, ln)
	}
	l.start(lns[0], lns[1], lns[2])
}

// hostLoadMeasured: the agent reads a server's load from /proc (Linux); on
// other systems its reports carry none.
func hostLoadMeasured() bool {
	_, err := os.Stat("/proc/meminfo")
	return err == nil
}

func waitUntil(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r *rig) servers() map[uint32]ServerView {
	r.t.Helper()
	list, err := r.e.Servers(r.ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	out := map[uint32]ServerView{}
	for _, s := range list {
		out[s.ID] = s
	}
	return out
}

// panelPlay asks the panel for a channel as a player at ip would; it
// returns the status and the redirect.
func (r *rig) panelPlay(user, pass string, ch int64, ip string) (int, string) {
	r.t.Helper()
	req := httptest.NewRequest("GET", fmt.Sprintf("/live/%s/%s/%d.ts", user, pass, ch), nil)
	req.RemoteAddr = net.JoinHostPort(ip, "40000")
	w := httptest.NewRecorder()
	r.xc.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		r.t.Logf("panel %s from %s: %d %s", req.URL.Path, ip, w.Code, strings.TrimSpace(w.Body.String()))
	}
	return w.Code, w.Header().Get("Location")
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// viewer is an MPEG-TS viewer reading in the background.
type viewer struct {
	lb    *testLB
	ended chan error
	bytes atomic.Int64
	leave func() // closes its connection
}

// play opens u (an LB's token or line-login URL) from ::1 when v6, follows
// the LB's redirect to its session and checks the first packets.
func (r *rig) play(u string, v6 bool) *viewer {
	t := r.t
	t.Helper()
	var lb *testLB
	for host, l := range r.byHost {
		if strings.Contains(u, "//"+host+"/") {
			lb = l
			if v6 {
				u = strings.Replace(u, "//"+host+"/", "//"+l.v6+"/", 1)
			}
		}
	}
	if lb == nil {
		t.Fatalf("not a stream server's URL: %s", u)
	}
	ctx, cancel := context.WithCancel(r.ctx)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "video/mp2t" {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("%s: %d %s", u, resp.StatusCode, b)
	}
	buf := make([]byte, 100*ts.PacketSize)
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		t.Fatal(err)
	}
	if _, err := tstest.Check(buf, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	v := &viewer{lb: lb, ended: make(chan error, 1), leave: cancel}
	go func() {
		defer resp.Body.Close()
		b := make([]byte, 32<<10)
		for {
			n, err := resp.Body.Read(b)
			v.bytes.Add(int64(n))
			if err != nil {
				v.ended <- err
				return
			}
		}
	}()
	return v
}

func (v *viewer) waitEnded(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case <-v.ended:
	case <-time.After(within):
		t.Fatalf("a viewer on server %d still plays", v.lb.id)
	}
}

// playing checks that the viewer is still connected 300 ms on and has got
// data since; a loaded machine may starve the reader longer, so the data
// may take up to 3 s (#75).
func (v *viewer) playing(t *testing.T) {
	t.Helper()
	n := v.bytes.Load()
	time.Sleep(300 * time.Millisecond)
	deadline := time.Now().Add(3 * time.Second)
	for {
		select {
		case err := <-v.ended:
			t.Fatalf("a viewer on server %d ended: %v", v.lb.id, err)
		default:
		}
		if v.bytes.Load() > n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a viewer on server %d gets no data", v.lb.id)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// line makes a line that sees every channel.
func (r *rig) line(name, pass string, maxConn int) *store.User {
	r.t.Helper()
	hash, err := auth.HashPassword(pass)
	if err != nil {
		r.t.Fatal(err)
	}
	if old, err := r.st.UserByUsername(r.ctx, name); err == nil {
		_, _ = r.st.DeleteUser(r.ctx, old.ID)
	}
	u, err := r.st.CreateUser(r.ctx, store.NewUser{Username: name, PasswordHash: hash, PasswordEnc: r.box.Seal(pass), Status: "active",
		MaxConnections: maxConn}, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.st.DeleteUser(context.Background(), u.ID) })
	return u
}

// TestPanelAsMain runs the panel with two stream servers end to end
// (IPTVOS_TEST_DATABASE_URL): enrollment from the admin API, the channel
// list on the servers, an Xtream URL sent to a server with a token and
// played, the connection limit across both servers, a password change that
// revokes and closes, the panel away (K-251: nobody new is admitted, running
// viewers play on during the bridge; a line revoked meanwhile ends first
// thing when the panel is back; past the bridge every viewer ends), and
// "cancel server".
func TestPanelAsMain(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("e2e-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })

	lb1 := r.addServer("one")
	lb2 := r.addServer("two")
	waitUntil(t, "both servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[lb1.id].Connected && s[lb2.id].Connected && s[lb1.id].Enrolled
	})
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]string{"distribution": "strict_rr"}, nil); c != http.StatusOK {
		t.Fatalf("settings: %d", c)
	}
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]string{"distribution": "random"}, nil); c != http.StatusBadRequest {
		t.Fatalf("a bad distribution: %d", c)
	}

	// the channel list arrives on both servers
	waitUntil(t, "channel list on the servers", 10*time.Second, func() bool {
		for _, l := range r.lbs {
			found := false
			for _, c := range l.a.Status().Channels {
				found = found || c.ID == fmt.Sprintf("c%d", ch)
			}
			if !found {
				return false
			}
		}
		return true
	})

	// an Xtream URL: a 302 to a server with a token, played as MPEG-TS
	u := r.line("e2eline", "secret-one", 2)
	code, loc := r.panelPlay(u.Username, "secret-one", ch, "127.0.0.1")
	if code != http.StatusFound || !strings.Contains(loc, fmt.Sprintf("/live/%d.ts?t=", ch)) {
		t.Fatalf("panel: %d %q", code, loc)
	}
	a := r.play(loc, false)
	code, loc = r.panelPlay(u.Username, "secret-one", ch, "::1")
	if code != http.StatusFound {
		t.Fatalf("second viewer: %d", code)
	}
	b := r.play(loc, true)
	if a.lb == b.lb {
		t.Fatalf("strict_rr sent both viewers to server %d", a.lb.id)
	}
	if code, _ := r.panelPlay(u.Username, "wrong", ch, "192.0.2.7"); code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", code)
	}

	// the limit (2) across both servers: a third address is refused, a
	// reconnect from a viewer's own address is not
	if code, _ := r.panelPlay(u.Username, "secret-one", ch, "192.0.2.7"); code != http.StatusForbidden {
		t.Fatalf("third connection: %d", code)
	}
	waitUntil(t, "sessions in the reports", 5*time.Second, func() bool {
		s := r.servers()
		return s[lb1.id].Sessions == 1 && s[lb2.id].Sessions == 1
	})
	if code, _ := r.panelPlay(u.Username, "secret-one", ch, "192.0.2.7"); code != http.StatusForbidden {
		t.Fatalf("third connection after the reports: %d", code)
	}
	if code, _ := r.panelPlay(u.Username, "secret-one", ch, "127.0.0.1"); code != http.StatusFound {
		t.Fatalf("a reconnect from the same address: %d", code)
	}
	a.playing(t)
	b.playing(t)

	// a password change revokes the line on both servers at once
	hash, _ := auth.HashPassword("secret-two")
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE users SET password = $2, password_enc = $3 WHERE id = $1`,
		u.ID, hash, r.box.Seal("secret-two")); err != nil {
		t.Fatal(err)
	}
	a.waitEnded(t, 3*time.Second)
	b.waitEnded(t, 3*time.Second)

	// the bridge (K-251): 0–10 "minutes" (a second each here)
	for _, bad := range []int{-1, 11} {
		if c := r.call("PUT", "/api/admin/engine/settings", map[string]int{"bridge_minutes": bad}, nil); c != http.StatusBadRequest {
			t.Fatalf("bridge %d: %d", bad, c)
		}
	}
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]int{"bridge_minutes": 10}, nil); c != http.StatusOK {
		t.Fatalf("bridge: %d", c)
	}
	waitUntil(t, "the bridge on the servers", 5*time.Second, func() bool {
		for _, l := range r.lbs {
			if st := l.a.Status().Link; st == nil || st.BridgeSeconds != 10 {
				return false
			}
		}
		return true
	})
	first, other := lb1, lb2
	if lb2.id < lb1.id {
		first, other = lb2, lb1
	}
	u2 := r.line("e2eaway", "away-pass", 2)
	u3 := r.line("e2erevoked", "revoked-pass", 1)
	viewerOn := func(user, pass, ip string) *viewer {
		t.Helper()
		for range 4 { // strict_rr: until it lands on the first server
			code, loc := r.panelPlay(user, pass, ch, ip)
			if code != http.StatusFound {
				t.Fatalf("panel: %d", code)
			}
			if strings.Contains(loc, "//"+first.v4+"/") {
				return r.play(loc, false)
			}
		}
		t.Fatal("no viewer on the first server")
		return nil
	}
	d := viewerOn(u2.Username, "away-pass", "127.0.0.1")
	rv := viewerOn(u3.Username, "revoked-pass", "127.0.0.1")
	takeAway := func() {
		r.down.Store(true)
		for id := range r.lbs {
			r.e.hub.Drop(id)
		}
		waitUntil(t, "servers notice the panel is away", 10*time.Second, func() bool {
			for _, l := range r.lbs {
				if st := l.a.Status().Link; st == nil || st.State != "away" {
					return false
				}
			}
			return true
		})
	}
	takeAway()
	// nobody new: no line login, and no token (the panel has no server)
	for _, l := range r.lbs {
		resp, err := noRedirect.Get(fmt.Sprintf("http://%s/live/%s/%s/%d.ts", l.v4, u2.Username, "away-pass", ch))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("line login on server %d while the panel is away: %d", l.id, resp.StatusCode)
		}
	}
	if code, _ := r.panelPlay(u2.Username, "away-pass", ch, "::1"); code == http.StatusFound {
		t.Fatal("a token while no server is connected")
	}
	// the line of rv is disabled while the servers cannot hear it
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE users SET status = 'disabled' WHERE id = $1`, u3.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the revocation kept for the servers", 5*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		_, ok := r.e.revoked[uint64(u3.ID)]
		return ok
	})
	d.playing(t)
	rv.playing(t) // the bridge: it plays on until the panel is back

	// the panel back within the bridge: the revocation comes first, the other viewer plays on
	r.down.Store(false)
	waitUntil(t, "servers back", 30*time.Second, func() bool {
		s := r.servers()
		return s[lb1.id].Connected && s[lb2.id].Connected
	})
	rv.waitEnded(t, 3*time.Second)
	d.playing(t)

	// past the bridge every viewer ends and the channel stops
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]int{"bridge_minutes": 2}, nil); c != http.StatusOK {
		t.Fatalf("bridge: %d", c)
	}
	waitUntil(t, "the shorter bridge on the server", 5*time.Second, func() bool {
		st := first.a.Status().Link
		return st != nil && st.BridgeSeconds == 2
	})
	takeAway()
	went := time.Now()
	d.waitEnded(t, 10*time.Second)
	if took := time.Since(went); took < time.Second {
		t.Fatalf("the viewer ended %s after the servers noticed, bridge 2 s", took)
	}
	waitUntil(t, "the channel stopped", 5*time.Second, func() bool { return first.a.Status().ChannelsRunning == 0 })
	r.down.Store(false)
	waitUntil(t, "servers back again", 30*time.Second, func() bool {
		s := r.servers()
		return s[lb1.id].Connected && s[lb2.id].Connected
	})
	// the first server takes viewers again once its report is fresh and the
	// channel starts again (a probe line without a limit, so u2's stays free)
	probe := r.line("e2eprobe", "probe-pass", 0)
	waitUntil(t, "the first server plays again", 20*time.Second, func() bool {
		code, loc := r.panelPlay(probe.Username, "probe-pass", ch, "127.0.0.1")
		if code != http.StatusFound || !strings.Contains(loc, "//"+first.v4+"/") {
			return false
		}
		resp, err := http.Get(loc)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	d = viewerOn(u2.Username, "away-pass", "127.0.0.1")

	// cancel server: it stops at once and may not come back
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/servers/%d/cancel", first.id), nil, nil); c != http.StatusNoContent {
		t.Fatalf("cancel: %d", c)
	}
	d.waitEnded(t, 3*time.Second)
	waitUntil(t, "the cancelled server is away", 10*time.Second, func() bool { return !r.servers()[first.id].Connected })
	if st := first.a.Status().Link; st == nil || st.State != "cancelled" {
		t.Fatalf("cancelled server's link: %+v", st)
	}
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/servers/%d/code", first.id), nil, nil); c != http.StatusConflict {
		t.Fatalf("a code for a cancelled server: %d", c)
	}
	code, loc = r.panelPlay(u2.Username, "away-pass", ch, "127.0.0.1")
	if code != http.StatusFound || !strings.Contains(loc, "//"+other.v4+"/") {
		t.Fatalf("after the cancel the other server takes the viewers: %d %q", code, loc)
	}
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/servers/%d", first.id), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
}

// TestPanelAsMainChannelAccess: a line that loses a channel (its bouquet no
// longer has it, or the channel becomes adult for a line that hides adult
// channels) has its sessions on that channel closed on the stream server;
// its other sessions play on (#50).
func TestPanelAsMainChannelAccess(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("e2e-access-%d", time.Now().UnixNano()%1e9)
	pool := r.st.Pool()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(r.ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var chA, chB int64
	for i, ch := range []*int64{&chA, &chB} {
		name := fmt.Sprintf("%s-%d", slug, i)
		if err := pool.QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
			name, src.URL).Scan(ch); err != nil {
			t.Fatal(err)
		}
	}
	var bq, cat int
	if err := pool.QueryRow(r.ctx, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, slug).Scan(&bq); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(r.ctx, `INSERT INTO categories (name, is_adult) VALUES ($1, true) RETURNING id`, slug).Scan(&cat); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE id = ANY($1)`, []int64{chA, chB})
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE id = $1`, bq)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id = $1`, cat)
	})
	exec(`INSERT INTO bouquet_streams (bouquet_id, stream_id) VALUES ($1, $2), ($1, $3)`, bq, chA, chB)

	lb := r.addServer("one")
	waitUntil(t, "the server connected with both channels", 10*time.Second, func() bool {
		if !r.servers()[lb.id].Connected {
			return false
		}
		n := 0
		for _, c := range lb.a.Status().Channels {
			if c.ID == fmt.Sprintf("c%d", chA) || c.ID == fmt.Sprintf("c%d", chB) {
				n++
			}
		}
		return n == 2
	})
	u := r.line("e2eaccess", "access-pass", 0)
	exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, bq)
	play := func(ch int64, ip string) *viewer {
		t.Helper()
		code, loc := r.panelPlay(u.Username, "access-pass", ch, ip)
		if code != http.StatusFound {
			t.Fatalf("panel, channel %d: %d", ch, code)
		}
		return r.play(loc, ip == "::1")
	}
	a := play(chA, "127.0.0.1")
	b := play(chB, "::1")

	// the bouquet loses channel B: its session closes, A plays on
	exec(`DELETE FROM bouquet_streams WHERE bouquet_id = $1 AND stream_id = $2`, bq, chB)
	b.waitEnded(t, 10*time.Second)
	a.playing(t)

	// channel A becomes adult and the line hides adult channels
	exec(`INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2)`, chA, cat)
	// a build (A is older than its guard for new sessions, as B was): adult,
	// but the line shows adult channels
	if err := r.e.Build(r.ctx); err != nil {
		t.Fatal(err)
	}
	a.playing(t)
	exec(`UPDATE users SET adult_mode = 'hide' WHERE id = $1`, u.ID)
	a.waitEnded(t, 10*time.Second)
}
