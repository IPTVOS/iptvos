package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// testMain is an in-process Main: link CA, enrollment, hub with a
// registry, and the key that signs viewer tokens.
type testMain struct {
	ca      *uplink.CA
	pub     ed25519.PublicKey
	key     ed25519.PrivateKey
	hub     *uplink.Hub
	enroll  *uplink.Enroller
	enrollS *httptest.Server
	linkS   *httptest.Server
	down    atomic.Bool // the control stream is refused (Main "away"); reports still get through

	mu      sync.Mutex
	hmac    map[uint32][]byte
	reports []uplink.Report
}

type allowLBs struct{}

func (allowLBs) Allowed(uint32, *x509.Certificate) bool { return true }

func newTestMain(t *testing.T) *testMain {
	t.Helper()
	ca, err := uplink.NewCA("test link ca")
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	srv, err := ca.ServerCert([]string{"127.0.0.1"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	m := &testMain{ca: ca, pub: pub, key: key, hmac: map[uint32][]byte{}}
	m.hub = &uplink.Hub{CA: ca, Registry: allowLBs{}, Ping: 100 * time.Millisecond, OnReport: func(r uplink.Report) {
		m.mu.Lock()
		m.reports = append(m.reports, r)
		m.mu.Unlock()
	}}
	link := m.hub.Handler()
	m.linkS = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.down.Load() && r.URL.Path == "/lb/v1/control" {
			http.Error(w, "away", http.StatusServiceUnavailable)
			return
		}
		link.ServeHTTP(w, r)
	}))
	m.linkS.TLS = m.hub.TLSConfig(srv)
	m.linkS.StartTLS()
	t.Cleanup(m.linkS.Close)
	m.enroll = &uplink.Enroller{CA: ca, TokenKey: pub, MainURL: m.linkS.URL, Store: func(lb uint32, _ *x509.Certificate, hk []byte) error {
		m.mu.Lock()
		m.hmac[lb] = hk
		m.mu.Unlock()
		return nil
	}}
	m.enrollS = httptest.NewUnstartedServer(m.enroll)
	m.enrollS.TLS = &tls.Config{Certificates: []tls.Certificate{srv}}
	m.enrollS.StartTLS()
	t.Cleanup(m.enrollS.Close)
	return m
}

// goAway makes Main unreachable: the stream ends and reconnects are refused.
func (m *testMain) goAway(lb uint32) {
	m.down.Store(true)
	m.hub.Drop(lb)
}

var nonce atomic.Uint64

func (m *testMain) token(lb uint32, line, ch uint64, ip string, archive ...bool) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return access.Sign(m.key, access.Claims{Archive: len(archive) > 0, Line: line, Channel: ch, LB: lb, IP: netip.MustParseAddr(ip),
		Expires: time.Now().Add(access.TokenTTL).Truncate(time.Millisecond), Nonce: binary.BigEndian.Uint64(b[:]) ^ nonce.Add(1)})
}

func (m *testMain) lastReport(lb uint32) (uplink.Report, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.reports) - 1; i >= 0; i-- {
		if m.reports[i].LB == lb {
			return m.reports[i], true
		}
	}
	return uplink.Report{}, false
}

type lbRig struct {
	m   *testMain
	a   *Agent
	lb  *LB
	srv *httptest.Server
	id  uint32
}

const testNum = 101 // the test channel's num

// newLBRig enrolls LB lbID with m and runs an agent in LB mode with one
// test-pattern channel ("demo", num 101).
// before changes the agent while nothing of it runs yet.
func newLBRig(t *testing.T, m *testMain, lbID uint32, p uplink.Policy, before ...func(*Agent)) *lbRig {
	t.Helper()
	state := t.TempDir()
	id, err := uplink.Enroll(context.Background(), m.enrollS.URL, m.enroll.NewCode(lbID), state)
	if err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()},
		Channels: []channel.Config{{ID: "demo", Num: testNum, Sources: []source.Spec{{URL: src.URL}}}}}, channel.Timing{}, nil)
	a.HLSOptions.MinSegment = 250 * time.Millisecond
	for _, f := range before {
		f(a)
	}
	lb, err := a.EnableLB(LBOptions{Identity: id, CertDir: state + "/play", PlayNames: []string{"play.test"},
		Policy: p, ReportEvery: 100 * time.Millisecond, Tick: 20 * time.Millisecond, Version: "test-1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { cancel(); srv.Close(); a.Close() })
	go lb.Run(ctx)
	return &lbRig{m: m, a: a, lb: lb, srv: srv, id: lbID}
}

func waitUntil(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(slack * d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func status(t *testing.T, u string) int {
	t.Helper()
	resp, _ := get(t, noRedirect, u)
	return resp.StatusCode
}

// viewer is an MPEG-TS viewer that keeps reading in the background.
type viewer struct {
	sid    string
	cancel context.CancelFunc
	ended  chan error
	bytes  atomic.Int64
}

// play opens an MPEG-TS viewer at u (following the redirect to the
// session), checks the first packets and keeps reading.
func play(t *testing.T, u string) *viewer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "video/mp2t" {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		t.Fatalf("%s: %d %s", u, resp.StatusCode, b)
	}
	buf := make([]byte, 100*ts.PacketSize)
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		cancel()
		t.Fatal(err)
	}
	if _, err := tstest.Check(buf, norm.OutFirstPID, 0x1B); err != nil {
		cancel()
		t.Fatal(err)
	}
	v := &viewer{sid: resp.Request.URL.Query().Get("s"), cancel: cancel, ended: make(chan error, 1)}
	go func() {
		defer resp.Body.Close()
		b := make([]byte, 32*1024)
		for {
			n, err := resp.Body.Read(b)
			v.bytes.Add(int64(n))
			if err != nil {
				v.ended <- err
				return
			}
		}
	}()
	t.Cleanup(cancel)
	return v
}

// slack is how much longer than on an idle machine the tests of this package
// wait for something to happen before they give up: the full CI runs beside
// other work, with the race detector.
const slack = 4

func (v *viewer) waitEnded(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case <-v.ended:
	case <-time.After(slack * within):
		t.Fatalf("viewer %s still playing", v.sid)
	}
}

func (v *viewer) stillPlaying(t *testing.T) {
	t.Helper()
	select {
	case err := <-v.ended:
		t.Fatalf("viewer %s ended: %v", v.sid, err)
	default:
	}
}

func connected(r *lbRig) func() bool { return func() bool { return r.lb.decide().Connected } }

func TestLBNeverConnectedAdmitsNobody(t *testing.T) {
	m := newTestMain(t)
	m.down.Store(true)
	r := newLBRig(t, m, 3, uplink.Policy{})
	time.Sleep(200 * time.Millisecond)
	if c := status(t, r.srv.URL+"/live/101.ts?t="+m.token(3, 1, testNum, "127.0.0.1")); c != http.StatusServiceUnavailable {
		t.Fatalf("never reached Main: %d", c)
	}
	if v := r.a.Status().Link; v == nil || v.State != "never connected" {
		t.Fatalf("link %+v", v)
	}
	// standalone routes keep working: status, metrics
	if c := status(t, r.srv.URL+"/status.json"); c != 200 {
		t.Fatal(c)
	}
	m.down.Store(false)
	waitUntil(t, "connected", 5*time.Second, connected(r))
	play(t, r.srv.URL+"/live/101.ts?t="+m.token(3, 1, testNum, "127.0.0.1")).cancel()
}

func TestLBTokensSessionsRevokeAndReports(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	base := r.srv.URL

	// TS with a token: redirected to its session, then played
	tok := m.token(7, 5, testNum, "127.0.0.1")
	resp, _ := get(t, noRedirect, base+"/live/101.ts?t="+tok)
	if resp.StatusCode != http.StatusFound || !strings.Contains(resp.Header.Get("Location"), "101.ts?s=") {
		t.Fatalf("token: %d %v", resp.StatusCode, resp.Header)
	}
	sid := strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1]
	v1 := play(t, base+"/live/101.ts?s="+sid)
	if c := status(t, base+"/live/101.ts?t="+tok); c != http.StatusForbidden {
		t.Fatalf("replayed token: %d", c)
	}
	if c := status(t, base+"/live/101.ts?t="+m.token(7, 5, testNum, "10.0.0.1")); c != http.StatusForbidden {
		t.Fatalf("token for another address: %d", c)
	}
	if c := status(t, base+"/live/101.ts?t="+m.token(8, 5, testNum, "127.0.0.1")); c != http.StatusForbidden {
		t.Fatalf("token for another LB: %d", c)
	}
	if c := status(t, base+"/live/101.ts"); c != http.StatusForbidden {
		t.Fatalf("no token: %d", c)
	}
	if c := status(t, base+"/live/101.ts?s=nosuchsession1"); c != http.StatusForbidden {
		t.Fatalf("unknown session: %d", c)
	}
	if c := status(t, base+"/live/5/5/101.ts"); c != http.StatusForbidden {
		t.Fatalf("line login while Main is there: %d", c)
	}

	// HLS with a token: the master's variant carries the LB session
	_, body := get(t, noRedirect, base+"/live/101.m3u8?t="+m.token(7, 6, testNum, "127.0.0.1"))
	variants, _, _ := uris(body)
	if len(variants) != 1 || !strings.Contains(variants[0], "index.m3u8?s=") {
		t.Fatalf("master:\n%s", body)
	}
	hsid := strings.SplitN(variants[0], "?s=", 2)[1]
	media := resolve(t, base+"/live/101.m3u8", variants[0])
	var segs []string
	waitUntil(t, "segments", 10*time.Second, func() bool {
		resp, body := get(t, noRedirect, media)
		if resp.StatusCode != 200 {
			t.Fatalf("media playlist: %d", resp.StatusCode)
		}
		segs, _, _ = uris(body)
		return len(segs) >= 2
	})
	seg := resolve(t, media, segs[len(segs)-1])
	resp, whole := get(t, noRedirect, seg)
	if resp.StatusCode != 200 || ts.PID(whole) != ts.PIDPAT {
		t.Fatalf("segment: %d", resp.StatusCode)
	}
	resp, part := get(t, noRedirect, seg, "Range", "bytes=188-375")
	if resp.StatusCode != http.StatusPartialContent || len(part) != 188 {
		t.Fatalf("range: %d %d", resp.StatusCode, len(part))
	}
	if c := status(t, strings.Split(seg, "?")[0]); c != http.StatusForbidden {
		t.Fatalf("segment without a session: %d", c)
	}
	if c := status(t, base+"/live/101/index.m3u8"); c != http.StatusForbidden {
		t.Fatalf("media playlist without a session: %d", c)
	}

	// reports: sessions, viewers, version, the LB id from the certificate
	waitUntil(t, "a report with both sessions", 5*time.Second, func() bool {
		rep, ok := m.lastReport(7)
		return ok && len(rep.Sessions) == 2 && rep.AgentVersion == "test-1" && rep.ChannelsRunning == 1 && rep.Viewers == 2
	})

	// revoke line 5: its TS viewer ends, the HLS session of line 6 stays
	m.hub.Send(7, uplink.Message{Type: uplink.MsgRevoke, Revoke: map[uint64]time.Time{5: time.Now()}})
	v1.waitEnded(t, 3*time.Second)
	if c := status(t, base+"/live/101.ts?s="+sid); c != http.StatusForbidden {
		t.Fatalf("revoked session: %d", c)
	}
	if c := status(t, media); c != 200 {
		t.Fatalf("other line's session after the revoke: %d", c)
	}
	// a soft close at a time: the session lives until then
	v2 := play(t, base+"/live/101.ts?t="+m.token(7, 9, testNum, "127.0.0.1"))
	m.hub.Send(7, uplink.Message{Type: uplink.MsgClose, Close: []uplink.SessionClose{{Session: v2.sid, At: time.Now().Add(400 * time.Millisecond)}},
		Revoke: nil})
	time.Sleep(200 * time.Millisecond)
	v2.stillPlaying(t)
	v2.waitEnded(t, 3*time.Second)
	m.hub.Send(7, uplink.Message{Type: uplink.MsgClose, Close: []uplink.SessionClose{{Session: hsid, At: time.Now()}}})
	waitUntil(t, "HLS session closed", 3*time.Second, func() bool { return status(t, media) == http.StatusForbidden })

	var st StatusView
	_, body = get(t, noRedirect, base+"/status.json")
	if err := json.Unmarshal(body, &st); err != nil || st.Link == nil || st.Link.State != "connected" || st.Link.LB != 7 {
		t.Fatalf("status link %+v %v", st.Link, err)
	}
}

// bridge sends lb Main's bridge (the `policy` message, K-251) and waits
// until the agent took it.
func (m *testMain) bridge(t *testing.T, r *lbRig, lb uint32, sec int) {
	t.Helper()
	m.hub.Send(lb, uplink.Message{Type: uplink.MsgPolicy, BridgeSeconds: &sec})
	waitUntil(t, "bridge", 3*time.Second, func() bool { return r.lb.Bridge() == time.Duration(sec)*time.Second })
}

// TestLBMainAwayBridgeThenStop (K-251): without Main the LB admits nobody
// (no token, no line login) and its running viewers play on until the
// bridge ends; then every viewer ends and every channel stops.
func TestLBMainAwayBridgeThenStop(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 4, uplink.Policy{Unreachable: 400 * time.Millisecond})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	if r.lb.Bridge() != uplink.DefaultBridge {
		t.Fatalf("bridge before Main sent one: %s", r.lb.Bridge())
	}
	m.bridge(t, r, 4, 3)
	base := r.srv.URL
	v1 := play(t, base+"/live/101.ts?t="+m.token(4, 1, testNum, "127.0.0.1"))
	fresh := m.token(4, 2, testNum, "127.0.0.1") // issued before Main went away, still valid

	m.goAway(4)
	waitUntil(t, "away", 3*time.Second, func() bool { return r.lb.decide().Bridging })
	if c := status(t, base+"/live/101.ts?t="+fresh); c != http.StatusServiceUnavailable {
		t.Fatalf("a new viewer with a valid token while Main is away: %d", c)
	}
	for _, u := range []string{"/live/u1/p1/101.ts", "/live/u1/p1/101.m3u8", "/movie/u1/p1/5.mp4", "/timeshift/u1/p1/10/1700000000/101.ts"} {
		if c := status(t, base+u); c != http.StatusServiceUnavailable && c != http.StatusNotFound {
			t.Fatalf("line login %s while Main is away: %d", u, c)
		}
	}
	if c := status(t, base+"/live/u1/p1/101.ts"); c != http.StatusServiceUnavailable {
		t.Fatalf("line login while Main is away: %d", c)
	}
	// a reconnect of the running viewer's own session still plays
	if c := status(t, base+"/live/101.m3u8?s="+v1.sid); c == http.StatusServiceUnavailable {
		t.Fatalf("running session refused during the bridge: %d", c)
	}
	if v := r.a.Status().Link; v.State != "away" || v.AwaySince == nil || v.BridgeSeconds != 3 {
		t.Fatalf("link %+v", v)
	}
	v1.stillPlaying(t)
	// the bridge ends: every viewer ends, every channel stops, nobody comes in
	v1.waitEnded(t, 8*time.Second)
	waitUntil(t, "channels stopped", 3*time.Second, func() bool { return r.a.Status().ChannelsRunning == 0 })
	if c := status(t, base+"/live/101.ts?t="+m.token(4, 3, testNum, "127.0.0.1")); c != http.StatusServiceUnavailable {
		t.Fatalf("after the stop: %d", c)
	}
}

// TestLBBridgeZero: a bridge of 0 ends the viewers as soon as Main counts
// as gone.
func TestLBBridgeZero(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 5, uplink.Policy{Unreachable: 300 * time.Millisecond})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	m.bridge(t, r, 5, 0)
	v := play(t, r.srv.URL+"/live/101.ts?t="+m.token(5, 1, testNum, "127.0.0.1"))
	if c := status(t, r.srv.URL+"/live/u1/p1/101.ts"); c != http.StatusForbidden {
		t.Fatalf("line login while Main is there: %d", c)
	}
	m.goAway(5)
	went := time.Now()
	v.waitEnded(t, 3*time.Second)
	if d := time.Since(went); d > 2*time.Second {
		t.Fatalf("viewer ended %s after Main went, bridge 0", d)
	}
	if d := r.lb.decide(); !d.Stop || d.AllowNew {
		t.Fatalf("decision %+v", d)
	}
}

func TestLBCancelStopsEverything(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 6, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	v := play(t, r.srv.URL+"/live/101.ts?t="+m.token(6, 1, testNum, "127.0.0.1"))
	m.hub.Send(6, uplink.Message{Type: uplink.MsgCancel})
	v.waitEnded(t, 3*time.Second)
	waitUntil(t, "channels stopped", 3*time.Second, func() bool { return r.a.Status().ChannelsRunning == 0 })
	if c := status(t, r.srv.URL+"/live/101.ts?t="+m.token(6, 1, testNum, "127.0.0.1")); c != http.StatusServiceUnavailable {
		t.Fatalf("after cancel: %d", c)
	}
	if l := r.a.Status().Link; l.State != "cancelled" {
		t.Fatalf("link %+v", l)
	}
}

func TestLBPlayCertificateAndACME(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))

	certPEM, keyPEM := playCert(t, "play.test")
	m.hub.Send(9, uplink.Message{Type: uplink.MsgCert, CertPEM: certPEM, KeyPEM: keyPEM})
	waitUntil(t, "certificate", 3*time.Second, func() bool { return !r.lb.certs.NotAfter().IsZero() })

	play := r.lb.PlayServer("127.0.0.1:0")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go play.Serve(tls.NewListener(ln, play.TLSConfig))
	t.Cleanup(func() { play.Close() })
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	c := &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "play.test", NextProtos: []string{"h2", "http/1.1"}}}}
	resp, err := c.Get("https://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.TLS == nil || resp.ProtoMajor != 1 {
		t.Fatalf("play TLS: %d %s", resp.StatusCode, resp.Proto)
	}
	if resp, err = c.Get("https://" + ln.Addr().String() + "/status.json"); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status page on the play domain: %d", resp.StatusCode)
	}
	if v := r.a.Status().Link; v.CertNotAfter == nil {
		t.Fatalf("link %+v", v)
	}

	port80 := httptest.NewServer(r.lb.HTTPHandler())
	t.Cleanup(port80.Close)
	m.hub.Send(9, uplink.Message{Type: uplink.MsgACME, ACMEToken: "tok-1", ACMEKeyAuth: "tok-1.thumb"})
	waitUntil(t, "challenge", 3*time.Second, func() bool {
		resp, body := get(t, noRedirect, port80.URL+"/.well-known/acme-challenge/tok-1")
		return resp.StatusCode == 200 && string(body) == "tok-1.thumb"
	})
	m.hub.Send(9, uplink.Message{Type: uplink.MsgACME, ACMEToken: "tok-1"})
	waitUntil(t, "challenge removed", 3*time.Second, func() bool {
		return status(t, port80.URL+"/.well-known/acme-challenge/tok-1") == http.StatusNotFound
	})
	// port 80 serves the viewer routes in plain HTTP, as TLS does (a load
	// balancer without a play domain, players without TLS): no redirect to https
	if c := status(t, port80.URL+"/live/101.ts?t=x"); c != http.StatusForbidden {
		t.Fatalf("port 80, a bad token: %d", c)
	}
	resp, _ = get(t, noRedirect, port80.URL+"/live/101.ts?t="+m.token(9, 5, testNum, "127.0.0.1"))
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || strings.HasPrefix(loc, "https:") || !strings.Contains(loc, "101.ts?s=") {
		t.Fatalf("port 80, a token: %d %s", resp.StatusCode, loc)
	}
	ts, err := http.Get(port80.URL + "/live/101.ts?s=" + strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1])
	if err != nil {
		t.Fatal(err)
	}
	pkt := make([]byte, 188)
	_, err = io.ReadFull(ts.Body, pkt)
	ts.Body.Close()
	if ts.StatusCode != 200 || ts.Header.Get("Content-Type") != "video/mp2t" || err != nil || pkt[0] != 0x47 {
		t.Fatalf("port 80, the stream: %d %s %v", ts.StatusCode, ts.Header.Get("Content-Type"), err)
	}
	if c := status(t, port80.URL+"/relay/v1/101.ts"); c != http.StatusForbidden {
		t.Fatalf("port 80, the relay without a link certificate: %d", c)
	}
	// 404: this rig has no VOD library; with one, 403 without TLS (serveVODOrigin)
	if c := status(t, port80.URL+vodOriginPrefix+"x"); c != http.StatusForbidden && c != http.StatusNotFound {
		t.Fatalf("port 80, the VOD origin without a link certificate: %d", c)
	}
	if c := status(t, port80.URL+"/status"); c != http.StatusNotFound {
		t.Fatalf("port 80 other path: %d", c)
	}
}

func TestStandaloneHasNoLineLogin(t *testing.T) {
	a := New(Config{Channels: []channel.Config{{ID: "demo", Num: testNum, Sources: []source.Spec{{URL: "http://127.0.0.1:1/x.ts"}}}}}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	if c := status(t, srv.URL+"/live/u/p/101.ts"); c != http.StatusNotFound {
		t.Fatalf("line login standalone: %d", c)
	}
	if c := status(t, srv.URL+"/live/101.ts"); c != http.StatusNotFound {
		t.Fatalf("numeric id standalone: %d", c)
	}
	if a.Status().Link != nil {
		t.Fatal("link view without LB mode")
	}
}

func playCert(t *testing.T, name string) ([]byte, []byte) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(90 * 24 * time.Hour), DNSNames: []string{name}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalPKCS8PrivateKey(k)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd})
}

func TestLBRevokeTimingAndOneFormatPerSession(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 11, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	base := r.srv.URL

	// an HLS session cannot also carry MPEG-TS
	_, body := get(t, noRedirect, base+"/live/101.m3u8?t="+m.token(11, 3, testNum, "127.0.0.1"))
	variants, _, _ := uris(body)
	if len(variants) != 1 {
		t.Fatalf("master:\n%s", body)
	}
	hsid := strings.SplitN(variants[0], "?s=", 2)[1]
	if c := status(t, base+"/live/101.ts?s="+hsid); c != http.StatusForbidden {
		t.Fatalf("TS on an HLS session: %d", c)
	}
	v := play(t, base+"/live/101.ts?t="+m.token(11, 4, testNum, "127.0.0.1"))
	if c := status(t, base+"/live/101/index.m3u8?s="+v.sid); c != http.StatusForbidden {
		t.Fatalf("HLS on a TS session: %d", c)
	}

	// a revocation from before the session's token does not close it, also
	// when it is repeated; one from after it does, however late it comes
	m.hub.Send(11, uplink.Message{Type: uplink.MsgRevoke, Revoke: map[uint64]time.Time{4: time.Now().Add(-10 * time.Second)}})
	time.Sleep(300 * time.Millisecond)
	if r.lb.sess.SessionNonce(v.sid) == 0 {
		t.Fatal("a viewer who came back is cut off")
	}
	at := time.Now()
	m.hub.Send(11, uplink.Message{Type: uplink.MsgRevoke, Revoke: map[uint64]time.Time{4: at}})
	v.waitEnded(t, 3*time.Second)
	old := map[uint64]time.Time{3: time.Now().Add(-time.Hour)}
	m.hub.Send(11, uplink.Message{Type: uplink.MsgRevoke, Revoke: old})
	time.Sleep(300 * time.Millisecond)
	if c := status(t, base+"/live/101/index.m3u8?s="+hsid); c != http.StatusOK {
		t.Fatalf("session closed by an old revocation: %d", c)
	}
}
