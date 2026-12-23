package streamlink

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// TestKeysMadeOnceSealed: the link keys are made once, kept sealed 0600 and
// read back the same; another SECRET_KEY is an error, not new keys.
func TestKeysMadeOnceSealed(t *testing.T) {
	dir := t.TempDir()
	box, _ := secure.NewBox("first secret key 0123456789")
	k1, err := LoadKeys(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, keyFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", fi, err)
	}
	k2, err := LoadKeys(dir, box)
	if err != nil {
		t.Fatal(err)
	}
	if k1.CA.Fingerprint() != k2.CA.Fingerprint() || !k1.Token.Equal(k2.Token) {
		t.Fatal("keys changed on the second load")
	}
	other, _ := secure.NewBox("another secret key 0123456789")
	if _, err := LoadKeys(dir, other); err == nil {
		t.Fatal("another SECRET_KEY opened the keys")
	}
	if _, err := LoadKeys(dir, nil); err == nil {
		t.Fatal("no SECRET_KEY: keys loaded")
	}
}
