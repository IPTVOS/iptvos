package xtream

import (
	"cmp"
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
//   - which version the line gets (versionPref): under which id a work
//     stands in its lists, and which one is the default among "versions".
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
func (h *Handler) perWork(u *store.User) bool { return h.listing(u) == "work" }

// listing: "work" or "each", the line's own way or the panel's.
func (h *Handler) listing(u *store.User) string {
	mode := u.VODListing
	if mode == "" && h.set != nil {
		mode = h.set.Get().VODListing
	}
	if mode != "work" {
		return "each"
	}
	return mode
}

// versionPref is what decides which version of a work a line gets.
//
// The id its lists show must not move under a player's favourites, so it
// follows only what an operator sets: the line's content language, its
// bouquets', the work's main version, the oldest. A version imported later
// never takes the place of one that fits as well. (Not the category a list
// is of: a work would stand in two categories under two ids.)
//
// The default among "versions" (what a player that knows them opens first)
// also follows the viewer: the version watched last comes first (of a series:
// the one its mark is kept under, then those of its episodes), then the
// languages above, the player's or device's, and that of the category the
// title was opened from.
type versionPref struct {
	line   *store.User       // nil: nobody in particular (the panel's preview of bouquets)
	chosen map[int64][]int64 // work → the versions the viewer watched, the last one first
	langs  []string          // the line's, then its bouquets': two letters, in the order they count
	device string            // the player's or device's language
	cat    string            // the language of the category the title was opened from
	works  *store.WorkIndex  // the works with several versions and their primary ones
}

// versionPref reads what decides a line's lists, with the index of every
// work that has several versions.
func (h *Handler) versionPref(ctx context.Context, u *store.User) *versionPref {
	var works *store.WorkIndex
	if h.vod != nil {
		works, _ = h.vod.Works(ctx)
	}
	return h.versionPrefOf(ctx, u, "", works, false)
}

// versionPrefOf reads a line's preferences among the works of an index;
// catLang is the language of the category a title was opened from ("" =
// none), watched: also what the viewer watched (for the default among
// "versions").
func (h *Handler) versionPrefOf(ctx context.Context, u *store.User, catLang string, works *store.WorkIndex, watched bool) *versionPref {
	p := &versionPref{line: u, chosen: map[int64][]int64{}, works: works}
	if p.works == nil {
		p.works = &store.WorkIndex{}
	}
	if len(p.works.Primary) == 0 {
		return p // no work has two versions: nothing to choose
	}
	if watched {
		if rows, err := h.st.LineWorkProgress(ctx, u.ID); err == nil {
			// A series' own mark (series:<id>) says in which version it is
			// watched; it goes before its episodes, of which one the series
			// lacks in that language was watched in another.
			for _, marks := range []bool{true, false} {
				for _, r := range rows { // newest first
					if r.Work != 0 && (r.Kind == "series") == marks && !slices.Contains(p.chosen[r.Work], r.Item) {
						p.chosen[r.Work] = append(p.chosen[r.Work], r.Item)
					}
				}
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
	p.device, p.cat = deviceLang(ctx), vodparse.ShortLanguage(catLang)
	return p
}

// version is one title of a work the line may see.
type version struct {
	it    *store.VODItem
	langs []string // two letters; none: not known
	pin   bool     // needsPIN
}

// needsPIN: the line has to give its PIN before this title plays: an adult
// one on a line that locks those, or one its age lock holds (agelock.go).
// This is the one place that says so, for lists, versions and watch positions alike:
// a title behind the PIN and one in front of it are never put into one entry,
// offered as each other's default or continued from each other's position.
// The web player asks the same of every "versions" entry (adult.ts).
func needsPIN(u *store.User, v libraryView, it *store.VODItem) bool {
	return u != nil && (u.AdultMode == "pin" && v.adult(it) || v.ageLocked(it))
}

// apart: the versions of a work as the line's lists fold them, those behind
// its PIN apart from the others. A player that does not know versions shows
// a list entry as it is: it must not lead to a film behind the PIN, nor
// hide one that needs none behind an entry that does.
func apart(vs []version) [][]version {
	var open, locked []version
	for _, v := range vs {
		if v.pin {
			locked = append(locked, v)
		} else {
			open = append(open, v)
		}
	}
	if len(locked) == 0 || len(open) == 0 {
		return [][]version{vs}
	}
	return [][]version{open, locked}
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
	if cats := v.lc.assign[id]; len(cats) > 0 { // the main one, as the title's texts (store.PendingMetadata)
		if l := vodparse.ShortLanguage(v.lc.cats[cats[0]].ContentLanguage); l != "" {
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

// listed is the version of work a line's lists show, among those it may see
// (at least one). Of two versions of one language – copies of another
// quality or cut – the main one, else the older: never one that came later.
func (p *versionPref) listed(work int64, vs []version) *store.VODItem {
	primary := p.works.Primary[work]
	return p.byLanguage(vs, primary, p.langs, func(a, b *store.VODItem) bool {
		if (a.ID == primary) != (b.ID == primary) {
			return a.ID == primary
		}
		return a.ID < b.ID
	})
}

// preferred is the line's default among the versions of work it may see (at
// least one): what the viewer watched last, else by language, where of two
// versions of one language the main one wins, else the sharper, else the older.
func (p *versionPref) preferred(work int64, vs []version) *store.VODItem {
	for _, id := range p.chosen[work] {
		for _, v := range vs {
			if v.it.ID == id {
				return v.it
			}
		}
	}
	primary := p.works.Primary[work]
	return p.byLanguage(vs, primary, append(slices.Clip(p.langs), p.device, p.cat), func(a, b *store.VODItem) bool {
		if (a.ID == primary) != (b.ID == primary) {
			return a.ID == primary
		}
		if a.MaxResolution != b.MaxResolution {
			return a.MaxResolution > b.MaxResolution
		}
		return a.ID < b.ID
	})
}

// byLanguage: the best version (better(a, b): a before b) of the first
// language that has one, else the primary one, else the oldest.
func (p *versionPref) byLanguage(vs []version, primary int64, langs []string, better func(a, b *store.VODItem) bool) *store.VODItem {
	var best *store.VODItem
	for _, l := range langs {
		if l == "" {
			continue
		}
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

// visibleVersions: the titles each view shows, and for every work among
// them its versions (a work with one visible title has one).
func visibleVersions(views []libraryView, works *store.WorkIndex, u *store.User) (visible [][]store.VODItem, by map[int64][]version) {
	visible, by = make([][]store.VODItem, len(views)), map[int64][]version{}
	for i, v := range views {
		visible[i] = v.items()
		for j := range visible[i] {
			it := &visible[i][j]
			if t, ok := works.Title[it.ID]; ok { // the catalog of a library does not say (store.WorkIndex)
				by[t.Work] = append(by[t.Work], version{it, v.versionLangs(it.ID, t.Language, t.Audio), needsPIN(u, v, it)})
			}
		}
	}
	return visible, by
}

// onePerWork leaves one version of every work in the views of a line: its
// default one (two where some of its versions are behind the line's PIN and
// others are not, see apart). The views keep every other title as it is.
func onePerWork(views []libraryView, p *versionPref) {
	if len(p.works.Primary) == 0 {
		return
	}
	visible, by := visibleVersions(views, p.works, p.line)
	skip, others, titles := map[int64]bool{}, map[int64][]int64{}, map[int64][]string{}
	for work, all := range by {
		for _, vs := range apart(all) {
			if len(vs) < 2 {
				continue
			}
			keep := p.listed(work, vs)
			slices.SortFunc(vs, func(a, b version) int { return cmp.Compare(a.it.ID, b.it.ID) })
			for _, v := range vs {
				if v.it != keep {
					skip[v.it.ID] = true
					others[keep.ID] = append(others[keep.ID], v.it.ID)
					if v.it.Title != keep.Title && !slices.Contains(titles[keep.ID], v.it.Title) {
						titles[keep.ID] = append(titles[keep.ID], v.it.Title)
					}
				}
			}
		}
	}
	for i := range views {
		list := visible[i]
		if len(skip) > 0 {
			list = slices.DeleteFunc(list, func(it store.VODItem) bool { return skip[it.ID] })
		}
		views[i].shown, views[i].others, views[i].otherTitles = &list, others, titles
	}
}

// otherVersions is "other_versions" of an entry in get_vod_streams and
// get_series, for a line whose lists name every work once: the stream ids
// (series ids) of the work's versions the line may see that the list leaves
// out. A player that kept a favourite or a watch position under one of them
// finds the entry it belongs to. On a line with a PIN an entry never names a
// version behind the PIN unless it is behind it itself (apart): a player
// cannot tell from an id what it leads to. "other_titles" are what those versions are
// called where it is not the entry's own title, so that a search finds the
// film under its name in another language. Additive, and absent where there
// is none.
func (v libraryView) otherVersions(e map[string]any, id, offset int64) {
	ids := v.others[id]
	if len(ids) == 0 {
		return
	}
	out := make([]int64, len(ids))
	for i, o := range ids {
		out[i] = offset + o
	}
	e["other_versions"] = out
	if t := v.otherTitles[id]; len(t) > 0 {
		e["other_titles"] = t
	}
}

// lineVersions lists the versions of a title's work the line may see, the
// title itself included (it is visible: the caller checked), the line's
// default first, then the oldest; def is the default one. A version behind
// the line's PIN is never the default of a title that is not.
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
			if !ok || o.Kind != it.Kind || ov.leftOut(o) { // left out of this player's lists: not offered beside another version either
				continue
			}
			x = lineVersion{it: o, v: ov, langs: ov.versionLangs(o.ID, o.Language, o.AudioLangs)}
		}
		out = append(out, x)
		vs = append(vs, version{x.it, x.langs, needsPIN(u, x.v, x.it)})
	}
	if !needsPIN(u, v, it) {
		vs = slices.DeleteFunc(vs, func(x version) bool { return x.pin })
	}
	def = h.versionPrefOf(ctx, u, catLang, one, true).preferred(it.WorkID, vs).ID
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
// Every version the line may see is there, also two of one language (1080p
// and 4K, another cut): a line's lists show one of those, "versions" all.
//
// A film (get_vod_info):
//
//	"work_key": "work:12",                   // "" = the title is alone; the key of the film's watch position, see progress.go
//	"versions": [{
//	    "stream_id": 100000123,              // plays as /movie/<user>/<pass>/<stream_id>.<container_extension>, answers get_vod_info
//	    "name": "Title (2020)",              // the version's own title: two versions of one language (another cut) differ in it or in "quality"
//	    "languages": ["de"],                 // audio, two letters; several when one file holds several; [] = not known
//	    "subtitles": ["de", "en"],           // languages of the subtitles in the file
//	    "quality": {"resolution": 1080, "hdr": false},   // resolution 0 = not known
//	    "container_extension": "mkv",
//	    "age": "16", "age_lock": "1",        // its age rating ("" = none); age_lock "1": the line's age lock holds this version
//	    "default": true,                     // the line's default version (one entry has it): what the viewer watched last, else by language
//	    "is_adult": "0",                     // "1": an adult title, as in the lists; a line with adult_mode "pin" gives its PIN first
//	    "current": false                     // the title that was asked for (one entry has it)
//	}]
//
// A series (get_series_info) has "series_id" in place of "stream_id" and
// "container_extension", and what the version holds:
//
//	"versions": [{
//	    "series_id": 55, "name": "…", "languages": ["en"], "subtitles": [], "quality": {…}, "default": false, "current": true,
//	    "episodes": {"1": [{"episode_num": 1, "id": "200000456", "container_extension": "mkv"}], "2": […]}
//	}]
//
// Versions of a series do not hold the same seasons and episodes. "episodes"
// (season → its episodes in order) says what each one has: the same season
// and episode_num in two versions is the same episode, and its "id" plays it
// in that version (/series/<user>/<pass>/<id>.<container_extension>).
// versionSubtitles are the languages a version has subtitles in ("subtitles"
// of a versions entry): those of the tracks in its file. Subtitles that come
// from somewhere else belong here as well.
func versionSubtitles(it *store.VODItem) []string {
	if it.SubLangs == nil {
		return []string{}
	}
	return it.SubLangs
}

func versionEntry(x lineVersion, def, current int64) map[string]any {
	it := x.it
	langs := x.langs
	if langs == nil {
		langs = []string{}
	}
	e := map[string]any{
		"name": displayName(it), "languages": langs, "subtitles": versionSubtitles(it),
		"quality": map[string]any{"resolution": it.MaxResolution, "hdr": it.HDR},
		"default": it.ID == def, "current": it.ID == current, "is_adult": adultFlag(x.v.adult(it)),
		"age": ageStr(it), "age_lock": x.v.ageLockFlag(it), // the line's age lock holds this version (agelock.go)
	}
	if it.Kind == "series" {
		e["series_id"] = it.ID
	} else {
		e["stream_id"] = movieOffset + it.ID
		e["container_extension"] = containerExt(it.Container)
	}
	return e
}
