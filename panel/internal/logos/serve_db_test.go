package logos

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// /logos/ answers with logos, and a folder of the library is none.
func TestServeLogo(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	l := New(store.New(pool), dir, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))))
	folder := filepath.Join(dir, "logos", "countries", "nowhere")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "one-xx.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{"/logos/countries/nowhere/one-xx.png": http.StatusOK, "/logos/countries/nowhere/": http.StatusNotFound,
		"/logos/countries": http.StatusNotFound, "/logos/": http.StatusNotFound} {
		w := httptest.NewRecorder()
		l.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}
