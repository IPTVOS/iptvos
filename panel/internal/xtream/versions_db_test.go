package xtream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/edge"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// workRig: one film in German, English and French, each in its own library,
// and a film that is there once.
type workRig struct {
	*vodRig
	de, en, fr, alone int64
	libDE, libEN      int
	libFR             int
	work              int64
	all               int // a bouquet with the three libraries
}

func newWorkRig(t *testing.T) *workRig {
	r := &workRig{vodRig: newVODRig(t)}
	r.h.sink = edge.Local{Store: r.st}
	tmdb := 920000 + int(r.id(`SELECT (random() * 70000)::int`))
	r.libDE, r.libEN, r.libFR = r.library("movie"), r.library("movie"), r.library("movie")
	film := func(lib int, key, lang string, id int) int64 {
		f := store.RemoteTitle{Key: key + r.tag, Title: "Harbour Lights", Year: 2019, URL: "http://src.example/" + key + r.tag + ".mkv", Language: lang}
		item := r.titles(lib, f)[f.Ref()]
		if id > 0 {
			if err := r.st.SaveItemMetadata(r.ctx, item, store.ItemMetadata{TMDB: id, Title: "Harbour Lights"}); err != nil {
				t.Fatal(err)
			}
		}
		return item
	}
	r.de, r.en, r.fr = film(r.libDE, "de", "de-DE", tmdb), film(r.libEN, "en", "en-US", tmdb), film(r.libFR, "fr", "fr-FR", tmdb)
	r.alone = film(r.libDE, "alone", "", 0)
	t.Cleanup(func() {
		_, _ = r.pool.Exec(context.Background(), `DELETE FROM vod_works WHERE tmdb_id = $1`, tmdb)
	})
	if err := r.st.GroupWorks(r.ctx, []int64{r.de}); err != nil {
		t.Fatal(err)
	}
	r.work = r.id(`SELECT work_id FROM vod_items WHERE id = $1`, r.en)
	r.all = r.bouquetOf(r.libDE, r.libEN, r.libFR)
	r.fresh()
	return r
}

func (r *workRig) bouquetOf(libs ...int) int {
	b := r.bouquet("b" + strconv.Itoa(libs[0]) + "-" + strconv.Itoa(len(libs)))
	for _, l := range libs {
		r.exec(`INSERT INTO bouquet_libraries (bouquet_id, library_id) VALUES ($1, $2)`, b, l)
	}
	return b
}

// perWorkLine is a line whose lists name every work once.
func (r *workRig) perWorkLine(name, lang string, bouquets ...int) *store.User {
	u := r.line(name, bouquets...)
	r.exec(`UPDATE users SET vod_listing = 'work', vod_language = $2 WHERE id = $1`, u.ID, lang)
	u.VODListing, u.VODLanguage = "work", lang
	return u
}

func (r *workRig) listed(u *store.User) []int64 {
	var ids []int64
	for _, m := range r.h.libraryVODStreams(r.ctx, "", u, "", 0) {
		ids = append(ids, m["stream_id"].(int64)-movieOffset)
	}
	slices.Sort(ids)
	return ids
}

type versionsAnswer struct {
	Work     string `json:"work_key"`
	Versions []struct {
		StreamID  int64 `json:"stream_id"`
		SeriesID  int64 `json:"series_id"`
		Languages []string
		Subtitles []string
		Quality   struct {
			Resolution int
			HDR        bool
		}
		Default, Current bool
		Adult            string `json:"is_adult"`
		AgeLock          string `json:"age_lock"`
		Episodes         map[string][]struct {
			Num int `json:"episode_num"`
			ID  string
		}
	}
	Episodes map[string][]struct {
		ID      string
		Num     int   `json:"episode_num"`
		Version int64 `json:"version"`
	}
}

func (r *workRig) info(u *store.User, id int64, query string, header ...string) versionsAnswer {
	r.t.Helper()
	req := httptest.NewRequest("GET", "http://panel.example/player_api.php?action=get_vod_info&"+query, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	req = withDevice(req)
	_ = req.ParseForm()
	rec := httptest.NewRecorder()
	r.h.libraryVODInfo(rec, req, u, movieOffset+id)
	var out versionsAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		r.t.Fatal(err, rec.Body.String())
	}
	return out
}

// def is the default version the answer names (0 = none).
func (a versionsAnswer) def() int64 {
	for _, v := range a.Versions {
		if v.Default {
			return v.StreamID - movieOffset
		}
	}
	return 0
}

func (a versionsAnswer) ids() []int64 {
	var out []int64
	for _, v := range a.Versions {
		out = append(out, v.StreamID-movieOffset)
	}
	slices.Sort(out)
	return out
}

// TestListModes: a line that lists each language gets every version, as
// before; a line that lists one per title gets the work once, under the id
// of its default version, and still plays and asks about the others.
func TestListModes(t *testing.T) {
	r := newWorkRig(t)
	each := r.line("each", r.all)
	if got, want := r.listed(each), []int64{r.de, r.en, r.fr, r.alone}; !sameIDs(got, want) {
		t.Fatalf("each language: listed %v, want %v", got, want)
	}
	// what a line of that kind gets does not depend on the works at all
	before, _ := json.Marshal(r.h.libraryVODStreams(r.ctx, "http://panel.example", each, "", 0))
	r.exec(`UPDATE vod_items SET work_id = NULL WHERE id = ANY($1)`, []int64{r.de, r.en, r.fr})
	r.fresh()
	without, _ := json.Marshal(r.h.libraryVODStreams(r.ctx, "http://panel.example", each, "", 0))
	r.exec(`UPDATE vod_items SET work_id = $2 WHERE id = ANY($1)`, []int64{r.de, r.en, r.fr}, r.work)
	r.fresh()
	if string(before) != string(without) {
		t.Fatal("the list of a line that lists each language differs with and without works")
	}

	one := r.perWorkLine("one", "en-US", r.all)
	if got, want := r.listed(one), []int64{r.en, r.alone}; !sameIDs(got, want) {
		t.Fatalf("one per title: listed %v, want %v", got, want)
	}
	for _, id := range []int64{r.de, r.en, r.fr} {
		if !r.h.libraryAccess(r.ctx, one, id, 0) {
			t.Errorf("one per title: version %d does not play", id)
		}
		if a := r.info(one, id, ""); len(a.Versions) != 3 || a.def() != r.en {
			t.Errorf("one per title: info of version %d: %+v", id, a)
		}
	}
	// the entry of a work names the versions its list leaves out; a list of every language names none
	for _, m := range r.h.libraryVODStreams(r.ctx, "", one, "", 0) {
		got, _ := m["other_versions"].([]int64)
		want := []int64(nil)
		if m["stream_id"].(int64) == movieOffset+r.en {
			want = []int64{movieOffset + r.de, movieOffset + r.fr}
		}
		if !slices.Equal(got, want) {
			t.Errorf("one per title: other_versions of %v = %v, want %v", m["stream_id"], got, want)
		}
	}
	// a version with a title of its own is found under it
	r.exec(`UPDATE vod_items SET title = 'Lumières du port' WHERE id = $1`, r.fr)
	r.fresh()
	for _, m := range r.h.libraryVODStreams(r.ctx, "", one, "", 0) {
		got, _ := m["other_titles"].([]string)
		if want := m["stream_id"].(int64) == movieOffset+r.en; want != slices.Equal(got, []string{"Lumières du port"}) {
			t.Errorf("one per title: other_titles of %v = %v", m["stream_id"], got)
		}
	}
	r.exec(`UPDATE vod_items SET title = 'Harbour Lights' WHERE id = $1`, r.fr)
	r.fresh()
	for _, m := range r.h.libraryVODStreams(r.ctx, "", each, "", 0) {
		if _, ok := m["other_versions"]; ok {
			t.Errorf("each language: entry %v names other versions", m["stream_id"])
		}
	}
	if r.h.listing(one) != "work" || r.h.listing(each) != "each" {
		t.Errorf("listing: one per title %q, each language %q", r.h.listing(one), r.h.listing(each))
	}
	// the playlist names the work once as well
	req := httptest.NewRequest("GET", "http://panel.example/get.php", nil)
	var inList []int64
	for _, e := range r.h.libraryM3U(req, one) {
		inList = append(inList, e.id-movieOffset)
	}
	if !sameIDs(inList, []int64{r.en, r.alone}) {
		t.Errorf("playlist of a line with one per title: %v, want %v", inList, []int64{r.en, r.alone})
	}
	if n := len(r.h.libraryM3U(req, each)); n != 4 {
		t.Errorf("playlist of a line with each language: %d entries, want 4", n)
	}
	// counts follow the lists
	if n := len(r.h.libraryVODStreams(r.ctx, "", one, "", 0)); n != 2 {
		t.Errorf("count of a line with one per title: %d", n)
	}
	// the panel's setting decides for lines that say nothing
	plain := r.line("plain", r.all)
	if r.h.perWork(plain) {
		t.Error("a line that says nothing lists one per title without the setting")
	}
	plain.VODListing = "each"
	if r.h.perWork(plain) {
		t.Error("a line set to each language lists one per title")
	}
}

func sameIDs(a, b []int64) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// TestDefaultVersion: the order in which a line's default version is chosen.
func TestDefaultVersion(t *testing.T) {
	r := newWorkRig(t)
	bqFR := r.bouquetOf(r.libFR)
	r.exec(`UPDATE bouquets SET vod_language = 'fr-FR' WHERE id = $1`, bqFR)
	u := r.perWorkLine("order", "", r.all)
	shown := func() int64 {
		t.Helper()
		ids := r.listed(u)
		for _, id := range ids {
			if id != r.alone {
				if len(ids) != 2 {
					t.Fatalf("listed %v", ids)
				}
				return id
			}
		}
		t.Fatalf("no version listed: %v", ids)
		return 0
	}
	// nothing is known: the work's primary version, here the oldest
	if got := shown(); got != r.de {
		t.Fatalf("nothing known: %d, want the primary %d", got, r.de)
	}
	if err := r.st.SetWorkPrimary(r.ctx, r.fr); err != nil {
		t.Fatal(err)
	}
	r.fresh()
	if got := shown(); got != r.fr {
		t.Fatalf("primary set by hand: %d, want %d", got, r.fr)
	}
	if err := r.st.SetWorkPrimary(r.ctx, r.de); err != nil {
		t.Fatal(err)
	}
	r.fresh()
	// the category the title was opened from
	english, err := r.st.CreateCategory(r.ctx, "English films "+r.tag, "vod", nil, false, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	cat := english.ID
	t.Cleanup(func() { _ = r.st.DeleteCategory(context.Background(), cat) })
	if a := r.info(u, r.de, "category_id="+strconv.Itoa(cat)); a.def() != r.en {
		t.Errorf("opened from an English category: default %d, want %d", a.def(), r.en)
	}
	// the device's language goes before the category's
	if a := r.info(u, r.de, "category_id="+strconv.Itoa(cat), "Accept-Language", "fr-CH,fr;q=0.9,en;q=0.8"); a.def() != r.fr {
		t.Errorf("a French device: default %d, want %d", a.def(), r.fr)
	}
	if a := r.info(u, r.de, "vod_language=en&"+url.Values{"category_id": {strconv.Itoa(cat)}}.Encode(), "Accept-Language", "fr"); a.def() != r.en {
		t.Errorf("the player names English: default %d, want %d", a.def(), r.en)
	}
	// an app of a module asks for the same details
	w := httptest.NewRecorder()
	r.h.LineVODInfo(w, httptest.NewRequest("GET", "http://panel.example/v1/vod/1?vod_language=fr", nil), u, movieOffset+r.de)
	var app versionsAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &app); err != nil {
		t.Fatal(err)
	}
	if app.def() != r.fr {
		t.Errorf("a French app: default %d, want %d", app.def(), r.fr)
	}
	// a bouquet's language goes before the device's
	r.exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, bqFR)
	if got := shown(); got != r.fr {
		t.Errorf("a French bouquet: %d, want %d", got, r.fr)
	}
	if a := r.info(u, r.de, "vod_language=en"); a.def() != r.fr {
		t.Errorf("a French bouquet and an English device: default %d, want %d", a.def(), r.fr)
	}
	// the line's own language goes before its bouquets'
	r.exec(`UPDATE users SET vod_language = 'en-US' WHERE id = $1`, u.ID)
	u.VODLanguage = "en-US"
	if got := shown(); got != r.en {
		t.Errorf("an English line: %d, want %d", got, r.en)
	}
	// what the viewer watched last decides the default among the versions, and
	// not the id the lists show: a player's favourites keep their id
	if err := r.st.SaveProgress(r.ctx, u.ID, "movie:"+strconv.FormatInt(movieOffset+r.de, 10), 300, 6000); err != nil {
		t.Fatal(err)
	}
	if got := shown(); got != r.en {
		t.Errorf("watched in German: the lists show %d, want the line's %d as before", got, r.en)
	}
	if a := r.info(u, r.fr, ""); a.def() != r.de || len(a.Versions) != 3 || !a.Versions[0].Default || a.Versions[0].Current ||
		!reflect.DeepEqual(a.Versions[0].Languages, []string{"de"}) || a.Work != "work:"+strconv.FormatInt(r.work, 10) {
		t.Errorf("info after watching German: %+v", a)
	}
	// nor does the device's language
	r.exec(`DELETE FROM line_progress WHERE user_id = $1`, u.ID)
	r.exec(`UPDATE users SET vod_language = '' WHERE id = $1`, u.ID)
	r.exec(`DELETE FROM user_bouquets WHERE user_id = $1 AND bouquet_id = $2`, u.ID, bqFR)
	u.VODLanguage = ""
	views := r.h.libraries(context.WithValue(r.ctx, deviceLangKey{}, "en"), u, "movie")
	for _, v := range views {
		for _, it := range v.items() {
			if it.ID == r.en || it.ID == r.fr {
				t.Errorf("an English device: the lists show %d, want the main version %d", it.ID, r.de)
			}
		}
	}
	r.exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, bqFR)
	// a language nobody has: the next rule decides
	r.exec(`DELETE FROM line_progress WHERE user_id = $1`, u.ID)
	r.exec(`UPDATE users SET vod_language = 'tr-TR' WHERE id = $1`, u.ID)
	u.VODLanguage = "tr-TR"
	if got := shown(); got != r.fr {
		t.Errorf("a Turkish line with a French bouquet: %d, want %d", got, r.fr)
	}
	// two versions of one language: the lists keep the older one, whatever came
	// later and however sharp it is; among "versions" the sharper is the default
	r.exec(`UPDATE vod_items SET language = 'fr-FR' WHERE id = $1`, r.en)
	r.exec(`UPDATE vod_files SET resolution = 1080 WHERE item_id = $1`, r.en)
	r.exec(`UPDATE vod_files SET resolution = 2160 WHERE item_id = $1`, r.fr)
	r.fresh()
	if got := shown(); got != r.en {
		t.Errorf("two French versions: the lists show %d, want the older %d", got, r.en)
	}
	a := r.info(u, r.en, "")
	if a.def() != r.fr || len(a.Versions) != 3 {
		t.Errorf("two French versions: default %d, want the sharper %d; %+v", a.def(), r.fr, a.Versions)
	}
	// both are there to choose from, told apart by their quality
	var french []int
	for _, v := range a.Versions {
		if reflect.DeepEqual(v.Languages, []string{"fr"}) {
			french = append(french, v.Quality.Resolution)
		}
	}
	if slices.Sort(french); !reflect.DeepEqual(french, []int{1080, 2160}) {
		t.Errorf("two French versions in the answer: %v", french)
	}
	// the main version goes before the older one
	if err := r.st.SetWorkPrimary(r.ctx, r.fr); err != nil {
		t.Fatal(err)
	}
	r.fresh()
	if got := shown(); got != r.fr {
		t.Errorf("two French versions, one the main version: %d, want %d", got, r.fr)
	}
	// a file with two audio languages is a version of both
	r.exec(`UPDATE vod_files SET audio_langs = '{tr,de}' WHERE item_id = $1`, r.de)
	r.exec(`DELETE FROM user_bouquets WHERE user_id = $1 AND bouquet_id = $2`, u.ID, bqFR)
	r.fresh()
	if got := shown(); got != r.de {
		t.Errorf("a file with Turkish and German audio for a Turkish line: %d, want %d", got, r.de)
	}
	if a := r.info(u, r.de, ""); !reflect.DeepEqual(a.Versions[0].Languages, []string{"tr", "de"}) {
		t.Errorf("languages of a file with two: %+v", a.Versions[0])
	}
}

// TestVersionRights: a line sees, is offered and is given by default only
// the versions its bouquets contain, adult rules included.
func TestVersionRights(t *testing.T) {
	r := newWorkRig(t)
	onlyEN := r.bouquetOf(r.libEN)
	u := r.perWorkLine("rights", "de-DE", onlyEN) // wants German, has English
	if got := r.listed(u); !sameIDs(got, []int64{r.en}) {
		t.Fatalf("listed %v, want only the English version", got)
	}
	a := r.info(u, r.en, "")
	if !sameIDs(a.ids(), []int64{r.en}) || a.def() != r.en {
		t.Fatalf("versions of a line with one library: %+v", a)
	}
	for _, id := range []int64{r.de, r.fr} {
		if r.h.libraryAccess(r.ctx, u, id, 0) {
			t.Errorf("version %d plays without its library", id)
		}
		if _, _, ok := r.h.findLibraryItem(r.ctx, u, "movie", id); ok {
			t.Errorf("version %d answers its info without its library", id)
		}
	}
	// the primary version is not the line's: the oldest one it has
	two := r.perWorkLine("two", "", r.bouquetOf(r.libEN, r.libFR))
	if got := r.listed(two); !sameIDs(got, []int64{r.en}) {
		t.Errorf("primary out of reach: listed %v, want %d", got, r.en)
	}
	if a := r.info(two, r.fr, ""); !sameIDs(a.ids(), []int64{r.en, r.fr}) || a.def() != r.en {
		t.Errorf("primary out of reach: %+v", a)
	}
	// a version in an adult category is not for a line that hides those
	adult := r.category("XX", "vod", true, nil)
	if _, err := r.st.SetItemsCategory(r.ctx, []int64{r.fr}, adult); err != nil {
		t.Fatal(err)
	}
	r.fresh()
	hide := r.perWorkLine("hide", "fr-FR", r.all)
	r.exec(`UPDATE users SET adult_mode = 'hide' WHERE id = $1`, hide.ID)
	hide.AdultMode = "hide"
	if got := r.listed(hide); !sameIDs(got, []int64{r.de, r.alone}) {
		t.Errorf("adult hidden: listed %v, want %v", got, []int64{r.de, r.alone})
	}
	if a := r.info(hide, r.de, ""); !sameIDs(a.ids(), []int64{r.de, r.en}) || a.def() != r.de {
		t.Errorf("adult hidden: %+v", a)
	}
	// what was watched in a version the line lost does not choose it
	if err := r.st.SaveProgress(r.ctx, u.ID, "movie:"+strconv.FormatInt(movieOffset+r.de, 10), 100, 6000); err != nil {
		t.Fatal(err)
	}
	if got := r.listed(u); !sameIDs(got, []int64{r.en}) {
		t.Errorf("watched a version that is gone: listed %v", got)
	}
	// deleting the primary title leaves the rest as they are
	full := r.perWorkLine("full", "", r.all)
	r.exec(`DELETE FROM vod_items WHERE id = $1`, r.de)
	r.fresh()
	if got := r.listed(full); !sameIDs(got, []int64{r.en, r.alone}) {
		t.Errorf("after the primary was deleted: listed %v, want %v", got, []int64{r.en, r.alone})
	}
	if a := r.info(full, r.fr, ""); !sameIDs(a.ids(), []int64{r.en, r.fr}) || a.def() != r.en {
		t.Errorf("after the primary was deleted: %+v", a)
	}
}

// TestVersionPIN: on a line that asks for its PIN before adult titles, a
// version behind the PIN and the others stay apart: two list entries, none
// naming the other, the adult one never the default of a title that is not,
// its watch position never the title's. Every version says whether it is an
// adult one, so a player that knows versions asks for the PIN.
func TestVersionPIN(t *testing.T) {
	r := newWorkRig(t)
	adult := r.category("XX", "vod", true, nil)
	if _, err := r.st.SetItemsCategory(r.ctx, []int64{r.fr}, adult); err != nil {
		t.Fatal(err)
	}
	r.exec(`UPDATE vod_items SET title = 'Lumières du port' WHERE id = $1`, r.fr)
	r.fresh()
	pin := r.perWorkLine("pin", "fr-FR", r.all) // wants French, which is behind the PIN
	r.exec(`UPDATE users SET adult_mode = 'pin' WHERE id = $1`, pin.ID)
	pin.AdultMode = "pin"
	for _, m := range r.h.libraryVODStreams(r.ctx, "", pin, "", 0) {
		id := m["stream_id"].(int64) - movieOffset
		others, _ := m["other_versions"].([]int64)
		switch id {
		case r.de:
			if !slices.Equal(others, []int64{movieOffset + r.en}) || m["other_titles"] != nil || m["is_adult"] != "0" {
				t.Errorf("the entry in front of the PIN: other_versions %v, other_titles %v, is_adult %v", others, m["other_titles"], m["is_adult"])
			}
		case r.fr:
			if others != nil || m["is_adult"] != "1" {
				t.Errorf("the entry behind the PIN: other_versions %v, is_adult %v", others, m["is_adult"])
			}
		case r.alone:
		default:
			t.Errorf("listed %d", id)
		}
	}
	if got := r.listed(pin); !sameIDs(got, []int64{r.de, r.fr, r.alone}) {
		t.Errorf("listed %v, want %v", got, []int64{r.de, r.fr, r.alone})
	}
	// the French one was watched last: still not the default of the German title
	key := func(id int64) string { return "movie:" + strconv.FormatInt(movieOffset+id, 10) }
	for i, id := range []int64{r.de, r.fr} {
		if err := r.st.SaveProgress(r.ctx, pin.ID, key(id), 100, 6000); err != nil {
			t.Fatal(err)
		}
		r.exec(`UPDATE line_progress SET at = now() - make_interval(mins => $3) WHERE user_id = $1 AND key = $2`, pin.ID, key(id), 10-5*i)
	}
	a := r.info(pin, r.de, "")
	if !sameIDs(a.ids(), []int64{r.de, r.en, r.fr}) || a.def() != r.de {
		t.Errorf("versions of the German title: %+v", a)
	}
	for _, v := range a.Versions {
		if want := map[bool]string{true: "1", false: "0"}[v.StreamID == movieOffset+r.fr]; v.Adult != want {
			t.Errorf("version %d: is_adult %q, want %q", v.StreamID-movieOffset, v.Adult, want)
		}
	}
	if a := r.info(pin, r.fr, ""); a.def() != r.fr {
		t.Errorf("asked behind the PIN, watched last: default %d", a.def())
	}
	rec := httptest.NewRecorder()
	r.h.lineProgress(rec, httptest.NewRequest("GET", "http://panel.example/api/line/progress", nil), pin)
	var got map[string]progressEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err, rec.Body.String())
	}
	if len(got) != 2 || got[key(r.de)].Pos != 100 || got[key(r.fr)].Latest != "" || got[key(r.fr)].WorkKey != "" {
		t.Errorf("positions: %+v", got)
	}
	// without a PIN on the line they are one title again
	each := r.perWorkLine("nopin", "fr-FR", r.all)
	if got := r.listed(each); !sameIDs(got, []int64{r.fr, r.alone}) {
		t.Errorf("no PIN: listed %v", got)
	}
}

// TestVersionAgeLock: a version the line's age lock holds stays apart from the
// others like an adult one behind the PIN, and a player that cannot ask for
// the PIN is not offered it where the line leaves such titles out.
func TestVersionAgeLock(t *testing.T) {
	r := newWorkRig(t)
	r.exec(`UPDATE vod_items SET age = 6 WHERE id = ANY($1)`, []int64{r.de, r.en, r.alone})
	r.exec(`UPDATE vod_items SET age = 16 WHERE id = $1`, r.fr)
	r.fresh()
	u := r.perWorkLine("age", "fr-FR", r.all) // wants French, which is rated 16
	if got := r.listed(u); !sameIDs(got, []int64{r.fr, r.alone}) {
		t.Errorf("no age lock: listed %v", got)
	}
	u.AgePin = 12
	for _, m := range r.h.libraryVODStreams(r.ctx, "", u, "", 0) {
		id := m["stream_id"].(int64) - movieOffset
		others, _ := m["other_versions"].([]int64)
		if want := map[bool]string{true: "1", false: "0"}[id == r.fr]; m["age_lock"] != want {
			t.Errorf("listed %d: age_lock %v, want %s", id, m["age_lock"], want)
		}
		if id == r.de && !slices.Equal(others, []int64{movieOffset + r.en}) || id == r.fr && others != nil {
			t.Errorf("listed %d: other_versions %v", id, others)
		}
	}
	if got := r.listed(u); !sameIDs(got, []int64{r.de, r.fr, r.alone}) {
		t.Errorf("listed %v, want %v", got, []int64{r.de, r.fr, r.alone})
	}
	key := func(id int64) string { return "movie:" + strconv.FormatInt(movieOffset+id, 10) }
	for i, id := range []int64{r.de, r.fr} { // the held one was watched last
		if err := r.st.SaveProgress(r.ctx, u.ID, key(id), 100, 6000); err != nil {
			t.Fatal(err)
		}
		r.exec(`UPDATE line_progress SET at = now() - make_interval(mins => $3) WHERE user_id = $1 AND key = $2`, u.ID, key(id), 10-5*i)
	}
	a := r.info(u, r.de, "")
	if !sameIDs(a.ids(), []int64{r.de, r.en, r.fr}) || a.def() != r.de {
		t.Errorf("versions of the German title: %+v", a)
	}
	for _, v := range a.Versions {
		if want := map[bool]string{true: "1", false: "0"}[v.StreamID == movieOffset+r.fr]; v.AgeLock != want {
			t.Errorf("version %d: age_lock %q, want %q", v.StreamID-movieOffset, v.AgeLock, want)
		}
	}
	rec := httptest.NewRecorder()
	r.h.lineProgress(rec, httptest.NewRequest("GET", "http://panel.example/api/line/progress", nil), u)
	var got map[string]progressEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err, rec.Body.String())
	}
	if len(got) != 2 || got[key(r.de)].Pos != 100 || got[key(r.fr)].Latest != "" || got[key(r.fr)].WorkKey != "" {
		t.Errorf("positions: %+v", got)
	}
	u.AgeLeaveOut = true // this request's player does not say that it asks for the PIN
	if got := r.listed(u); !sameIDs(got, []int64{r.de, r.alone}) {
		t.Errorf("left out: listed %v", got)
	}
	if a := r.info(u, r.de, ""); !sameIDs(a.ids(), []int64{r.de, r.en}) {
		t.Errorf("left out: versions %v", a.ids())
	}
}

// TestWorkProgress: positions keep their keys and carry their work; of one
// work only the newest is answered, and never one of a version the line may
// not see when it may see another.
func TestWorkProgress(t *testing.T) {
	r := newWorkRig(t)
	u := r.line("watch", r.all)
	key := func(id int64) string { return "movie:" + strconv.FormatInt(movieOffset+id, 10) }
	save := func(id int64, pos float64, ago int) {
		t.Helper()
		if err := r.st.SaveProgress(r.ctx, u.ID, key(id), pos, 6000); err != nil {
			t.Fatal(err)
		}
		r.exec(`UPDATE line_progress SET at = now() - make_interval(mins => $3) WHERE user_id = $1 AND key = $2`, u.ID, key(id), ago)
	}
	read := func(u *store.User) map[string]progressEntry {
		t.Helper()
		rec := httptest.NewRecorder()
		r.h.lineProgress(rec, httptest.NewRequest("GET", "http://panel.example/api/line/progress", nil), u)
		var out map[string]progressEntry
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err, rec.Body.String())
		}
		return out
	}
	save(r.de, 100, 30)
	save(r.en, 900, 10)
	save(r.alone, 50, 20)
	remove := func(u *store.User, id int64) {
		t.Helper()
		form := url.Values{"key": {key(id)}, "pos": {"-1"}}
		req := httptest.NewRequest("POST", "http://panel.example/api/line/progress", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		_ = req.ParseForm()
		rec := httptest.NewRecorder()
		r.h.lineSaveProgress(rec, req, u)
		if rec.Code != http.StatusNoContent {
			t.Fatal("remove:", rec.Code, rec.Body.String())
		}
	}
	// a line that lists every language: each version has its own position, as before
	got := read(u)
	if len(got) != 3 || got[key(r.de)].Pos != 100 || got[key(r.en)].Pos != 900 || got[key(r.alone)].Pos != 50 {
		t.Fatalf("each language: %+v", got)
	}
	for k, e := range got {
		if e.WorkKey != "" || e.Latest != "" {
			t.Fatalf("each language: %s has %+v", k, e)
		}
	}
	// a line that lists every film once has one entry for it: the version watched last
	work := "work:" + strconv.FormatInt(r.work, 10)
	one := *u
	one.VODListing = "work"
	if got := read(&one); len(got) != 2 || got[key(r.en)].Pos != 900 || got[key(r.en)].WorkKey != work || got[key(r.en)].Latest != key(r.en) ||
		got[key(r.alone)].WorkKey != "" || got[key(r.alone)].Pos != 50 {
		t.Fatalf("one per title: %+v", got)
	}
	// the newest is of a version the line no longer has: the position of the one it has is offered
	r.exec(`DELETE FROM user_bouquets WHERE user_id = $1`, u.ID)
	r.exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, r.bouquetOf(r.libDE))
	if got := read(&one); len(got) != 2 || got[key(r.de)].Pos != 100 {
		t.Fatalf("one per title, the English version lost: %+v", got)
	}
	r.exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, r.all)
	// each language: removing a key removes that key
	remove(u, r.de)
	if got := read(u); len(got) != 2 || got[key(r.en)].Pos != 900 {
		t.Fatalf("each language, after the German position was removed: %+v", got)
	}
	// one per title: removing the entry removes the film, not one language of it
	save(r.de, 100, 30)
	remove(&one, r.en)
	if got := read(u); len(got) != 1 || got[key(r.alone)].Pos != 50 {
		t.Fatalf("one per title, after the film was removed: %+v", got)
	}
}

// TestSeriesVersions: versions of a series hold different episodes. Each says
// what it has; a line that lists one per title reaches an episode only the
// other version has under the series it is shown.
func TestSeriesVersions(t *testing.T) {
	r := &workRig{vodRig: newVODRig(t)}
	tmdb := 930000 + int(r.id(`SELECT (random() * 60000)::int`))
	libDE, libEN := r.library("series"), r.library("series")
	show := func(lib int, key, lang string, eps ...store.RemoteEpisode) int64 {
		f := store.RemoteTitle{Key: key + r.tag, Title: "Night Ferry", Language: lang, Episodes: eps}
		id := r.titles(lib, f)[f.Ref()]
		if err := r.st.SaveItemMetadata(r.ctx, id, store.ItemMetadata{TMDB: tmdb, Title: "Night Ferry"}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ep := func(s, e int, tag string) store.RemoteEpisode {
		return store.RemoteEpisode{Season: s, Episode: e, URL: "http://src.example/" + tag + r.tag + strconv.Itoa(s) + strconv.Itoa(e) + ".mkv"}
	}
	de := show(libDE, "de", "de-DE", ep(1, 1, "de"), ep(1, 2, "de"))
	en := show(libEN, "en", "en-US", ep(1, 1, "en"), ep(1, 2, "en"), ep(1, 3, "en"), ep(2, 1, "en"))
	t.Cleanup(func() { _, _ = r.pool.Exec(context.Background(), `DELETE FROM vod_works WHERE tmdb_id = $1`, tmdb) })
	if err := r.st.GroupWorks(r.ctx, []int64{de, en}); err != nil {
		t.Fatal(err)
	}
	r.fresh()
	all := r.bouquetOf(libDE, libEN)
	info := func(u *store.User, id int64) versionsAnswer {
		t.Helper()
		req := httptest.NewRequest("GET", "http://panel.example/player_api.php?action=get_series_info", nil)
		_ = req.ParseForm()
		rec := httptest.NewRecorder()
		r.h.seriesInfo(rec, req, u, id)
		var out versionsAnswer
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err, rec.Body.String())
		}
		return out
	}
	each := r.line("each", all)
	a := info(each, de)
	if len(a.Episodes["1"]) != 2 || len(a.Episodes["2"]) != 0 {
		t.Fatalf("each language: the German series holds %+v", a.Episodes)
	}
	if len(a.Versions) != 2 || a.Versions[0].SeriesID != de || !a.Versions[0].Current || len(a.Versions[0].Episodes["1"]) != 2 ||
		a.Versions[1].SeriesID != en || len(a.Versions[1].Episodes["1"]) != 3 || len(a.Versions[1].Episodes["2"]) != 1 {
		t.Fatalf("each language: versions %+v", a.Versions)
	}
	if got := len(r.h.seriesList(r.ctx, "", each, "")); got != 2 {
		t.Fatalf("each language: %d series listed", got)
	}
	one := r.perWorkLine("one", "de-DE", all)
	shows := r.h.seriesList(r.ctx, "", one, "")
	if len(shows) != 1 || shows[0]["series_id"] != de {
		t.Fatalf("one per title: listed %+v", shows)
	}
	if _, ok := shows[0]["other_titles"]; ok {
		t.Errorf("one per title: other_titles %v of versions with the same title", shows[0]["other_titles"])
	}
	if o, _ := shows[0]["other_versions"].([]int64); !slices.Equal(o, []int64{en}) {
		t.Errorf("one per title: other_versions %v, want the English series", shows[0]["other_versions"])
	}
	a = info(one, de)
	s1, s2 := a.Episodes["1"], a.Episodes["2"]
	if len(s1) != 3 || s1[0].Version != 0 || s1[1].Version != 0 || s1[2].Num != 3 || s1[2].Version != en || len(s2) != 1 || s2[0].Version != en {
		t.Fatalf("one per title: episodes %+v", a.Episodes)
	}
	// the episode filled in is the English one's and plays for the line
	if s1[2].ID != a.Versions[1].Episodes["1"][2].ID {
		t.Errorf("the episode filled in is %s, the English version names %s", s1[2].ID, a.Versions[1].Episodes["1"][2].ID)
	}
	id, _ := strconv.ParseInt(s2[0].ID, 10, 64)
	if !r.h.libraryAccess(r.ctx, one, 0, id-episodeOffset) {
		t.Error("an episode filled in from the other version does not play")
	}
	// An episode the German series lacks was watched in English after the series was marked in German:
	// the series stays German. Without a mark the episode watched last decides.
	def := func(a versionsAnswer) int64 {
		for _, v := range a.Versions {
			if v.Default {
				return v.SeriesID
			}
		}
		return 0
	}
	if err := r.st.SaveProgress(r.ctx, one.ID, "series:"+strconv.FormatInt(de, 10), 31, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SaveProgress(r.ctx, one.ID, "episode:"+s1[2].ID, 400, 2400); err != nil {
		t.Fatal(err)
	}
	r.exec(`UPDATE line_progress SET at = now() + interval '1 minute' WHERE user_id = $1 AND key LIKE 'episode:%'`, one.ID)
	if got := def(info(one, de)); got != de {
		t.Errorf("a series marked in German with an episode watched in English: default %d, want the German %d", got, de)
	}
	r.exec(`DELETE FROM line_progress WHERE user_id = $1 AND key LIKE 'series:%'`, one.ID)
	if got := def(info(one, de)); got != en {
		t.Errorf("no mark, an episode watched in English: default %d, want the English %d", got, en)
	}
	r.exec(`DELETE FROM line_progress WHERE user_id = $1`, one.ID)
	// the playlist of such a line holds every episode once
	if n := len(r.h.libraryM3U(httptest.NewRequest("GET", "http://panel.example/get.php", nil), one)); n != 4 {
		t.Errorf("playlist of a line with one per title: %d episodes, want 4", n)
	}
	if n := len(r.h.libraryM3U(httptest.NewRequest("GET", "http://panel.example/get.php", nil), each)); n != 6 {
		t.Errorf("playlist of a line with each language: %d episodes, want 6", n)
	}
	// a line without the English library gets nothing from it
	only := r.perWorkLine("only", "", r.bouquetOf(libDE))
	if a := info(only, de); len(a.Episodes["1"]) != 2 || len(a.Episodes["2"]) != 0 || len(a.Versions) != 1 {
		t.Errorf("a line with the German library only: %+v", a)
	}
	// the portal of a box lists the same: the series once, with the episodes and
	// the season only the English version has
	req := httptest.NewRequest("GET", "http://panel.example/portal.php", nil)
	portal := func(u *store.User) (series []stalkerMovie) {
		list, _, _ := r.h.stalkerSeries(req, u)
		for _, m := range list {
			if m.series.ID == de || m.series.ID == en {
				series = append(series, m)
			}
		}
		return series
	}
	list := portal(one)
	if len(list) != 1 || list[0].series.ID != de {
		t.Fatalf("portal, one per title: %+v", list)
	}
	german := map[int64]bool{}
	own, _ := r.st.ItemEpisodes(r.ctx, de)
	for _, e := range own {
		german[e.ID] = true
	}
	var got []string
	for _, e := range r.h.stalkerEpisodes(req, list[0]) {
		from := "en"
		if german[e.ID] {
			from = "de"
		}
		got = append(got, fmt.Sprintf("%d.%d %s", e.Season, e.Episode, from))
	}
	if want := []string{"1.1 de", "1.2 de", "1.3 en", "2.1 en"}; !reflect.DeepEqual(got, want) {
		t.Errorf("portal, one per title: episodes %v, want %v", got, want)
	}
	page := []map[string]any{{"is_series": 1, "id": strconv.FormatInt(stalkerSeriesOffset+de, 10)}}
	r.h.stalkerSeasonNumbers(r.ctx, page, map[int64][]int64{de: list[0].others})
	if !reflect.DeepEqual(page[0]["series"], []int{1, 2}) {
		t.Errorf("portal, one per title: seasons %v", page[0]["series"])
	}
	if !list[0].holds(en) || !list[0].holds(de) || list[0].holds(de+en+1) {
		t.Error("portal: the series does not stand for its other version")
	}
	if list := portal(only); len(list) != 1 || len(r.h.stalkerEpisodes(req, list[0])) != 2 {
		t.Errorf("portal, a line with the German library only: %+v", list)
	}
	if list := portal(each); len(list) != 2 || len(list[0].others)+len(list[1].others) != 0 {
		t.Errorf("portal, each language: %+v", list)
	} else {
		for _, m := range list {
			if want := map[int64]int{de: 2, en: 4}[m.series.ID]; len(r.h.stalkerEpisodes(req, m)) != want {
				t.Errorf("portal, each language: series %d has %d episodes, want %d", m.series.ID, len(r.h.stalkerEpisodes(req, m)), want)
			}
		}
	}
}

// fresh: the lists see what the test just changed (the index of the works is
// otherwise renewed beside the lists).
func (r *workRig) fresh() {
	r.h.vod.Invalidate()
	r.h.vod.ForgetWorks()
}

// The panel's player preview lists as the line does and names the languages
// a title's page offers.
func TestPreviewVersions(t *testing.T) {
	r := newWorkRig(t)
	preview := func(l PreviewListing) map[int64][]string {
		t.Helper()
		cats, err := LibraryPreview(r.ctx, r.st, r.h.vod, []int{r.all}, false, "movie", l)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64][]string{}
		for _, c := range cats {
			for _, s := range c.Samples {
				out[s.ItemID] = s.Languages
			}
		}
		return out
	}
	one := preview(PreviewListing{PerWork: true, Languages: []string{"", "en-US"}})
	if len(one) != 2 || !slices.Equal(one[r.en], []string{"en", "de", "fr"}) || one[r.alone] != nil {
		t.Errorf("one per title, English: %v", one)
	}
	if one = preview(PreviewListing{PerWork: true}); len(one) != 2 || !slices.Equal(one[r.de], []string{"de", "en", "fr"}) {
		t.Errorf("one per title, no language: %v, want the main version %d", one, r.de)
	}
	each := preview(PreviewListing{})
	if len(each) != 4 || !slices.Equal(each[r.fr], []string{"fr", "de", "en"}) || !slices.Equal(each[r.de], []string{"de", "en", "fr"}) || each[r.alone] != nil {
		t.Errorf("each language: %v", each)
	}
}
