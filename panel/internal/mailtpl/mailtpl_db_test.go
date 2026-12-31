package mailtpl

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestCurrentAfterFailedRead: a read the database did not answer is not
// remembered: the next e-mail has the owner's text.
func TestCurrentAfterFailedRead(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s, d := New(store.New(pool), b, nil), ByKey("line")
	if err := s.Save(ctx, d, "en", Content{Subject: "Own", Body: "Own text"}, "test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Reset(ctx, d, "en") })
	off, cancel := context.WithCancel(ctx)
	cancel()
	s.Current(off, d, "en")
	if c, custom := s.Current(ctx, d, "en"); !custom || c.Subject != "Own" {
		t.Errorf("%+v, %v", c, custom)
	}
}
