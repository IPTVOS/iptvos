package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestReusedNumber: with the line's new credentials the provider gives a
// film's number to another film. The old title is missing, the new film a
// title of its own: neither plays or replaces the other.
func TestReusedNumber(t *testing.T) {
	r := newVODRig(t)
	films, series := "DE | Films $T", "DE | Series $T"
	r.list(films+" ; DE | Quiet Valley ; http://one.example/movie/u/p/$T1.mkv",
		films+" ; DE | Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv",
		series+" ; DE | North Pier S01 E01 ; http://one.example/series/u/p/$T3.mkv",
		films+" ; Тихая долина ; http://one.example/movie/u/p/$T4.mkv", films+" ; Огни гавани ; http://one.example/movie/u/p/$T5.mkv")
	r.reload()
	r.importAll(nil, films)
	r.importAll(map[string]any{"as_series": true}, series)

	r.list(films+" ; DE | Paper Moonrise ; http://one.example/movie/u2/p2/$T1.mkv",
		films+" ; DE | Harbour Lights (2020) ; http://one.example/movie/u2/p2/$T2.mkv",
		series+" ; DE | Glass Orchard S01 E01 ; http://one.example/series/u2/p2/$T3.mkv",
		films+" ; ТИХАЯ ДОЛИНА ; http://one.example/movie/u2/p2/$T4.mkv", films+" ; Другой фильм ; http://one.example/movie/u2/p2/$T5.mkv")
	const want = `Harbour Lights http://one.example/movie/u2/p2/$T2.mkv
		North Pier 1x1 http://one.example/series/u/p/$T3.mkv missing
		Quiet Valley http://one.example/movie/u/p/$T1.mkv missing
		Огни гавани http://one.example/movie/u/p/$T5.mkv missing
		Тихая долина http://one.example/movie/u2/p2/$T4.mkv`
	r.reload()
	r.want("numbers given to others", r.q(rigFiles), want)
	r.importAll(nil, films)
	r.reload()
	r.want("the new films beside them", r.q(rigFiles), strings.NewReplacer("\n\t\tQuiet", "\n\t\tPaper Moonrise http://one.example/movie/u2/p2/$T1.mkv\n\t\tQuiet",
		"\n\t\tОгни", "\n\t\tДругой фильм http://one.example/movie/u2/p2/$T5.mkv\n\t\tОгни").Replace(want))
}

// TestReusedNumberSameLogin: the provider gives a film's or an episode's URL to another one,
// the login stays. The old title is missing under its own name, the import
// makes the new film a title of its own, and with new credentials later each
// follows its own name.
func TestReusedNumberSameLogin(t *testing.T) {
	r := newVODRig(t)
	films, series := "DE | Films $T", "DE | Series $T"
	load := func() {
		t.Helper()
		r.reload()
		r.importAll(nil, films)
		r.importAll(map[string]any{"as_series": true}, series)
		r.reload()
	}
	r.list(films+" ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv",
		series+" ; North Pier S01 E01 ; http://one.example/series/u/p/$T3.mkv")
	load()
	r.exec(`UPDATE vod_files SET source_name = '' WHERE source_url LIKE '%' || $1 || '2.mkv'`, r.tag) // from before the names were recorded
	old := r.id(fileOf, r.tag, "1.mkv")
	r.list(films+" ; Paper Moonrise (2021) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Winter Ferry (2022) ; http://one.example/movie/u/p/$T2.mkv",
		series+" ; Glass Orchard S01 E01 ; http://one.example/series/u/p/$T3.mkv")
	r.reload()
	r.want("their URLs are others'", r.q(rigFiles), `Harbour Lights http://one.example/movie/u/p/$T2.mkv missing
		North Pier 1x1 http://one.example/series/u/p/$T3.mkv missing
		Quiet Valley http://one.example/movie/u/p/$T1.mkv missing`)
	const all = `Glass Orchard 1x1 http://one.example/series/u/p/$T3.mkv
		Harbour Lights http://one.example/movie/u/p/$T2.mkv missing
		North Pier 1x1 http://one.example/series/u/p/$T3.mkv missing
		Paper Moonrise http://one.example/movie/u/p/$T1.mkv
		Quiet Valley http://one.example/movie/u/p/$T1.mkv missing
		Winter Ferry http://one.example/movie/u/p/$T2.mkv`
	load()
	r.want("the new ones beside them", r.q(rigFiles), all)
	load()
	r.want("and again", r.q(rigFiles), all)
	r.want("the old name", r.q(`SELECT source_name FROM vod_files WHERE id = $2 AND $1 <> ''`, old), "Quiet Valley (2018)")
	r.list(films+" ; Paper Moonrise (2021) ; http://one.example/movie/u2/p2/$T1.mkv", films+" ; Winter Ferry (2022) ; http://one.example/movie/u2/p2/$T2.mkv",
		series+" ; Glass Orchard S01 E01 ; http://one.example/series/u2/p2/$T3.mkv")
	r.reload()
	r.want("new credentials", r.q(rigFiles), strings.NewReplacer("Glass Orchard 1x1 http://one.example/series/u/p/", "Glass Orchard 1x1 http://one.example/series/u2/p2/",
		"Paper Moonrise http://one.example/movie/u/p/", "Paper Moonrise http://one.example/movie/u2/p2/", "Winter Ferry http://one.example/movie/u/p/", "Winter Ferry http://one.example/movie/u2/p2/").Replace(all))
	r.list(films + " ; Quiet Valley (2018) ; http://one.example/movie/u2/p2/$T1.mkv")
	r.reload()
	r.want("the old film has its number again", r.q(`SELECT source_url || ' ' || (source_missing_at IS NULL) FROM vod_files WHERE id = $2 AND $1 <> ''`, old), "http://one.example/movie/u2/p2/$T1.mkv true")
}

// TestRenamedEntries: another tag, year or spelling, a longer name where the
// other names stayed, and a playlist that renames everything: the titles stay
// what they are, and no film is imported twice.
func TestRenamedEntries(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	set := func(names ...string) {
		t.Helper()
		var lines []string
		for i, n := range names {
			lines = append(lines, fmt.Sprintf("%s ; %s ; http://one.example/movie/u/p/$T%d.mkv", films, n, i))
		}
		r.list(lines...)
		r.reload()
		r.importAll(nil, films)
	}
	state := func(what string, n int) {
		t.Helper()
		r.want(what, r.q(`SELECT count(*) || ' titles, ' || count(source_missing_at) || ' missing' FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`), fmt.Sprintf("%d titles, 0 missing", n))
	}
	names := []string{"Quiet Valley (2018)", "Harbour Lights", "1917", "Paper Moonrise", "Winter Ferry", "Copper Lane", "Glass Orchard"}
	set(names...)
	set("Quiet Valley 4K (2019)", "4K-DE - Harbour Lights", "1917 (2019)", "Paper Moonrise (DE)", "TR ▎ Winter Ferry", "Copper Lane: The Long Way Home", "Glass Orchard")
	state("other tags", 7)
	r.want("the names are known", r.q(`SELECT source_name FROM vod_files WHERE source_url LIKE '%' || $1 || '5.mkv'`), "Copper Lane: The Long Way Home")
	for i := range 8 {
		names = append(names, fmt.Sprintf("Film Number %c", 'A'+i))
	}
	set(names...)
	state("more films", 15)
	for i := range names {
		names[i] = fmt.Sprintf("Другое название %c", 'А'+i)
	}
	set(names...)
	state("all renamed", 15)
}

// TestReusedNumberUnknownName: a title whose playlist name was never recorded
// (added before 2.0.4) does not take the film another title already is.
func TestReusedNumberUnknownName(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	r.list(films+" ; Paper Moonrise (2021) ; http://one.example/movie/u2/p2/$T1.mkv", films+" ; Glass Orchard ; http://one.example/movie/u2/p2/$T2.mkv")
	r.reload()
	r.importAll(nil, films)
	lib := r.id(`SELECT i.library_id FROM vod_items i JOIN vod_files f ON f.item_id = i.id WHERE f.source_url LIKE '%' || $1 || '1.mkv'`, r.tag)
	for n, title := range map[string]string{"1": "Quiet Valley", "2": "Harbour Lights"} {
		item := r.id(`INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', $2, $3) RETURNING id`, lib, "old"+r.tag+n, title)
		r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url, provider_id) VALUES ('', 0, 0, $1, $2, $3)`, item, "http://one.example/movie/u/p/"+r.tag+n+".mkv", r.provider.ID)
	}
	r.reload()
	r.want("both stay what they are", r.q(rigFiles), `Glass Orchard http://one.example/movie/u2/p2/$T2.mkv
		Harbour Lights http://one.example/movie/u/p/$T2.mkv missing
		Paper Moonrise http://one.example/movie/u2/p2/$T1.mkv
		Quiet Valley http://one.example/movie/u/p/$T1.mkv missing`)
}

// oneOff imports the rig's playlist by its address, without a provider.
func (r *vodRig) oneOff(series bool, groups ...string) {
	r.t.Helper()
	var mapping []map[string]any
	for _, g := range groups {
		mapping = append(mapping, map[string]any{"name": strings.ReplaceAll(g, "$T", r.tag), "type": "vod", "as_series": series})
	}
	body, _ := json.Marshal(map[string]any{"url": r.url, "mapping": mapping})
	rr := httptest.NewRecorder()
	r.importRun(rr, httptest.NewRequest(http.MethodPost, "/api/admin/import", strings.NewReader(string(body))))
	if rr.Code != http.StatusOK {
		r.t.Fatalf("import: %d %s", rr.Code, rr.Body)
	}
}

// byHand adds a film by its address, as the API does.
func (r *vodRig) byHand(title string, year int, url string) int64 {
	r.t.Helper()
	lib, err := r.movieLibrary(r.ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	res, err := r.st.UpsertRemoteTitles(r.ctx, lib.ID, []store.RemoteTitle{{Key: "hand " + r.tag + url, Title: title, Year: year, URL: strings.ReplaceAll(url, "$T", r.tag)}})
	if err != nil {
		r.t.Fatal(err)
	}
	for _, id := range res.ItemIDs {
		return id
	}
	return 0
}

// TestOwnLoginStays: a film added by hand with another login on a provider's
// host belongs to nobody's playlist: no download and no import changes it.
func TestOwnLoginStays(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	mine := r.byHand("Quiet Valley", 2018, "http://one.example/movie/mine/mine/$T1.mkv")
	line := films + " ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv"
	const want = `Quiet Valley http://one.example/movie/mine/mine/$T1.mkv
		Quiet Valley http://one.example/movie/u/p/$T1.mkv`
	r.list(line)
	r.reload()
	r.importAll(nil, films)
	r.reload()
	r.want("beside a provider", r.q(rigFiles), want)
	r.exec(`DELETE FROM vod_items i USING vod_files f WHERE f.item_id = i.id AND f.provider_id = $1`, r.provider.ID)
	r.oneOff(false, films)
	r.want("beside a playlist without a provider", r.q(rigFiles), want)
	r.list(strings.Replace(line, "/u/p/", "/u2/p2/", 1))
	r.oneOff(false, films)
	r.want("the playlist's film follows its login", r.q(rigFiles), strings.Replace(want, "/u/p/", "/u2/p2/", 1))
	r.want("the own title", r.q(`SELECT count(*)::text FROM vod_items WHERE id = $2 AND $1 <> ''`, mine), "1")
}

// TestMergeKeepsIDs: of two copies of a film the one with TMDB's details
// stays, else the older one, and the apps' id of the other one leads to it.
func TestMergeKeepsIDs(t *testing.T) {
	for _, tc := range []struct {
		name             string
		oldTMDB, newTMDB int
		keepOld          bool
	}{{"none", 0, 0, true}, {"the older", 7001, 0, true}, {"the newer", 0, 7002, false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newVODRig(t)
			films := "DE | Films $T"
			r.list(films + " ; Quiet Valley (2018) ; http://one.example/movie/u2/p2/$T1.mkv")
			older := r.byHand("Quiet Valley", 2018, "http://one.example/movie/u/p/$T1.mkv")
			r.exec(`UPDATE vod_files SET provider_id = $1 WHERE item_id = $2`, r.provider.ID, older)
			newer := r.byHand("Quiet Valley", 2018, "http://one.example/movie/u2/p2/$T1.mkv")
			r.exec(`UPDATE vod_items SET tmdb_id = NULLIF($1, 0) WHERE id = $2`, tc.oldTMDB, older)
			r.exec(`UPDATE vod_items SET tmdb_id = NULLIF($1, 0) WHERE id = $2`, tc.newTMDB, newer)
			r.exec(`INSERT INTO stream_moved (stream_id, item_id) VALUES ($1, $2), ($1 + 1, $3)`, 90_000_000+older*2, older, newer)
			keep, gone := older, newer
			if !tc.keepOld {
				keep, gone = newer, older
			}
			r.reload()
			r.want("one film", r.q(rigFiles), "Quiet Valley http://one.example/movie/u2/p2/$T1.mkv")
			r.want("which", r.q(`SELECT (item_id = $2)::text || (provider_id IS NOT NULL) FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`, keep), "truetrue")
			for _, id := range []int64{store.MovieIDBase + gone, 90_000_000 + older*2, 90_000_000 + older*2 + 1} {
				if item, _, err := r.st.MovedStream(r.ctx, id); err != nil || item != keep {
					t.Errorf("id %d leads to %d (%v), want %d", id, item, err, keep)
				}
			}
		})
	}
}

// TestMergeKeepsRecords: what names a copy or its file – an XUI import's
// record, a Created channel's programme – names the title that stays.
func TestMergeKeepsRecords(t *testing.T) {
	r := newVODRig(t)
	films, series := "DE | Films $T", "DE | Series $T"
	r.list(films+" ; Quiet Valley (2018) ; http://one.example/movie/u2/p2/$T1.mkv", series+" ; North Pier S01 E01 ; http://one.example/series/u2/p2/$T3.mkv")
	r.reload()
	r.importAll(map[string]any{"as_series": true}, series)
	older := r.byHand("Quiet Valley", 2018, "http://one.example/movie/u/p/$T1.mkv")
	r.exec(`UPDATE vod_files SET provider_id = $1 WHERE item_id = $2`, r.provider.ID, older)
	newer := r.byHand("Quiet Valley", 2018, "http://one.example/movie/u2/p2/$T1.mkv")
	// the episode under its old address beside the new one
	r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, episode_id, source_url, provider_id) SELECT '', 0, 0, item_id, episode_id, 'http://one.example/series/u/p/' || $1 || '3.mkv', provider_id
		FROM vod_files WHERE source_url LIKE '%/series/u2/%' || $1 || '%'`, r.tag)
	r.exec(`INSERT INTO xui_import_map (source, kind, xui_id, local_id) VALUES ($1, 'movie', 1, $2)`, "test"+r.tag, newer)
	r.exec(`WITH s AS (INSERT INTO streams (name, stream_slug, source_url, stream_type) VALUES ('Own ' || $1, 'own-' || $1, 'playout:' || $1, 'live') RETURNING id),
		c AS (INSERT INTO playout_channels (stream_id) SELECT id FROM s RETURNING stream_id)
		INSERT INTO playout_items (stream_id, position, file_id) SELECT stream_id, row_number() OVER (ORDER BY f.id), f.id FROM c, vod_files f
		WHERE f.source_url LIKE '%/movie/u2/%' || $1 || '%' OR f.source_url LIKE '%/series/u/%' || $1 || '%'`, r.tag)

	const programmes = `SELECT f.source_url FROM playout_items p JOIN streams s ON s.id = p.stream_id JOIN vod_files f ON f.id = p.file_id WHERE s.name = 'Own ' || $1 ORDER BY p.position`
	r.reload()
	r.want("merged", r.q(rigFiles), `North Pier 1x1 http://one.example/series/u2/p2/$T3.mkv
		Quiet Valley http://one.example/movie/u2/p2/$T1.mkv`)
	r.want("the XUI record", r.q(`SELECT (local_id = $2)::text FROM xui_import_map WHERE source = 'test' || $1`, older), "true")
	r.want("the channel's programmes", r.q(programmes), `http://one.example/movie/u2/p2/$T1.mkv
		http://one.example/series/u2/p2/$T3.mkv`)
	// a source removed by hand: the title's other one plays, a removed title's file goes on
	r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url) VALUES ('', 0, 0, $1, 'http://mine.example/' || $2 || '.mkv')`, older, r.tag)
	r.call(r.deleteTitleSource, "DELETE", "", r.id(fileOf, r.tag, "1.mkv"), nil, 204)
	r.want("the other source", r.q(programmes), `http://mine.example/$T.mkv
		http://one.example/series/u2/p2/$T3.mkv`)
	r.exec(`DELETE FROM vod_items WHERE id = $1`, older)
	r.want("the title is gone, its file still shown", r.q(programmes), `http://mine.example/$T.mkv
		http://one.example/series/u2/p2/$T3.mkv`)
}

// TestMergeKeepsWhatWasSet: the title that stays, here the newer one with
// TMDB's details, has the older one's category and the lines' newest watch
// position; a copy whose link was edited by hand is no copy.
func TestMergeKeepsWhatWasSet(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	r.list(films+" ; Quiet Valley (2018) ; http://one.example/movie/u2/p2/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u2/p2/$T2.mkv")
	older, newer := r.byHand("Quiet Valley", 2018, "http://one.example/movie/u/p/$T1.mkv"), r.byHand("Quiet Valley", 2018, "http://one.example/movie/u2/p2/$T1.mkv")
	lights, edited := r.byHand("Harbour Lights", 2020, "http://one.example/movie/u/p/$T2.mkv"), r.byHand("Harbour Lights", 2020, "http://mine.example/$T.mkv")
	r.exec(`UPDATE vod_files SET provider_id = $1 WHERE item_id = ANY($2)`, r.provider.ID, []int64{older, newer, lights})
	r.exec(`UPDATE vod_items SET tmdb_id = 7003 WHERE id = $1`, newer)
	r.call(r.editTitleSource, "PATCH", "", r.id(`SELECT id FROM vod_files WHERE item_id = $1`, edited), map[string]any{"source_url": "http://one.example/movie/u2/p2/" + r.tag + "2.mkv"}, 204)
	for n, item := range map[string]int64{"mine": older, "import's": newer} {
		r.exec(`WITH c AS (INSERT INTO categories (name, category_type) VALUES ($1, 'vod') RETURNING id) INSERT INTO vod_item_categories (item_id, category_id) SELECT $2, id FROM c`, n+" "+r.tag, item)
	}
	r.exec(`WITH c AS (INSERT INTO categories (name, category_type, sort_order) VALUES ($1, 'vod', -1) RETURNING id) INSERT INTO vod_item_categories (item_id, category_id) SELECT $2, id FROM c`, "also mine "+r.tag, older)
	a := r.id(`INSERT INTO users (username, password) VALUES ('a' || $1, 'x') RETURNING id`, r.tag)
	b := r.id(`INSERT INTO users (username, password) VALUES ('b' || $1, 'x') RETURNING id`, r.tag)
	t.Cleanup(func() { r.exec(`DELETE FROM users WHERE id = ANY($1)`, []int64{a, b}) })
	watched := func(line, item int64, pos, ago int) {
		r.exec(`INSERT INTO line_progress (user_id, key, pos, dur, at) VALUES ($1, 'movie:' || $2::bigint, $3, 5000, now() - make_interval(mins => $4))`, line, store.MovieIDBase+item, pos, ago)
	}
	watched(a, older, 900, 1)
	watched(a, newer, 100, 60)
	watched(b, older, 200, 60)
	watched(b, newer, 700, 1)
	r.reload()
	r.want("one film", r.q(`SELECT string_agg(i.id::text, ' ' ORDER BY i.id) FROM vod_items i WHERE i.id = ANY($2) AND $1 <> ''`, []int64{older, newer}), fmt.Sprint(newer))
	r.want("the categories", r.q(`SELECT c.name || CASE WHEN x.main THEN ' (main)' ELSE '' END FROM vod_item_categories x JOIN categories c ON c.id = x.category_id WHERE x.item_id = $2 AND $1 <> '' ORDER BY 1`, newer), "also mine $T\nmine $T (main)")
	r.want("the positions", r.q(`SELECT u.username || ' ' || (p.key = 'movie:' || $3::bigint) || ' ' || p.pos FROM line_progress p JOIN users u ON u.id = p.user_id WHERE u.id = ANY($2) AND $1 <> '' ORDER BY 1`, []int64{a, b}, store.MovieIDBase+newer),
		"a$T true 900\nb$T true 700")
	r.want("the edited one", r.q(`SELECT source_url FROM vod_files WHERE item_id = $2 AND $1 <> ''`, edited), "http://one.example/movie/u2/p2/$T2.mkv")
	r.want("beside the followed one", r.q(`SELECT source_url FROM vod_files WHERE item_id = $2 AND $1 <> ''`, lights), "http://one.example/movie/u2/p2/$T2.mkv")
}

// TestLinkByHand: a link edited by hand stays as it is through downloads and
// imports, on the provider's host and on another one; "Use the playlist's
// link" brings back the playlist's, with the address it has by then.
func TestLinkByHand(t *testing.T) {
	r := newVODRig(t)
	films, series := "DE | Films $T", "DE | Series $T"
	set := func(cred string) {
		r.list(films+" ; Quiet Valley (2018) ; http://one.example/movie/"+cred+"/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/"+cred+"/$T2.mkv",
			series+" ; North Pier S01 E01 ; http://one.example/series/"+cred+"/$T3.mkv")
	}
	load := func() {
		r.importAll(nil, films)
		r.importAll(map[string]any{"as_series": true}, series)
		r.reload()
	}
	set("u/p")
	load()
	film, other, ep := r.id(fileOf, r.tag, "1.mkv"), r.id(fileOf, r.tag, "2.mkv"), r.id(fileOf, r.tag, "3.mkv")
	item := r.id(`SELECT item_id FROM vod_files WHERE id = $1`, film)
	edit := func(id int64, url string) {
		t.Helper()
		r.call(r.editTitleSource, "PATCH", "", id, map[string]any{"source_url": strings.ReplaceAll(url, "$T", r.tag)}, 204)
	}
	edit(film, "http://one.example/movie/u/p/$T9.mkv")
	edit(other, "http://mine.example/$T.mkv")
	edit(ep, "http://one.example/series/u/p/$T8.mkv")
	r.call(r.editTitleSource, "PATCH", "", film, map[string]any{"user_agent": "Mine/1", "referer": "http://mine.example/"}, 204)
	r.call(r.editTitleSource, "PATCH", "", other, map[string]any{"user_agent": "Mine/1", "referer": "http://mine.example/"}, 204)
	const byHand = `Harbour Lights http://mine.example/$T.mkv
		North Pier 1x1 http://one.example/series/u/p/$T8.mkv
		Quiet Valley http://one.example/movie/u/p/$T9.mkv`
	load()
	r.want("the same playlist again", r.q(rigFiles), byHand)
	set("u2/p2")
	r.reload()
	load()
	r.want("new credentials", r.q(rigFiles), byHand)
	links := 0
	for _, f := range r.call(r.getItem, "GET", "", item, nil, 200)["files"].([]any) {
		if f.(map[string]any)["playlist_url"] == "http://one.example/movie/u2/p2/"+r.tag+"1.mkv" {
			links++
		}
	}
	if links != 1 {
		t.Fatal("the title does not say that its link is not the playlist's")
	}
	// the playlist gives the edited film's number to another one: that film is imported
	r.list(films + " ; Paper Moonrise (2021) ; http://one.example/movie/u2/p2/$T1.mkv")
	r.reload()
	r.importAll(nil, films)
	r.want("another film under its old link", r.q(`SELECT i.title FROM vod_files f JOIN vod_items i ON i.id = f.item_id WHERE f.source_url LIKE '%/u2/%' || $1 || '1.mkv'`), "Paper Moonrise")
	r.exec(`DELETE FROM vod_items WHERE title = 'Paper Moonrise' AND id IN (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '%')`, r.tag)
	set("u2/p2")
	r.playlist.Store(strings.Replace(r.playlist.Load().(string), "\nhttp://one.example/movie/u2/p2/"+r.tag+"2", "\n#EXTVLCOPT:http-user-agent=Listed/2\nhttp://one.example/movie/u2/p2/"+r.tag+"2", 1))
	r.reload()
	r.prov.Forget(r.provider.ID) // as after a restart
	for _, id := range []int64{film, other, ep} {
		r.call(r.editTitleSource, "PATCH", "", id, map[string]any{"playlist_link": true}, 204)
	}
	r.call(r.editTitleSource, "PATCH", "", film, map[string]any{"playlist_link": true}, 409) // it has it
	const back = `Harbour Lights http://one.example/movie/u2/p2/$T2.mkv
		North Pier 1x1 http://one.example/series/u2/p2/$T3.mkv
		Quiet Valley http://one.example/movie/u2/p2/$T1.mkv`
	r.want("back", r.q(rigFiles), back)
	r.want("asked for as the playlist says", r.q(`SELECT source_user_agent || '|' || source_referer FROM vod_files WHERE source_url LIKE '%/movie/%' || $1 || '%' ORDER BY id`), "|\nListed/2|")
	r.want("the provider's again", r.q(`SELECT count(*)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%' AND provider_id = $2`, r.provider.ID), "3")
	set("u3/p3")
	r.reload()
	r.want("and it follows", r.q(rigFiles), strings.ReplaceAll(back, "/u2/p2/", "/u3/p3/"))
}

// TestEmptyAndShortPlaylist: a download without entries is a failed one, and
// a much shorter list than before marks nothing until a second download says
// the same. Channels and library titles alike.
func TestEmptyAndShortPlaylist(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	var all []string
	for n := 1; n <= 5; n++ {
		all = append(all, fmt.Sprintf("%s ; Film %d ; http://one.example/movie/u/p/$T%d.mkv", films, n, n))
	}
	r.list(all...)
	r.importAll(nil, films)
	for n := 1; n <= 5; n++ {
		r.exec(`INSERT INTO streams (name, stream_slug, source_url, stream_type, provider_id) VALUES ('Ch ' || $1, 'ch-' || $1, 'http://one.example/live/u/p/' || $1 || '.ts', 'live', $2)`, r.tag+strconv.Itoa(n), r.provider.ID)
		all = append(all, fmt.Sprintf("DE | TV $T ; Ch %d ; http://one.example/live/u/p/$T%d.ts", n, n))
	}
	r.list(all...)
	r.reload()
	missing := func(what, want string) {
		t.Helper()
		r.want(what, r.q(`SELECT (SELECT count(*) FROM streams WHERE provider_id = $2 AND source_missing_at IS NOT NULL) || ' channels, ' ||
			(SELECT count(*) FROM vod_files WHERE provider_id = $2 AND source_missing_at IS NOT NULL) || ' films' WHERE $1 <> ''`, r.provider.ID), want)
	}
	missing("all there", "0 channels, 0 films")

	r.list()
	if _, err := r.prov.Playlist(r.ctx, r.provider, true); err == nil {
		t.Fatal("a playlist without entries is a success")
	}
	if pl := r.prov.Cached(r.provider.ID); pl == nil || len(pl.Entries) != 10 {
		t.Fatal("the last good playlist is gone")
	}
	missing("empty", "0 channels, 0 films")
	r.want("the provider shows the error", r.q(`SELECT (last_error <> '')::text || entry_count FROM providers WHERE id = $2 AND $1 <> ''`, r.provider.ID), "true10")

	short := append(append([]string{}, all[:2]...), all[5:7]...)
	r.list(short...)
	r.reload()
	missing("2 of 5", "0 channels, 0 films")
	r.list(all...)
	r.reload()
	r.list(short...)
	r.reload()
	missing("short again after a full one", "0 channels, 0 films")
	r.reload()
	missing("confirmed", "3 channels, 3 films")
	r.list(all...)
	r.reload()
	missing("back", "0 channels, 0 films")
	r.list(all[:9]...)
	r.reload()
	missing("one channel left", "1 channels, 0 films")
	r.list(all[:5]...)
	r.reload()
	missing("only the channels are gone", "1 channels, 0 films")
	r.reload()
	missing("really", "5 channels, 0 films")

	// two short lists that each have another part: only what neither has is gone
	r.list(all...)
	r.reload()
	missing("back again", "0 channels, 0 films")
	r.list(all[0], all[1], all[5], all[6])
	r.reload()
	missing("one part", "0 channels, 0 films")
	r.list(all[2], all[3], all[7], all[8])
	r.reload()
	missing("another part", "1 channels, 1 films")
	r.want("the one neither has", r.q(`SELECT source_url FROM vod_files WHERE source_url LIKE '%' || $1 || '%' AND source_missing_at IS NOT NULL`), "http://one.example/movie/u/p/$T5.mkv")
	r.list(all[:9]...)
	r.reload()
	missing("a full one after them", "1 channels, 0 films")
}

// TestMovedSeriesReimport: a series moved to another library gets its new
// episodes there, by its addresses or its provider, and is not made again.
func TestMovedSeriesReimport(t *testing.T) {
	r := newVODRig(t)
	const series = "DE | Series $T"
	line := func(cred string, n int) string {
		return fmt.Sprintf("%s ; North Pier $T S01 E0%d ; http://one.example/series/%s/$T%d.mkv", series, n, cred, n)
	}
	load := func(lines ...string) {
		t.Helper()
		r.list(lines...)
		r.reload()
		r.importAll(map[string]any{"as_series": true}, series)
	}
	load(line("u/p", 1), line("u/p", 2))
	item := r.id(`SELECT DISTINCT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`, r.tag)
	name, kind, source := "Zz moved "+r.tag, "series", "remote"
	lib, err := r.st.SaveLibrary(r.ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &source})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.st.DeleteLibrary(r.ctx, lib.ID) })
	if err := r.st.MoveTitle(r.ctx, item, lib.ID); err != nil {
		t.Fatal(err)
	}
	const where = `SELECT DISTINCT i.id::text || ' ' || (i.library_id = $2) || ' ' || (SELECT count(*) FROM vod_files x WHERE x.item_id = i.id) FROM vod_items i JOIN vod_files f ON f.item_id = i.id WHERE f.source_url LIKE '%' || $1 || '%'`
	load(line("u/p", 1), line("u/p", 2), line("u/p", 3))
	r.want("by its addresses", r.q(where, lib.ID), fmt.Sprint(item, " true 3"))
	r.exec(`DELETE FROM vod_files WHERE source_url LIKE '%' || $1 || '2.mkv' OR source_url LIKE '%' || $1 || '3.mkv'`, r.tag)
	load(line("u/p", 4))
	r.want("by its provider", r.q(where, lib.ID), fmt.Sprint(item, " true 2"))
	// episodes that came as VOD streams (importing the group as films) join it too
	r.list(line("u/p", 4), line("u/p", 5))
	r.reload()
	r.importAll(nil, series)
	if _, err := r.moveToSeries(r.ctx, nil, false); err != nil {
		t.Fatal(err)
	}
	r.want("as streams", r.q(where, lib.ID), fmt.Sprint(item, " true 3"))
	r.want("no stream left", r.q(`SELECT count(*)::text FROM streams WHERE source_url LIKE '%' || $1 || '%'`), "0")
	// the same name in the other language is a series of its own
	r.list("EN | Series $T ; North Pier $T S01 E01 ; http://one.example/series/u/p/$T6.mkv")
	r.reload()
	r.importAll(map[string]any{"as_series": true}, "EN | Series $T")
	r.want("another language", r.q(`SELECT count(DISTINCT item_id)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`), "2")
}

// TestLinkByHandUnknownOrigin: a link edited before the title's provider and
// playlist name were ever recorded stays, too; the next download says whose
// the old one was. One of a title added by hand is nobody's.
func TestLinkByHandUnknownOrigin(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	line := films + " ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv"
	film := r.byHand("Quiet Valley", 2018, "http://one.example/movie/u/p/$T1.mkv")
	own := r.byHand("Harbour Lights", 2020, "http://mine.example/$T.mkv")
	file := func(item int64) map[string]any {
		t.Helper()
		return r.call(r.getItem, "GET", "", item, nil, 200)["files"].([]any)[0].(map[string]any)
	}
	for _, item := range []int64{film, own} {
		id := int64(file(item)["id"].(float64))
		r.call(r.editTitleSource, "PATCH", "", id, map[string]any{"source_url": fmt.Sprintf("http://other.example/%s%d.mkv", r.tag, item)}, 204)
		r.call(r.editTitleSource, "PATCH", "", id, map[string]any{"playlist_link": true}, 409)
	}
	edited := r.q(rigFiles)
	r.list(line)
	r.reload()
	r.importAll(nil, films)
	r.want("the same playlist", r.q(rigFiles), edited)
	r.list(strings.Replace(line, "/u/p/", "/u2/p2/", 1))
	r.reload()
	r.importAll(nil, films)
	r.want("new credentials", r.q(rigFiles), edited)
	if f := file(film); f["by_hand"] != true || f["playlist_url"] != "http://one.example/movie/u2/p2/"+r.tag+"1.mkv" {
		t.Fatalf("the playlist's link: %v", f)
	}
	if f := file(own); f["by_hand"] != nil || f["playlist_url"] != nil {
		t.Fatalf("a title of nobody's playlist: %v", f)
	}
	r.call(r.editTitleSource, "PATCH", "", int64(file(film)["id"].(float64)), map[string]any{"playlist_link": true}, 204)
	r.want("the provider's", r.q(`SELECT (provider_id = $2)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv' AND item_id = $3`, r.provider.ID, film), "true")
}

// TestMovedSeriesOneLanguage: a series from before the languages were stored,
// moved to another library, gets one language's episodes – the ones it has
// addresses of; the other language is a series of its own.
func TestMovedSeriesOneLanguage(t *testing.T) {
	r := newVODRig(t)
	en, de := "EN | Series $T", "DE | Series $T"
	line := func(group string, ep, n int) string {
		return fmt.Sprintf("%s ; North Pier $T S01 E0%d ; http://one.example/series/u/p/$T%d.mkv", group, ep, n)
	}
	r.list(line(de, 1, 1), line(de, 2, 2))
	r.reload()
	r.importAll(map[string]any{"as_series": true}, de)
	item := r.id(`SELECT DISTINCT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`, r.tag)
	name, kind, source := "Zz moved "+r.tag, "series", "remote"
	lib, err := r.st.SaveLibrary(r.ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &source})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.st.DeleteLibrary(r.ctx, lib.ID) })
	if err := r.st.MoveTitle(r.ctx, item, lib.ID); err != nil {
		t.Fatal(err)
	}
	const where = `SELECT i.language || ' ' || (i.id = $2) || ' ' || string_agg(right(split_part(f.source_url, '.mkv', 1), 1), ',' ORDER BY f.source_url)
		FROM vod_items i JOIN vod_files f ON f.item_id = i.id WHERE f.source_url LIKE '%' || $1 || '%' GROUP BY i.id, i.language ORDER BY 1`
	for _, tc := range []struct{ what, sql string }{{"by its addresses", ""}, {"by its provider", `UPDATE vod_files SET source_url = replace(source_url, '/u/p/', '/old/old/') WHERE source_url LIKE '%' || $1 || '%'`}} {
		r.exec(`DELETE FROM vod_items i USING vod_files f WHERE f.item_id = i.id AND i.id <> $2 AND f.source_url LIKE '%' || $1 || '%'`, r.tag, item)
		r.exec(`UPDATE vod_items SET language = '' WHERE id = $1`, item)
		if tc.sql != "" {
			r.exec(tc.sql, r.tag)
			r.exec(`DELETE FROM vod_files WHERE source_url LIKE '%' || $1 || '3.mkv'`, r.tag)
		}
		r.list(line(en, 1, 4), line(en, 2, 5), line(en, 3, 6), line(de, 1, 1), line(de, 2, 2), line(de, 3, 3))
		if tc.sql == "" {
			r.reload()
		}
		r.importAll(map[string]any{"as_series": true}, en, de)
		r.want(tc.what+": titles", r.q(`SELECT count(DISTINCT item_id)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`), "2")
		if tc.sql == "" {
			r.want(tc.what, r.q(where, item), "de-DE true 1,2,3\nen-US false 4,5,6")
		}
	}
}

// Names that earlier versions stored with unreadable letters are the same
// titles once the playlist's encoding is read: they play on, get their name,
// and no import makes them a second time.
func TestUnreadableNamesAreTheSameTitles(t *testing.T) {
	r := newVODRig(t)
	films, series := "FR | Films $T", "FR | Series $T"
	r.list(films+" ; Café étoilé (2018) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv",
		series+" ; Vallée (2019) S01 E01 ; http://one.example/series/u/p/$T3.mkv")
	load := func() {
		t.Helper()
		r.importAll(nil, films)
		r.importAll(map[string]any{"as_series": true}, series)
	}
	r.reload()
	load()
	want := r.q(rigFiles)
	garble := `translate(%s, 'éÉ', '��')`
	r.exec(`UPDATE vod_items SET title = `+fmt.Sprintf(garble, "title")+`, folder = `+fmt.Sprintf(garble, "folder")+`, metadata_at = now(), metadata_error = 'no match'
		WHERE id IN (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '%')`, r.tag)
	r.exec(`UPDATE vod_files SET source_name = `+fmt.Sprintf(garble, "source_name")+` WHERE source_url LIKE '%' || $1 || '%'`, r.tag)
	r.reload()
	r.want("the names are read", r.q(rigFiles), want)
	r.want("and asked for at TMDB", r.q(`SELECT DISTINCT (i.metadata_at IS NULL)::text FROM vod_items i JOIN vod_files f ON f.item_id = i.id WHERE f.source_url LIKE '%' || $1 || '%' AND i.title LIKE '%é%'`), "true")
	load()
	r.want("nothing twice", r.q(rigFiles), want)
	r.want("the series' key", r.q(`SELECT DISTINCT i.folder FROM vod_items i JOIN vod_files f ON f.item_id = i.id WHERE f.source_url LIKE '%' || $1 || '3.mkv'`), "vallée (2019)")
}

// Episodes that an earlier version took for films ("S01 EP02") go into their
// series at the next import, and are no films beside it any more. A film
// that only has the same URL stays.
func TestFilmsThatAreEpisodes(t *testing.T) {
	r := newVODRig(t)
	group := "DE | Shows $T"
	r.list(group+" ; Quiet Valley S01 EP01 ; http://one.example/movie/u/p/$T1.mkv", group+" ; Quiet Valley S01 EP02 ; http://one.example/movie/u/p/$T2.mkv")
	r.reload()
	lib, err := r.movieLibrary(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var films []store.RemoteTitle
	for i, name := range []string{"Quiet Valley S01 EP01", "Harbour Lights"} { // as 2.0.4 had them
		films = append(films, store.RemoteTitle{Key: "old " + r.tag + name, Title: name, URL: fmt.Sprintf("http://one.example/movie/u/p/%s%d.mkv", r.tag, i+1)})
	}
	old, err := r.st.UpsertRemoteTitles(r.ctx, lib.ID, films)
	if err != nil {
		t.Fatal(err)
	}
	film := old.ItemIDs[films[0].Key]
	res := r.importAll(map[string]any{"as_series": true}, group)
	r.want("one title each", r.q(rigFiles), `Harbour Lights http://one.example/movie/u/p/$T2.mkv
		Quiet Valley 1x1 http://one.example/movie/u/p/$T1.mkv
		Quiet Valley 1x2 http://one.example/movie/u/p/$T2.mkv`)
	if res.Moved != 1 {
		t.Errorf("the import says %d were moved", res.Moved)
	}
	item, ep, err := r.st.MovedStream(r.ctx, store.MovieIDBase+film)
	if err != nil || ep == 0 || ep != r.id(`SELECT episode_id FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv'`, r.tag) {
		t.Errorf("the film's old id: item %d, episode %d, %v", item, ep, err)
	}
}

// unnamed makes the rig's titles ones from before the names were recorded.
func (r *vodRig) unnamed() {
	r.t.Helper()
	r.exec(`UPDATE vod_files SET source_name = '' WHERE source_url LIKE '%' || $1 || '%'`, r.tag)
}

// TestUnnamedTitleKeepsItsFilm: titles whose playlist name nobody knows, from
// a playlist imported by its address. One whose URL is surely another film's
// by now does not play it; all that may still be the same title play on.
func TestUnnamedTitleKeepsItsFilm(t *testing.T) {
	r := newVODRig(t)
	films, series := "Films $T", "Shows $T"
	r.list(films+" ; Quiet Valley (2001) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Harbour Lights ; http://one.example/movie/u/p/$T2.mkv",
		films+" ; Copper Lane (2015) ; http://one.example/movie/u/p/$T3.mkv", films+" ; Winter Ferry ; http://one.example/movie/u/p/$T4.mkv",
		films+" ; Glass Orchard (1999) ; http://one.example/movie/u/p/$T5.mkv", films+" ; Paper Lantern (1990) ; http://one.example/movie/u/p/$T6.mkv")
	r.oneOff(false, films)
	r.list(series+" ; North Pier (2004) S01 E01 ; http://one.example/series/u/p/$T7.mkv", series+" ; South Pier (2004) S01 E01 ; http://one.example/series/u/p/$T8.mkv")
	r.oneOff(true, series)
	r.unnamed()
	r.exec(`UPDATE vod_items i SET title = 'Some Hit', year = 1987, tmdb_id = 9101 FROM vod_files f WHERE f.item_id = i.id AND f.source_url LIKE '%' || $1 || '5.mkv'`, r.tag) // TMDB took it for another film
	if err := r.st.SameTitle(r.ctx, r.id(fileOf, r.tag, "6.mkv")); err != nil {
		t.Fatal(err)
	}
	r.list(films+" ; Paper Moonrise (2021) ; http://one.example/movie/u/p/$T1.mkv", // another year
		films+" ; Night Train ; http://one.example/movie/u/p/$T2.mkv", films+" ; Harbour Lights ; http://one.example/movie/u/p/$T12.mkv", // listed elsewhere
		films+" ; Kupfergasse (2015) ; http://one.example/movie/u/p/$T3.mkv", // the same year: translated
		films+" ; Winterfähre ; http://one.example/movie/u/p/$T4.mkv",        // nothing says more
		films+" ; Glass Orchard (1999) ; http://one.example/movie/u/p/$T5.mkv",
		films+" ; Papierlaterne (2012) ; http://one.example/movie/u/p/$T6.mkv", // the operator said so
		series+" ; Glass Tower (2020) S01 E01 ; http://one.example/series/u/p/$T7.mkv", series+" ; South Pier (2004) S01 E02 ; http://one.example/series/u/p/$T8.mkv")
	r.oneOff(false, films)
	const blocked = `SELECT i.title || ' < ' || f.source_name FROM vod_files f JOIN vod_items i ON i.id = f.item_id WHERE f.source_url LIKE '%' || $1 || '%' AND f.source_reused AND f.source_missing_at IS NOT NULL ORDER BY 1`
	const want = `Harbour Lights < Harbour Lights
		North Pier < north pier (2004) S01E01
		Quiet Valley < Quiet Valley (2001)`
	r.want("do not play another film", r.q(blocked), want)
	r.want("the new films are there", r.q(`SELECT i.title FROM vod_files f JOIN vod_items i ON i.id = f.item_id WHERE f.source_url LIKE '%' || $1 || '%' AND NOT f.source_reused AND i.title IN ('Paper Moonrise', 'Night Train', 'Kupfergasse') ORDER BY 1`), "Night Train\nPaper Moonrise")
	r.oneOff(false, films)
	r.want("and it stays so", r.q(blocked), want)
}

// TestNameKeptWhileMissing: a film from before the names were recorded leaves
// the playlist, and its URL comes back as another film: its name, known from
// the last download, is kept, and with it the film.
func TestNameKeptWhileMissing(t *testing.T) {
	r := newVODRig(t)
	films := "Films $T"
	stay := []string{films + " ; Harbour Lights ; http://one.example/movie/u/p/$T2.mkv", films + " ; Winter Ferry ; http://one.example/movie/u/p/$T3.mkv"}
	r.list(append(stay, films+" ; Quiet Valley ; http://one.example/movie/u/p/$T1.mkv")...)
	r.reload()
	r.importAll(nil, films)
	r.unnamed()
	r.list(stay...)
	r.reload()
	r.want("the name", r.q(`SELECT source_name FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv'`), "Quiet Valley")
	r.list(append(stay, films+" ; Paper Moonrise ; http://one.example/movie/u/p/$T1.mkv")...)
	r.reload()
	r.importAll(nil, films)
	r.want("both films", r.q(rigFiles), `Harbour Lights http://one.example/movie/u/p/$T2.mkv
		Paper Moonrise http://one.example/movie/u/p/$T1.mkv
		Quiet Valley http://one.example/movie/u/p/$T1.mkv missing
		Winter Ferry http://one.example/movie/u/p/$T3.mkv`)
}

// TestUnnamedNumberOfAnotherFilm: with new credentials, a title without a
// recorded name does not follow its number to a film of another name and year.
func TestUnnamedNumberOfAnotherFilm(t *testing.T) {
	r := newVODRig(t)
	films := "Films $T"
	r.list(films+" ; Quiet Valley (2001) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv", films+" ; Copper Lane (2015) ; http://one.example/movie/u/p/$T3.mkv")
	r.reload()
	r.importAll(nil, films)
	r.unnamed()
	r.exec(`DELETE FROM provider_snapshots WHERE provider_id = $1`, r.provider.ID)
	r.list(films+" ; Paper Moonrise (2021) ; http://one.example/movie/u2/p2/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u2/p2/$T2.mkv", films+" ; Kupfergasse (2015) ; http://one.example/movie/u2/p2/$T3.mkv")
	r.reload()
	r.importAll(nil, films)
	r.want("each its own", r.q(rigFiles), `Copper Lane http://one.example/movie/u2/p2/$T3.mkv
		Harbour Lights http://one.example/movie/u2/p2/$T2.mkv
		Paper Moonrise http://one.example/movie/u2/p2/$T1.mkv
		Quiet Valley http://one.example/movie/u/p/$T1.mkv missing`)
}
