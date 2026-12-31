package logos

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// An index stored with the name keys of an earlier version gets the current
// ones at the start, without a download.
func TestStoredIndexGetsCurrentKeys(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	before, err := st.AllLogos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.ReplaceLogoIndex(ctx, before) }()
	if err := st.ReplaceLogoIndex(ctx, []store.Logo{
		{Path: "countries/germany/sample-tv-de.png", Country: "germany", Code: "de", Key: "sampletv", Name: "Sample TV", Size: 1},
		{Path: "countries/russia/спорт-1-ru.png", Country: "russia", Code: "ru", Key: "1", Name: "Спорт 1", Size: 1},
	}); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	l := New(st, t.TempDir(), i18n.NewLogger(b, "en", slog.Default()))
	l.EnsureIndex(ctx)
	m, err := l.Matcher(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for channel, want := range map[string]string{"DE: Sample TV HD": "countries/germany/sample-tv-de.png", "RU: Спорт 1": "countries/russia/спорт-1-ru.png", "RU: Кино 1": ""} {
		if got, _ := m.Best(channel, ""); got.Path != want {
			t.Errorf("%s: %q, want %q", channel, got.Path, want)
		}
	}
}
