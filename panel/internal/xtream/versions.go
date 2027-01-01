package xtream

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// One film or series in several languages (store/titleworks.go). Every title
// stays a title with its own id and its own rights; titles of one work are
// its versions. Two things are decided here for a line:
//
//   - how its lists look: every version its own entry, as before ("each"), or
//     every work once under the id of the line's default version ("work");
//   - which version is the line's default, first hit wins: the version the
//     viewer watched last (their own choice), the line's content language,
//     its bouquets' (in the bouquets' order), the player's or device's, the
//     language of the category the title was opened from, the work's primary
//     version.
//
// Only versions the line may see count, by the same rule as the lists
// (libraryView.visible): a version outside its bouquets, or an adult one for
// a line that hides those, is neither listed nor offered nor chosen.

type deviceLangKey struct{}

// withDevice notes the language the player asks in: ?vod_language=, else the
// first one of Accept-Language ("" = it names none).
func withDevice(r *http.Request) *http.Request {
	l := vodparse.ShortLanguage(r.URL.Query().Get("vod_language"))
	if l == "" {
		first, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
		first, _, _ = strings.Cut(first, ";")
		l = vodparse.ShortLanguage(first)
	}
	if l == "" {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), deviceLangKey{}, l))
}

func deviceLang(ctx context.Context) string {
	l, _ := ctx.Value(deviceLangKey{}).(string)
	return l
}

// perWork: the line's players list one entry per work.
func (h *Handler) perWork(u *store.User) bool {
	mode := u.VODListing
	if mode == "" && h.set != nil {
		mode = h.set.Get().VODListing
	}
	return mode == "work"
}

// versionPref is what decides a line's default version of a work.
type versionPref struct {
	chosen map[int64][]int64 // work → the versions the viewer watched, the last one first
	langs  []string          // two letters, in the order they count
	works  *store.WorkIndex  // the works with several versions and their primary ones
}

// versionPref reads a line's preferences for its lists, with the index of
// every work that has several versions.
func (h *Handler) versionPref(ctx context.Context, u *store.User) *versionPref {
	var works *store.WorkIndex
	if h.vod != nil {
		works, _ = h.vod.Works(ctx)
	}
	return h.versionPrefOf(ctx, u, "", works)
}

// versionPrefOf reads a line's preferences among the works of an index;
// catLang is the language of the category a title was opened from ("" = none).
func (h *Handler) versionPrefOf(ctx context.Context, u *store.User, catLang string, works *store.WorkIndex) *versionPref {
	p := &versionPref{chosen: map[int64][]int64{}, works: works}
	if p.works == nil {
		p.works = &store.WorkIndex{}
	}
	if len(p.works.Primary) == 0 {
		return p // no work has two versions: nothing to choose
	}
	if rows, err := h.st.LineWorkProgress(ctx, u.ID); err == nil {
		for _, r := range rows { // newest first
			if r.Work != 0 && !slices.Contains(p.chosen[r.Work], r.Item) {
				p.chosen[r.Work] = append(p.chosen[r.Work], r.Item)
			}
		}
	}
	add := func(l string) {
		if l = vodparse.ShortLanguage(l); l != "" && !slices.Contains(p.langs, l) {
			p.langs = append(p.langs, l)
		}
	}
	add(u.VODLanguage)
	if ls, err := h.st.LineVODLanguages(ctx, u.ID); err == nil {
		for _, l := range ls {
			add(l)
		}
	}
	add(deviceLang(ctx))
	add(catLang)
	return p
}

// version is one title of a work the line may see.
type version struct {
	it    *store.VODItem
	langs []string // two letters; none: not known
}

// versionLangs is what a version is in: the audio languages of its file when
// it holds several, else the title's language (its own, its category's), a
// single audio language the file names, or its library's.
func (v libraryView) versionLangs(id int64, language string, audio []string) []string {
	if len(audio) > 1 {
		return audio
	}
	if l := vodparse.ShortLanguage(language); l != "" {
		return []string{l}
	}
	if cat, ok := v.lc.assign[id]; ok {
		if l := vodparse.ShortLanguage(v.lc.cats[cat].ContentLanguage); l != "" {
			return []string{l}
		}
	}
	if len(audio) == 1 {
		return audio
	}
	if l := vodparse.ShortLanguage(v.lib.Language); l != "" {
		return []string{l}
	}
	return nil
}

// pick is the line's default among the versions of work it may see (at
// least one). Two versions of one language are copies of another quality:
// the primary one, else the sharper, else the older.
func (p *versionPref) pick(work int64, vs []version) *store.VODItem {
	for _, id := range p.chosen[work] {
		for _, v := range vs {
			if v.it.ID == id {
				return v.it
			}
		}
	}
	primary := p.works.Primary[work]
	better := func(a, b *store.VODItem) bool { // a before b
		if (a.ID == primary) != (b.ID == primary) {
			return a.ID == primary
		}
		if a.MaxResolution != b.MaxResolution {
			return a.MaxResolution > b.MaxResolution
		}
		return a.ID < b.ID
	}
	var best *store.VODItem
	for _, l := range p.langs {
		for _, v := range vs {
			if slices.Contains(v.langs, l) && (best == nil || better(v.it, best)) {
				best = v.it
			}
		}
		if best != nil {
			return best
		}
	}
	for _, v := range vs {
		if v.it.ID == primary {
			return v.it
		}
	}
	best = vs[0].it // the primary is not the line's to see: the oldest it has
	for _, v := range vs[1:] {
		if v.it.ID < best.ID {
			best = v.it
		}
	}
	return best
}

// onePerWork leaves one version of every work in the views of a line: its
// default one. The views keep every other title as it is.
func onePerWork(views []libraryView, p *versionPref) {
	if len(p.works.Primary) == 0 {
		return
	}
	visible := make([][]store.VODItem, len(views))
	by := map[int64][]version{}
	for i, v := range views {
		visible[i] = v.items()
		for j := range visible[i] {
			it := &visible[i][j]
			if t, ok := p.works.Title[it.ID]; ok { // the catalog of a library does not say (store.WorkIndex)
				by[t.Work] = append(by[t.Work], version{it, v.versionLangs(it.ID, t.Language, t.Audio)})
			}
		}
	}
	skip, others := map[int64]bool{}, map[int64][]int64{}
	for work, vs := range by {
		if len(vs) < 2 {
			continue
		}
		keep := p.pick(work, vs)
		for _, v := range vs {
			if v.it != keep {
				skip[v.it.ID] = true
				others[keep.ID] = append(others[keep.ID], v.it.ID)
			}
		}
		slices.Sort(others[keep.ID])
	}
	for i := range views {
		list := visible[i]
		if len(skip) > 0 {
			list = slices.DeleteFunc(list, func(it store.VODItem) bool { return skip[it.ID] })
		}
		views[i].shown, views[i].others = &list, others
	}
}

// lineVersions lists the versions of a title's work the line may see, the
// title itself included (it is visible: the caller checked), the line's
// default first, then the oldest; def is the default one.
func (h *Handler) lineVersions(ctx context.Context, u *store.User, it *store.VODItem, v libraryView, catLang string) (out []lineVersion, def int64) {
	self := lineVersion{it: it, v: v, langs: v.versionLangs(it.ID, it.Language, it.AudioLangs)}
	if it.WorkID == 0 {
		return []lineVersion{self}, it.ID
	}
	members, err := h.st.WorkMembers(ctx, it.WorkID)
	if err != nil || len(members) < 2 {
		return []lineVersion{self}, it.ID
	}
	var vs []version
	one := &store.WorkIndex{Primary: map[int64]int64{}} // this work alone: a title's info never reads the whole index
	for _, m := range members {
		if m.Primary {
			one.Primary[it.WorkID] = m.ID
		}
		x := self
		if m.ID != it.ID {
			o, ov, ok := h.lineTitle(ctx, u, m.ID, 0)
			if !ok || o.Kind != it.Kind {
				continue
			}
			x = lineVersion{it: o, v: ov, langs: ov.versionLangs(o.ID, o.Language, o.AudioLangs)}
		}
		out = append(out, x)
		vs = append(vs, version{x.it, x.langs})
	}
	def = h.versionPrefOf(ctx, u, catLang, one).pick(it.WorkID, vs).ID
	sort.SliceStable(out, func(i, j int) bool { return out[i].it.ID == def && out[j].it.ID != def })
	return out, def
}

// lineVersion is a version with the view it is seen through.
type lineVersion struct {
	it    *store.VODItem
	v     libraryView
	langs []string
}

// categoryLang is the content language of the category a player names
// (category_id), "" when it names none or the category has none.
func (h *Handler) categoryLang(ctx context.Context, id string) string {
	n, err := strconv.Atoi(id)
	if err != nil || n <= 0 {
		return ""
	}
	cats, err := h.st.CachedCategories(ctx)
	if err != nil {
		return ""
	}
	for _, c := range cats {
		if c.ID == n {
			return c.ContentLanguage
		}
	}
	return ""
}

func workKey(it *store.VODItem) string {
	if it.WorkID == 0 {
		return ""
	}
	return "work:" + strconv.FormatInt(it.WorkID, 10)
}

// versionEntry is one entry of "versions" in get_vod_info and
// get_series_info. The array is additive: players that do not know it ignore
// it. It always holds the asked title itself, alone when the film has no
// other version the line may see; the line's default version comes first.
//
// A film (get_vod_info):
//
//	"work_key": "work:12",                   // "" = the title is alone; the key of the film's watch position, see progress.go
//	"versions": [{
//	    "stream_id": 2000000123,             // plays as /movie/<user>/<pass>/<stream_id>.<container_extension>, answers get_vod_info
//	    "name": "Title (2020)",
//	    "languages": ["de"],                 // audio, two letters; several when one file holds several; [] = not known
//	    "subtitles": ["de", "en"],           // languages of the subtitles in the file
//	    "quality": {"resolution": 1080, "hdr": false},   // resolution 0 = not known
//	    "container_extension": "mkv",
//	    "default": true,                     // the line's default version (one entry has it)
//	    "current": false                     // the title that was asked for (one entry has it)
//	}]
//
// A series (get_series_info) has "series_id" in place of "stream_id" and
// "container_extension", and what the version holds:
//
//	"versions": [{
//	    "series_id": 55, "name": "…", "languages": ["en"], "subtitles": [], "quality": {…}, "default": false, "current": true,
//	    "episodes": {"1": [{"episode_num": 1, "id": "3000000456", "container_extension": "mkv"}], "2": […]}
//	}]
//
// Versions of a series do not hold the same seasons and episodes. "episodes"
// (season → its episodes in order) says what each one has: the same season
// and episode_num in two versions is the same episode, and its "id" plays it
// in that version (/series/<user>/<pass>/<id>.<container_extension>).
func versionEntry(x lineVersion, def, current int64) map[string]any {
	it := x.it
	langs := x.langs
	if langs == nil {
		langs = []string{}
	}
	e := map[string]any{
		"name": displayName(it), "languages": langs, "subtitles": it.SubLangs,
		"quality": map[string]any{"resolution": it.MaxResolution, "hdr": it.HDR},
		"default": it.ID == def, "current": it.ID == current,
	}
	if it.Kind == "series" {
		e["series_id"] = it.ID
	} else {
		e["stream_id"] = movieOffset + it.ID
		e["container_extension"] = containerExt(it.Container)
	}
	return e
}
