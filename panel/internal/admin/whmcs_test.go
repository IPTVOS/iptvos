package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/whmcsmod"
)

// The release's WHMCS zip: the newest of the release directory is offered
// with its size and hash, a build without one says so and the download 404s.
// Not offered (before the module's release): nothing, even with a zip.
func TestWHMCSModule(t *testing.T) {
	defer func(v bool) { whmcsmod.Offered = v }(whmcsmod.Offered)
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	h := &Handler{cfg: &config.Config{DocsDir: dir}, b: b}
	info := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		h.whmcsModule(rec, httptest.NewRequest(http.MethodGet, "/api/admin/whmcs-module", nil))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	download := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.whmcsModuleDownload(rec, httptest.NewRequest(http.MethodGet, "/api/admin/whmcs-module/download", nil))
		return rec
	}

	whmcsmod.Offered = true
	if got := info(); got["available"] != false || got["offered"] != true {
		t.Fatalf("no zip: %v", got)
	}
	if rec := download(); rec.Code != http.StatusNotFound {
		t.Fatalf("no zip: download %d", rec.Code)
	}

	newest := []byte("PK newest")
	if err := os.WriteFile(filepath.Join(dir, "iptvos-whmcs-1.2.0.zip"), newest, 0o644); err != nil {
		t.Fatal(err)
	}
	whmcsmod.Offered = false
	if got := info(); got["available"] != false || got["offered"] != false || len(got) != 2 {
		t.Fatalf("not offered yet: %v", got)
	}
	if rec := download(); rec.Code != http.StatusNotFound {
		t.Fatalf("not offered yet: download %d", rec.Code)
	}
	whmcsmod.Offered = true

	for name, body := range map[string][]byte{
		"iptvos-whmcs-1.0.0.zip":        []byte("PK old"),
		"iptvos-whmcs-1.2.0-beta.1.zip": []byte("PK beta"),
		"iptvos-whmcs-1.2.0.zip":        newest,
		"iptvos-whmcs-latest.zip":       []byte("not a version"),
		"CHANGELOG.md":                  []byte("# Changelog"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256(newest)
	got := info()
	if got["available"] != true || got["offered"] != true || got["file"] != "iptvos-whmcs-1.2.0.zip" || got["version"] != "1.2.0" ||
		got["size"] != float64(len(newest)) || got["sha256"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("info: %v", got)
	}
	rec := download()
	if rec.Code != http.StatusOK || rec.Body.String() != string(newest) {
		t.Fatalf("download: %d %q", rec.Code, rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="iptvos-whmcs-1.2.0.zip"` {
		t.Fatalf("Content-Disposition: %q", cd)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("Content-Type: %q", ct)
	}
}
