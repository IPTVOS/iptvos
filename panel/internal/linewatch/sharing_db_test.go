package linewatch

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// TestSharingDisableSendsEvents: a line the panel disables for account
// sharing is announced like one suspended by hand.
func TestSharingDisableSendsEvents(t *testing.T) {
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
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := set.Update(ctx, map[string]any{"share_max_ips": 1.0, "share_action": "disable"}); err != nil {
		t.Fatal(err)
	}
	hook, err := st.SaveWebhook(ctx, 0, store.Webhook{URL: "https://hooks.example.com/x", SecretEnc: "x", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, store.NewUser{Username: "shared-line", PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, c, set, nil, nil, log)
	s.SetWebhooks(webhooks.New(st, nil, log))
	s.Seen(ctx, u, "198.51.100.1", "")
	s.Seen(ctx, u, "198.51.100.2", "")
	if u, err = st.UserByID(ctx, u.ID); err != nil || u.Status != "disabled" {
		t.Fatalf("line: %+v %v", u, err)
	}
	rows, err := pool.Query(ctx, `SELECT event FROM webhook_outbox WHERE webhook_id = $1 AND body LIKE '%"disabled"%' ORDER BY event`, hook.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || !slices.Equal(got, []string{"line.suspended", "line.updated"}) {
		t.Fatalf("events %v: %v", got, err)
	}
}
