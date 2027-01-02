package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
)

type pickRow struct {
	ProviderID int64  `json:"provider_id"`
	Key        string `json:"key"`
	Title      string `json:"title"`
	Group      string `json:"group"`
	InLibrary  bool   `json:"in_library"`
}

// pickable searches the rig's provider; the titles by their group.
func (r *vodRig) pickable(t *testing.T, kind, q string) map[string]pickRow {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/?kind="+kind+"&q="+q+"&provider_id="+strconv.FormatInt(r.provider.ID, 10), nil)
	req = req.WithContext(adminauth.WithPrincipal(r.ctx, &adminauth.Principal{Role: "owner", APIKey: true}))
	rr := httptest.NewRecorder()
	r.pickSearch(rr, req)
	var out struct{ Titles []pickRow }
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || rr.Code != http.StatusOK {
		t.Fatalf("search %s %q: %d %s", kind, q, rr.Code, rr.Body)
	}
	by := map[string]pickRow{}
	for _, h := range out.Titles {
		by[h.Group] = h
	}
	return by
}

func (r *vodRig) pickInto(t *testing.T, kind string, cat int, h pickRow) pickResult {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"kind": kind, "category_id": cat, "picks": []map[string]any{{"provider_id": h.ProviderID, "key": h.Key}}})
	rr := r.post(t, r.pickAdd, string(body))
	var res pickResult
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil || rr.Code != http.StatusOK {
		t.Fatalf("add %s: %d %s", h.Title, rr.Code, rr.Body)
	}
	return res
}

func (r *vodRig) newCategory(t *testing.T, name, typ string, adult bool) (id int) {
	t.Helper()
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO categories (name, category_type, is_adult) VALUES ($1 || ' ' || $2, $3, $4) RETURNING id`, name, r.tag, typ, adult).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestPickStaysStream: a film whose address needs a user agent and one put
// into a category for adults stay VOD streams, as after an import. They are
// added all the same: the answer says so, and the search finds them there.
func TestPickStaysStream(t *testing.T) {
	r := newVODRig(t)
	r.playlist.Store(strings.ReplaceAll("#EXTM3U\n#EXTINF:-1 group-title=\"EN | One $T\",Pickme$T Valley (2018)\n#EXTVLCOPT:http-user-agent=Some/1.0\nhttp://one.example/movie/u/p/$T11.mkv\n"+
		"#EXTINF:-1 group-title=\"EN | Two $T\",Pickme$T Shore (2019)\nhttp://one.example/movie/u/p/$T12.mkv\n"+
		"#EXTINF:-1 group-title=\"EN | Three $T\",Pickme$T Hill (2020)\nhttp://one.example/movie/u/p/$T13.mkv\n", "$T", r.tag))
	r.reload()
	films, adult := r.newCategory(t, "Picked", "vod", false), r.newCategory(t, "Picked 18", "vod", true)
	cats := map[string]int{"EN | One " + r.tag: films, "EN | Two " + r.tag: adult, "EN | Three " + r.tag: films}
	for group, h := range r.pickable(t, "movie", "pickme"+r.tag) {
		want := pickResult{Movies: 1, Streams: 1}
		if strings.HasPrefix(group, "EN | Three") {
			want.Streams = 0
		}
		if h.InLibrary {
			t.Errorf("%s is in the library before", h.Title)
		}
		if res := r.pickInto(t, "movie", cats[group], h); res != want {
			t.Errorf("%s: %+v, want %+v", h.Title, res, want)
		}
	}
	r.want("the streams", r.q(`SELECT s.name || ' | ' || c.name FROM streams s JOIN categories c ON c.id = s.category_id WHERE s.source_url LIKE '%' || $1 || '%' ORDER BY 1`),
		"Pickme$T Shore (2019) | Picked 18 $T\nPickme$T Valley (2018) | Picked $T")
	r.want("the library", r.q(rigFiles), "Pickme$T Hill http://one.example/movie/u/p/$T13.mkv")
	again := r.pickable(t, "movie", "pickme"+r.tag)
	for group, h := range again {
		if !h.InLibrary {
			t.Errorf("%s is not said to be there", h.Title)
		}
		if res := r.pickInto(t, "movie", cats[group], h); res != (pickResult{Already: 1}) {
			t.Errorf("%s again: %+v", h.Title, res)
		}
	}
	if len(again) != 3 {
		t.Errorf("found %v", again)
	}
}

// TestPickSeriesAgain: a series that is there is picked from another group
// into another category: it gets the episodes it lacked, is in the chosen
// category as well, and the answer does not call it a new one.
func TestPickSeriesAgain(t *testing.T) {
	r := newVODRig(t)
	r.list("EN | Series $T ; Pickme$T Pier S01 E01 ; http://one.example/series/u/p/$T21.mkv",
		"EN | Other $T ; Pickme$T Pier S01 E01 ; http://one.example/series/u/p/$T31.mkv",
		"EN | Other $T ; Pickme$T Pier S01 E02 ; http://one.example/series/u/p/$T32.mkv")
	r.reload()
	one, two := r.newCategory(t, "One", "series", false), r.newCategory(t, "Two", "series", false)
	shows := r.pickable(t, "series", "pickme"+r.tag)
	if res := r.pickInto(t, "series", one, shows["EN | Series "+r.tag]); res != (pickResult{Series: 1, Episodes: 1}) {
		t.Errorf("new: %+v", res)
	}
	if res := r.pickInto(t, "series", two, shows["EN | Other "+r.tag]); res != (pickResult{SeriesHad: 1, Episodes: 2}) {
		t.Errorf("there already: %+v", res)
	}
	r.want("its categories", r.q(`SELECT i.title || ' | ' || c.name || ' | ' || ic.main FROM vod_item_categories ic JOIN vod_items i ON i.id = ic.item_id JOIN categories c ON c.id = ic.category_id
		WHERE c.name LIKE '%' || $1 ORDER BY 1`), "Pickme$T Pier | One $T | true\nPickme$T Pier | Two $T | false")
}

// An episode that is a VOD stream can be picked with its series, which takes it in.
func TestPickEpisodeStream(t *testing.T) {
	r := newVODRig(t)
	r.list("EN | Series $T ; Pickme$T Pier S01 E01 ; http://one.example/series/u/p/$T21.mkv")
	r.reload()
	var id int64
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type) VALUES ('Pickme' || $1 || ' Pier S01 E01', 'pick-' || $1, 'http://one.example/series/u/p/' || $1 || '21.mkv', 'vod') RETURNING id`, r.tag).Scan(&id); err != nil {
		t.Fatal(err)
	}
	h := r.pickable(t, "series", "pickme"+r.tag)["EN | Series "+r.tag]
	if h.Key == "" || h.InLibrary {
		t.Fatalf("found %+v", h)
	}
	if res := r.pickInto(t, "series", r.newCategory(t, "One", "series", false), h); res != (pickResult{Series: 1, Episodes: 1}) {
		t.Errorf("%+v", res)
	}
	r.want("the stream is gone", r.q(`SELECT name FROM streams WHERE source_url LIKE '%' || $1 || '%'`), "")
}
