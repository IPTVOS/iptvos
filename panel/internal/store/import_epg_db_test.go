package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestImportKeepsChosenGuide: a playlist imported again replaces a channel's
// EPG id with its own, but not one a person chose – unless a person typed the
// new one in the import, which then counts as chosen, for new channels too.
func TestImportKeepsChosenGuide(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	tag := words.Digits(8)
	src := "http://guide-" + tag + ".example/"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE source_url LIKE $1`, src+"%")
		_, _ = pool.Exec(context.Background(), `DELETE FROM categories WHERE name = $1`, "Guide "+tag)
	})
	entry := func(name string, typed bool) ImportEntry {
		return ImportEntry{Name: name, Group: "Guide " + tag, Type: "live", TvgID: "list." + name, TvgIDTyped: typed, URL: src + name}
	}
	res, err := s.Import(ctx, []ImportEntry{entry("plain", false), entry("chosen", false), entry("typed", true), entry("retyped", false), entry("replaced", false)}, ImportOptions{})
	if err != nil || len(res.CreatedIDs) != 5 {
		t.Fatal(res, err)
	}
	ids := map[string]int64{}
	rows, err := pool.Query(ctx, `SELECT id, name FROM streams WHERE source_url LIKE $1`, src+"%")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		ids[n] = id
	}
	mine := "mine.one"
	for _, n := range []string{"chosen", "retyped"} {
		if _, err := s.UpdateStream(ctx, ids[n], StreamPatch{EPGChannelID: &mine}); err != nil {
			t.Fatal(err)
		}
	}
	var ups []ImportUpdate
	for _, n := range []string{"plain", "chosen", "typed", "retyped", "replaced"} {
		ups = append(ups, ImportUpdate{ID: ids[n], URL: src + n, TvgID: "again." + n, TvgIDTyped: n == "retyped", SetTvgID: n != "plain"})
	}
	if _, err := s.Import(ctx, nil, ImportOptions{Updates: ups}); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[string]struct {
		id   string
		hand bool
	}{"plain": {"list.plain", false}, "replaced": {"again.replaced", false}, "chosen": {mine, true}, "typed": {"list.typed", true}, "retyped": {"again.retyped", true}} {
		var id string
		var hand bool
		if err := pool.QueryRow(ctx, `SELECT epg_channel_id, epg_by_hand FROM streams WHERE id = $1`, ids[n]).Scan(&id, &hand); err != nil {
			t.Fatal(err)
		}
		if id != want.id || hand != want.hand {
			t.Errorf("%s: %q, by hand %v, want %+v", n, id, hand, want)
		}
	}
}
