package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/webasset"
)

func staticStatus(mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// TestPublicFonts: the fonts of ui/public that the CSS names are served.
func TestPublicFonts(t *testing.T) {
	mux := http.NewServeMux()
	register(mux, webasset.Load(os.DirFS("../../ui/public"), "."))
	css, err := os.ReadFile(filepath.FromSlash("../../ui/src/styles.css"))
	if err != nil {
		t.Fatal(err)
	}
	refs := regexp.MustCompile(`url\('(/static/[^']+)'\)`).FindAllStringSubmatch(string(css), -1)
	if len(refs) == 0 {
		t.Fatal("the CSS names no static file")
	}
	for _, m := range refs {
		if rec := staticStatus(mux, m[1]); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: %d", m[1], rec.Code)
		}
	}
	if rec := staticStatus(mux, "/static/fonts/none.woff2"); rec.Code != http.StatusNotFound {
		t.Errorf("a missing font: %d", rec.Code)
	}
}

// TestBuiltStaticFiles: every /static/ file the built pages, their CSS and
// scripts name is in the embedded UI and served. scripts/check-package.sh
// runs it with the UI it packs (IPTVOS_UI_BUILT=1); without a built UI it is
// skipped.
func TestBuiltStaticFiles(t *testing.T) {
	assets := loadAdmin()
	if _, ok := assets["index.html"]; !ok {
		if os.Getenv("IPTVOS_UI_BUILT") == "1" {
			t.Fatal("the admin UI is not built")
		}
		t.Skip("the admin UI is not built")
	}
	mux := http.NewServeMux()
	register(mux, assets)
	ref := regexp.MustCompile(`/static/[A-Za-z0-9_./-]+\.(?:js|css|woff2?|svg|png|jpg|webp|wasm|json)\b`)
	seen := map[string]bool{}
	for name, a := range assets {
		if !strings.HasSuffix(name, ".html") && !strings.HasSuffix(name, ".css") && !strings.HasSuffix(name, ".js") {
			continue
		}
		for _, p := range ref.FindAllString(string(a.Data), -1) {
			if seen[p] {
				continue
			}
			seen[p] = true
			if rec := staticStatus(mux, p); rec.Code != http.StatusOK {
				t.Errorf("%s names %s: %d", name, p, rec.Code)
			}
		}
	}
	if !seen["/static/fonts/sora-700-logo.woff2"] {
		t.Error("the built CSS does not name the logo font")
	}
}
