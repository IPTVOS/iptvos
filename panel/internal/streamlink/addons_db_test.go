package streamlink

import (
	"context"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestWatchBouquets: an add-on adds to the bouquets of a line and never
// narrows a line that has every channel.
func TestWatchBouquets(t *testing.T) {
	for _, c := range []struct {
		own, addons []int32
		want        []int
	}{
		{nil, nil, nil},
		{nil, []int32{7}, nil},
		{[]int32{3, 1}, nil, []int{1, 3}},
		{[]int32{3, 1}, []int32{7, 3, 2}, []int{1, 2, 3, 7}},
	} {
		if got := watchBouquets(c.own, c.addons); !slices.Equal(got, c.want) {
			t.Errorf("own %v, add-ons %v: %v, want %v", c.own, c.addons, got, c.want)
		}
	}
}

// TestLinesWithAddons: the servers get for each line what the view
// line_bouquets says it may watch – the line's own bouquets, those of its
// add-ons, none of an add-on that has ended, and every channel for a line
// without bouquets of its own (IPTVOS_TEST_DATABASE_URL).
func TestLinesWithAddons(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	sfx := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	one := func(q string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return id
	}
	bouquet := func(name string) int64 { return one(`INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, name+sfx) }
	base, sport, kids := bouquet("sl-base"), bouquet("sl-sport"), bouquet("sl-kids")
	addon := func(name string, b int64) int64 {
		id := one(`INSERT INTO packages (name, duration_days, is_addon) VALUES ($1, 30, true) RETURNING id`, name+sfx)
		one(`INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $2) RETURNING package_id`, id, b)
		return id
	}
	sports, kidsA, same := addon("sl-sports", sport), addon("sl-kids", kids), addon("sl-same", base)
	user := func(name string, own ...int64) int64 {
		id := one(`INSERT INTO users (username, password, status, max_connections, exp_date) VALUES ($1, 'x', 'active', 1, now() + interval '5 days') RETURNING id`, name+sfx)
		for _, b := range own {
			one(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2) RETURNING user_id`, id, b)
		}
		return id
	}
	give := func(line, addon int64, ends string) {
		one(`INSERT INTO line_addons (user_id, addon_id, ends_at) VALUES ($1, $2, now() + $3::interval) RETURNING user_id`, line, addon, ends)
	}
	with, all, plain := user("sl-with", base), user("sl-all"), user("sl-plain", base)
	one(`INSERT INTO line_addons (user_id, addon_id) VALUES ($1, $2) RETURNING user_id`, with, sports) // to the line's end
	give(with, kidsA, "-1 minute")                                                                     // ended
	give(with, same, "1 day")                                                                          // a bouquet the line has itself
	give(all, sports, "1 day")

	lines, _, err := db{pool: pool}.lines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64][]int{with: {int(base), int(sport)}, all: nil, plain: {int(base)}}
	seen := 0
	for _, l := range lines {
		w, ok := want[l.ID]
		if !ok {
			continue
		}
		seen++
		if !slices.Equal(l.Bouquets, w) {
			t.Errorf("line %s: %v, want %v", l.User, l.Bouquets, w)
		}
		var view []int32
		if err := pool.QueryRow(ctx, `SELECT COALESCE(array_agg(bouquet_id ORDER BY bouquet_id), '{}') FROM line_bouquets WHERE user_id = $1`, l.ID).Scan(&view); err != nil {
			t.Fatal(err)
		}
		if len(view) != len(l.Bouquets) {
			t.Errorf("line %s: the view says %v, the servers get %v", l.User, view, l.Bouquets)
		}
		for i := range view {
			if i < len(l.Bouquets) && int(view[i]) != l.Bouquets[i] {
				t.Errorf("line %s: the view says %v, the servers get %v", l.User, view, l.Bouquets)
			}
		}
	}
	if seen != 3 {
		t.Fatalf("%d of the 3 lines were read", seen)
	}
}
