package uplink

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type allowAll struct{ denied atomic.Uint32 }

func (a *allowAll) Allowed(lb uint32, _ *x509.Certificate) bool { return a.denied.Load() != lb }

type rig struct {
	ca      *CA
	enroll  *Enroller
	hub     *Hub
	reg     *allowAll
	enrollS *httptest.Server
	linkS   *httptest.Server
	stored  map[uint32][]byte
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ca, err := NewCA("test link ca")
	if err != nil {
		t.Fatal(err)
	}
	tokenPub, _, _ := ed25519.GenerateKey(nil)
	srvCert, err := ca.ServerCert([]string{"127.0.0.1"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{ca: ca, reg: &allowAll{}, stored: map[uint32][]byte{}}
	var mu sync.Mutex
	r.hub = &Hub{CA: ca, Registry: r.reg, Ping: 200 * time.Millisecond}
	r.linkS = httptest.NewUnstartedServer(r.hub.Handler())
	r.linkS.TLS = r.hub.TLSConfig(srvCert)
	r.linkS.StartTLS()
	t.Cleanup(r.linkS.Close)
	r.enroll = &Enroller{CA: ca, TokenKey: tokenPub, MainURL: r.linkS.URL, Store: func(lb uint32, _ *x509.Certificate, hk []byte) error {
		mu.Lock()
		r.stored[lb] = hk
		mu.Unlock()
		return nil
	}}
	r.enrollS = httptest.NewUnstartedServer(r.enroll)
	r.enrollS.TLS = &tls.Config{Certificates: []tls.Certificate{srvCert}}
	r.enrollS.StartTLS()
	t.Cleanup(r.enrollS.Close)
	return r
}

func TestEnrollConnectReportAndCancel(t *testing.T) {
	r := newRig(t)
	code := r.enroll.NewCode(7)
	dir := t.TempDir()
	id, err := Enroll(context.Background(), r.enrollS.URL, code, dir)
	if err != nil {
		t.Fatal(err)
	}
	if id.LB != 7 || len(id.HMACKey) != 32 || string(r.stored[7]) != string(id.HMACKey) {
		t.Fatalf("identity %+v", id)
	}
	for _, f := range []string{"key.pem", "cert.pem", "ca.pem", "bundle.json"} {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", f, st.Mode(), err)
		}
	}
	if _, err := Enroll(context.Background(), r.enrollS.URL, code, t.TempDir()); err == nil {
		t.Fatal("a code was used twice")
	}

	var got []Message
	var mu sync.Mutex
	reports := make(chan Report, 10)
	r.hub.OnReport = func(rep Report) { reports <- rep }
	c := &Client{ID: id, ReportEvery: 200 * time.Millisecond,
		OnMessage: func(m Message) { mu.Lock(); got = append(got, m); mu.Unlock() },
		Report:    func() Report { return Report{LB: 999, Viewers: 3} }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	waitFor(t, "connected", func() bool { return len(r.hub.Connected()) == 1 })
	// Main counts it as connected before the answer is back at the server
	waitFor(t, "a contact", func() bool { return !c.LastContact().IsZero() })
	rep := <-reports
	if rep.LB != 7 || rep.Viewers != 3 {
		t.Fatalf("report %+v: the certificate must decide the LB id", rep)
	}
	if !r.hub.Send(7, Message{Type: MsgRevoke, Revoke: map[uint64]time.Time{5: time.Now()}}) {
		t.Fatal("send failed")
	}
	r.hub.Send(7, Message{Type: MsgCancel})
	waitFor(t, "messages", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 2 })
	if !c.Cancelled() || got[0].Revoke[5].IsZero() {
		t.Fatalf("cancel %v messages %+v", c.Cancelled(), got)
	}
}

func TestWrongMainIsRefusedAtEnrollment(t *testing.T) {
	r := newRig(t)
	other := newRig(t)
	code := r.enroll.NewCode(1)
	// the code names r's CA; other's server must not get the LB's enrollment
	if _, err := Enroll(context.Background(), other.enrollS.URL, code, t.TempDir()); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("enrolled with the wrong Main: %v", err)
	}
	if _, err := Enroll(context.Background(), r.enrollS.URL, "nonsense", t.TempDir()); err == nil {
		t.Fatal("malformed code accepted")
	}
}

func TestRevokedLBAndForeignCertificateRefused(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(4), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.reg.denied.Store(4)
	c := &Client{ID: id}
	c.init()
	resp, err := c.http.Get(r.linkS.URL + "/lb/v1/control")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("revoked LB got %d", resp.StatusCode)
	}
	// a certificate from another CA does not even get through TLS
	other := newRig(t)
	id2, err := Enroll(context.Background(), other.enrollS.URL, other.enroll.NewCode(4), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id2.CAs = id.CAs // trust r's server, present other's client certificate
	c2 := &Client{ID: id2}
	c2.init()
	if resp, err := c2.http.Get(r.linkS.URL + "/lb/v1/control"); err == nil {
		resp.Body.Close()
		t.Fatalf("foreign certificate accepted: %d", resp.StatusCode)
	}
}

func TestReconnectAfterMainRestart(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(2), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{ID: id, ReportEvery: 100 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	waitFor(t, "connected", func() bool { return len(r.hub.Connected()) == 1 })
	r.hub.Drop(2)
	r.linkS.CloseClientConnections()
	waitFor(t, "reconnected", func() bool { return len(r.hub.Connected()) == 1 })
}

func TestPolicy(t *testing.T) {
	var p Policy
	t0 := time.Unix(10_000, 0)
	cases := []struct {
		name      string
		away      time.Duration
		bridge    time.Duration
		cancelled bool
		never     bool
		want      Decision
	}{
		{"connected", 3 * time.Second, DefaultBridge, false, false, Decision{Connected: true, AllowNew: true}},
		{"cancelled", 0, DefaultBridge, true, false, Decision{Stop: true}},
		{"never reached", 0, DefaultBridge, false, true, Decision{}},
		// K-251: without Main nobody new, ever; running viewers until the bridge ends
		{"away 16 s", 16 * time.Second, DefaultBridge, false, false, Decision{Bridging: true}},
		{"away 5 min", 5 * time.Minute, DefaultBridge, false, false, Decision{Bridging: true}},
		{"away past the bridge", 15*time.Second + DefaultBridge, DefaultBridge, false, false, Decision{Stop: true}},
		{"bridge 0: at once", 15 * time.Second, 0, false, false, Decision{Stop: true}},
		{"bridge 0: still reachable", 14 * time.Second, 0, false, false, Decision{Connected: true, AllowNew: true}},
		{"bridge over the maximum", 15*time.Second + MaxBridge, time.Hour, false, false, Decision{Stop: true}},
		{"negative bridge", 15 * time.Second, -time.Minute, false, false, Decision{Stop: true}},
		{"away 60 min", 60 * time.Minute, DefaultBridge, false, false, Decision{Stop: true}},
	}
	for _, c := range cases {
		last := t0.Add(-c.away)
		if c.never {
			last = time.Time{}
		}
		if got := p.Decide(t0, last, c.cancelled, c.bridge); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestEnrolledLBCannotPoseAsMain(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(7), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// LB 7 serves TLS with its own client certificate chained to Main's CA
	fake := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the fake Main received the enrollment request")
	}))
	fake.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{id.TLS.Certificate[0], r.ca.Cert.Raw}, PrivateKey: id.TLS.PrivateKey}}}
	fake.StartTLS()
	defer fake.Close()
	if _, err := Enroll(context.Background(), fake.URL, r.enroll.NewCode(9), t.TempDir()); err == nil {
		t.Fatal("an LB's client certificate passed as Main's")
	}
}

func TestNoRegistryAdmitsNobody(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(3), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.hub.Registry = nil
	c := &Client{ID: id}
	c.init()
	resp, err := c.http.Get(r.linkS.URL + "/lb/v1/control")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d without a registry", resp.StatusCode)
	}
}

// TestHelloFirst (K-251): a new control stream starts with Hello's
// messages (Main's revocations), before the first ping and OnConnect's.
func TestHelloFirst(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(4), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sec := 120
	r.hub.Hello = func(lb uint32) []Message {
		return []Message{{Type: MsgRevoke, Revoke: map[uint64]time.Time{9: time.Now()}}, {Type: MsgPolicy, BridgeSeconds: &sec}}
	}
	r.hub.OnConnect = func(lb uint32) { r.hub.Send(lb, Message{Type: MsgClose}) }
	c := &Client{ID: id}
	c.init()
	resp, err := c.http.Get(r.linkS.URL + "/lb/v1/control")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	var got []string
	for len(got) < 4 {
		var m Message
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		got = append(got, m.Type)
		if m.Type == MsgPolicy && (m.BridgeSeconds == nil || *m.BridgeSeconds != 120) {
			t.Fatalf("policy %+v", m)
		}
	}
	if strings.Join(got, ",") != "revoke,policy,ping,close" {
		t.Fatalf("order %v", got)
	}
}

// A start that wants a connection of a source proxy waits for Main once: not
// while the link is down, and not again before Main is heard.
func TestSourceProxyWithoutMain(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(5), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.hub.Ping = time.Hour // heard only when it sends something
	var silent atomic.Bool
	r.hub.OnSourceProxy = func(lb uint32, req SourceProxyRequest) (SourceProxyGrant, error) {
		if silent.Load() {
			time.Sleep(3 * time.Second)
		}
		return SourceProxyGrant{ID: req.IDs[0], Conns: 1}, nil
	}
	c := &Client{ID: id, ReportEvery: time.Hour}
	ask := func() (bool, time.Duration) {
		began := time.Now()
		_, err := c.SourceProxy(context.Background(), []int64{1})
		return err == nil, time.Since(began)
	}
	if ok, took := ask(); ok || took > 100*time.Millisecond {
		t.Fatalf("before the link stands: %v after %v", ok, took)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	waitFor(t, "a connection", func() bool { ok, _ := ask(); return ok })
	silent.Store(true)
	if ok, took := ask(); ok || took < time.Second {
		t.Fatalf("Main says nothing: %v after %v", ok, took)
	}
	if ok, took := ask(); ok || took > 100*time.Millisecond {
		t.Fatalf("Main still says nothing: %v after %v", ok, took)
	}
	silent.Store(false)
	r.hub.Send(5, Message{Type: MsgRevoke})
	waitFor(t, "a connection again", func() bool { ok, _ := ask(); return ok })
}
