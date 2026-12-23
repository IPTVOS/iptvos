package certs

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/letsencrypt/pebble/v2/ca"
	"github.com/letsencrypt/pebble/v2/db"
	"github.com/letsencrypt/pebble/v2/va"
	"github.com/letsencrypt/pebble/v2/wfe"
	"golang.org/x/crypto/acme"
)

// pebbleCA runs Let's Encrypt's test CA in-process. Its validator checks the
// HTTP-01 answer on 127.0.0.1:httpPort for real.
func pebbleCA(t *testing.T, httpPort int) *httptest.Server {
	t.Helper()
	t.Setenv("PEBBLE_VA_NOSLEEP", "1")
	logger := log.New(io.Discard, "", 0)
	store := db.NewMemoryStore()
	authority := ca.New(logger, store, "", "ecdsa", 0, 1, map[string]ca.Profile{"default": {Description: "test", ValidityPeriod: 0}})
	validator := va.New(logger, httpPort, 0, false, "", store)
	front := wfe.New(logger, store, validator, authority, nil, false, false, 0, 0)
	srv := httptest.NewTLSServer(front.Handler())
	t.Cleanup(srv.Close)
	return srv
}

// lbServer is an LB's port-80 side: the challenge handler of a store.
func lbServer(t *testing.T, s *Store) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	srv := &http.Server{Handler: s.ChallengeHandler(http.NotFoundHandler())}
	go srv.Serve(ln)
	if ln6, err := net.Listen("tcp", "[::1]:"+strconv.Itoa(port)); err == nil { // "localhost" may resolve to ::1
		go srv.Serve(ln6)
	}
	t.Cleanup(func() { srv.Close() })
	return port
}

func TestObtainThroughLBsAndServe(t *testing.T) {
	// two LBs: Main publishes every answer to both and checks they serve it
	lb1, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lb2, _ := NewStore(t.TempDir())
	lb2.Names = []string{"localhost"}
	port := lbServer(t, lb1) // the CA happens to ask LB 1
	port2 := lbServer(t, lb2)
	acmeSrv := pebbleCA(t, port)

	accKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	published := 0
	iss := &Issuer{
		Client: &acme.Client{Key: accKey, DirectoryURL: acmeSrv.URL + "/dir", HTTPClient: acmeSrv.Client()},
		Publish: func(ctx context.Context, token, keyAuth string) error {
			published++
			lb1.AddChallenge(token, keyAuth)
			lb2.AddChallenge(token, keyAuth)
			return SelfCheck(ctx, []string{"127.0.0.1:" + strconv.Itoa(port), "127.0.0.1:" + strconv.Itoa(port2)}, "localhost", token, keyAuth)
		},
		Unpublish: func(token string) { lb1.RemoveChallenge(token); lb2.RemoveChallenge(token) },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	certPEM, keyPEM, notAfter, err := iss.Obtain(ctx, []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if published != 1 || notAfter.Before(time.Now()) {
		t.Fatalf("published %d, not after %v", published, notAfter)
	}
	if len(lb1.chals) != 0 || len(lb2.chals) != 0 {
		t.Fatal("challenge answers left behind")
	}

	// Main encrypts the key for its database
	master := make([]byte, 32)
	rand.Read(master)
	sealed, err := Seal(master, keyPEM)
	if err != nil || bytes.Contains(sealed, []byte("PRIVATE KEY")) {
		t.Fatalf("sealed key: %v", err)
	}
	if back, err := Open(master, sealed); err != nil || !bytes.Equal(back, keyPEM) {
		t.Fatalf("open: %v", err)
	}

	// an LB installs it and serves it at once, files 0600
	if err := lb2.Set(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(lb2.dir, "play.pem")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("play.pem: %v %v", st.Mode(), err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", lb2.TLSConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true, ServerName: "localhost", NextProtos: []string{"h2", "http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	st := conn.ConnectionState()
	conn.Close()
	if st.NegotiatedProtocol == "h2" {
		t.Fatal("h2 offered on the play domain")
	}
	got, _ := x509.ParseCertificate(st.PeerCertificates[0].Raw)
	if got.DNSNames[0] != "localhost" || !lb2.NotAfter().Equal(got.NotAfter) {
		t.Fatalf("served %v", got.DNSNames)
	}
	// a restarted LB loads it from disk
	again, err := NewStore(lb2.dir)
	if err != nil || again.NotAfter().IsZero() {
		t.Fatalf("reload: %v", err)
	}
}

func TestSetRefusesMismatchedPair(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	if err := s.Set([]byte("x"), []byte("y")); err == nil {
		t.Fatal("garbage accepted")
	}
	if !s.NotAfter().IsZero() {
		t.Fatal("a certificate is served")
	}
}

func TestChallengeHandler(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	s.AddChallenge("tok", "tok.thumb")
	h := s.ChallengeHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(299) }))
	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Code, rec.Body.String()
	}
	if code, body := get("/.well-known/acme-challenge/tok"); code != 200 || body != "tok.thumb" {
		t.Fatalf("%d %q", code, body)
	}
	if code, _ := get("/.well-known/acme-challenge/other"); code != 404 {
		t.Fatalf("unknown token %d", code)
	}
	if code, _ := get("/live/x.ts"); code != 299 {
		t.Fatal("other paths must pass through")
	}
	now = now.Add(ChallengeTTL + time.Second)
	if code, _ := get("/.well-known/acme-challenge/tok"); code != 404 {
		t.Fatal("expired answer served")
	}
}

func TestRenewerTiming(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	cert := selfSigned(t, now.Add(40*24*time.Hour))
	var alarms int
	fail := errors.New("ca down")
	r := &Renewer{Domains: []string{"x"}, Current: func() []byte { return cert }, now: func() time.Time { return now },
		Save: func(c, k []byte) error { return nil }, Alarm: func(time.Duration, error) { alarms++ },
		Issuer: &Issuer{Client: &acme.Client{DirectoryURL: "http://127.0.0.1:1/dir"}, Publish: func(context.Context, string, string) error { return fail }, Unpublish: func(string) {}}}
	if renewed, err := r.Check(context.Background()); renewed || err != nil {
		t.Fatalf("40 days left: %v %v", renewed, err)
	}
	now = now.Add(15 * 24 * time.Hour) // 25 days left: renew, no alarm yet
	if _, err := r.Check(context.Background()); err == nil || alarms != 0 {
		t.Fatalf("25 days left: err %v alarms %d", err, alarms)
	}
	now = now.Add(5 * 24 * time.Hour) // 20 days left and failing: alarm
	if _, err := r.Check(context.Background()); err == nil || alarms != 1 {
		t.Fatalf("20 days left: err %v alarms %d", err, alarms)
	}
}

func selfSigned(t *testing.T, notAfter time.Time) []byte {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: bigOne(), NotBefore: notAfter.Add(-90 * 24 * time.Hour), NotAfter: notAfter, DNSNames: []string{"x"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return pemCert(der)
}

func bigOne() *big.Int { return big.NewInt(1) }

func pemCert(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestRenewerSavesBeforeAskingAgainAndAlarmsWhenMissing(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	obtained := 0
	saveErr := errors.New("db down")
	var alarms int
	r := &Renewer{Domains: []string{"x"}, Current: func() []byte { return nil }, now: func() time.Time { return now },
		Alarm: func(time.Duration, error) { alarms++ }}
	r.Issuer = &Issuer{}
	r.Save = func(c, k []byte) error { return saveErr }
	// stand in for a CA: the pending pair is what a successful Obtain left
	r.pendingCert, r.pendingKey = []byte("cert"), []byte("key")
	if _, err := r.Check(context.Background()); err == nil || alarms != 1 {
		t.Fatalf("missing certificate and a failing save: err %v alarms %d", err, alarms)
	}
	if r.pendingCert == nil {
		t.Fatal("the obtained certificate was thrown away")
	}
	saveErr = nil
	if renewed, err := r.Check(context.Background()); !renewed || err != nil || obtained != 0 || r.pendingCert != nil {
		t.Fatalf("second check must save the pending pair without asking the CA: %v %v", renewed, err)
	}
}

func TestStoreSurvivesBrokenFileAndRefusesWrongName(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "play.pem"), []byte("half written"), 0o600)
	s, err := NewStore(dir)
	if err != nil || !s.NotAfter().IsZero() {
		t.Fatalf("a broken file must not stop the LB: %v", err)
	}
	s.Names = []string{"play.example.test"}
	certPEM, keyPEM := selfSignedPair(t, "other.example.test")
	if err := s.Set(certPEM, keyPEM); err == nil {
		t.Fatal("a certificate for another name was accepted")
	}
	good, goodKey := selfSignedPair(t, "play.example.test")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = s.Set(good, goodKey) }()
	}
	wg.Wait()
	again, _ := NewStore(dir)
	if again.NotAfter().IsZero() {
		t.Fatal("concurrent sets left a broken file")
	}
}

func selfSignedPair(t *testing.T, name string) ([]byte, []byte) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: bigOne(), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(90 * 24 * time.Hour), DNSNames: []string{name}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalPKCS8PrivateKey(k)
	return pemCert(der), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd})
}

// An IP address (#182): Let's Encrypt names one only in its short-lived
// profile; the order asks for it, the CSR carries the address, not a name.
func TestObtainForAnIPAddressWithProfile(t *testing.T) {
	lb, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	port := lbServer(t, lb)
	t.Setenv("PEBBLE_VA_NOSLEEP", "1")
	logger := log.New(io.Discard, "", 0)
	store := db.NewMemoryStore()
	authority := ca.New(logger, store, "", "ecdsa", 0, 1, map[string]ca.Profile{
		"default":         {Description: "test", ValidityPeriod: 0},
		ProfileShortLived: {Description: "short", ValidityPeriod: 160 * 3600},
	})
	validator := va.New(logger, port, 0, false, "", store)
	front := wfe.New(logger, store, validator, authority, nil, false, false, 0, 0)
	srv := httptest.NewTLSServer(front.Handler())
	t.Cleanup(srv.Close)

	accKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	iss := &Issuer{
		Client:  &acme.Client{Key: accKey, DirectoryURL: srv.URL + "/dir", HTTPClient: srv.Client()},
		Profile: ProfileShortLived,
		Publish: func(ctx context.Context, token, keyAuth string) error {
			lb.AddChallenge(token, keyAuth)
			return SelfCheck(ctx, []string{"127.0.0.1:" + strconv.Itoa(port)}, "127.0.0.1", token, keyAuth)
		},
		Unpublish: lb.RemoveChallenge,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	certPEM, keyPEM, notAfter, err := iss.Obtain(ctx, []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := lb.Set(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	leaf := lb.Leaf()
	if len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) || len(leaf.DNSNames) != 0 {
		t.Fatalf("names %v %v", leaf.IPAddresses, leaf.DNSNames)
	}
	if life := notAfter.Sub(leaf.NotBefore); life > 7*24*time.Hour {
		t.Fatalf("not the short-lived profile: %v", life)
	}
	// a CA without the profile refuses the order before any challenge
	plain := pebbleCA(t, port)
	iss.Client = &acme.Client{Key: accKey, DirectoryURL: plain.URL + "/dir", HTTPClient: plain.Client()}
	if _, _, _, err := iss.Obtain(ctx, []string{"127.0.0.1"}); err == nil {
		t.Fatal("a profile the CA does not offer")
	}
}
