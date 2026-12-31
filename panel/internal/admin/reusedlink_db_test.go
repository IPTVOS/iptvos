package admin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A link the playlist gave to another film does not play under the old title,
// and players do not list that one: not before the next import, nor after it.
func TestReusedLinkDoesNotPlay(t *testing.T) {
	r := newVODRig(t)
	films, series := "DE | Films $T", "DE | Series $T"
	r.list(films+" ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv",
		series+" ; North Pier S01 E01 ; http://one.example/series/u/p/$T3.mkv", series+" ; North Pier S01 E02 ; http://one.example/series/u/p/$T4.mkv")
	r.reload()
	r.importAll(nil, films)
	r.importAll(map[string]any{"as_series": true}, series)
	r.reload()
	item := func(n string) int64 {
		return r.id(`SELECT item_id FROM vod_files WHERE source_url LIKE '%' || $1 || $2 ORDER BY id LIMIT 1`, r.tag, n)
	}
	valley, lights, pier := item("1.mkv"), item("2.mkv"), item("3.mkv")
	file := r.id(fileOf, r.tag, "1.mkv")
	lib := r.id(`SELECT library_id FROM vod_items WHERE id = $1`, valley)
	plays := func(item int64) string {
		t.Helper()
		f, err := r.st.PlayingFile(r.ctx, item, 0)
		if errors.Is(err, store.ErrNotFound) {
			return "nothing"
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(f.SourceURL, r.tag, "$T")
	}
	listed := func(item int64) bool {
		t.Helper()
		all, err := r.st.CatalogItems(r.ctx, int(lib))
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range all {
			if i.ID == item {
				return true
			}
		}
		return false
	}
	patch := func(body string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodPatch, "/api/admin/vod/files/"+strconv.FormatInt(file, 10), strings.NewReader(body))
		req.SetPathValue("id", strconv.FormatInt(file, 10))
		rr := httptest.NewRecorder()
		r.editTitleSource(rr, req)
		return rr.Code
	}
	given := func() {
		r.list(films+" ; Paper Moonrise (2021) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv",
			series+" ; Glass Orchard S01 E01 ; http://one.example/series/u/p/$T3.mkv", series+" ; North Pier S01 E02 ; http://one.example/series/u/p/$T4.mkv")
		r.reload()
	}
	gone := func(when string) {
		t.Helper()
		r.want(when, plays(valley)+" "+plays(lights), "nothing http://one.example/movie/u/p/$T2.mkv")
		if listed(valley) || !listed(lights) {
			t.Fatalf("%s: players list the old title %t, the other %t", when, listed(valley), listed(lights))
		}
		if _, err := r.st.LineTitle(r.ctx, 0, valley, 0); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: a player's old link finds the title: %v", when, err)
		}
	}
	given()
	gone("before the import")
	eps, err := r.st.ItemEpisodes(r.ctx, pier)
	if err != nil || len(eps) != 2 || !eps[0].Reused || eps[1].Reused {
		t.Fatalf("episodes: %+v %v", eps, err)
	}
	if m, err := r.st.PlaylistEpisodes(r.ctx, []int64{pier}); err != nil || len(m[pier]) != 1 || m[pier][0].Episode != 2 {
		t.Fatalf("playlist episodes: %+v %v", m, err)
	}
	r.importAll(nil, films)
	r.reload()
	gone("after the import")
	r.want("the new film", plays(r.id(`SELECT f.item_id FROM vod_files f JOIN vod_items i ON i.id = f.item_id WHERE i.title = 'Paper Moonrise' AND f.source_url LIKE '%' || $1 || '%'`, r.tag)), "http://one.example/movie/u/p/$T1.mkv")

	// the provider only renamed it: the operator says so, and it stays so
	if c := patch(`{"same_title":true}`); c != http.StatusNoContent {
		t.Fatal(c)
	}
	r.reload()
	r.reload()
	r.want("the same film", plays(valley), "http://one.example/movie/u/p/$T1.mkv")

	// given to yet another one; an edited link plays, and there is no way back to the playlist's
	r.list(films+" ; Winter Ferry (2022) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv")
	r.reload()
	gone("given away again")
	if c := patch(`{"source_url":"http://two.example/` + r.tag + `/own.mkv"}`); c != http.StatusNoContent {
		t.Fatal(c)
	}
	r.reload()
	r.want("edited", plays(valley), "http://two.example/$T/own.mkv")
	if !listed(valley) {
		t.Fatal("players do not list the title with its new link")
	}
	if c := patch(`{"playlist_link":true}`); c == http.StatusNoContent {
		t.Fatal("back to a link that is another film's")
	}

	// the film has its address again
	if c := patch(`{"source_url":"http://one.example/movie/u/p/` + r.tag + `1.mkv"}`); c != http.StatusNoContent {
		t.Fatal(c)
	}
	r.want("typed in by hand", plays(valley), "http://one.example/movie/u/p/$T1.mkv")
}

// Its old name back in the playlist: the old title plays again by itself.
func TestReusedLinkComesBack(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	r.list(films + " ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv")
	r.reload()
	r.importAll(nil, films)
	r.list(films + " ; Paper Moonrise (2021) ; http://one.example/movie/u/p/$T1.mkv")
	r.reload()
	state := `SELECT f.source_reused || ' ' || (f.source_missing_at IS NOT NULL) FROM vod_files f WHERE f.source_url LIKE '%' || $1 || '%'`
	r.want("given away", r.q(state), "true true")
	r.list(films + " ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv")
	r.reload()
	r.want("back", r.q(state), "false false")
}
