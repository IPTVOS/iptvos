package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

func (r *vodRig) id(sql string, args ...any) int64 {
	r.t.Helper()
	var id int64
	if err := r.pool.QueryRow(r.ctx, sql, args...).Scan(&id); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (r *vodRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.ctx, sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

// call runs a handler of a path with {id}.
func (r *vodRig) call(f http.HandlerFunc, method, query string, id int64, body any, want int) map[string]any {
	r.t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, "/x?"+query, strings.NewReader(string(b)))
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	req = req.WithContext(adminauth.WithPrincipal(req.Context(), &adminauth.Principal{APIKey: true}))
	rr := httptest.NewRecorder()
	f(rr, req)
	if rr.Code != want {
		r.t.Fatalf("%s %s %v: %d %s, want %d", method, query, body, rr.Code, rr.Body, want)
	}
	out := map[string]any{}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return out
}

const fileOf = `SELECT id FROM vod_files WHERE source_url LIKE '%' || $1 || $2`

// TestMissingTitles: titles whose provider no longer lists them are counted
// and found by the filter, a series by its episodes, and leave it again.
func TestMissingTitles(t *testing.T) {
	r := newVODRig(t)
	all := []string{"DE | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", "DE | Films $T ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv",
		"DE | Series $T ; North Pier S01 E01 ; http://one.example/series/u/p/$T3.mkv", "DE | Series $T ; North Pier S01 E02 ; http://one.example/series/u/p/$T4.mkv"}
	r.list(all...)
	r.importAll(nil, "DE | Films $T")
	r.importAll(map[string]any{"as_series": true}, "DE | Series $T")
	check := func(kind, titles string, episodes int) {
		t.Helper()
		out := r.call(r.listTitles, "GET", "kind="+kind+"&state=missing&sort=title", 0, nil, 200)
		var got []string
		for _, x := range out["titles"].([]any) {
			m := x.(map[string]any)
			if s := r.id(`SELECT count(*) FROM vod_files WHERE item_id = $1 AND source_url LIKE '%' || $2 || '%'`, m["item_id"], r.tag); s > 0 {
				got = append(got, m["title"].(string))
				if int(m["missing"].(float64)) != episodes {
					t.Errorf("%s: missing %v, want %d", m["title"], m["missing"], episodes)
				}
			}
		}
		if s := strings.Join(got, ","); s != titles || int(out["counts"].(map[string]any)["missing"].(float64)) != int(out["total"].(float64)) {
			t.Fatalf("missing %s: %q, want %q (%v)", kind, s, titles, out["counts"])
		}
	}
	check("movie", "", 0)
	r.list(all[1], all[2])
	r.reload()
	check("movie", "Quiet Valley", 1)
	check("series", "North Pier", 1)
	gone := ""
	for _, e := range r.call(r.getItem, "GET", "", r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '4.mkv'`, r.tag), nil, 200)["episodes"].([]any) {
		if m := e.(map[string]any); m["missing"] == true {
			gone += fmt.Sprint(m["episode"], " ")
		}
	}
	r.want("the episode itself says so", gone, "2 ")
	// a second source that is there: not missing
	item := r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv'`, r.tag)
	r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url) VALUES ('', 0, 0, $1, 'http://mine.example/' || $2 || '.mkv')`, item, r.tag)
	check("movie", "", 0)
	r.exec(`DELETE FROM vod_files WHERE source_url LIKE 'http://mine.example/%'`)
	r.list(all...)
	r.reload()
	check("movie", "", 0)
	check("series", "", 0)
}

// TestTitleSources: the address of one source, its removal, the servers of
// a title, and what is refused.
func TestTitleSources(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", "DE | Series $T ; North Pier S01 E01 ; http://one.example/series/u/p/$T3.mkv",
		"DE | Series $T ; North Pier S01 E02 ; http://one.example/series/u/p/$T4.mkv")
	r.importAll(nil, "DE | Films $T")
	r.importAll(map[string]any{"as_series": true}, "DE | Series $T")
	film := r.id(fileOf, r.tag, "1.mkv")
	item := r.id(`SELECT item_id FROM vod_files WHERE id = $1`, film)
	r.exec(`UPDATE vod_files SET source_missing_at = now() WHERE id = $1`, film)
	r.call(r.editTitleSource, "PATCH", "", film, map[string]any{"source_url": "ftp://x/y"}, 400)
	r.call(r.editTitleSource, "PATCH", "", film, map[string]any{"source_url": "http://one.example/movie/u/p/" + r.tag + "9.mp4", "user_agent": "Box/1"}, 204)
	const state = `SELECT source_url || ' ' || container || ' ' || source_user_agent || ' ' || (provider_id IS NOT NULL) || ' ' || (source_missing_at IS NOT NULL) FROM vod_files WHERE id = $2 AND $1 <> ''`
	r.want("same host: still the provider's", r.q(state, film), "http://one.example/movie/u/p/$T9.mp4 mp4 Box/1 true false")
	r.call(r.editTitleSource, "PATCH", "", film, map[string]any{"source_url": "http://mine.example/" + r.tag + ".ts"}, 204)
	r.want("another host: on its own", r.q(state, film), "http://mine.example/$T.ts ts Box/1 false false")
	r.reload()
	r.want("the provider leaves it alone", r.q(state, film), "http://mine.example/$T.ts ts Box/1 false false")

	r.call(r.deleteTitleSource, "DELETE", "", film, nil, 409) // the only one
	ep := r.id(fileOf, r.tag, "4.mkv")
	r.call(r.deleteTitleSource, "DELETE", "", ep, nil, 204)
	r.want("its episode is gone with it", r.q(`SELECT count(*)::text FROM vod_episodes e JOIN vod_files f ON f.item_id = e.item_id WHERE f.source_url LIKE '%' || $1 || '3.mkv'`), "1")

	srv := r.id(`INSERT INTO engine_servers (name, status) VALUES ('LB ' || $1, 'active') RETURNING id`, r.tag)
	t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM engine_servers WHERE id = $1`, srv) })
	r.call(r.setTitleServers, "PUT", "", item, map[string]any{"server_ids": []int64{srv + 1000}}, 400)
	r.call(r.setTitleServers, "PUT", "", item, map[string]any{"server_ids": []int64{srv}}, 200)
	if f, err := r.st.BestFile(r.ctx, item, 0); err != nil || len(f.ServerIDs) != 1 || int64(f.ServerIDs[0]) != srv {
		t.Fatalf("servers %+v %v", f, err)
	}
	r.call(r.setTitleServers, "PUT", "", item, map[string]any{"server_ids": []int64{}}, 200)
	if f, err := r.st.BestFile(r.ctx, item, 0); err != nil || len(f.ServerIDs) != 1 || f.ServerIDs[0] != 0 {
		t.Fatalf("back to Main: %+v %v", f, err)
	}
}

// TestTitlesBulk: category, library, servers and delete on many titles.
func TestTitlesBulk(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", "DE | Films $T ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv")
	r.importAll(nil, "DE | Films $T")
	a, b := r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv'`, r.tag), r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '2.mkv'`, r.tag)
	keys := []string{"item:" + strconv.FormatInt(a, 10), "item:" + strconv.FormatInt(b, 10), "stream:5"}
	bulk := func(action string, extra map[string]any, done, failed, skipped int) {
		t.Helper()
		body := map[string]any{"kind": "movie", "keys": keys, "action": action}
		for k, v := range extra {
			body[k] = v
		}
		out := r.call(r.titlesBulk, "POST", "", 0, body, 200)
		if int(out["done"].(float64)) != done || int(out["failed"].(float64)) != failed || int(out["skipped"].(float64)) != skipped {
			t.Fatalf("%s: %v, want %d done, %d failed, %d skipped", action, out, done, failed, skipped)
		}
		if left := out["failed_keys"].([]any); len(left) != failed || failed == 1 && left[0] != keys[0] {
			t.Fatalf("%s: failed titles %v", action, left)
		}
	}
	cat, err := r.st.CreateCategory(r.ctx, "Mine "+r.tag, "vod", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	bulk("category", map[string]any{"category_id": cat.ID}, 2, 0, 1)
	r.want("category", r.q(`SELECT count(*)::text FROM vod_item_categories WHERE category_id = $2 AND $1 <> ''`, cat.ID), "2")
	bulk("category", map[string]any{"category_id": 0}, 2, 0, 1)
	r.want("automatic again", r.q(`SELECT count(*)::text FROM vod_item_categories WHERE item_id IN ($2, $3) AND $1 <> ''`, a, b), "0")

	srv := r.id(`INSERT INTO engine_servers (name, status) VALUES ('LB ' || $1, 'active') RETURNING id`, r.tag)
	t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM engine_servers WHERE id = $1`, srv) })
	bulk("servers", map[string]any{"server_ids": []int64{srv}}, 2, 0, 1)
	r.want("servers", r.q(`SELECT string_agg(DISTINCT server_ids::text, ',') FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`), "{"+strconv.FormatInt(srv, 10)+"}")

	name, kind, source := "Second "+r.tag, "movie", "remote"
	lib, err := r.st.SaveLibrary(r.ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &source})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.st.DeleteLibrary(r.ctx, lib.ID) })
	// the other library has a title of that key: that one stays
	r.exec(`INSERT INTO vod_items (library_id, kind, folder, title) SELECT $1, 'movie', folder, title FROM vod_items WHERE id = $2`, lib.ID, a)
	bulk("library", map[string]any{"library_id": lib.ID}, 1, 1, 1)
	r.want("moved", r.q(`SELECT (library_id = $2)::text FROM vod_items WHERE id IN ($3, $4) AND $1 <> '' ORDER BY id`, lib.ID, a, b), "false\ntrue")
	other := r.id(`INSERT INTO vod_libraries (name, kind, source) VALUES ('Shows ' || $1, 'series', 'remote') RETURNING id`, r.tag)
	t.Cleanup(func() { _ = r.st.DeleteLibrary(r.ctx, int(other)) })
	bulk("library", map[string]any{"library_id": other}, 0, 2, 1)

	bulk("delete", nil, 2, 0, 1)
	r.want("deleted", r.q(`SELECT count(*)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`), "0")
}

// TestSplitTitle: a series that an earlier version made of a German and an
// English group is taken apart on request; what is not known stays.
func TestSplitTitle(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Series $T ; North Pier S01 E01 ; http://one.example/series/u/p/$T1.mkv", "DE | Series $T ; North Pier S01 E02 ; http://one.example/series/u/p/$T2.mkv",
		"EN | Series $T ; North Pier S01 E01 ; http://one.example/series/u/p/$T3.mkv", "EN | Series $T ; North Pier S01 E03 ; http://one.example/series/u/p/$T4.mkv",
		"Other $T ; Something ; http://one.example/movie/u/p/$T5.mkv")
	r.importAll(map[string]any{"as_series": true}, "DE | Series $T", "EN | Series $T")
	// the state before 2.0.4: one title, a source of its own added by hand
	de, en := r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv'`, r.tag), r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '3.mkv'`, r.tag)
	r.exec(`UPDATE vod_files f SET episode_id = o.id, item_id = $1 FROM vod_episodes e JOIN vod_episodes o ON o.item_id = $1 AND o.season = e.season AND o.episode = e.episode
		WHERE f.episode_id = e.id AND e.item_id = $2`, de, en)
	r.exec(`UPDATE vod_episodes SET item_id = $1 WHERE item_id = $2 AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = vod_episodes.id)`, de, en)
	r.exec(`UPDATE vod_files f SET item_id = $1 FROM vod_episodes e WHERE e.id = f.episode_id AND e.item_id = $1`, de)
	r.exec(`DELETE FROM vod_items WHERE id = $1`, en)
	r.exec(`UPDATE vod_items SET language = '', tmdb_id = 77, metadata_at = now() WHERE id = $1`, de)
	r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, episode_id, source_url) SELECT '', 0, 0, item_id, episode_id, 'http://mine.example/' || $1 || '.mkv' FROM vod_files WHERE source_url LIKE '%' || $1 || '2.mkv'`, r.tag)
	third := r.id(`SELECT episode_id FROM vod_files WHERE source_url LIKE '%' || $1 || '4.mkv'`, r.tag)
	list := func() string {
		return r.q(`SELECT i.language || ' ' || e.season || 'x' || e.episode || ' ' || string_agg(f.source_url, ',' ORDER BY f.source_url) FROM vod_items i JOIN vod_episodes e ON e.item_id = i.id
			LEFT JOIN vod_files f ON f.episode_id = e.id WHERE i.id IN (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '%') GROUP BY i.id, e.id ORDER BY 1`)
	}
	r.want("one title", list(), ` 1x1 http://one.example/series/u/p/$T1.mkv,http://one.example/series/u/p/$T3.mkv
		 1x2 http://mine.example/$T.mkv,http://one.example/series/u/p/$T2.mkv
		 1x3 http://one.example/series/u/p/$T4.mkv`)

	out := r.call(r.titleLanguages, "GET", "", de, nil, 200)
	langs := out["languages"].([]any)
	if len(langs) != 2 || out["unknown"].(float64) != 1 {
		t.Fatalf("languages %v", out)
	}
	if l := langs[0].(map[string]any); l["language"] != "de-DE" || l["keep"] != true || l["sources"].(float64) != 2 || l["groups"].([]any)[0] != "DE | Series "+r.tag {
		t.Fatalf("languages %v", out)
	}
	made := r.call(r.splitTitle, "POST", "", de, nil, 200)["item_ids"].([]any)
	r.want("a title per language", list(), `de-DE 1x1 http://one.example/series/u/p/$T1.mkv
		de-DE 1x2 http://mine.example/$T.mkv,http://one.example/series/u/p/$T2.mkv
		en-US 1x1 http://one.example/series/u/p/$T3.mkv
		en-US 1x3 http://one.example/series/u/p/$T4.mkv`)
	r.want("the third episode keeps its id", r.q(`SELECT (item_id = $3)::text FROM vod_episodes WHERE id = $2 AND $1 <> ''`, third, int64(made[0].(float64))), "true")
	r.want("both ask TMDB again, in their language and category", r.q(`SELECT (i.metadata_at IS NULL)::text || ' ' || i.tmdb_id || ' ' || c.name FROM vod_items i JOIN vod_item_categories ic ON ic.item_id = i.id JOIN categories c ON c.id = ic.category_id
		WHERE i.id IN (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '%') ORDER BY 1`), "true 77 DE | Series $T\ntrue 77 EN | Series $T")
	r.importAll(map[string]any{"as_series": true}, "DE | Series $T", "EN | Series $T")
	r.want("the next import finds both", r.q(`SELECT count(DISTINCT item_id)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`), "2")
	r.call(r.splitTitle, "POST", "", de, nil, 409) // one language now
}

// TestSplitTitleCategory: a group that was imported into a category of
// another name gives none by its name: the new title is in the original's.
func TestSplitTitleCategory(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", "EN | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T2.mkv")
	r.importAll(map[string]any{"target_name": "Abroad " + r.tag, "target_type": "vod"}, "DE | Films $T")
	item := r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv'`, r.tag)
	r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url, provider_id) VALUES ('', 0, 0, $1, 'http://one.example/movie/u/p/' || $2 || '2.mkv', $3)`, item, r.tag, r.provider.ID)
	made := r.call(r.splitTitle, "POST", "", item, nil, 200)["item_ids"].([]any)
	r.want("its category", r.q(`SELECT c.name FROM vod_item_categories ic JOIN categories c ON c.id = ic.category_id WHERE ic.item_id = $2 AND $1 <> ''`, int64(made[0].(float64))), "Abroad $T")
}

// TestTitlePageWithoutTMDB: a title is found by its own id and shown from the
// library: a duplicate, one without a match, one without a TMDB key.
func TestTitlePageWithoutTMDB(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", "EN | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T2.mkv")
	r.importAll(nil, "DE | Films $T", "EN | Films $T")
	for _, n := range []string{"1.mkv", "2.mkv"} {
		item := r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || $2`, r.tag, n)
		out := r.call(r.titleDetail, "GET", "item_id="+strconv.FormatInt(item, 10), 0, nil, 200)
		if int64(out["item_id"].(float64)) != item || out["details"].(map[string]any)["title"] != "Quiet Valley" || len(out["place"].(map[string]any)["categories"].([]any)) != 1 {
			t.Fatalf("detail %v", out)
		}
	}
	r.call(r.titleDetail, "GET", "", 0, nil, 400)
}

// vodEngine answers for the stream servers.
type vodEngine struct {
	StreamEngine
	dest    string // "": the panel passes the title on
	err     error
	account string // the address with the login of the account taken
	held    *int   // the provider's connections the panel holds
}

func (e vodEngine) PanelTitle(_ context.Context, _ int64, _, _ string, _ uint64, prov int64, src *vodremote.Source) (func(), error) {
	if e.err != nil || prov == 0 {
		return nil, e.err
	}
	if e.held == nil {
		return func() {}, nil
	}
	src.URL = e.account
	*e.held++
	return func() { *e.held-- }, nil
}

func (e vodEngine) VODPlayURL(_ context.Context, line int64, _ int, _ string, item, episode int64, hls bool) (string, bool, bool, error) {
	if line != 0 || (item > 0) == (episode > 0) {
		return "", false, false, errors.New("not a preview of one title")
	}
	if hls {
		return e.dest + "/hls/master.m3u8", false, true, e.err
	}
	return e.dest, false, e.dest != "" || e.err != nil, e.err
}

// TestAdminPlay: the panel's own player gets a title as a viewer does: from
// its stream server, else through the panel with the provider's user agent;
// a switched-off provider's title says so.
func TestAdminPlay(t *testing.T) {
	r := newVODRig(t)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.UserAgent() != "Box/2" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		if strings.HasSuffix(q.URL.Path, ".m3u8") {
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\npart1.ts\n"))
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, q, "", time.Unix(1, 0), strings.NewReader("film "+path.Base(q.URL.Path)))
	}))
	t.Cleanup(src.Close)
	r.list("DE | Films $T ; Quiet Valley (2018) ; "+src.URL+"/movie/u/p/$T1.mp4", "DE | Films $T ; Harbour Lights (2020) ; "+src.URL+"/movie/u/p/$T2.m3u8",
		"DE | Series $T ; North Pier S01 E01 ; "+src.URL+"/series/u/p/$T3.mp4")
	r.importAll(nil, "DE | Films $T")
	r.importAll(map[string]any{"as_series": true}, "DE | Series $T")
	r.exec(`UPDATE providers SET user_agent = 'Box/2' WHERE id = $1`, r.provider.ID)
	get := func(link string, item int64) string {
		t.Helper()
		_, q, _ := strings.Cut(link, "?")
		req := httptest.NewRequest("GET", "/x?"+q, nil)
		req.SetPathValue("id", strconv.FormatInt(item, 10))
		rr := httptest.NewRecorder()
		r.playItem(rr, req)
		return strconv.Itoa(rr.Code) + " " + rr.Body.String()
	}
	itemOf := func(n string) int64 {
		return r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || $2`, r.tag, n)
	}

	film := itemOf("1.mp4")
	out := r.call(r.previewItem, "GET", "", film, nil, 200)
	if got := get(out["url"].(string), film); out["server"] != false || out["hls"] != "" || got != "200 film "+r.tag+"1.mp4" {
		t.Fatalf("%v: %s", out, got)
	}
	series := itemOf("3.mp4")
	ep := r.id(`SELECT id FROM vod_episodes WHERE item_id = $1`, series)
	out = r.call(r.previewItem, "GET", "episode_id="+strconv.FormatInt(ep, 10), series, nil, 200)
	if got := get(out["url"].(string), series); got != "200 film "+r.tag+"3.mp4" {
		t.Fatalf("%v: %s", out, got)
	}
	r.call(r.previewItem, "GET", "episode_id="+strconv.FormatInt(ep, 10), film, nil, 404) // not this title's
	hls := itemOf("2.m3u8")
	out = r.call(r.previewItem, "GET", "", hls, nil, 200)
	if out["hls"] != out["url"] {
		t.Fatalf("hls: %v", out)
	}
	list := get(out["hls"].(string), hls)
	if i := strings.Index(list, "play?"); i < 0 || strings.Contains(list, src.URL) || !strings.HasPrefix(get(strings.TrimSpace(list[i:]), hls), "200 film part1.ts") {
		t.Fatalf("hls through the panel: %s", list)
	}

	r.engine2 = vodEngine{dest: "https://lb.example/vod/1.mp4"}
	if out = r.call(r.previewItem, "GET", "", film, nil, 200); out["url"] != "https://lb.example/vod/1.mp4" || out["server"] != true || out["hls"] != "" {
		t.Fatalf("from its server: %v", out)
	}
	// a file on a stream server, with its HLS; its URL can still be picked
	own := r.id(`INSERT INTO engine_vod_files (kind, library_id, source, source_ref, name, state, item_id, hls, size) SELECT 'movie', library_id, 'url', 'x', 'Quiet.Valley.mkv', 'ready', id, true, 5 FROM vod_items WHERE id = $1 RETURNING id`, film)
	r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url) VALUES ('', 5, 0, $1, $2)`, film, "engine://"+strconv.FormatInt(own, 10))
	if out = r.call(r.previewItem, "GET", "", film, nil, 200); out["hls"] != "https://lb.example/vod/1.mp4/hls/master.m3u8" {
		t.Fatalf("own file: %v", out)
	}
	file := r.id(fileOf, r.tag, "1.mp4")
	if out = r.call(r.previewItem, "GET", "file_id="+strconv.FormatInt(file, 10), film, nil, 200); out["server"] != false || get(out["url"].(string), film) != "200 film "+r.tag+"1.mp4" {
		t.Fatalf("its URL: %v", out)
	}
	r.engine2 = vodEngine{err: errors.New("no server")}
	r.call(r.previewItem, "GET", "", film, nil, 503)

	// every connection of the provider is in use: said so, nothing is asked of it
	r.engine2 = vodEngine{err: streamlink.ErrProviderFull}
	r.call(r.previewItem, "GET", "", hls, nil, 503)
	if got := get("?", hls); !strings.HasPrefix(got, "503") {
		t.Fatalf("provider full: %s", got)
	}
	slots := vodEngine{account: src.URL + "/movie/a/b/account.mp4", held: new(int)}
	r.engine2 = slots
	r.exec(`DELETE FROM vod_files WHERE source_url LIKE 'engine://%' AND item_id = $1`, film)
	if got := get("?", film); got != "200 film account.mp4" || *slots.held != 0 {
		t.Fatalf("with a connection of its own: %s, %d held", got, *slots.held)
	}

	r.engine2 = nil
	r.exec(`UPDATE providers SET enabled = false WHERE id = $1`, r.provider.ID)
	r.call(r.previewItem, "GET", "", hls, nil, 409)
	if got := get("?", hls); !strings.HasPrefix(got, "409") {
		t.Fatalf("switched off: %s", got)
	}
}

// serversEngine reports stream servers and their disks.
type serversEngine struct {
	StreamEngine
	servers []streamlink.VODServerView
}

func (e serversEngine) VODServers() []streamlink.VODServerView { return e.servers }

// TestVODOverview: VOD OS checks what 2.0 needs (the servers that keep files
// and their disks) and names titles that will not play.
func TestVODOverview(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", "DE | Films $T ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv")
	r.importAll(nil, "DE | Films $T")
	overview := func() (string, map[string]float64) {
		t.Helper()
		out := r.call(r.vodOverview, "GET", "", 0, nil, 200)
		var checks []string
		for _, c := range out["checks"].([]any) {
			m := c.(map[string]any)
			s := m["key"].(string) + " " + m["level"].(string)
			if m["key"] != "libraries" {
				s += " " + strconv.Itoa(int(m["count"].(float64)))
			}
			if d, ok := m["detail"].(string); ok {
				s += " " + d
			}
			checks = append(checks, s)
		}
		sugg := map[string]float64{}
		for _, c := range out["suggestions"].([]any) {
			sugg[c.(map[string]any)["key"].(string)] = c.(map[string]any)["count"].(float64)
		}
		return strings.Join(checks, ", "), sugg
	}
	checks, before := overview()
	r.want("no server keeps files: fine", checks, "tmdb critical 0, libraries ok, servers ok 0")
	const gb = 1 << 30
	r.engine2 = serversEngine{servers: []streamlink.VODServerView{{Name: "A", Library: true, Capacity: 1000 * gb, Free: 500 * gb, State: "ok"}, {Name: "B", State: "no_library"}}}
	checks, _ = overview()
	r.want("one keeps files", checks, "tmdb critical 0, libraries ok, servers ok 1, disk ok 50")
	r.engine2 = serversEngine{servers: []streamlink.VODServerView{{Name: "A", Library: true, Capacity: 1000 * gb, Free: 55 * gb, State: "low_space"}, {Name: "B", State: "error"}}}
	checks, sugg := overview()
	r.want("little room, one broken", checks, "tmdb critical 0, libraries ok, servers warning 1 B, disk warning 94")
	if sugg["disk_full"] != 94 {
		t.Fatalf("suggestions %v", sugg)
	}
	r.engine2 = serversEngine{servers: []streamlink.VODServerView{{Name: "A", Library: true, Capacity: 1000 * gb, Free: 50 * gb, State: "low_space"}}}
	checks, _ = overview()
	r.want("no room", checks, "tmdb critical 0, libraries ok, servers ok 1, disk critical 95")

	r.list("DE | Films $T ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv")
	r.reload()
	r.exec(`UPDATE providers SET enabled = false WHERE id = $1`, r.provider.ID)
	if _, sugg = overview(); sugg["missing_movie"] != before["missing_movie"]+1 || sugg["off_movie"] != before["off_movie"]+2 {
		t.Fatalf("suggestions %v, before %v", sugg, before)
	}
}

// TestBouquetCountsAutoCategories: a bouquet with only an automatic category
// counts the titles its lines see.
func TestBouquetCountsAutoCategories(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Films $T ; Quiet Valley (1961) ; http://one.example/movie/u/p/$T1.mkv", "DE | Films $T ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv")
	r.importAll(nil, "DE | Films $T")
	r.exec(`UPDATE vod_items SET year = 1861 WHERE id = (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv')`, r.tag)
	lib := int(r.id(`SELECT library_id FROM vod_items WHERE id = (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv')`, r.tag))
	cat, err := r.st.CreateAutoCategory(r.ctx, "Old "+r.tag, "vod", "old"+r.tag, store.AutoRule{Library: lib, Type: "years", From: 1860, To: 1869}, "")
	if err != nil {
		t.Fatal(err)
	}
	name := "Bouquet " + r.tag
	b, err := r.st.SaveBouquet(r.ctx, 0, &name, nil, []int{cat}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.exec(`DELETE FROM bouquets WHERE id = $1`, b.ID) })
	if out := r.call(r.getBouquet, "GET", "", int64(b.ID), nil, 200); out["movie_count"].(float64) != 1 || out["series_count"].(float64) != 0 {
		t.Fatalf("counts %v", out)
	}
	// counted once while nothing changes, and again when something does
	count := func(what string, want, runs int) {
		t.Helper()
		if out := r.call(r.getBouquet, "GET", "", int64(b.ID), nil, 200); int(out["movie_count"].(float64)) != want || r.autoTitles.runs != runs {
			t.Fatalf("%s: %v movies, counted %d times, want %d and %d", what, out["movie_count"], r.autoTitles.runs, want, runs)
		}
	}
	count("again", 1, 1)
	hand, err := r.st.CreateCategory(r.ctx, "Hand "+r.tag, "vod", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.SaveBouquet(r.ctx, b.ID, nil, nil, []int{cat, hand.ID}, nil); err != nil {
		t.Fatal(err)
	}
	count("another category in the bouquet", 1, 2)
	second := r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '2.mkv'`, r.tag)
	if _, err := r.st.SetItemsCategory(r.ctx, []int64{second}, hand.ID); err != nil {
		t.Fatal(err)
	}
	count("a title placed by hand", 2, 3)
	r.exec(`UPDATE vod_items SET year = 1862 WHERE id = $1`, second)
	r.vod.Invalidate()
	count("a title in both counts once", 2, 4)
	count("and stays", 2, 4)
}

// TestFilmFromProviderPage: a film added on its own from a provider's page
// plays from the servers chosen there, as an imported one does.
func TestFilmFromProviderPage(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", "DE | Films $T ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv")
	srv := r.id(`INSERT INTO engine_servers (name, status) VALUES ('LB ' || $1, 'active') RETURNING id`, r.tag)
	t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM engine_servers WHERE id = $1`, srv) })
	cat := r.id(`INSERT INTO categories (name, category_type) VALUES ('Films ' || $1, 'vod') RETURNING id`, r.tag)
	for n, servers := range map[string][]int64{"1.mkv": {srv, 999999}, "2.mkv": {}} {
		r.call(r.applyProviderEntry, "POST", "", int64(r.provider.ID), map[string]any{"url": "http://one.example/movie/u/p/" + r.tag + n,
			"create": map[string]any{"category_ids": []int64{cat}, "server_ids": servers}}, 201)
	}
	if _, err := r.moveToMovies(r.ctx, nil, false); err != nil {
		t.Fatal(err)
	}
	r.want("the servers of the films", r.q(`SELECT (server_ids = ARRAY[$2::int]) || ' ' || (server_ids <@ '{0}'::int[]) FROM vod_files WHERE source_url LIKE '%' || $1 || '%' ORDER BY source_url`, srv),
		"true false\nfalse true")
}

// TestTitleSourcesRoles: a title's links are for the roles that see sources;
// the others get what it is, where it plays from and that a link was edited.
func TestTitleSourcesRoles(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	r.list(films + " ; Quiet Valley $T ; http://one.example/movie/u/p/$T1.mkv")
	r.reload()
	r.importAll(nil, films)
	file := r.id(fileOf, r.tag, "1.mkv")
	item := r.id(`SELECT item_id FROM vod_files WHERE id = $1`, file)
	r.call(r.editTitleSource, "PATCH", "", file, map[string]any{"source_url": "http://mine.example/" + r.tag + ".mkv", "user_agent": "Player", "referer": "http://ref.example/page"}, 204)
	r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url) VALUES ('', 0, 0, $1, 'engine://9' || $2)`, item, r.tag)
	ask := func(role string, f http.HandlerFunc, query string) string {
		t.Helper()
		req := httptest.NewRequest("GET", "/x?"+query, nil)
		req.SetPathValue("id", strconv.FormatInt(item, 10))
		rr := httptest.NewRecorder()
		f(rr, req.WithContext(adminauth.WithPrincipal(req.Context(), &adminauth.Principal{Role: role})))
		if rr.Code != 200 {
			t.Fatalf("%s: %d %s", role, rr.Code, rr.Body)
		}
		return rr.Body.String()
	}
	if b := ask("admin", r.getItem, ""); !strings.Contains(b, "http://mine.example/") || !strings.Contains(b, `"playlist_url":"http://one.example/`) || !strings.Contains(b, "ref.example") {
		t.Fatalf("an admin: %s", b)
	}
	b := ask("viewer", r.getItem, "")
	for _, want := range []string{`"by_hand":true`, `"source_url":"engine://9`, "Quiet Valley"} {
		if !strings.Contains(b, want) {
			t.Errorf("without %s: %s", want, b)
		}
	}
	for what, b := range map[string]string{"title": b, "detail": ask("viewer", r.titleDetail, fmt.Sprintf("item_id=%d", item)), "list": ask("viewer", r.listTitles, "kind=movie&q="+r.tag),
		"items": ask("viewer", r.listItems, "q="+r.tag), "stats": ask("viewer", r.titleStats, "kind=movie"), "recent": ask("viewer", r.recentItems, ""), "languages": ask("viewer", r.titleLanguages, "")} {
		for _, no := range []string{"one.example", "mine.example", "ref.example"} {
			if strings.Contains(b, no) {
				t.Errorf("%s has %s: %s", what, no, b)
			}
		}
	}
}

type faultyEngine struct {
	StreamEngine
	res     streamlink.VODFaultyResult
	items   []int64
	preview bool
	did     string
}

func (e *faultyEngine) CheckFaultyVOD(_ context.Context, items []int64) (streamlink.VODFaultyResult, error) {
	e.did, e.items = "check", items
	return e.res, nil
}

func (e *faultyEngine) DeleteFaultyVOD(_ context.Context, items []int64, preview bool) (streamlink.VODFaultyResult, error) {
	e.did, e.items, e.preview = "delete", items, preview
	return e.res, nil
}

type refusal struct{}

func (refusal) Error() string { return "refused" }
func (refusal) Message() (string, []string) {
	return "error.engine_vod_no_check_on", []string{"server", "LB 1"}
}

// TestTitlesBulkFaulty: check_files and delete_files hand the titles to the
// stream engine and answer with what was done and what was not, in words.
func TestTitlesBulkFaulty(t *testing.T) {
	r := newVODRig(t)
	e := &faultyEngine{res: streamlink.VODFaultyResult{Files: 3, Done: 1, Removed: 1, Skipped: 1, Failed: map[int64]error{7: refusal{}, 8: refusal{}}}}
	r.engine2 = e
	body := map[string]any{"kind": "movie", "keys": []string{"item:5", "item:6", "item:7", "item:8", "stream:9"}, "action": "delete_files"}
	out := r.call(r.titlesBulkPreview, "POST", "", 0, body, 200)
	if e.did != "delete" || !e.preview || len(e.items) != 4 {
		t.Fatalf("%+v", e)
	}
	if got := fmt.Sprint(out["done"], out["failed"], out["skipped"], out["files"], out["titles_removed"], out["failed_keys"], out["errors"]); got !=
		"1 2 2 3 1 [item:7 item:8] [LB 1 cannot check files now: it is not connected or needs an update.]" {
		t.Fatal(got)
	}
	r.call(r.titlesBulk, "POST", "", 0, body, 200)
	if e.preview {
		t.Fatal("only a preview")
	}
	body["action"] = "check_files"
	r.call(r.titlesBulkPreview, "POST", "", 0, body, 400)
	r.call(r.titlesBulk, "POST", "", 0, body, 200)
	if e.did != "check" {
		t.Fatal(e.did)
	}
	keys := make([]string, 501)
	for i := range keys {
		keys[i] = "item:" + strconv.Itoa(i+1)
	}
	body["keys"] = keys
	r.call(r.titlesBulk, "POST", "", 0, body, 400)
}
