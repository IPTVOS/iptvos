package db

import (
	"context"
	"testing"
)

// TestTitleBracketRepair: titles stored as "Name (" lose the bracket, and a
// series the key it is found by at the next import; others stay as they are.
func TestTitleBracketRepair(t *testing.T) {
	ctx, pool := testPool(t, PoolOptions{MaxConns: 2})
	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	body, err := migrationsFS.ReadFile("migrations/0284_vod_title_bracket.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	lib := map[string]int{}
	for _, l := range [][2]string{{"series", "remote"}, {"movie", "remote"}, {"movie", "files"}} {
		var id int
		if err := tx.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ('Example '||$1||$2, $1, $2) RETURNING id`, l[0], l[1]).Scan(&id); err != nil {
			t.Fatal(err)
		}
		lib[l[0]+" "+l[1]] = id
	}
	for _, c := range []struct {
		lib, folder, title string
		year               any
		tmdb               any
		wantFolder, want   string
		again              bool // TMDB is asked again
	}{
		{"series remote", "paper show ( (2019)", "Paper Show (", 2019, nil, "paper show (2019)", "Paper Show", true},
		{"series remote", "paper show ( (2019) {en}", "Paper Show (", 2019, nil, "paper show (2019) {en}", "Paper Show", true},
		{"series remote", "quiet show - ( (2020)", "The Quiet Show", 2020, 5, "quiet show (2020)", "The Quiet Show", false},
		{"series remote", "copper lane (2021)", "Copper Lane", 2021, 6, "copper lane (2021)", "Copper Lane", false},
		{"series remote", "copper lane ( (2021)", "Copper Lane (", 2021, nil, "copper lane ( (2021)", "Copper Lane", true},
		{"movie remote", "stream:41", "Paper Lantern (", 2010, nil, "stream:41", "Paper Lantern", true},
		{"movie remote", "by hand", "What (", 2010, nil, "by hand", "What (", false},
		{"movie remote", "stream:42", "What (", nil, nil, "stream:42", "What (", false},
		{"movie files", "Harbour (2015) 4K", "Harbour (", 2015, nil, "Harbour (2015) 4K", "Harbour", true},
	} {
		if _, err := tx.Exec(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, year, tmdb_id, metadata_at, metadata_error, imdb_id)
			VALUES ($1, split_part($2, ' ', 1), $3, $4, $5, $6, now(), CASE WHEN $6::int IS NULL THEN 'no match' ELSE '' END, $7)`,
			lib[c.lib], c.lib, c.folder, c.title, c.year, c.tmdb, "x "+c.folder); err != nil {
			t.Fatal(err)
		}
		defer func() {
			var folder, title string
			var again bool
			if err := tx.QueryRow(ctx, `SELECT folder, title, metadata_at IS NULL FROM vod_items WHERE library_id = $1 AND imdb_id = $2`, lib[c.lib], "x "+c.folder).Scan(&folder, &title, &again); err != nil {
				t.Error(err)
			} else if folder != c.wantFolder || title != c.want || again != c.again {
				t.Errorf("%q %q: now %q %q, asked again %t", c.folder, c.title, folder, title, again)
			}
		}()
	}
	for range 2 { // a second run changes nothing
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			t.Fatal(err)
		}
	}
}
