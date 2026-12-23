package epg

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestAutoMapSkips247: "Map channels automatically" leaves a 24/7 channel
// alone – its generated guide id stays even when a source knows a channel of
// the same name, and it is no "no match" either (IPT-322).
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestAutoMapSkips247(t *testing.T) {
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
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'automap-247-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name = 'Automap 247 test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Automap 247 test'`)
	}
	clean()
	defer clean()

	var src int
	if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url) VALUES ('Automap 247 test', 'http://epg.example/a.xml') RETURNING id`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, 'SampleOne', 'Sample One'), ($1, 'SampleTwo', 'Sample Two')`, src); err != nil {
		t.Fatal(err)
	}
	own, err := st.CreateStream(ctx, store.NewStream{Name: "Sample One", Slug: "automap-247-own", SourceURL: "playout:", StreamType: "live", Category: "Automap 247 test", EPGChannelID: "247.automap-247-own"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateStream(ctx, store.NewStream{Name: "Sample Nothing", Slug: "automap-247-none", SourceURL: "playout:", StreamType: "live", Category: "Automap 247 test", EPGChannelID: "247.automap-247-none"}); err != nil {
		t.Fatal(err)
	}
	live, err := st.CreateStream(ctx, store.NewStream{Name: "Sample Two", Slug: "automap-247-live", SourceURL: "http://src.example/2.ts", StreamType: "live", Category: "Automap 247 test"})
	if err != nil {
		t.Fatal(err)
	}

	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	res, err := New(st, i18n.NewLogger(b, "en", slog.Default())).AutoMap(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(res.Unmatched, "Sample Nothing") {
		t.Error("a 24/7 channel must not be listed as no match")
	}
	for _, sm := range res.Samples {
		if sm.Stream == "Sample One" {
			t.Errorf("the 24/7 channel was mapped to %s", sm.ChannelID)
		}
	}
	got, err := st.StreamByID(ctx, own.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EPGChannelID != "247.automap-247-own" {
		t.Errorf("the 24/7 channel's guide id became %q", got.EPGChannelID)
	}
	if got, err = st.StreamByID(ctx, live.ID); err != nil {
		t.Fatal(err)
	}
	if got.EPGChannelID != "SampleTwo" {
		t.Errorf("the live channel was mapped to %q, want SampleTwo", got.EPGChannelID)
	}
}
