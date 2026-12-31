package xtream

import (
	"context"
	"fmt"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestMovedStreamPlays (#516): a VOD stream moved into the library keeps
// playing under its old id (players kept /movie/…/<stream id> links), and
// the moved title shows its provider in the list.
func TestMovedStreamPlays(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close) // registered first: closes after the other cleanups
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	tag := words.Digits(8)
	name, kind, source, mode := "Moved "+tag, "movie", "remote", "direct"
	lib, err := st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &source, RemoteMode: &mode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteLibrary(context.Background(), lib.ID) })
	src := "https://vod.example.com/" + tag + ".mkv"
	res, err := st.UpsertRemoteTitles(ctx, lib.ID, []store.RemoteTitle{{Key: "stream:1", Title: "Moved film " + tag, URL: src}})
	if err != nil {
		t.Fatal(err)
	}
	item := res.ItemIDs["stream:1"]
	var prov int64
	if err := pool.QueryRow(ctx, `INSERT INTO providers (name, url_enc) VALUES ($1, 'sealed') RETURNING id`, "Prov "+tag).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, prov) })
	old := int64(99000000) + int64(len(tag)) // stream ids stay below movieOffset
	if err := st.RecordStreamMoves(ctx, []store.StreamMove{{StreamID: old, ItemID: item, ProviderID: &prov}}); err != nil {
		t.Fatal(err)
	}
	if got, ep, err := st.MovedStream(ctx, old); err != nil || got != item || ep != 0 {
		t.Fatalf("moved item: %d %v", got, err)
	}
	if _, _, err := st.MovedStream(ctx, old+1); err != store.ErrNotFound {
		t.Fatalf("an id never moved: %v", err)
	}
	list, _, err := st.Titles(ctx, store.TitleQuery{Kind: "movie", Q: "Moved film " + tag, Limit: 10})
	if err != nil || len(list) != 1 || list[0].Source != store.SourceProvider || list[0].Provider != "Prov "+tag {
		t.Fatalf("moved title in the list: %+v %v", list, err)
	}

	u, err := st.CreateUser(ctx, store.NewUser{Username: "moved" + tag, Status: "active", MaxConnections: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), u.ID) })
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewPlayBox(secure.RandomToken(32))
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st) // whether links expire
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := &Handler{st: st, b: b, vod: catalog.New(st), links: box, set: set}
	rec := httptest.NewRecorder()
	h.sendStream(rec, httptest.NewRequest("GET", "/movie/x/y/1.mkv?kf=1", nil), u, "vod", old)
	if rec.Code != http.StatusFound || !relayTarget(t, h, rec.Header().Get("Location"), u.ID, src) {
		t.Fatalf("old id: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// the id of a copy that was merged into the title (Store.SyncProviderFiles)
	copyID := movieOffset + item + 5_000_000
	if err := st.RecordStreamMoves(ctx, []store.StreamMove{{StreamID: copyID, ItemID: item}}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.sendStream(rec, httptest.NewRequest("GET", "/movie/x/y/1.mkv?kf=1", nil), u, "vod", copyID)
	if rec.Code != http.StatusFound || !relayTarget(t, h, rec.Header().Get("Location"), u.ID, src) {
		t.Fatalf("a merged copy's id: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = httptest.NewRecorder()
	h.libraryVODInfo(rec, httptest.NewRequest("GET", "/player_api.php", nil), u, copyID)
	if !strings.Contains(rec.Body.String(), "Moved film "+tag) {
		t.Fatalf("a merged copy's info: %s", rec.Body.String())
	}
	for id, want := range map[int64]string{copyID: fmt.Sprint("movie ", item), movieOffset + item: fmt.Sprint("movie ", item), old: fmt.Sprint("movie ", item), old + 1: fmt.Sprint("channel ", old+1)} {
		if kind, target := h.ReportedFilm(ctx, u, id); fmt.Sprint(kind, " ", target) != want {
			t.Errorf("a report of %d is about %s %d, want %s", id, kind, target, want)
		}
	}
	// what keeps a stream from moving: a bouquet holding it, backup sources
	var sid, bq int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type) VALUES ($1, $2, 'https://vod.example.com/b.mp4', 'vod') RETURNING id`,
		"Blocked "+tag, "blocked-"+tag).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, sid) })
	if err := pool.QueryRow(ctx, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, "Blocks "+tag).Scan(&bq); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM bouquets WHERE id = $1`, bq) })
	if _, err := pool.Exec(ctx, `INSERT INTO bouquet_streams (bouquet_id, stream_id) VALUES ($1, $2)`, bq, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO stream_sources (stream_id, source_url) VALUES ($1, 'https://backup.example.com/b.mp4')`, sid); err != nil {
		t.Fatal(err)
	}
	if inB, back, err := st.StreamMoveBlocks(ctx); err != nil || !inB[sid] || !back[sid] {
		t.Fatalf("blocks: %v %v %v", inB[sid], back[sid], err)
	}
	// get_vod_info by the old id answers with the moved title's info: the
	// same two steps player_api takes
	got, ep, ok := h.movedStream(ctx, u, old)
	if !ok || got != item || ep != 0 {
		t.Fatalf("moved stream of the line: %d %d %v", got, ep, ok)
	}
	rec = httptest.NewRecorder()
	h.libraryVODInfo(rec, httptest.NewRequest("GET", "/player_api.php", nil), u, movieOffset+got)
	if !strings.Contains(rec.Body.String(), "Moved film "+tag) {
		t.Fatalf("info by the old id: %s", rec.Body.String())
	}

	// a film that is an episode by now: its ids play the episode, the watch
	// position went with it
	name, kind = "Moved shows "+tag, "series"
	shows, err := st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &source, RemoteMode: &mode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteLibrary(context.Background(), shows.ID) })
	epSrc := "https://vod.example.com/" + tag + "-e2.mkv"
	res, err = st.UpsertRemoteTitles(ctx, lib.ID, []store.RemoteTitle{{Key: "stream:2", Title: "Quiet Valley S01 EP02", URL: epSrc}})
	if err != nil {
		t.Fatal(err)
	}
	film := res.ItemIDs["stream:2"]
	if err := st.RecordStreamMoves(ctx, []store.StreamMove{{StreamID: old + 2, ItemID: film}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO line_progress (user_id, key, pos, dur) VALUES ($1, $2, 60, 600)`, u.ID, fmt.Sprint("movie:", movieOffset+film)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertRemoteTitles(ctx, shows.ID, []store.RemoteTitle{{Title: "Quiet Valley " + tag, Episodes: []store.RemoteEpisode{{Season: 1, Episode: 2, URL: epSrc}}}}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.MoveFilmsToEpisodes(ctx, shows.ID, []string{epSrc}); err != nil || n != 1 {
		t.Fatalf("films that became episodes: %d %v", n, err)
	}
	h.vod.Invalidate()
	for _, id := range []int64{movieOffset + film, old + 2} {
		rec = httptest.NewRecorder()
		h.sendStream(rec, httptest.NewRequest("GET", "/movie/x/y/1.mkv?kf=1", nil), u, "vod", id)
		if rec.Code != http.StatusFound || !relayTarget(t, h, rec.Header().Get("Location"), u.ID, epSrc) {
			t.Errorf("id %d of a film that is an episode: %d %q", id, rec.Code, rec.Header().Get("Location"))
		}
	}
	var pos string
	if err := pool.QueryRow(ctx, `SELECT string_agg(key || ' ' || pos, ',') FROM line_progress WHERE user_id = $1`, u.ID).Scan(&pos); err != nil {
		t.Fatal(err)
	}
	if _, ep, _ := st.MovedStream(ctx, old+2); pos != fmt.Sprint("episode:", episodeOffset+ep, " 60") {
		t.Errorf("watch positions: %s", pos)
	}
}

// Check the same source mapping as the player would use without giving
// the upstream URL to the player.
func relayTarget(t *testing.T, h *Handler, location string, line int64, source string) bool {
	t.Helper()
	_, rest, ok := strings.Cut(location, "/vodrelay/")
	if !ok || strings.Contains(location, source) || strings.Contains(location, "vod.example.com") {
		return false
	}
	token, _, _ := strings.Cut(rest, "/")
	claims, err := h.links.Open(token)
	if err != nil || claims.LineID != line {
		return false
	}
	var movie, episode int64
	switch claims.Kind {
	case secure.PlayMovie:
		movie = claims.ID
	case secure.PlaySeries:
		episode = claims.ID
	default:
		return false
	}
	file, err := h.st.BestFile(context.Background(), movie, episode)
	return err == nil && file.SourceURL == source
}
