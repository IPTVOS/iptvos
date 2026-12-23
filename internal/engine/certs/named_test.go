package certs

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
)

// A certificate for one play address (#190): served to a viewer that asks
// for its name, the play certificate to everyone else; kept on disk and
// read again on a restart; refused for another name; removed by name.
func TestNamedCertificates(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	play, playKey := selfSignedPair(t, "play.example.test")
	if err := s.Set(play, playKey); err != nil {
		t.Fatal(err)
	}
	other, otherKey := selfSignedPair(t, "tv.example.test")
	if err := s.SetNamed("wrong.example.test", other, otherKey); err == nil {
		t.Fatal("a certificate for another name was accepted")
	}
	if err := s.SetNamed("../x", other, otherKey); err == nil {
		t.Fatal("a path was accepted as a name")
	}
	if err := s.SetNamed("TV.example.test.", other, otherKey); err != nil {
		t.Fatal(err)
	}
	pick := func(st *Store, sni string) string {
		c, err := st.TLSConfig().GetCertificate(&tls.ClientHelloInfo{ServerName: sni})
		if err != nil {
			t.Fatal(err)
		}
		if c.Leaf != nil {
			return c.Leaf.DNSNames[0]
		}
		leaf, _ := parseLeaf(c)
		return leaf
	}
	if got := pick(s, "tv.example.test"); got != "tv.example.test" {
		t.Fatalf("named address served %q", got)
	}
	if got := pick(s, "play.example.test"); got != "play.example.test" {
		t.Fatalf("play domain served %q", got)
	}
	if got := pick(s, ""); got != "play.example.test" {
		t.Fatalf("no name served %q", got)
	}
	if fi, err := os.Stat(filepath.Join(dir, "names", "tv.example.test.pem")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("stored: %v %v", fi, err)
	}
	again, _ := NewStore(dir)
	if got := pick(again, "tv.example.test"); got != "tv.example.test" {
		t.Fatalf("after a restart %q", got)
	}
	if len(again.Named()) != 1 {
		t.Fatalf("named: %v", again.Named())
	}
	if err := again.SetNamed("tv.example.test", nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := pick(again, "tv.example.test"); got != "play.example.test" {
		t.Fatalf("removed name still served %q", got)
	}
}

func parseLeaf(c *tls.Certificate) (string, error) {
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return "", err
	}
	return leaf.DNSNames[0], nil
}
