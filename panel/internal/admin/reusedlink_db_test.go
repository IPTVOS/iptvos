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

const linkStates = `SELECT count(*) || ' reused ' || count(*) FILTER (WHERE source_reused) || ' missing ' || count(source_missing_at) FROM vod_files WHERE source_url LIKE '%' || $1 || '%'`

// A name typed in the review of the import is not the playlist's: an
// unchanged playlist changes nothing.
func TestEditedNameIsNoOtherFilm(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	r.list(films+" ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv", films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv")
	r.reload()
	r.importAll(map[string]any{"entries": []map[string]any{{"i": 0, "url": "http://one.example/movie/u/p/" + r.tag + "1.mkv", "name": "Stilles Tal (2018)"}}}, films)
	r.want("the operator's title, the playlist's name", r.q(`SELECT i.title || ' < ' || f.source_name FROM vod_files f JOIN vod_items i ON i.id = f.item_id WHERE f.source_url LIKE '%' || $1 || '%' ORDER BY f.source_url`),
		"Stilles Tal < Quiet Valley (2018)\nHarbour Lights < Harbour Lights (2020)")
	r.reload()
	r.want("nothing changed", r.q(linkStates), "2 reused 0 missing 0")
}

// A provider that translates part of its list does not switch the films off.
func TestTranslatedListPlaysOn(t *testing.T) {
	for _, renamed := range []int{2, 24, 33} {
		r := newVODRig(t)
		films := "DE | Films $T"
		names := func(n int) (l []string) {
			for i := 1; i <= 40; i++ {
				name := "Alpha Story " + words40[i-1]
				if i <= n {
					name = "Erzählung " + words40[40-i] + " Ende"
				}
				l = append(l, films+" ; "+name+" (2018) ; http://one.example/movie/u/p/$T"+strconv.Itoa(100+i)+".mkv")
			}
			return l
		}
		r.list(names(0)...)
		r.reload()
		r.importAll(nil, films)
		r.list(names(renamed)...)
		for range 3 {
			r.reload()
			off := 0
			if renamed == 2 { // a few: other films
				off = 2
			}
			if got := r.q(linkStates); !strings.HasPrefix(got, "40 reused "+strconv.Itoa(off)+" ") {
				t.Errorf("%d of 40 renamed: %s", renamed, got)
			}
		}
	}
}

var words40 = strings.Fields(`amber birch cedar delta ember fjord grove heath inlet jetty knoll larch maple north ocean pearl quartz river slate thorn
	umber vale willow xenon yarrow zephyr acorn basalt cobalt dune estuary fern gale harbor island juniper kelp lagoon meadow nettle`)

// Films of a group whose links do not look like films are listed all the same:
// two are told by their ending, the third comes as a channel and is taken as a film.
func TestPlainLinksStayListed(t *testing.T) {
	r := newVODRig(t)
	r.list("Films $T ; Quiet Valley (2018) ; http://one.example/films/$T1.mp4", "Films $T ; Harbour Lights (2020) ; http://one.example/films/$T2.mkv", "Films $T ; Winter Ferry (2020) ; http://one.example/films/$T3")
	r.reload()
	r.importAll(nil, "Films $T")
	r.importAll(map[string]any{"type": "live", "target_type": "vod"}, "Films $T")
	for range 3 {
		r.reload()
	}
	r.want("all listed", r.q(linkStates), "3 reused 0 missing 0")
}
