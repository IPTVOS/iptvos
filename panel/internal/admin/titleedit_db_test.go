package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/logos"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestEditTitleDetails: who may edit a title's details by hand, what is
// refused, and that the change is in the audit log.
func TestEditTitleDetails(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	h.cfg.SessionTTL = time.Hour
	if h.guard, err = adminauth.New(h.cfg, h.st, c, h.b, h.log, nil); err != nil {
		t.Fatal(err)
	}
	h.vod = vod.New(h.st, nil, h.log)
	h.logos = logos.New(h.st, t.TempDir(), h.log)
	mux := http.NewServeMux()
	h.registerTitleEdit(mux)

	sfx := words.Digits(8)
	name, kind, remote := "Edit rights "+sfx, "series", "remote"
	lib, err := h.st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &remote})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.st.DeleteLibrary(ctx, lib.ID) })
	show := store.RemoteTitle{Key: "rights:" + sfx, Title: "Own Recording " + sfx, Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: "http://files.test/" + sfx + ".mkv"}}}
	res, err := h.st.UpsertRemoteTitles(ctx, lib.ID, []store.RemoteTitle{show})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(res.ItemIDs[show.Ref()], 10)
	eps, _ := h.st.ItemEpisodes(ctx, res.ItemIDs[show.Ref()])
	ep := strconv.FormatInt(eps[0].ID, 10)

	session := func(name, role string, perms map[string]string) string {
		a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.SetAdminPermissions(ctx, a.ID, perms); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		tok := name + sfx
		if err := c.KVSet(ctx, "as:"+secure.HashToken(tok), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	who := map[string]string{
		"admin": session("eadmin", "admin", nil), "viewer": session("eviewer", "viewer", nil),
		"vod":     session("evod", "staff", map[string]string{"vod": "write"}),
		"vodread": session("evodr", "staff", map[string]string{"vod": "read"}),
		"support": session("esup", "staff", map[string]string{"support": "write"}),
	}
	call := func(as, method, path string, body []byte, ctype string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: who[as]})
		r.Header.Set("X-Requested-With", "iptvos")
		r.Header.Set("Content-Type", ctype)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	jsonCall := func(as, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return call(as, method, path, []byte(body), "application/json")
	}

	// the right: the read-only role and staff without the library's right may not
	for _, x := range []struct{ method, path, body string }{
		{"PATCH", "/api/admin/titles/" + id + "/details", `{"overview":"Typed by hand."}`},
		{"PATCH", "/api/admin/titles/" + id + "/episodes/" + ep, `{"title":"First part"}`},
		{"PUT", "/api/admin/titles/" + id + "/seasons/1", `{"name":"Spring"}`},
		{"POST", "/api/admin/vod/match-rules", `{"kind":"movie","title":"Rights ` + sfx + `","tmdb_id":900030}`},
	} {
		for as, may := range map[string]bool{"viewer": false, "vodread": false, "support": false, "vod": true, "admin": true} {
			w := jsonCall(as, x.method, x.path, x.body)
			if got := w.Code != http.StatusForbidden; got != may || may && w.Code >= 300 && w.Code != http.StatusConflict {
				t.Errorf("%s %s as %s: %d %s", x.method, x.path, as, w.Code, w.Body)
			}
		}
	}
	t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM vod_match_rules WHERE title = $1`, "Rights "+sfx) })
	// a rule's title is read as the import reads a name; one with nothing to read is refused in words
	if w := jsonCall("admin", "POST", "/api/admin/vod/match-rules", `{"kind":"movie","title":"EN \u007c rights `+sfx+`","search_title":"1917"}`); w.Code != http.StatusConflict {
		t.Errorf("the same title as a file name: %d %s", w.Code, w.Body)
	}
	if w := jsonCall("admin", "POST", "/api/admin/vod/match-rules", `{"kind":"movie","title":"( - )","search_title":"1917"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "No title can be read") {
		t.Errorf("a name without a title: %d %s", w.Code, w.Body)
	}
	it, err := h.st.ItemByID(ctx, res.ItemIDs[show.Ref()])
	if err != nil || it.Overview != "Typed by hand." || len(it.OwnFields) != 1 {
		t.Fatalf("after the edits: %+v %v", it, err)
	}

	// refused: an address that is no picture's, a trailer that is no YouTube video, a field that does not exist
	for body, want := range map[string]int{
		`{"poster":"javascript:alert(1)"}`: 400, `{"backdrop":"//other.test/x.jpg"}`: 400, `{"trailer":"https://video.test/watch?v=abcdefghijk"}`: 400,
		`{"title":""}`: 400, `{"year":12}`: 400, `{"release":["library_id"]}`: 400, `{"tmdb_id":5}`: 400, `{"rating":11}`: 400,
		`{"trailer":"https://www.youtube.com/watch?v=abcdefghijk&t=3","year":2024,"country":"Norway"}`: 200,
	} {
		if w := jsonCall("admin", "PATCH", "/api/admin/titles/"+id+"/details", body); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if it, _ = h.st.ItemByID(ctx, it.ID); it.Trailer != "abcdefghijk" || it.Country != "Norway" || it.Year == nil || *it.Year != 2024 {
		t.Errorf("trailer %q, country %q, year %v", it.Trailer, it.Country, it.Year)
	}

	// a picture of one's own: checked and written anew like a channel logo
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewNRGBA(image.Rect(0, 0, 300, 450)))
	w := call("admin", "POST", "/api/admin/titles/picture", pic.Bytes(), "image/png")
	var up struct{ URL string }
	_ = json.Unmarshal(w.Body.Bytes(), &up)
	if w.Code != http.StatusCreated || !strings.HasPrefix(up.URL, "/logos/own/titles/") || !strings.HasSuffix(up.URL, ".jpg") {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	if w := call("admin", "POST", "/api/admin/titles/picture", []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), "image/svg+xml"); w.Code != 400 {
		t.Errorf("an SVG was taken: %d", w.Code)
	}
	if w := call("viewer", "POST", "/api/admin/titles/picture", pic.Bytes(), "image/png"); w.Code != http.StatusForbidden {
		t.Errorf("the read-only role uploaded: %d", w.Code)
	}
	if w := jsonCall("admin", "PATCH", "/api/admin/titles/"+id+"/details", `{"poster":"`+up.URL+`"}`); w.Code != 200 {
		t.Errorf("poster: %d %s", w.Code, w.Body)
	}

	// the audit log has the edit, with who and what
	var n int
	for range 50 {
		_ = h.st.Pool().QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'titles.details' AND target_id = $1 AND actor = $2 AND status = 200
			AND details->>'overview' = 'Typed by hand.'`, id, "eadmin"+sfx).Scan(&n)
		if n > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if n == 0 {
		t.Error("the edit is not in the audit log")
	}
	t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM audit_log WHERE actor LIKE '%' || $1`, sfx) })
}

// TestSplitTitleKeepsOwn: the title a language gets of its own keeps what the
// operator typed and does not depend on the language, locked as before, and
// the seasons' own details; title and plot are fetched in its language.
func TestSplitTitleKeepsOwn(t *testing.T) {
	r := newVODRig(t)
	r.list("DE | Series $T ; North Pier S01 E01 ; http://one.example/series/u/p/$T1.mkv", "DE | Series $T ; North Pier S01 E02 ; http://one.example/series/u/p/$T2.mkv",
		"DE | Series $T ; North Pier S01 E04 ; http://one.example/series/u/p/$T5.mkv", "EN | Series $T ; North Pier S01 E01 ; http://one.example/series/u/p/$T3.mkv",
		"EN | Series $T ; North Pier S01 E03 ; http://one.example/series/u/p/$T4.mkv")
	r.importAll(map[string]any{"as_series": true}, "DE | Series $T", "EN | Series $T")
	// one title of both languages, as in TestSplitTitle
	de, en := r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '1.mkv'`, r.tag), r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || '3.mkv'`, r.tag)
	r.exec(`UPDATE vod_files f SET episode_id = o.id, item_id = $1 FROM vod_episodes e JOIN vod_episodes o ON o.item_id = $1 AND o.season = e.season AND o.episode = e.episode
		WHERE f.episode_id = e.id AND e.item_id = $2`, de, en)
	r.exec(`UPDATE vod_episodes SET item_id = $1 WHERE item_id = $2 AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = vod_episodes.id)`, de, en)
	r.exec(`UPDATE vod_files f SET item_id = $1 FROM vod_episodes e WHERE e.id = f.episode_id AND e.item_id = $1`, de)
	r.exec(`DELETE FROM vod_items WHERE id = $1`, en)
	r.exec(`UPDATE vod_items SET language = '', tmdb_id = 0 WHERE id = $1`, de)
	found := store.ItemMetadata{TMDB: 78, Title: "Nordpier", Overview: "Gefundener Text.", Poster: "https://img.test/found.jpg", Genres: []string{"Drama"}, GenreIDs: []int{18}, Runtime: 45}
	if err := r.st.SaveItemMetadata(r.ctx, de, found); err != nil {
		t.Fatal(err)
	}
	p := func(s string) *string { return &s }
	own := "/logos/own/titles/0123456789abcdef01234567.jpg"
	if err := r.st.EditItem(r.ctx, de, store.ItemEdit{Title: p("Mein Nordpier"), Overview: p("Mein Text."), Poster: &own, Genres: &[]string{"Harbour"}, Country: p("Nowhere")}); err != nil {
		t.Fatal(err)
	}
	first := r.id(`SELECT id FROM vod_episodes WHERE item_id = $1 AND season = 1 AND episode = 1`, de)
	if err := r.st.EditEpisode(r.ctx, de, first, store.EpisodeEdit{Title: p("Erste Folge"), Still: &own}); err != nil {
		t.Fatal(err)
	}
	third := r.id(`SELECT id FROM vod_episodes WHERE item_id = $1 AND season = 1 AND episode = 3`, de)
	if err := r.st.EditEpisode(r.ctx, de, third, store.EpisodeEdit{Title: p("Dritte Folge"), AirDate: p("2020-02-03")}); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetSeason(r.ctx, de, store.Season{Season: 1, Name: "Spring", Poster: own}); err != nil {
		t.Fatal(err)
	}

	made := r.call(r.splitTitle, "POST", "", de, nil, 200)["item_ids"].([]any)
	other := int64(made[0].(float64))
	const state = `SELECT language || ' | ' || array_to_string(ARRAY(SELECT unnest(own_fields) ORDER BY 1), ',') || ' | ' || title || ' | ' || overview || ' | ' || poster || ' | ' ||
		array_to_string(genres, ',') || ' | ' || country || ' | ' || found::text FROM vod_items WHERE id = $2 AND $1 <> ''`
	r.want("the kept title", r.q(state, de), `de-DE | country,genres,overview,poster,title | Mein Nordpier | Mein Text. | `+own+` | Harbour | Nowhere | {"title": "Nordpier", "genres": ["Drama"], "poster": "https://img.test/found.jpg", "overview": "Gefundener Text.", "genre_ids": [18]}`)
	r.want("the new title", r.q(state, other), `en-US | country,genres,poster | Mein Nordpier |  | `+own+` | Harbour | Nowhere | {"genres": ["Drama"], "poster": "https://img.test/found.jpg", "genre_ids": [18]}`)
	r.want("its season", r.q(`SELECT name || ' ' || poster FROM vod_seasons WHERE item_id = $2 AND $1 <> ''`, other), "Spring "+own)
	r.want("its episodes", r.q(`SELECT episode || ' ' || array_to_string(own_fields, ',') || ' ' || still || ' ' || title FROM vod_episodes WHERE item_id = $2 AND $1 <> '' ORDER BY episode`, other),
		"1 still "+own+" \n3 air_date  Dritte Folge")

	// the fetch after the split, in the new title's language
	if err := r.st.SaveItemMetadata(r.ctx, other, store.ItemMetadata{TMDB: 78, Title: "North Pier", Overview: "Found text.", Poster: "https://img.test/en.jpg", Genres: []string{"Drama"}, GenreIDs: []int{18}}); err != nil {
		t.Fatal(err)
	}
	r.want("after its fetch", r.q(state, other), `en-US | country,genres,poster | North Pier | Found text. | `+own+` | Harbour | Nowhere | {"genres": ["Drama"], "poster": "https://img.test/en.jpg", "genre_ids": [18]}`)
	aired := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := r.st.SaveEpisodeMeta(r.ctx, other, []store.EpisodeMeta{{Season: 1, Episode: 1, Title: "Part one", Still: "https://img.test/e1.jpg"},
		{Season: 1, Episode: 3, Title: "Part three", AirDate: &aired}}); err != nil {
		t.Fatal(err)
	}
	r.want("its episodes after theirs", r.q(`SELECT title || ' ' || still || COALESCE(air_date::text, '') FROM vod_episodes WHERE item_id = $2 AND $1 <> '' ORDER BY episode`, other),
		"Part one "+own+"\nPart three 2020-02-03")
}
