package streamlink

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/letsencrypt/pebble/v2/ca"
	pebbledb "github.com/letsencrypt/pebble/v2/db"
	"github.com/letsencrypt/pebble/v2/va"
	"github.com/letsencrypt/pebble/v2/wfe"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
)

func TestNormalizeDomains(t *testing.T) {
	got, err := NormalizeDomains([]string{" Play.Example.com., lb1.example.com", "play.example.com"})
	if err != nil || strings.Join(got, " ") != "play.example.com lb1.example.com" {
		t.Fatalf("got %v %v", got, err)
	}
	if got, err := NormalizeDomains(nil); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
	for _, bad := range []string{"*.example.com", "192.0.2.1", "::1", "a..b", "-a.example.com", "a_b.example.com", "example.123", strings.Repeat("a", 64) + ".com"} {
		if _, err := NormalizeDomains([]string{bad}); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

// pebble runs Let's Encrypt's test CA in process (as internal/engine/certs'
// tests do); its validator asks 127.0.0.1:httpPort for every HTTP-01 answer.
func pebble(t *testing.T, httpPort int) *httptest.Server {
	t.Helper()
	t.Setenv("PEBBLE_VA_NOSLEEP", "1")
	logger := log.New(io.Discard, "", 0)
	store := pebbledb.NewMemoryStore()
	authority := ca.New(logger, store, "", "ecdsa", 0, 1, map[string]ca.Profile{"default": {Description: "test", ValidityPeriod: 0}})
	validator := va.New(logger, httpPort, 0, false, "", store)
	front := wfe.New(logger, store, validator, authority, nil, false, false, 0, 0)
	srv := httptest.NewTLSServer(front.Handler())
	t.Cleanup(srv.Close)
	return srv
}

// certLB is a stream server with its port-80 and TLS play listeners.
type certLB struct {
	id      uint32
	lb      *agent.LB
	httpAt  string       // its port 80 (challenge answers)
	tlsAt   string       // its play listener
	answers atomic.Int32 // challenge answers it served
}

// listenBoth listens on 127.0.0.1 and, with the same port, on ::1
// ("localhost" may resolve to either).
func listenBoth(t *testing.T) []net.Listener {
	t.Helper()
	ln := listen(t, "127.0.0.1:0")
	out := []net.Listener{ln}
	if ln6, err := net.Listen("tcp", "[::1]:"+strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)); err == nil {
		out = append(out, ln6)
	}
	return out
}

// addCertLB makes a server on the admin API, enrolls an agent in LB mode
// and serves its port-80 handler on http and its play listener over TLS.
func (r *rig) addCertLB(name string, http80 []net.Listener) *certLB {
	r.t.Helper()
	return r.addCertLBAt(name, http80, "https://localhost", []string{"localhost"})
}

// addCertLBAt is addCertLB with its play address and the names a
// certificate must cover (none: any).
func (r *rig) addCertLBAt(name string, http80 []net.Listener, playURL string, names []string) *certLB {
	t := r.t
	t.Helper()
	var out struct {
		Server Server `json:"server"`
		Code   string `json:"code"`
	}
	if c := r.call("POST", "/api/admin/engine/servers", map[string]any{"name": name, "play_url": playURL}, &out); c != http.StatusCreated {
		t.Fatalf("create server: %d", c)
	}
	state := t.TempDir()
	id, err := uplink.Enroll(r.ctx, r.e.LinkURL()+"/lb/v1/enroll", out.Code, state)
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := agent.New(agent.Config{BufferBudgetMB: 64, HLS: agent.HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, quiet)
	lb, err := a.EnableLB(agent.LBOptions{Identity: id, CertDir: state + "/play", PlayNames: names,
		ReportEvery: 100 * time.Millisecond, Silence: linkSilence, Tick: 20 * time.Millisecond, Version: "test-agent",
		Policy: uplink.Policy{Unreachable: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	c := &certLB{id: id.LB, lb: lb, httpAt: http80[0].Addr().String()}
	ch := lb.HTTPHandler()
	h80 := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		rec := httptest.NewRecorder()
		ch.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK && strings.HasPrefix(req.URL.Path, "/.well-known/acme-challenge/") {
			c.answers.Add(1)
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	})}
	for _, ln := range http80 {
		go h80.Serve(ln)
	}
	tlsLn := listen(t, "127.0.0.1:0")
	play := lb.PlayServer("")
	go play.Serve(tls.NewListener(tlsLn, play.TLSConfig))
	c.tlsAt = tlsLn.Addr().String()
	ctx, cancel := context.WithCancel(r.ctx)
	t.Cleanup(func() { cancel(); h80.Close(); play.Close(); a.Close() })
	go lb.Run(ctx)
	waitUntil(t, name+" connected", 10*time.Second, func() bool { return r.servers()[c.id].Connected })
	return c
}

// served is the leaf certificate c's play listener serves (nil: none).
func (c *certLB) served() []byte {
	conn, err := tls.Dial("tcp", c.tlsAt, &tls.Config{ServerName: "localhost", InsecureSkipVerify: true})
	if err != nil {
		return nil
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0].Raw
}

type alarms struct {
	mu  sync.Mutex
	evs []alert.Event
}

func (a *alarms) Notify(ev alert.Event) {
	a.mu.Lock()
	a.evs = append(a.evs, ev)
	a.mu.Unlock()
}

func (a *alarms) keys() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, ev := range a.evs {
		out = append(out, ev.Key+"/"+ev.Level)
	}
	return out
}

// The panel obtains the play certificate from Pebble through two stream
// servers: every challenge answer goes to both and the panel checks both
// serve it before the CA asks; the certificate is stored with its key
// sealed and served on both servers' TLS listeners; a server that connects
// later gets it at once.
func TestPlayCertificateThroughServers(t *testing.T) {
	http1, http2 := listenBoth(t), listenBoth(t)
	acmeSrv := pebble(t, http1[0].Addr().(*net.TCPAddr).Port) // the CA asks server 1 (round-robin DNS picked it)
	addrs := &sync.Map{}
	note := &alarms{}
	r := newRig(t, func(o *Options) {
		o.ACMEDirectory, o.ACMEHTTPClient, o.Notify = acmeSrv.URL+"/dir", acmeSrv.Client(), note
		o.ChallengeAddr = func(lb uint32) string {
			if a, ok := addrs.Load(lb); ok {
				return a.(string)
			}
			return ""
		}
	})
	lb1 := r.addCertLB("lb1", http1)
	lb2 := r.addCertLB("lb2", http2)
	addrs.Store(lb1.id, lb1.httpAt)
	addrs.Store(lb2.id, lb2.httpAt)

	var st CertStatus
	if c := r.call("PUT", "/api/admin/engine/certificate", map[string]any{"domains": []string{"*.example.com"}, "ca": CALetsEncrypt}, nil); c != http.StatusBadRequest {
		t.Fatalf("a wildcard: %d", c)
	}
	if c := r.call("PUT", "/api/admin/engine/certificate", map[string]any{"domains": []string{"localhost"}, "ca": CALetsEncrypt}, &st); c != http.StatusOK {
		t.Fatalf("set the play domain: %d", c)
	}
	waitUntil(t, "the certificate", 60*time.Second, func() bool { return r.e.PlayCert() != nil })
	chain := r.e.PlayCert()
	leaf, err := leafOf(chain)
	if err != nil || leaf.VerifyHostname("localhost") != nil {
		t.Fatalf("leaf: %v", err)
	}
	// the answer reached both servers and both served it (the panel's check
	// on both, the CA's on server 1), and it is gone again
	if lb1.answers.Load() < 2 || lb2.answers.Load() < 1 {
		t.Fatalf("answers served: lb1 %d, lb2 %d", lb1.answers.Load(), lb2.answers.Load())
	}
	r.e.certMu.Lock()
	left := len(r.e.cs.chals)
	r.e.certMu.Unlock()
	if left != 0 {
		t.Fatal("challenge answers left behind")
	}
	// stored with the key sealed
	sealed, _ := r.e.d.setting(r.ctx, settingPlayKey, "")
	if sealed == "" || strings.Contains(sealed, "PRIVATE KEY") {
		t.Fatalf("stored key: %q", sealed)
	}
	if key, err := r.box.Open(sealed); err != nil || !strings.Contains(key, "PRIVATE KEY") {
		t.Fatalf("open the stored key: %v", err)
	}
	if acct, _ := r.e.d.setting(r.ctx, settingACMEAccount, ""); acct == "" || strings.Contains(acct, "PRIVATE KEY") {
		t.Fatal("account key not stored sealed")
	}
	// both servers serve it on their TLS listener
	for _, l := range []*certLB{lb1, lb2} {
		waitUntil(t, "certificate served", 10*time.Second, func() bool { return bytes.Equal(l.served(), leaf.Raw) })
	}
	st = r.certStatus()
	if st.State != "ok" || st.NotAfter == nil || !st.NotAfter.Equal(leaf.NotAfter) || st.LastError != "" {
		t.Fatalf("status: %+v", st)
	}
	// a server that connects later gets the stored certificate at once
	http3 := listenBoth(t)
	lb3 := r.addCertLB("lb3", http3)
	addrs.Store(lb3.id, lb3.httpAt)
	waitUntil(t, "certificate on the new server", 10*time.Second, func() bool { return bytes.Equal(lb3.served(), leaf.Raw) })
	// a server whose stream dropped while a new certificate was saved gets
	// it when it is back
	r.down.Store(true)
	r.e.hub.Drop(lb1.id)
	waitUntil(t, "lb1 away", 10*time.Second, func() bool { return !r.servers()[lb1.id].Connected })
	newCert, newKey := selfSigned(t, "localhost")
	r.e.certMu.Lock()
	gen, dir, domains := r.e.cs.gen, r.e.cs.dir, r.e.cs.domains
	r.e.certMu.Unlock()
	if err := r.e.savePlayCert(gen-1, dir, domains, newCert, newKey); err == nil {
		t.Fatal("a renewal for older settings saved its certificate")
	}
	if err := r.e.savePlayCert(gen, dir, domains, newCert, newKey); err != nil {
		t.Fatal(err)
	}
	newLeaf, _ := leafOf(newCert)
	waitUntil(t, "new certificate on lb2", 10*time.Second, func() bool { return bytes.Equal(lb2.served(), newLeaf.Raw) })
	if bytes.Equal(lb1.served(), newLeaf.Raw) {
		t.Fatal("lb1 got it while away")
	}
	r.down.Store(false)
	waitUntil(t, "new certificate on lb1 after its reconnect", 10*time.Second, func() bool { return bytes.Equal(lb1.served(), newLeaf.Raw) })
	if k := note.keys(); len(k) != 0 {
		t.Fatalf("alerts: %v", k)
	}
	chain = newCert

	// a panel started anew loads it from the database
	if err := r.e.loadPlayCert(r.ctx); err != nil || !bytes.Equal(r.e.PlayCert(), chain) {
		t.Fatalf("reload: %v", err)
	}
}

func (r *rig) certStatus() CertStatus {
	r.t.Helper()
	var out struct {
		Certificate CertStatus `json:"certificate"`
	}
	if c := r.call("GET", "/api/admin/engine", nil, &out); c != http.StatusOK {
		r.t.Fatalf("overview: %d", c)
	}
	return out.Certificate
}

// Renewing fails (the CA cannot be reached) without a certificate: the
// alarm goes out and the page shows the error.
func TestPlayCertificateAlarm(t *testing.T) {
	note := &alarms{}
	dead := listen(t, "127.0.0.1:0")
	deadURL := "http://" + dead.Addr().String() + "/dir"
	dead.Close()
	r := newRig(t, func(o *Options) {
		o.ACMEDirectory, o.Notify = deadURL, note
		o.ChallengeAddr = func(uint32) string { return "" }
	})
	// no server connected: it waits, no alarm
	if c := r.call("PUT", "/api/admin/engine/certificate", map[string]any{"domains": []string{"play.example.com"}, "ca": CAStaging}, nil); c != http.StatusOK {
		t.Fatalf("set the play domain: %d", c)
	}
	waitUntil(t, "waiting", 5*time.Second, func() bool { return r.certStatus().State == "waiting" })
	if k := note.keys(); len(k) != 0 {
		t.Fatalf("alerts without a server: %v", k)
	}
	r.addCertLB("lb1", listenBoth(t)) // its connect starts the attempt
	waitUntil(t, "the alarm", 30*time.Second, func() bool { return len(note.keys()) > 0 })
	if k := note.keys(); k[0] != "notify.play_cert_failed/"+alert.LevelCritical {
		t.Fatalf("alerts: %v", k)
	}
	note.mu.Lock()
	ev := note.evs[0]
	note.mu.Unlock()
	if ev.Type != alert.TypeHealth || ev.Args["domain"] != "play.example.com" || ev.Args["days"] != "0" || ev.Args["error"] == "" {
		t.Fatalf("alarm: %+v", ev)
	}
	st := r.certStatus()
	if st.State != "failed" || st.LastError == "" || st.LastAttempt == nil || st.NotAfter != nil || st.CA != CAStaging || !st.CustomCA {
		t.Fatalf("status: %+v", st)
	}
}

// selfSigned makes a certificate and key (PEM) for name, valid for 90 days.
func selfSigned(t *testing.T, name string) (certPEM, keyPEM []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(90 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalPKCS8PrivateKey(k)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd})
}

// A server that cannot be checked: the attempt fails, the answer is taken
// back from every server and nothing is left pending.
func TestPlayCertificatePublishFails(t *testing.T) {
	http1 := listenBoth(t)
	acmeSrv := pebble(t, http1[0].Addr().(*net.TCPAddr).Port)
	note := &alarms{}
	r := newRig(t, func(o *Options) {
		o.ACMEDirectory, o.ACMEHTTPClient, o.Notify = acmeSrv.URL+"/dir", acmeSrv.Client(), note
		o.ChallengeAddr = func(uint32) string { return "" } // its port 80 is not known
	})
	r.addCertLB("lb1", http1)
	if c := r.call("PUT", "/api/admin/engine/certificate", map[string]any{"domains": []string{"localhost"}, "ca": CALetsEncrypt}, nil); c != http.StatusOK {
		t.Fatalf("set the play domain: %d", c)
	}
	waitUntil(t, "the failure", 30*time.Second, func() bool { return r.certStatus().State == "failed" })
	if st := r.certStatus(); !strings.Contains(st.LastError, "address") {
		t.Fatalf("status: %+v", st)
	}
	r.e.certMu.Lock()
	left := len(r.e.cs.chals)
	r.e.certMu.Unlock()
	if left != 0 || r.e.PlayCert() != nil {
		t.Fatalf("%d answers left, certificate %v", left, r.e.PlayCert() != nil)
	}
	waitUntil(t, "the alarm", 5*time.Second, func() bool { return len(note.keys()) > 0 })
}
