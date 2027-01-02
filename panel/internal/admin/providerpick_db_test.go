package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
)

// TestPickFromProvider: a film and a series are found by name in the
// playlist the panel holds, added into the chosen category the way an import
// adds them, and named as in the library afterwards.
func TestPickFromProvider(t *testing.T) {
	r := newVODRig(t)
	r.list("EN | Films $T ; Pickme$T Valley (2018) ; http://one.example/movie/u/p/$T11.mkv",
		"EN | Films $T ; Pickme$T Shore (2020) ; http://one.example/movie/u/p/$T12.mkv",
		"EN | Series $T ; Pickme$T Pier S01 E01 ; http://one.example/series/u/p/$T21.mkv",
		"EN | Series $T ; Pickme$T Pier S02 E01 ; http://one.example/series/u/p/$T22.mkv",
		"EN | News $T ; Pickme$T News ; http://one.example/live/u/p/$T31.ts")
	r.reload()
	type hit struct {
		ProviderID int64  `json:"provider_id"`
		Key        string `json:"key"`
		Title      string `json:"title"`
		Year       int    `json:"year"`
		Seasons    int    `json:"seasons"`
		Episodes   int    `json:"episodes"`
		InLibrary  bool   `json:"in_library"`
	}
	search := func(kind, q string) []hit {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/?kind="+kind+"&q="+q+"&provider_id="+strconv.FormatInt(r.provider.ID, 10), nil)
		req = req.WithContext(adminauth.WithPrincipal(r.ctx, &adminauth.Principal{Role: "owner", APIKey: true}))
		rr := httptest.NewRecorder()
		r.pickSearch(rr, req)
		var out struct {
			Titles []hit `json:"titles"`
			Total  int   `json:"total"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || rr.Code != http.StatusOK || out.Total != len(out.Titles) {
			t.Fatalf("search %s %q: %d %s", kind, q, rr.Code, rr.Body)
		}
		return out.Titles
	}
	films := search("movie", "pickme"+r.tag)
	if len(films) != 2 {
		t.Fatalf("films: %+v", films)
	}
	shows := search("series", "pickme"+r.tag+"+pier")
	if len(shows) != 1 || shows[0].Seasons != 2 || shows[0].Episodes != 2 || shows[0].InLibrary {
		t.Fatalf("series: %+v", shows)
	}
	var valley hit
	for _, f := range films {
		if f.Year == 2018 {
			valley = f
		}
	}
	var filmCat, showCat int
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO categories (name, category_type) VALUES ('Picked films ' || $1, 'vod') RETURNING id`, r.tag).Scan(&filmCat); err != nil {
		t.Fatal(err)
	}
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO categories (name, category_type) VALUES ('Picked shows ' || $1, 'series') RETURNING id`, r.tag).Scan(&showCat); err != nil {
		t.Fatal(err)
	}
	add := func(kind string, h hit, cat int) pickResult {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"kind": kind, "category_id": cat, "picks": []map[string]any{{"provider_id": h.ProviderID, "key": h.Key}}})
		rr := r.post(t, r.pickAdd, string(body))
		var res pickResult
		if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil || rr.Code != http.StatusOK {
			t.Fatalf("add %s: %d %s", kind, rr.Code, rr.Body)
		}
		return res
	}
	if rr := r.post(t, r.pickAdd, `{"kind":"movie","category_id":`+strconv.Itoa(showCat)+`,"picks":[{"provider_id":1,"key":"x"}]}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("a film into a series category: %d", rr.Code)
	}
	if res := add("movie", valley, filmCat); res.Movies != 1 || res.Already+res.Gone+res.Rejected != 0 {
		t.Fatalf("film: %+v", res)
	}
	if res := add("series", shows[0], showCat); res.Series != 1 || res.Episodes != 2 {
		t.Fatalf("series: %+v", res)
	}
	r.want("the library", r.q(rigFiles), `Pickme$T Pier 1x1 http://one.example/series/u/p/$T21.mkv
		Pickme$T Pier 2x1 http://one.example/series/u/p/$T22.mkv
		Pickme$T Valley http://one.example/movie/u/p/$T11.mkv`)
	r.want("their categories", r.q(`SELECT i.title || ' | ' || c.name FROM vod_item_categories ic JOIN vod_items i ON i.id = ic.item_id JOIN categories c ON c.id = ic.category_id
		WHERE c.name LIKE '%' || $1 ORDER BY 1`), "Pickme$T Pier | Picked shows $T\nPickme$T Valley | Picked films $T")
	r.want("no stream is left", r.q(`SELECT name FROM streams WHERE source_url LIKE '%' || $1 || '%' AND stream_type = 'vod'`), "")
	// a second time: nothing comes twice, and the search says what is there
	if res := add("movie", valley, filmCat); res.Movies != 0 || res.Already != 1 {
		t.Fatalf("the film again: %+v", res)
	}
	if res := add("series", shows[0], showCat); res.Series != 0 || res.Already != 1 {
		t.Fatalf("the series again: %+v", res)
	}
	for _, f := range search("movie", "pickme"+r.tag) {
		if f.InLibrary != (f.Year == 2018) {
			t.Errorf("in the library: %+v", f)
		}
	}
	if s := search("series", "pickme"+r.tag); len(s) != 1 || !s[0].InLibrary {
		t.Errorf("the series in the library: %+v", s)
	}
	if res := add("movie", hit{ProviderID: r.provider.ID, Key: "nothing"}, filmCat); res.Gone != 1 {
		t.Fatalf("a key the playlist does not have: %+v", res)
	}
}
