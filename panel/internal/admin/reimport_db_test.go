package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// vodHandler is a handler on the test database with a provider whose
// playlist the test sets; its library titles, categories and provider are
// gone afterwards.
type vodRig struct {
	*Handler
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	playlist atomic.Value // the M3U the provider answers
	provider *store.Provider
	url      string // the playlist's address
	tag      string
}

func newVODRig(t *testing.T) *vodRig {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("vod rig test secret, not a real one")
	if err != nil {
		t.Fatal(err)
	}
	r := &vodRig{Handler: testHandler(t), t: t, ctx: ctx, pool: pool, tag: words.Digits(8)}
	r.st, r.c = store.New(pool), c
	r.prov = provider.New(r.st, box, c, r.log)
	r.vod = vod.New(r.st, box, r.log)
	r.set = settings.New(r.st)
	r.relay = vodremote.New([]byte("rig"))
	r.playlist.Store("#EXTM3U\n")
	private := webhooks.AllowPrivateSources
	webhooks.AllowPrivateSources = true // the playlist comes from loopback
	t.Cleanup(func() { webhooks.AllowPrivateSources = private })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(r.playlist.Load().(string))) }))
	t.Cleanup(srv.Close)
	r.url = srv.URL + "/get.php"
	name, url := "Rig "+r.tag, r.prov.Seal(r.url)
	if r.provider, err = r.st.CreateProvider(ctx, store.ProviderInput{Name: &name, URLEnc: &url}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM vod_items i USING vod_files f WHERE f.item_id = i.id AND f.source_url LIKE '%' || $1 || '%'`, r.tag)
		_, _ = pool.Exec(ctx, `DELETE FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`, r.tag)
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE source_url LIKE '%' || $1 || '%'`, r.tag)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name LIKE '%' || $1 || '%'`, r.tag)
		_, _ = pool.Exec(ctx, `DELETE FROM providers WHERE id = $1`, r.provider.ID)
	})
	return r
}

// list sets the provider's playlist: lines "group ; name ; url" ($T: the tag).
func (r *vodRig) list(lines ...string) {
	b := strings.Builder{}
	b.WriteString("#EXTM3U\n")
	for _, l := range lines {
		p := strings.Split(strings.ReplaceAll(l, "$T", r.tag), " ; ")
		b.WriteString(`#EXTINF:-1 group-title="` + p[0] + `",` + p[1] + "\n" + p[2] + "\n")
	}
	r.playlist.Store(b.String())
}

// reload downloads the playlist again (a refresh, or the provider changed).
func (r *vodRig) reload() {
	r.t.Helper()
	if _, err := r.prov.Playlist(r.ctx, r.provider, true); err != nil {
		r.t.Fatal(err)
	}
}

// importAll imports groups of the provider; extra goes into each mapping.
func (r *vodRig) importAll(extra map[string]any, groups ...string) store.ImportResult {
	r.t.Helper()
	var mapping []map[string]any
	for _, g := range groups {
		m := map[string]any{"name": strings.ReplaceAll(g, "$T", r.tag), "type": "vod"}
		for k, v := range extra {
			m[k] = v
		}
		mapping = append(mapping, m)
	}
	body, _ := json.Marshal(map[string]any{"provider_id": r.provider.ID, "mapping": mapping})
	rr := httptest.NewRecorder()
	r.importRun(rr, httptest.NewRequest(http.MethodPost, "/api/admin/import", strings.NewReader(string(body))))
	if rr.Code != http.StatusOK {
		r.t.Fatalf("import: %d %s", rr.Code, rr.Body)
	}
	var res store.ImportResult
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		r.t.Fatal(err)
	}
	return res
}

// strings of a one-column query over the rig's rows.
func (r *vodRig) q(sql string, args ...any) string {
	r.t.Helper()
	rows, err := r.pool.Query(r.ctx, sql, append([]any{r.tag}, args...)...)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			r.t.Fatal(err)
		}
		out = append(out, strings.ReplaceAll(s, r.tag, "$T"))
	}
	if rows.Err() != nil {
		r.t.Fatal(rows.Err())
	}
	return strings.Join(out, "\n")
}

const rigFiles = `SELECT (i.title || CASE WHEN e.id IS NULL THEN '' ELSE ' ' || e.season || 'x' || e.episode END || ' ' || f.source_url || CASE WHEN f.source_missing_at IS NULL THEN '' ELSE ' missing' END) COLLATE "C"
	FROM vod_files f JOIN vod_items i ON i.id = f.item_id LEFT JOIN vod_episodes e ON e.id = f.episode_id WHERE f.source_url LIKE '%' || $1 || '%' ORDER BY 1`

func (r *vodRig) want(what, got, want string) {
	r.t.Helper()
	if want = strings.ReplaceAll(want, "\t", ""); got != want {
		r.t.Fatalf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

// TestReimportAfterChange: the provider's credentials, then its host change.
// Films and episodes stay the titles they are and play the new address; the
// old one is gone, nothing is there twice, and a title the new playlist does
// not have is missing until it is back.
func TestReimportAfterChange(t *testing.T) {
	r := newVODRig(t)
	films, series := "DE | Films $T", "DE | Series $T"
	set := func(host, cred string) {
		r.list(films+" ; DE | Quiet Valley (2018) ; http://"+host+".example/movie/"+cred+"/$T1.mkv",
			films+" ; DE | Harbour Lights (2020) ; http://"+host+".example/movie/"+cred+"/$T2.mp4",
			series+" ; DE | North Pier S01 E01 ; http://"+host+".example/series/"+cred+"/$T3.mkv")
		r.reload()
	}
	set("one", "u/p")
	r.importAll(nil, films)
	r.importAll(map[string]any{"as_series": true}, series)
	r.want("first import", r.q(rigFiles), `Harbour Lights http://one.example/movie/u/p/$T2.mp4
		North Pier 1x1 http://one.example/series/u/p/$T3.mkv
		Quiet Valley http://one.example/movie/u/p/$T1.mkv`)
	r.want("provider", r.q(`SELECT count(*)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%' AND provider_id = $2`, r.provider.ID), "3")
	ids := r.q(`SELECT DISTINCT item_id::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%' ORDER BY 1`)

	set("one", "u2/p2")
	r.importAll(nil, films)
	r.importAll(map[string]any{"as_series": true}, series)
	r.want("new credentials", r.q(rigFiles), `Harbour Lights http://one.example/movie/u2/p2/$T2.mp4
		North Pier 1x1 http://one.example/series/u2/p2/$T3.mkv
		Quiet Valley http://one.example/movie/u2/p2/$T1.mkv`)

	set("two", "u3/p3")
	r.importAll(nil, films)
	r.importAll(map[string]any{"as_series": true}, series)
	r.want("new host", r.q(rigFiles), `Harbour Lights http://two.example/movie/u3/p3/$T2.mp4
		North Pier 1x1 http://two.example/series/u3/p3/$T3.mkv
		Quiet Valley http://two.example/movie/u3/p3/$T1.mkv`)
	r.want("the same titles", r.q(`SELECT DISTINCT item_id::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%' ORDER BY 1`), ids)

	// another service with its own numbers: 1 is another film there
	r.list(films+" ; DE | Paper Moonrise (2021) ; http://three.example/movie/a/b/$T1.mkv", films+" ; DE | Harbour Lights (2020) ; http://three.example/movie/a/b/$T2.mp4")
	r.reload()
	r.want("another film's number", r.q(rigFiles), `Harbour Lights http://three.example/movie/a/b/$T2.mp4
		North Pier 1x1 http://two.example/series/u3/p3/$T3.mkv missing
		Quiet Valley http://two.example/movie/u3/p3/$T1.mkv missing`)

	set("two", "u3/p3")
	r.want("back", r.q(rigFiles), `Harbour Lights http://two.example/movie/u3/p3/$T2.mp4
		North Pier 1x1 http://two.example/series/u3/p3/$T3.mkv
		Quiet Valley http://two.example/movie/u3/p3/$T1.mkv`)
}

// TestRepairSecondCopies: what an address change had left behind before –
// the film twice, the episode with a dead address beside the new one, no
// provider on the series – is put right by the next download. A copy with a
// source of its own stays.
func TestRepairSecondCopies(t *testing.T) {
	r := newVODRig(t)
	films, series := "DE | Films $T", "DE | Series $T"
	r.list(films+" ; Quiet Valley (2018) ; http://one.example/movie/u2/p2/$T1.mkv",
		films+" ; Harbour Lights (2020) ; http://one.example/movie/u2/p2/$T2.mkv",
		series+" ; North Pier S01 E01 ; http://one.example/series/u2/p2/$T3.mkv")
	r.reload()
	r.importAll(nil, films)
	r.importAll(map[string]any{"as_series": true}, series)
	x := func(sql string, args ...any) {
		t.Helper()
		if _, err := r.pool.Exec(r.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// the state an earlier version left: older titles with the old address
	old := func(title, id string) (item int64) {
		var lib int
		if err := r.pool.QueryRow(r.ctx, `SELECT library_id, id FROM vod_items WHERE title = $1 AND id IN (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $2 || '%')`, title, r.tag).Scan(&lib, &item); err != nil {
			t.Fatal(err)
		}
		// the imported one becomes the copy: a new row for it, the old title keeps the older id
		var copyID int64
		if err := r.pool.QueryRow(r.ctx, `INSERT INTO vod_items (library_id, kind, folder, title, year) VALUES ($1, 'movie', $2, $3, 2020) RETURNING id`, lib, "copy"+r.tag+id, title).Scan(&copyID); err != nil {
			t.Fatal(err)
		}
		x(`UPDATE vod_files SET item_id = $1 WHERE item_id = $2`, copyID, item)
		x(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url, provider_id) VALUES ('', 0, 0, $1, $2, $3)`, item, "http://one.example/movie/u/p/"+r.tag+id+".mkv", r.provider.ID)
		x(`INSERT INTO stat_vod (day, item_id, plays) VALUES (current_date, $1, 2), (current_date, $2, 3)`, item, copyID)
		return copyID
	}
	quiet, harbour := old("Quiet Valley", "1"), old("Harbour Lights", "2")
	x(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url) VALUES ('', 0, 0, $1, $2)`, harbour, "http://mine.example/"+r.tag+".mkv")
	x(`INSERT INTO vod_files (rel_path, size, mtime, item_id, episode_id, source_url) SELECT '', 0, 0, item_id, episode_id, 'http://one.example/series/u/p/' || $1 || '3.mkv'
		FROM vod_files WHERE source_url LIKE '%/series/%' || $1 || '%'`, r.tag)
	x(`UPDATE vod_files SET provider_id = NULL WHERE source_url LIKE '%/series/%' || $1 || '%'`, r.tag)
	// a Created channel shows the copy
	x(`WITH s AS (INSERT INTO streams (name, stream_slug, source_url, stream_type) VALUES ('Own ' || $1, 'own-' || $1, 'playout:' || $1, 'live') RETURNING id),
		c AS (INSERT INTO playout_channels (stream_id) SELECT id FROM s RETURNING stream_id) INSERT INTO playout_items (stream_id, position, item_id) SELECT stream_id, 0, $2 FROM c`, r.tag, quiet)

	r.reload()
	r.want("the Created channel shows the title", r.q(`SELECT i.title FROM playout_items p JOIN streams s ON s.id = p.stream_id JOIN vod_items i ON i.id = p.item_id WHERE s.name = 'Own ' || $1`), "Quiet Valley")
	r.want("repaired", r.q(rigFiles), `Harbour Lights http://mine.example/$T.mkv
		Harbour Lights http://one.example/movie/u2/p2/$T2.mkv
		Harbour Lights http://one.example/movie/u2/p2/$T2.mkv
		North Pier 1x1 http://one.example/series/u2/p2/$T3.mkv
		Quiet Valley http://one.example/movie/u2/p2/$T1.mkv`)
	r.want("the copy is gone, the one with a source of its own stays", r.q(`SELECT (id = $2)::text || (id = $3)::text FROM vod_items WHERE folder LIKE 'copy' || $1 || '%'`, quiet, harbour), "falsetrue")
	r.want("its views stay", r.q(`SELECT s.plays::text FROM stat_vod s JOIN vod_items i ON i.id = s.item_id WHERE i.title = 'Quiet Valley' AND i.id IN (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '%')`), "5")
	r.want("providers", r.q(`SELECT count(*)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%' AND provider_id IS NULL`), "1")
}

// TestImportLanguages: the same series and film from a German and an English
// group are two titles each; a category set by hand survives an import.
func TestImportLanguages(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Series $T ; North Pier S01 E01 ; http://one.example/series/u/p/$T1.mkv",
		"EN | Series $T ; North Pier S01 E01 ; http://one.example/series/u/p/$T2.mkv",
		"DE | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T3.mkv",
		"EN | Films $T ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T4.mkv")
	both := func() {
		r.importAll(map[string]any{"as_series": true}, "DE | Series $T", "EN | Series $T")
		r.importAll(nil, "DE | Films $T", "EN | Films $T")
	}
	both()
	const titles = `SELECT i.title || ' ' || i.language || ' ' || c.name || ' ' || string_agg(f.source_url, ',' ORDER BY f.id) FROM vod_items i JOIN vod_files f ON f.item_id = i.id
		JOIN vod_item_categories ic ON ic.item_id = i.id JOIN categories c ON c.id = ic.category_id WHERE f.source_url LIKE '%' || $1 || '%' GROUP BY i.id, c.id ORDER BY 1`
	want := `North Pier de-DE DE | Series $T http://one.example/series/u/p/$T1.mkv
		North Pier en-US EN | Series $T http://one.example/series/u/p/$T2.mkv
		Quiet Valley de-DE DE | Films $T http://one.example/movie/u/p/$T3.mkv
		Quiet Valley en-US EN | Films $T http://one.example/movie/u/p/$T4.mkv`
	r.want("two languages", r.q(titles), want)
	both()
	r.want("again", r.q(titles), want)

	cat, err := r.st.CreateCategory(r.ctx, "Mine "+r.tag, "series", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(r.ctx, `UPDATE vod_item_categories SET category_id = $1 WHERE item_id = (SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $2 || '1.mkv')`, cat.ID, r.tag); err != nil {
		t.Fatal(err)
	}
	both()
	r.want("a category set by hand", r.q(titles), strings.Replace(want, "DE | Series $T", "Mine $T", 1))
}

// TestImportTitleServers: the stream servers chosen in the import are the
// titles' servers – films and episodes; none is the main server. Importing
// again changes them only when servers are chosen, and a deleted server
// leaves the lists.
func TestImportTitleServers(t *testing.T) {
	r := newVODRig(t)
	server := func(n string) (id int) {
		if err := r.pool.QueryRow(r.ctx, `INSERT INTO engine_servers (name, status) VALUES ($1, 'active') RETURNING id`, "Rig "+n+" "+r.tag).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.pool.Exec(r.ctx, `DELETE FROM engine_servers WHERE id = $1`, id) })
		return id
	}
	a, b := server("a"), server("b")
	films, series := "DE | Films $T", "DE | Series $T"
	r.list(films+" ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", series+" ; North Pier S01 E01 ; http://one.example/series/u/p/$T2.mkv")
	run := func(ids ...int) {
		r.importAll(map[string]any{"server_ids": append([]int{}, ids...)}, films)
		r.importAll(map[string]any{"server_ids": append([]int{}, ids...), "as_series": true}, series)
	}
	servers := func() string {
		s := r.q(`SELECT i.title || ' ' || array_to_string(f.server_ids, ',') FROM vod_files f JOIN vod_items i ON i.id = f.item_id WHERE f.source_url LIKE '%' || $1 || '%' ORDER BY 1`)
		s = strings.ReplaceAll(s, strconv.Itoa(a), "A")
		return strings.ReplaceAll(s, strconv.Itoa(b), "B")
	}
	run(a, 1<<30)
	r.want("chosen", servers(), "North Pier A\nQuiet Valley A")
	run()
	r.want("again without a choice", servers(), "North Pier A\nQuiet Valley A")
	run(b, a)
	r.want("again with others", servers(), "North Pier B,A\nQuiet Valley B,A")
	for _, id := range []int{a, b} {
		if _, err := r.pool.Exec(r.ctx, `DELETE FROM engine_servers WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	r.want("deleted servers", servers(), "North Pier 0\nQuiet Valley 0")
}

// TestReimportEpisodesAsVOD: a group of episodes imported as VOD (without
// as_series) is moved into the series library; imported again nothing is
// created, not even for a moment, and the servers chosen by then are taken.
// An episode's address that another one has by now is new.
func TestReimportEpisodesAsVOD(t *testing.T) {
	r := newVODRig(t)
	const group = "DE | Series $T"
	line := func(show string, ep int) string {
		return fmt.Sprintf("%s ; %s S01 E0%d ; http://one.example/series/u/p/$T%d.mkv", group, show, ep, ep)
	}
	streams := func(what, want string) {
		t.Helper()
		r.want(what, r.q(`SELECT count(*)::text FROM streams WHERE source_url LIKE '%' || $1 || '%'`), want)
	}
	move := func() {
		t.Helper()
		if _, err := r.moveToSeries(r.ctx, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	r.list(line("North Pier $T", 1), line("North Pier $T", 2))
	r.reload()
	if res := r.importAll(nil, group); res.Created != 2 {
		t.Fatalf("first: %+v", res)
	}
	move()
	streams("moved", "0")
	for _, extra := range []map[string]any{nil, {"duplicates": "update"}} {
		if res := r.importAll(extra, group); res.Created != 0 || res.Skipped != 2 {
			t.Fatalf("again (%v): created %d, skipped %d", extra, res.Created, res.Skipped)
		}
		streams("no stream", "0")
	}
	r.want("the episodes", r.q(`SELECT count(*)::text FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`), "2")
	r.list(line("North Pier $T", 1), line("Glass Orchard $T", 2))
	r.reload()
	if res := r.importAll(nil, group); res.Created != 1 || res.Skipped != 1 {
		t.Fatalf("another show's: created %d, skipped %d", res.Created, res.Skipped)
	}
	move()
	r.want("a series of its own", r.q(`SELECT i.title || ' ' || (f.source_missing_at IS NOT NULL) FROM vod_files f JOIN vod_items i ON i.id = f.item_id WHERE f.source_url LIKE '%' || $1 || '2.mkv' ORDER BY 1`), "Glass Orchard $T false\nNorth Pier $T true")
}
