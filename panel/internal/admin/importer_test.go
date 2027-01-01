package admin

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func ptr[T any](v T) *T { return &v }

func TestMatchExisting(t *testing.T) {
	existing := []store.Stream{
		{ID: 1, Name: "Demo One", SourceURL: "http://old/1", StreamType: "live", CategoryName: "DE"},
		{ID: 2, Name: "DE: Demo Two HD", SourceURL: "http://p/demo2", StreamType: "live"},
		{ID: 3, Name: "UK: Demo News", SourceURL: "http://old/3", StreamType: "live"},
		{ID: 4, Name: "Film (2020)", SourceURL: "http://old/4", StreamType: "vod"},
		{ID: 5, Name: "24/7 Loop", SourceURL: "playout:7", StreamType: "live"},
	}
	entries := []store.ImportEntry{
		{Name: "DE: Demo One FHD", Type: "live", URL: "http://new/1"},   // name, bare existing
		{Name: "DE: Demo Two", Type: "live", URL: "http://p/demo2"},     // URL
		{Name: "DE: Demo News", Type: "live", URL: "http://new/3"},      // other country: no match
		{Name: "Film (2019)", Type: "vod", URL: "http://new/4"},         // other year: no match
		{Name: "Film (2020)", Type: "vod", URL: "http://new/4b"},        // name
		{Name: "Demo One HD", Type: "live", URL: "http://new/1b"},       // same channel again: taken
		{Name: "DE: Demo Two HD", Type: "live", URL: "http://p/demo22"}, // channel taken by the URL match
		{Name: "24/7 Loop", Type: "live", URL: "http://new/5"},          // 24/7 channels are not matched
		{Name: "Demo One", Type: "vod", URL: "http://new/1c"},           // other type
	}
	got := matchExisting(entries, existing, 0)
	want := []struct {
		id     int64
		by     string
		taken  bool
		action string
	}{
		{1, "name", false, actUpdate},
		{2, "url", false, actSkip},
		{0, "", false, actAdd},
		{0, "", false, actAdd},
		{4, "name", false, actUpdate},
		{1, "name", true, actSkip},
		{2, "name", true, actSkip},
		{0, "", false, actAdd},
		{0, "", false, actAdd},
	}
	for i, w := range want {
		m := got[i]
		switch {
		case w.id == 0 && m != nil:
			t.Errorf("entry %d (%s): unexpected match %+v", i, entries[i].Name, *m)
		case w.id != 0 && (m == nil || m.ID != w.id || m.By != w.by || m.Taken != w.taken):
			t.Errorf("entry %d (%s): got %+v, want id %d by %s taken %v", i, entries[i].Name, m, w.id, w.by, w.taken)
		}
		if a := defaultAction(m, true); a != w.action {
			t.Errorf("entry %d: action %s, want %s", i, a, w.action)
		}
	}
	// the same source again is refreshed, never a second copy (a re-import of a provider's
	// playlist used to add every film and channel once more)
	if a := defaultAction(&dupMatch{By: "url"}, false); a != actUpdate {
		t.Errorf("url match without skip_existing: %s", a)
	}
}

// TestMatchStreamAndTvg: the same provider stream or EPG id beats the name,
// and a name match with another EPG id is no match.
func TestMatchStreamAndTvg(t *testing.T) {
	prov := int64(7)
	other := int64(8)
	existing := []store.Stream{
		{ID: 1, Name: "Sport 1", SourceURL: "http://old.example/u/p/101", StreamType: "live", ProviderID: &prov, EPGChannelID: "sport1.de"},
		{ID: 2, Name: "Sport 1", SourceURL: "http://old.example/u/p/202", StreamType: "live", ProviderID: &prov, EPGChannelID: "sport1.uk"},
		{ID: 3, Name: "News", SourceURL: "http://x.example/news.m3u8", StreamType: "live", EPGChannelID: "News.de"},
		{ID: 4, Name: "Film", SourceURL: "http://old.example/movie/u/p/55.mkv", StreamType: "vod", ProviderID: &other},
		{ID: 5, Name: "Kino", SourceURL: "http://old.example/movie/u/p/66.mkv", StreamType: "vod", ProviderID: &prov},
	}
	entries := []store.ImportEntry{
		{Name: "UK: Sport 1", Type: "live", URL: "http://new.example/live/u2/p2/202.ts", TvgID: "sport1.uk"}, // stream (new host and credentials)
		{Name: "Sport 1 HD", Type: "live", URL: "http://cdn.example/s1.m3u8", TvgID: "sport1.de"},            // tvg (not the first name candidate)
		{Name: "Info", Type: "live", URL: "http://y.example/info", TvgID: "news.de"},                         // tvg, case-insensitive, other name
		{Name: "Sport 1", Type: "live", URL: "http://z.example/s1", TvgID: "sport1.fr"},                      // name, but every candidate has another EPG id
		{Name: "Film", Type: "vod", URL: "http://new.example/movie/u/p/55.mkv"},                              // other provider's stream: by name
		{Name: "Kino 2", Type: "vod", URL: "http://new.example/movie/u/p/66.mp4"},                            // same provider's film
	}
	got := matchExisting(entries, existing, prov)
	want := []struct {
		id int64
		by string
	}{{2, "stream"}, {1, "tvg"}, {3, "tvg"}, {0, ""}, {4, "name"}, {5, "stream"}}
	for i, w := range want {
		m := got[i]
		switch {
		case w.id == 0 && m != nil:
			t.Errorf("entry %d (%s): unexpected match %+v", i, entries[i].Name, *m)
		case w.id != 0 && (m == nil || m.ID != w.id || m.By != w.by):
			t.Errorf("entry %d (%s): got %+v, want id %d by %s", i, entries[i].Name, m, w.id, w.by)
		}
	}
	// without the provider the stream number means nothing
	if m := matchExisting(entries[:1], existing, 0)[0]; m == nil || m.By != "tvg" || m.ID != 2 {
		t.Errorf("no provider: %+v", m)
	}
	for raw, want := range map[string]string{
		"http://h/live/u/p/123.ts": "live:123", "http://h/u/p/123": "live:123", "http://h/movie/u/p/9.mkv": "movie:9",
		"http://h/series/u/p/9.mp4": "series:9", "http://h/a/b/c": "", "http://h/u/p/1?x=1": "", "http://h/s.m3u8": "",
	} {
		if got := streamKey(raw); got != want {
			t.Errorf("streamKey(%s) = %q, want %q", raw, got, want)
		}
	}
}

// TestMatchVariantsAndPaths: a "+1" channel sharing its main channel's EPG
// id and another path ending in the same stream number are new channels
// while the existing channel's source is still in the playlist.
func TestMatchVariantsAndPaths(t *testing.T) {
	prov := int64(7)
	existing := []store.Stream{
		{ID: 1, Name: "Alpha Sport", SourceURL: "http://a.example/alpha.m3u8", StreamType: "live", EPGChannelID: "alpha.sport"},
		{ID: 2, Name: "Beta", SourceURL: "http://cdn.example/sd/beta/101.m3u8", StreamType: "live", ProviderID: &prov},
	}
	main := store.ImportEntry{Name: "Alpha Sport", Type: "live", URL: "http://a.example/alpha.m3u8", TvgID: "alpha.sport"}
	plus := store.ImportEntry{Name: "Alpha Sport +1", Type: "live", URL: "http://a.example/alpha1.m3u8", TvgID: "alpha.sport", EPGShift: 60}
	beta := store.ImportEntry{Name: "Beta", Type: "live", URL: "http://cdn.example/sd/beta/101.m3u8"}
	gamma := store.ImportEntry{Name: "Gamma", Type: "live", URL: "http://cdn.example/hd/gamma/101.m3u8"}

	got := matchExisting([]store.ImportEntry{main, plus, beta, gamma}, existing, prov)
	if got[0] == nil || got[0].ID != 1 || got[0].By != "url" || got[2] == nil || got[2].ID != 2 {
		t.Errorf("sources still in the playlist: %+v %+v", got[0], got[2])
	}
	if got[1] != nil || got[3] != nil {
		t.Errorf("+1 / other path matched: %+v %+v", got[1], got[3])
	}

	// the main channel moved: its new URL takes it, the +1 (other offset) stays new
	moved := main
	moved.URL = "http://a.example/alpha-new.m3u8"
	got = matchExisting([]store.ImportEntry{plus, moved}, existing, prov)
	if got[0] != nil || got[1] == nil || got[1].ID != 1 || got[1].By != "tvg" {
		t.Errorf("moved main: +1 %+v, main %+v", got[0], got[1])
	}
	// a +1 without tvg-shift: the renamed main channel still comes first
	plain := plus
	plain.EPGShift = 0
	got = matchExisting([]store.ImportEntry{plain, moved}, existing, prov)
	if got[1] == nil || got[1].ID != 1 || (got[0] != nil && !got[0].Taken) {
		t.Errorf("+1 without shift: +1 %+v, main %+v", got[0], got[1])
	}

	// a stream number twice in the playlist is no evidence
	gamma2 := gamma
	gamma2.URL = "http://cdn.example/hd/delta/101.m3u8"
	got = matchExisting([]store.ImportEntry{gamma, gamma2}, existing, prov)
	if got[0] != nil || got[1] != nil {
		t.Errorf("stream number twice: %+v %+v", got[0], got[1])
	}
}

func TestGroupDelivery(t *testing.T) {
	def := store.ImportDelivery{ServerIDs: []int{1, 2}, ArchiveDays: 3, ArchiveServerID: 2}
	d, msg := groupDelivery(def, groupMapping{})
	if msg != "" || len(d.ServerIDs) != 2 || d.ArchiveServerID != 2 || d.ArchiveDays != 3 {
		t.Fatalf("inherit: %+v %q", d, msg)
	}
	// other servers: the inherited archive server is dropped
	d, msg = groupDelivery(def, groupMapping{ServerIDs: &[]int{3, 3}})
	if msg != "" || len(d.ServerIDs) != 1 || d.ArchiveServerID != 0 {
		t.Fatalf("override: %+v %q", d, msg)
	}
	if len(def.ServerIDs) != 2 {
		t.Fatal("defaults changed")
	}
	for name, m := range map[string]groupMapping{
		"archive server not among servers": {ArchiveServerID: ptr(5)},
		"archive server without servers":   {ServerIDs: &[]int{}, ArchiveServerID: ptr(1)},
		"archive days":                     {ArchiveDays: ptr(31)},
		"negative days":                    {ArchiveDays: ptr(-2)},
		"bad server id":                    {ServerIDs: &[]int{0}},
	} {
		if _, msg := groupDelivery(def, m); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
	if d, msg := groupDelivery(def, groupMapping{ArchiveDays: ptr(archiveFromPlaylist)}); msg != "" || d.ArchiveDays != archiveFromPlaylist {
		t.Errorf("as in the playlist: %+v %q", d, msg)
	}
}

// TestPlanCatchupAndChannelNumbers: "as in the playlist" gives each channel
// its own catch-up days (at most 30), and channel numbers order a category.
func TestPlanCatchupAndChannelNumbers(t *testing.T) {
	entries := []store.ImportEntry{
		{Name: "C", Group: "G", Type: "live", URL: "http://x/c", CatchupDays: 7, ChNo: 3},
		{Name: "A", Group: "G", Type: "live", URL: "http://x/a", CatchupDays: 90, ChNo: 1},
		{Name: "N", Group: "H", Type: "live", URL: "http://x/n"},
		{Name: "Z", Group: "G", Type: "live", URL: "http://x/z"},
		{Name: "B", Group: "G", Type: "live", URL: "http://x/b", ChNo: 2},
	}
	tg := importTarget{ref: store.CategoryRef{Name: "G", Type: "live"}, delivery: store.ImportDelivery{ArchiveDays: archiveFromPlaylist}}
	th := importTarget{ref: store.CategoryRef{Name: "H", Type: "live"}, delivery: store.ImportDelivery{ArchiveDays: 2}}
	p := planImport(entries, make([]*dupMatch, len(entries)), map[gkey]importTarget{{"G", "live"}: tg, {"H", "live"}: th}, nil, nil, true)
	days := map[string]int{}
	for _, e := range p.create {
		days[e.Name] = e.Delivery.ArchiveDays
	}
	if days["C"] != 7 || days["A"] != 30 || days["Z"] != 0 || days["N"] != 2 {
		t.Errorf("archive days %v", days)
	}
	byChannelNumber(p.create)
	var order []string
	for _, e := range p.create {
		order = append(order, e.Name)
	}
	if got := strings.Join(order, ""); got != "ABCZN" {
		t.Errorf("order %s, want ABCZN", got)
	}
}

func TestResolveEdit(t *testing.T) {
	cats := map[int]store.Category{1: {ID: 1, Name: "Movies", Type: "vod"}, 2: {ID: 2, Name: "News", Type: "live"}}
	ok := []entryEdit{
		{Action: actUpdate, Name: ptr(" Demo Two "), Logo: ptr("https://x/l.png"), TvgID: ptr("demo2.de")},
		{Logo: ptr("/logos/de/demo2.png")},
		{Logo: ptr("")},
		{CategoryID: 2},
		{CategoryName: "New one"},
	}
	for i, e := range ok {
		if _, msg := resolveEdit(e, "live", cats); msg != "" {
			t.Errorf("ok %d: %s", i, msg)
		}
	}
	if ed, _ := resolveEdit(ok[0], "live", cats); *ed.name != "Demo Two" {
		t.Errorf("name not trimmed: %q", *ed.name)
	}
	bad := []entryEdit{
		{Action: "delete"},
		{Name: ptr("  ")},
		{Logo: ptr("javascript:alert(1)")},
		{Logo: ptr("//evil/x.png")},
		{TvgID: ptr("a\nb")},
		{CategoryID: 1}, // vod category for a live entry
		{CategoryID: 9},
	}
	for i, e := range bad {
		if _, msg := resolveEdit(e, "live", cats); msg == "" {
			t.Errorf("bad %d accepted", i)
		}
	}
}

func TestFindEdited(t *testing.T) {
	entries := []store.ImportEntry{{URL: "a"}, {URL: "b"}, {URL: "b"}, {URL: "c"}}
	group := []int{1, 2, 3}
	used := map[int]bool{}
	if p := findEdited(group, entries, entryEdit{I: 1, URL: "b"}, used); p != 2 {
		t.Errorf("by index: %d", p)
	}
	used[1] = true
	if p := findEdited(group, entries, entryEdit{I: 2, URL: "b"}, used); p != 2 {
		t.Errorf("moved: %d", p)
	}
	if p := findEdited(group, entries, entryEdit{I: 0, URL: "x"}, used); p != -1 {
		t.Errorf("gone: %d", p)
	}
}

func TestPlanImport(t *testing.T) {
	entries := []store.ImportEntry{
		{Name: "A", Group: "G", Type: "live", URL: "http://a", Logo: "http://l/a"},
		{Name: "B", Group: "G", Type: "live", URL: "http://b"},
		{Name: "C", Group: "G", Type: "live", URL: "http://c", TvgID: "c.de"},
		{Name: "D", Group: "G", Type: "live", URL: "http://d"},
		{Name: "D again", Group: "H", Type: "live", URL: "http://d"},
		{Name: "E", Group: "Other", Type: "live", URL: "http://e"},
		{Name: "F", Group: "G", Type: "live", URL: "http://f"},
	}
	matches := []*dupMatch{nil, {ID: 10, By: "url"}, {ID: 11, By: "name"}, nil, nil, nil, {ID: 11, By: "name", Taken: true}}
	g := importTarget{ref: store.CategoryRef{Name: "Target", Type: "live"}, delivery: store.ImportDelivery{ServerIDs: []int{4}, ArchiveDays: 2}}
	h := importTarget{ref: store.CategoryRef{Name: "H", Type: "live"}}
	targets := map[gkey]importTarget{{"G", "live"}: g, {"H", "live"}: h}
	edits := map[int]resolvedEdit{
		0: {name: ptr("A renamed"), tvg: ptr("typed.de"), category: &store.CategoryRef{Name: "News", Type: "live"}},
		2: {logo: ptr("http://l/c")},
		6: {action: actUpdate}, // second update of channel 11: skipped
	}
	p := planImport(entries, matches, targets, edits, map[string]bool{}, true)
	if len(p.create) != 2 || p.create[0].Name != "A renamed" || p.create[0].Group != "News" || !p.create[0].TvgIDTyped || p.create[1].TvgIDTyped || p.create[1].Name != "D" || p.create[1].Group != "Target" {
		t.Fatalf("create: %+v", p.create)
	}
	if d := p.create[1].Delivery; d == nil || d.ServerIDs[0] != 4 || d.ArchiveDays != 2 {
		t.Errorf("delivery: %+v", d)
	}
	if len(p.updates) != 1 || p.updates[0].Delivery == nil {
		t.Fatalf("updates: %+v", p.updates)
	}
	// the group's delivery goes to the existing channel too (#523)
	u := p.updates[0]
	u.Delivery = nil
	if u != (store.ImportUpdate{ID: 11, URL: "http://c", Logo: "http://l/c", TvgID: "c.de"}) {
		t.Errorf("updates: %+v", p.updates)
	}
	if p.skipped != 3 { // B (URL), D again (repeated URL), F (channel already updated)
		t.Errorf("skipped %d", p.skipped)
	}
	if refs := p.refs[gkey{"G", "live"}]; len(refs) != 2 {
		t.Errorf("refs: %+v", refs)
	}

	// nothing else is set on the existing channel unless the import says so; an
	// EPG id typed in the review replaces its own, the playlist's empty one never
	g.set = updateSets{servers: true, archive: true, epg: true}
	targets[gkey{"G", "live"}] = g
	u = planImport(entries, matches, targets, edits, map[string]bool{}, true).updates[0]
	if !u.SetServers || !u.SetArchive || !u.SetTvgID {
		t.Errorf("an update that sets all: %+v", u)
	}
	g.set = updateSets{epg: true}
	targets[gkey{"G", "live"}] = g
	u = planImport(entries, matches, targets, map[int]resolvedEdit{2: {action: actSkip}, 6: {action: actUpdate}}, map[string]bool{}, true).updates[0]
	if u.SetServers || u.SetArchive || u.SetTvgID {
		t.Errorf("an entry without an EPG id: %+v", u)
	}
	g.set = updateSets{}
	targets[gkey{"G", "live"}] = g
	u = planImport(entries, matches, targets, map[int]resolvedEdit{2: {tvg: ptr("typed.de")}}, map[string]bool{}, true).updates[0]
	if !u.SetTvgID || u.TvgID != "typed.de" {
		t.Errorf("a typed EPG id: %+v", u)
	}
	// as backups: every match of the channel, not the source it plays already
	g.duplicates = actBackup
	targets[gkey{"G", "live"}] = g
	p = planImport(entries, matches, targets, nil, map[string]bool{}, true)
	if len(p.backups) != 2 || p.backups[0] != (store.ImportBackup{ID: 11, URL: "http://c"}) || p.backups[1].URL != "http://f" || len(p.updates) != 0 || len(p.create) != 2 || p.skipped != 2 {
		t.Errorf("as backups: %+v updates %d create %d skipped %d", p.backups, len(p.updates), len(p.create), p.skipped)
	}

	// bulk action for the group's duplicates, an explicit skip and an exclude
	g.duplicates = actAdd
	targets[gkey{"G", "live"}] = g
	p = planImport(entries, matches, targets, map[int]resolvedEdit{3: {action: actSkip}}, map[string]bool{"http://a": true}, true)
	if len(p.create) != 4 || len(p.updates) != 0 || p.skipped != 0 { // B, C, D again, F
		t.Errorf("bulk add: create %d updates %d skipped %d", len(p.create), len(p.updates), p.skipped)
	}
	// update without a match (channel deleted meanwhile) adds
	p = planImport(entries[:1], []*dupMatch{nil}, targets, map[int]resolvedEdit{0: {action: actUpdate}}, nil, true)
	if len(p.create) != 1 {
		t.Errorf("update without match: %+v", p)
	}
}

// A film listed several times in one playlist (qualities, groups) is created once.
func TestPlanImportVODTitles(t *testing.T) {
	entries := []store.ImportEntry{
		{Name: "Dead in Tombstone (2013)", Group: "Movies", Type: "vod", URL: "http://v/1.mkv"},
		{Name: "Dead in Tombstone (2013)", Group: "Movies", Type: "vod", URL: "http://v/2.mkv"},
		{Name: "Dead In Tombstone (2013)", Group: "Movies", Type: "vod", URL: "http://v/3.mp4"},
		{Name: "Tombstone (1993)", Group: "Movies", Type: "vod", URL: "http://v/4.mkv"},
	}
	targets := map[gkey]importTarget{{"Movies", "vod"}: {ref: store.CategoryRef{Name: "Movies", Type: "vod"}}}
	p := planImport(entries, []*dupMatch{nil, nil, nil, nil}, targets, nil, nil, true)
	if len(p.create) != 2 || p.create[0].URL != "http://v/1.mkv" || p.create[1].Name != "Tombstone (1993)" || p.skipped != 2 {
		t.Fatalf("create %+v skipped %d", p.create, p.skipped)
	}
	// explicitly added: a second copy on purpose
	p = planImport(entries, []*dupMatch{nil, nil, nil, nil}, targets, map[int]resolvedEdit{1: {action: actAdd, explicitAddition: true}}, nil, true)
	if len(p.create) != 3 {
		t.Fatalf("explicit: %d", len(p.create))
	}
}

// TestLongFilmNames: two films whose long names differ only at the end are two films.
func TestLongFilmNames(t *testing.T) {
	const start = "The Extraordinarily Long Adventures of the Harbour Lighthouse Keepers "
	entries := []store.ImportEntry{
		{Name: start + "Part One (2019)", Group: "Movies", Type: "vod", URL: "http://v/1.mkv"},
		{Name: start + "Part Two (2021)", Group: "Movies", Type: "vod", URL: "http://v/2.mkv"},
		{Name: start + "PART ONE [2019]", Group: "Movies", Type: "vod", URL: "http://v/3.mkv"},
	}
	targets := map[gkey]importTarget{{"Movies", "vod"}: {ref: store.CategoryRef{Name: "Movies", Type: "vod"}}}
	if p := planImport(entries, make([]*dupMatch, 3), targets, nil, nil, true); len(p.create) != 2 || p.create[1].URL != "http://v/2.mkv" || p.skipped != 1 {
		t.Errorf("create %+v skipped %d", p.create, p.skipped)
	}
	got := matchExisting(entries, []store.Stream{{ID: 1, Name: start + "Part One (2019)", SourceURL: "http://old/1", StreamType: "vod"}}, 0)
	if got[0] == nil || got[0].ID != 1 || got[1] != nil {
		t.Errorf("matches %+v %+v", got[0], got[1])
	}
}

// TestPlanSeries: a group imported as series gives its episodes to series
// (one per show, in the group's series category); entries without a marker,
// films and skipped entries stay out of them.
func TestPlanSeries(t *testing.T) {
	entries := []store.ImportEntry{
		{Name: "EN - Show A (2019) S01 E01", Group: "S", Type: "vod", URL: "http://x/series/u/p/1.mkv", Logo: "http://img/a.jpg"},
		{Name: "EN - Show A (2019) S01 E02", Group: "S", Type: "vod", URL: "http://x/series/u/p/2.mkv"},
		{Name: "Show B 2x03", Group: "S", Type: "vod", URL: "http://x/series/u/p/3.mp4"},
		{Name: "Show B Special", Group: "S", Type: "vod", URL: "http://x/series/u/p/4.mp4"},             // no marker: stays VOD
		{Name: "Film S01 E01", Group: "S", Type: "vod", Kind: "movie", URL: "http://x/movie/u/p/5.mp4"}, // tvg-type="movie"
		{Name: "Show B 2x04", Group: "S", Type: "vod", URL: "http://x/series/u/p/6.mp4"},                // skipped in the review
		{Name: "Show C S01E01", Group: "T", Type: "vod", URL: "http://x/series/u/p/7.mp4"},              // group not as series
	}
	targets := map[gkey]importTarget{
		{"S", "vod"}: {ref: store.CategoryRef{Name: "Drama", Type: "vod"}, asSeries: true},
		{"T", "vod"}: {ref: store.CategoryRef{Name: "T", Type: "vod"}},
	}
	edits := map[int]resolvedEdit{5: {action: actSkip}}
	p := planImport(entries, make([]*dupMatch, len(entries)), targets, edits, nil, true)
	if len(p.series) != 2 {
		t.Fatalf("%d series: %+v", len(p.series), p.series)
	}
	a, b := p.series[0], p.series[1]
	if a.title.Title != "Show A" || a.title.Year != 2019 || len(a.title.Episodes) != 2 || a.title.Poster != "http://img/a.jpg" ||
		a.category != (store.CategoryRef{Name: "Drama", Type: "series"}) {
		t.Errorf("show A: %+v", a)
	}
	if b.title.Title != "Show B" || len(b.title.Episodes) != 1 || b.title.Episodes[0].Season != 2 || b.title.Episodes[0].Episode != 3 {
		t.Errorf("show B: %+v", b)
	}
	var created []string
	for _, e := range p.create {
		created = append(created, e.Name)
	}
	if got := strings.Join(created, "|"); got != "Show B Special|Film S01 E01|Show C S01E01" {
		t.Errorf("created %s", got)
	}
}

// TestSeriesEpisode: an episode needs a marker; a loose "1x02" also needs a
// sign of a series, and tvg-type="movie" keeps a film a film.
func TestSeriesEpisode(t *testing.T) {
	for _, c := range []struct {
		e    store.ImportEntry
		want bool
	}{
		{store.ImportEntry{Name: "Show S01 E02", Type: "vod", URL: "http://x/movie/u/p/1.mp4", Group: "Filme"}, true},
		{store.ImportEntry{Name: "Bir Dizi 1. Sezon 3. Bölüm", Type: "vod", URL: "http://x/u/p/1.mp4", Group: "Yerli"}, true},
		{store.ImportEntry{Name: "Show 1x02", Type: "vod", URL: "http://x/movie/u/p/1.mp4", Group: "Filme"}, false},
		{store.ImportEntry{Name: "Show 1x02", Type: "vod", URL: "http://x/movie/u/p/1.mp4", Group: "TR | Diziler"}, true},
		{store.ImportEntry{Name: "Show 1x02", Type: "vod", Kind: "series", URL: "http://x/u/p/1.mp4", Group: "VOD"}, true},
		{store.ImportEntry{Name: "Show 1x02", Type: "vod", URL: "http://x/series/u/p/1.mp4", Group: "VOD"}, true},
		{store.ImportEntry{Name: "Show S01 E02", Type: "vod", Kind: "movie", URL: "http://x/movie/u/p/1.mp4"}, false},
		{store.ImportEntry{Name: "Show S01 E02", Type: "live", URL: "http://x/u/p/1"}, false},
		{store.ImportEntry{Name: "A Film (2020)", Type: "vod", Kind: "series", URL: "http://x/series/u/p/1.mp4"}, false},
	} {
		if _, got := seriesEpisode(c.e, c.e.Name); got != c.want {
			t.Errorf("%+v: %v, want %v", c.e, got, c.want)
		}
	}
	for name, want := range map[string]bool{"TR | Diziler": true, "DE | Serien": true, "Séries": true, "Yabancı Dizi": true, "Dizi Arşivi": true,
		"EN | TV Shows": true, "DE | Filme": false, "Serie A Highlights": true, "Disney": false} {
		if seriesGroup(name) != want {
			t.Errorf("seriesGroup(%q) = %v", name, !want)
		}
	}
}

// TestSeriesByDefault: the review ticks "as series" for a VOD group that is
// mostly episodes, or a series group with some.
func TestSeriesByDefault(t *testing.T) {
	for _, c := range []struct {
		g    previewGroup
		want bool
	}{
		{previewGroup{Name: "VOD", Type: "vod", Count: 10, Episodes: 6}, true},
		{previewGroup{Name: "VOD", Type: "vod", Count: 10, Episodes: 5}, false},
		{previewGroup{Name: "TR | Diziler", Type: "vod", Count: 10, Episodes: 2}, true},
		{previewGroup{Name: "TR | Diziler", Type: "vod", Count: 10}, false},
		{previewGroup{Name: "News", Type: "live", Count: 10, Episodes: 10}, false},
	} {
		if got := seriesByDefault(&c.g); got != c.want {
			t.Errorf("%+v: %v, want %v", c.g, got, c.want)
		}
	}
}

// TestPlanSeriesMovesFlatStreams: an episode imported before as a film (same
// URL or provider stream) is replaced by the episode; a name match is not.
func TestPlanSeriesMovesFlatStreams(t *testing.T) {
	entries := []store.ImportEntry{
		{Name: "Show S01 E01", Group: "S", Type: "vod", URL: "http://x/movie/u/p/1.mp4"},
		{Name: "Show S01 E02", Group: "S", Type: "vod", URL: "http://x/movie/u/p/2.mp4"},
		{Name: "Show S01 E03", Group: "S", Type: "vod", URL: "http://x/movie/u/p/3.mp4"},
	}
	matches := []*dupMatch{{ID: 11, By: "url"}, {ID: 12, By: "stream"}, {ID: 13, By: "name"}}
	targets := map[gkey]importTarget{{"S", "vod"}: {ref: store.CategoryRef{Name: "S", Type: "vod"}, asSeries: true}}
	p := planImport(entries, matches, targets, nil, nil, true)
	if len(p.series) != 1 || len(p.series[0].title.Episodes) != 3 || len(p.create)+len(p.updates) != 0 {
		t.Fatalf("plan %+v", p)
	}
	want := map[string][]int64{"http://x/movie/u/p/1.mp4": {11}, "http://x/movie/u/p/2.mp4": {12}}
	if fmt.Sprint(p.moved) != fmt.Sprint(want) {
		t.Errorf("moved %v, want %v", p.moved, want)
	}
}

// TestPlanStreamSeries: VOD streams that are episodes go to series named like
// their category, with its bouquets; films, live channels, adult and
// disabled episodes, streams with own headers and other ids stay.
func TestPlanStreamSeries(t *testing.T) {
	streams := []store.Stream{
		{ID: 1, Name: "Show S01 E01", StreamType: "vod", Enabled: true, SourceURL: "http://x/movie/u/p/1.mp4", CategoryName: "Diziler", CategoryIDs: []int{5}, LogoURL: "http://img/1.jpg"},
		{ID: 2, Name: "Show S01 E02", StreamType: "vod", Enabled: true, SourceURL: "http://x/movie/u/p/2.mp4", CategoryName: "Diziler", CategoryIDs: []int{5, 6}},
		{ID: 3, Name: "Other 2x01", StreamType: "vod", Enabled: true, SourceURL: "http://x/movie/u/p/3.mp4", CategoryName: "Diziler", IsAdult: true},
		{ID: 4, Name: "A Film (2020)", StreamType: "vod", Enabled: true, SourceURL: "http://x/movie/u/p/4.mp4", CategoryName: "Filmler"},
		{ID: 5, Name: "Show S01 E03", StreamType: "live", SourceURL: "http://x/u/p/5"},
		{ID: 6, Name: "Show S01 E04", StreamType: "vod", Enabled: true, SourceURL: "http://x/movie/u/p/6.mp4", SourceUserAgent: "UA"},
		{ID: 8, Name: "Show S01 E06", StreamType: "vod", SourceURL: "http://x/movie/u/p/8.mp4", CategoryName: "Diziler"}, // disabled
		{ID: 7, Name: "Show 1x05", StreamType: "vod", Enabled: true, SourceURL: "http://x/movie/u/p/7.mp4", CategoryName: "Filmler"},
	}
	p := planStreamSeries(streams, nil, nil, nil)
	if p.episodes != 2 || p.kept != 3 || len(p.series) != 1 {
		t.Fatalf("plan %+v", p)
	}
	show := p.series[0]
	if show.title.Title != "Show" || len(show.title.Episodes) != 2 || show.title.Poster != "http://img/1.jpg" || show.category != (store.CategoryRef{Name: "Diziler", Type: "series"}) {
		t.Errorf("show %+v", show)
	}
	ref := store.CategoryRef{Name: "Diziler", Type: "series"}
	if !slices.Equal(p.bouquets[ref], []int{5, 6}) || len(p.adult) != 0 {
		t.Errorf("bouquets %v adult %v", p.bouquets, p.adult)
	}
	if len(p.moved) != 2 {
		t.Errorf("moved %v", p.moved)
	}
	if only := planStreamSeries(streams, map[int64]bool{2: true}, nil, nil); only.episodes != 1 || len(only.series) != 1 {
		t.Errorf("ids: %+v", only)
	}
}

// TestImportBackupsOfOtherCountries: "Newsline" of three countries matches a
// channel named without one: the group's "Add all as backup sources" takes
// the first country's entries only; the others wait for a choice of their own.
func TestImportBackupsOfOtherCountries(t *testing.T) {
	var entries []store.ImportEntry
	for i, n := range []string{"DE: Newsline", "UK: Newsline", "FR: Newsline HD", "DE: Newsline HD", "Newsline", "UK: Owned", "DE: Owned"} {
		entries = append(entries, store.ImportEntry{Name: n, Group: "G", Type: "live", URL: fmt.Sprintf("http://p.example/%d", i)})
	}
	entries[5].TvgID, entries[6].TvgID = "owned", "owned"
	existing := []store.Stream{{ID: 1, Name: "Newsline", StreamType: "live", SourceURL: "http://old.example/1"},
		{ID: 2, Name: "DE: Owned", StreamType: "live", SourceURL: "http://old.example/2", EPGChannelID: "owned"}}
	matches := matchExisting(entries, existing, 0)
	for i, want := range []bool{false, true, true, false, false, true, false} {
		if matches[i] == nil || matches[i].OtherCountry != want {
			t.Errorf("%s: %+v, other country %v", entries[i].Name, matches[i], want)
		}
	}
	targets := map[gkey]importTarget{{"G", "live"}: {ref: store.CategoryRef{Name: "G", Type: "live"}, duplicates: actBackup}}
	urls := func(p importPlan) (out string) {
		for _, b := range p.backups {
			out += b.URL[len(b.URL)-1:]
		}
		return out
	}
	p := planImport(entries, matches, targets, nil, nil, true)
	if urls(p) != "0346" || p.skipped != 3 || len(p.create) != 0 {
		t.Errorf("backups %s, skipped %d, created %d", urls(p), p.skipped, len(p.create))
	}
	if p = planImport(entries, matches, targets, map[int]resolvedEdit{1: {action: actBackup}}, nil, true); urls(p) != "01346" || p.skipped != 2 {
		t.Errorf("one chosen: backups %s, skipped %d", urls(p), p.skipped)
	}
}

// Films and channels named in another script are told apart by their own
// letters, not by the digits between them.
func TestImportOtherScripts(t *testing.T) {
	films := []store.ImportEntry{
		{Name: "Бумажный фонарь (2010)", Group: "Movies", Type: "vod", URL: "http://v/1.mkv"},
		{Name: "Огни гавани (2010)", Group: "Movies", Type: "vod", URL: "http://v/2.mkv"},
		{Name: "ОГНИ ГАВАНИ (2010)", Group: "Movies", Type: "vod", URL: "http://v/3.mkv"},
		{Name: "وادي هادئ (2010)", Group: "Movies", Type: "vod", URL: "http://v/4.mkv"},
	}
	p := planImport(films, make([]*dupMatch, 4), map[gkey]importTarget{{"Movies", "vod"}: {ref: store.CategoryRef{Name: "Movies", Type: "vod"}}}, nil, nil, true)
	if len(p.create) != 3 || p.skipped != 1 {
		t.Errorf("films: created %d, skipped %d", len(p.create), p.skipped)
	}
	existing := []store.Stream{
		{ID: 7, Name: "Спорт 1", StreamType: "live", SourceURL: "http://a.example/live/u/p/1.ts"},
		{ID: 8, Name: "Harbour TV 1", StreamType: "live", SourceURL: "http://a.example/live/u/p/2.ts"},
	}
	m := matchExisting([]store.ImportEntry{
		{Name: "Кино 1", Type: "live", URL: "http://b.example/live/u/p/11.ts"},
		{Name: "Harbour TV +1", Type: "live", URL: "http://b.example/live/u/p/12.ts"},
		{Name: "RU: СПОРТ 1 HD", Type: "live", URL: "http://b.example/live/u/p/13.ts"},
	}, existing, 0)
	if m[0] != nil || m[1] != nil || m[2] == nil || m[2].ID != 7 {
		t.Errorf("channels: %+v %+v %+v", m[0], m[1], m[2])
	}
}

// A file that was imported as a channel stays that channel now that its
// ending makes the entry a film.
func TestFileChannelStays(t *testing.T) {
	entries := []store.ImportEntry{{Name: "Loop", Group: "Info", Type: "vod", URL: "https://example.com/loop.mp4"}}
	m := matchExisting(entries, []store.Stream{{ID: 7, Name: "Loop", StreamType: "live", SourceURL: "https://example.com/loop.mp4"}}, 0)
	if m[0] == nil || m[0].ID != 7 || m[0].By != "url" {
		t.Fatalf("match %+v", m[0])
	}
}
