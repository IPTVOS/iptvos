package agent

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func TestSelfUpdateRequestAndResult(t *testing.T) {
	if st := updateStatus(""); st != nil {
		t.Fatalf("no directory: %+v", st)
	}
	dir := filepath.Join(t.TempDir(), "update")
	if st := updateStatus(dir); st != nil {
		t.Fatalf("missing directory: %+v", st)
	}
	if err := requestUpdate(dir, "2.1.0"); err == nil {
		t.Fatal("a request without the updater's directory")
	}
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if st := updateStatus(dir); st == nil || st.State != uplink.UpdateIdle {
		t.Fatalf("idle: %+v", st)
	}
	for _, bad := range []string{"", "latest", "2.1", "2.1.0; rm -rf /", "../2.1.0"} {
		if err := requestUpdate(dir, bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	// an old result goes with a new request
	if err := os.WriteFile(filepath.Join(dir, "result"), []byte("failed 2.0.9 22 damaged\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := requestUpdate(dir, "2.1.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "result")); !os.IsNotExist(err) {
		t.Fatal("the old result stayed")
	}
	if st := updateStatus(dir); st.State != uplink.UpdateRequested || st.Version != "2.1.0" {
		t.Fatalf("requested: %+v", st)
	}
	if err := requestUpdate(dir, "2.1.1"); err == nil {
		t.Fatal("a second request while one waits")
	}
	// the updater took the request and wrote its result
	_ = os.Remove(filepath.Join(dir, "request"))
	if err := os.WriteFile(filepath.Join(dir, "result"), []byte("failed 2.1.0 50 the update needs a restart of the agent\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	st := updateStatus(dir)
	if st.State != uplink.UpdateFailed || st.Version != "2.1.0" || st.Code != uplink.UpdateRestartCode || st.Error != "the update needs a restart of the agent" || st.At.IsZero() {
		t.Fatalf("failed: %+v", st)
	}
}

func TestParseUpdateResult(t *testing.T) {
	for in, want := range map[string]uplink.UpdateStatus{
		"running 2.1.0\n":               {State: uplink.UpdateRunning, Version: "2.1.0"},
		"done 2.1.0 updated":            {State: uplink.UpdateDone, Version: "2.1.0"},
		"failed 2.1.0 21 not signed":    {State: uplink.UpdateFailed, Version: "2.1.0", Code: 21, Error: "not signed"},
		"failed 2.1.0 the disk is full": {State: uplink.UpdateFailed, Version: "2.1.0", Error: "the disk is full"},
		"rubbish":                       {State: uplink.UpdateIdle},
		"":                              {State: uplink.UpdateIdle},
	} {
		if got := parseResult(in); *got != want {
			t.Errorf("%q: got %+v, want %+v", in, *got, want)
		}
	}
}

func TestCertInfo(t *testing.T) {
	if certInfo(nil) != nil {
		t.Fatal("no certificate")
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	nb, na := time.Now().Add(-time.Hour).Truncate(time.Second), time.Now().Add(6*24*time.Hour).Truncate(time.Second)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{}, Issuer: pkix.Name{CommonName: "Test CA"},
		IPAddresses: []net.IP{net.ParseIP("192.0.2.10")}, DNSNames: []string{"play.example.com"}, NotBefore: nb, NotAfter: na}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	ci := certInfo(leaf)
	if len(ci.Names) != 2 || ci.Names[0] != "play.example.com" || ci.Names[1] != "192.0.2.10" || !ci.NotAfter.Equal(na) || !ci.NotBefore.Equal(nb) {
		t.Fatalf("%+v", ci)
	}
}
