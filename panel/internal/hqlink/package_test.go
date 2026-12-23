package hqlink

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/updates"
)

// releaseKey: a throwaway release key and its public key file.
func releaseKey(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	path := filepath.Join(t.TempDir(), "release-signing.pub")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	return key, path
}

// pkgHQ answers the two package requests with body as the package of name,
// SHA256SUMS signed with key (sumsFor: what SHA256SUMS lists).
type pkgHQ struct {
	key         ed25519.PrivateKey
	name        string // the name the HQ answers with
	body        []byte
	sumsFor     []byte // the content SHA256SUMS hashes (body unless a test changes it)
	notEntitled bool
	asked       []string
}

func (p *pkgHQ) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct{ Version, Arch string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	p.asked = append(p.asked, r.URL.Path+" "+in.Version+" "+in.Arch)
	if p.notEntitled {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"error":{"code":"not_entitled"}}`))
		return
	}
	if r.URL.Path == "/api/panel/v1/package/file" {
		_, _ = w.Write(p.body)
		return
	}
	src := p.sumsFor
	if src == nil {
		src = p.body
	}
	h := sha256.Sum256(src)
	sums := hex.EncodeToString(h[:]) + "  " + p.name + "\n"
	_ = json.NewEncoder(w).Encode(map[string]any{"name": p.name, "sha256sums": sums,
		"sha256sums_sig": base64.StdEncoding.EncodeToString(ed25519.Sign(p.key, []byte(sums))), "size": len(p.body)})
}

func TestFetchPackage(t *testing.T) {
	ctx := context.Background()
	f := &fakeHQ{approve: 1}
	s, hq, entKey, clk := linked(t, f, t.TempDir())
	relKey, relPub := releaseKey(t)
	name := PackageName("2.1.0", "arm64")
	p := &pkgHQ{key: relKey, name: name, body: []byte("the package with modules")}
	f.mu.Lock()
	f.pkg = p
	mods := []EntitledModule{{Key: "epg", Until: clk.now().Add(30 * day), Sub: 1}}
	f.entDoc = func() string { return signDoc(entKey, docFor(s, hq.URL, clk.now(), mods...)) }
	f.mu.Unlock()
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}

	// only EPG (no code in the package): nothing is asked
	if s.NeedsModulesPackage() {
		t.Fatal("EPG needs no package with modules")
	}
	if _, err := s.FetchPackage(ctx, "2.1.0", "arm64", t.TempDir(), relPub); !errors.Is(err, ErrNoPackageModule) {
		t.Fatalf("without a package module: %v", err)
	}
	if len(p.asked) != 0 {
		t.Fatalf("asked IPTV OS: %v", p.asked)
	}

	f.mu.Lock()
	mods = append(mods, EntitledModule{Key: "hello", Until: clk.now().Add(30 * day), Sub: 2, Package: true})
	f.mu.Unlock()
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.PackageModules(); len(got) != 1 || got[0] != "hello" {
		t.Fatalf("package modules: %v", got)
	}
	for _, bad := range [][2]string{{"2.1", "arm64"}, {"2.1.0", "386"}, {"../x", "amd64"}} {
		if _, err := s.FetchPackage(ctx, bad[0], bad[1], t.TempDir(), relPub); err == nil {
			t.Errorf("%v taken", bad)
		}
	}

	dir := t.TempDir()
	got, err := s.FetchPackage(ctx, "2.1.0", "arm64", dir, relPub)
	if err != nil || got != name {
		t.Fatalf("fetch: %q %v", got, err)
	}
	if err := updates.VerifyRelease(relPub, dir, name); err != nil {
		t.Fatalf("the fetched files do not verify: %v", err)
	}

	// another name than asked for (e.g. the open package, or another version): refused
	p.name = "iptvos-panel-2.1.0-linux-arm64.tar.gz"
	if _, err := s.FetchPackage(ctx, "2.1.0", "arm64", t.TempDir(), relPub); err == nil {
		t.Error("a package of another name was taken")
	}
	p.name = name

	// signed with another key: refused, and the file is not kept
	other, _ := releaseKey(t)
	p.key = other
	dir = t.TempDir()
	if _, err := s.FetchPackage(ctx, "2.1.0", "arm64", dir, relPub); !errors.Is(err, updates.ErrUnsigned) {
		t.Errorf("another key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Error("a package that does not verify was kept")
	}
	p.key = relKey

	// changed on the way (the hash does not match): refused
	p.sumsFor = []byte("something else of the same length..")
	if _, err := s.FetchPackage(ctx, "2.1.0", "arm64", t.TempDir(), relPub); !errors.Is(err, updates.ErrUnsigned) {
		t.Errorf("changed package: %v", err)
	}
	p.sumsFor = nil

	// IPTV OS says no (the module was moved to another panel meanwhile)
	p.notEntitled = true
	if _, err := s.FetchPackage(ctx, "2.1.0", "arm64", t.TempDir(), relPub); !errors.Is(err, ErrNoPackageModule) {
		t.Errorf("not entitled at HQ: %v", err)
	}
}
