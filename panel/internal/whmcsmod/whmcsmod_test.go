package whmcsmod

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const changelog = `# Changelog

## [1.1.0] – 2026-12-20

- Reconciliation shows package drift.
* Faster import.

## 1.0.0 (2026-12-01)

First public version.
- Setup wizard.
`

// The newest zip of the directory, with this version's changelog, the
// lowest api_version from lib/Service.php and the signed checksum.
func TestFind(t *testing.T) {
	defer func(v bool) { Offered = v }(Offered)
	dir := t.TempDir()
	write := func(name string, body []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mod := zipOf(t, map[string]string{
		"modules/addons/iptvos/CHANGELOG.md":     changelog,
		"modules/servers/iptvos/lib/Service.php": "<?php\n    public const VERSION = '1.1.0';\n    public const API_VERSION = 3;\n    public const MIN_API_VERSION = 2;\n",
	})
	write("iptvos-whmcs-1.0.0.zip", zipOf(t, map[string]string{"x": "old"}))
	write("iptvos-whmcs-1.1.0.zip", mod)

	Offered = false
	if _, err := Find(dir); !os.IsNotExist(err) {
		t.Fatalf("not offered: %v", err)
	}
	Offered = true
	m, err := Find(dir)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(mod)
	if m.File != "iptvos-whmcs-1.1.0.zip" || m.Version != "1.1.0" || m.Size != int64(len(mod)) || m.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("module: %+v", m)
	}
	if want := []string{"Reconciliation shows package drift.", "Faster import."}; !slices.Equal(m.Changelog, want) {
		t.Fatalf("changelog %q, want %q", m.Changelog, want)
	}
	if m.MinAPIVersion != 2 {
		t.Fatalf("min api version %d", m.MinAPIVersion)
	}
	if m.Sums != nil || m.Sig != nil {
		t.Fatal("unsigned release has a signature")
	}

	// signed: both files, the signature whole
	sums := []byte(hex.EncodeToString(sum[:]) + "  iptvos-whmcs-1.1.0.zip\n")
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	write(SumsFile, sums)
	write(SigFile, []byte("short"))
	if m, _ := Find(dir); m.Sig != nil {
		t.Fatal("a broken signature is passed on")
	}
	write(SigFile, ed25519.Sign(priv, sums))
	if m, _ = Find(dir); !bytes.Equal(m.Sums, sums) || !ed25519.Verify(priv.Public().(ed25519.PublicKey), m.Sums, m.Sig) {
		t.Fatalf("signed: %q %x", m.Sums, m.Sig)
	}

	// without MIN_API_VERSION the module needs the api_version it knows; a
	// zip that is none is offered as it is
	write("iptvos-whmcs-1.2.0.zip", zipOf(t, map[string]string{"modules/servers/iptvos/lib/Service.php": "public const API_VERSION = 1;"}))
	if m, _ = Find(dir); m.Version != "1.2.0" || m.MinAPIVersion != 1 || len(m.Changelog) != 0 {
		t.Fatalf("1.2.0: %+v", m)
	}
	write("iptvos-whmcs-1.3.0.zip", []byte("not a zip"))
	if m, err = Find(dir); err != nil || m.Version != "1.3.0" {
		t.Fatalf("not a zip: %+v %v", m, err)
	}
}

func TestChangelog(t *testing.T) {
	for v, want := range map[string][]string{
		"1.0.0": {"First public version.", "Setup wizard."},
		"1.1.0": {"Reconciliation shows package drift.", "Faster import."},
		"0.9.0": {},
	} {
		if got := Changelog([]byte(changelog), v); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", v, got, want)
		}
	}
}

// A wrapped item is one entry, a paragraph too, and both are plain text: the
// module escapes what it shows, so markdown would reach the admin as "**".
func TestChangelogWrappedMarkdown(t *testing.T) {
	md := "## 1.0.1 – unreleased\n\n" +
		"The first public version. Runs on WHMCS 9.0 and 9.1,\n" +
		"PHP 8.2 to 8.4.\n\n" +
		"- **Client area:** the QR code opens the\n" +
		"  [player](https://example.com/p) on a phone.\n" +
		"- A server without a Port says\n" +
		"  `public_url_missing` instead of *Internal server error*; `**` stays.\n" +
		"  - __Nested__ item, external_ref kept.\n" +
		"1. Numbered item.\n" +
		"### Fixed\n" +
		"* A stray ` backtick.\n\n" +
		"## 1.0.0\n\n- Older.\n"
	want := []string{
		"The first public version. Runs on WHMCS 9.0 and 9.1, PHP 8.2 to 8.4.",
		"Client area: the QR code opens the player on a phone.",
		"A server without a Port says public_url_missing instead of Internal server error; ** stays.",
		"Nested item, external_ref kept.",
		"Numbered item.",
		"A stray ` backtick.",
	}
	if got := Changelog([]byte(md), "1.0.1"); !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
