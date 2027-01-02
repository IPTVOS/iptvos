package xtream

import (
	"compress/gzip"
	"encoding/xml"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// titles asks for a line's guide and returns "key=title" of its programmes
// at the moment at.
func (r *xmltvRig) titles(u *store.User, at time.Time) string {
	r.Helper()
	w := httptest.NewRecorder()
	r.h.xmltvFor(w, httptest.NewRequest("GET", "http://panel.example.com/xmltv.php", nil), u)
	if w.Code != 200 {
		r.Fatalf("the guide: %d", w.Code)
	}
	var body io.Reader = w.Body
	if w.Header().Get("Content-Encoding") == "gzip" {
		gz, err := gzip.NewReader(body)
		if err != nil {
			r.Fatal(err)
		}
		body = gz
	}
	var doc struct {
		Programmes []struct {
			Channel string `xml:"channel,attr"`
			Start   string `xml:"start,attr"`
			Stop    string `xml:"stop,attr"`
			Title   string `xml:"title"`
			Desc    string `xml:"desc"`
		} `xml:"programme"`
	}
	if err := xml.NewDecoder(body).Decode(&doc); err != nil {
		r.Fatal(err)
	}
	var out []string
	for _, p := range doc.Programmes {
		from, _ := time.Parse("20060102150405 -0700", p.Start)
		to, _ := time.Parse("20060102150405 -0700", p.Stop)
		if !at.Before(from) && at.Before(to) {
			out = append(out, strings.TrimSuffix(p.Channel, r.tag)+"="+p.Title+"/"+p.Desc)
		}
	}
	return strings.Join(out, " ")
}

// TestGuideLanguages: a guide in several languages is kept in those the panel
// ticks and shown in the channel's, its category's as the default; the line's
// own language comes first where the programme has it; a panel that ticks
// none, and a programme in one language, show the first title as before.
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestGuideLanguages(t *testing.T) {
	r := newXMLTVRig(t)
	kept := []string{"de", "en"}
	play := playout.New(r.st, nil, nil)
	play.SetGuideLanguages(func() []string { return kept })
	r.h.play = play
	now := time.Now().UTC().Truncate(time.Second)
	multi, plain := r.channel("multi", 0), r.channel("plain", 0)
	stamp := func(t time.Time) string { return t.Format("20060102150405 -0700") }
	doc := `<tv><channel id="` + multi.EPGChannelID + `"><display-name>Multi</display-name></channel>
		<channel id="` + plain.EPGChannelID + `"><display-name>Plain</display-name></channel>
		<programme start="` + stamp(now.Add(-time.Minute)) + `" stop="` + stamp(now.Add(time.Hour)) + `" channel="` + multi.EPGChannelID + `">
			<title lang="fr">Le film</title><title lang="en">The film</title><title lang="de-DE">Der Film</title><title lang="es">La pelicula</title>
			<desc lang="fr">histoire</desc><desc lang="en">story</desc></programme>
		<programme start="` + stamp(now.Add(-time.Minute)) + `" stop="` + stamp(now.Add(time.Hour)) + `" channel="` + plain.EPGChannelID + `">
			<title lang="fr">Le journal</title><desc lang="fr">nouvelles</desc></programme></tv>`
	load := func() {
		t.Helper()
		if _, _, err := r.st.ReplaceEPGParts(r.ctx, r.src, func(parts *store.EPGParts) error {
			_, err := epg.ParseEachIn(strings.NewReader(doc), now.Add(-time.Hour), now.Add(24*time.Hour), kept, parts.Add)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	load()
	var rows int
	if err := r.st.Pool().QueryRow(r.ctx, `SELECT count(*) FROM epg_programme_texts WHERE source_id = $1`, r.src).Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("texts kept: %d (%v), want the two ticked languages of the one programme in several", rows, err)
	}
	anyone, german := r.line("anyone", multi, plain), r.line("german", multi, plain)
	de := "de"
	german, err := r.st.UpdateUser(r.ctx, german.ID, store.UserPatch{VODLanguage: &de})
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string, u *store.User, want string) {
		t.Helper()
		if got := r.titles(u, now); got != want {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
	check("no language chosen", anyone, "multi=Le film/histoire plain=Le journal/nouvelles")
	// the line's own language comes first; German has no description, and no other language's is put under a German title
	check("a German line", german, "multi=Der Film/ plain=Le journal/nouvelles")
	en := "en"
	if _, err := r.st.UpdateStream(r.ctx, multi.ID, store.StreamPatch{EPGLanguage: &en}); err != nil {
		t.Fatal(err)
	}
	check("the channel's language", anyone, "multi=The film/story plain=Le journal/nouvelles")
	check("the line's before the channel's", german, "multi=Der Film/ plain=Le journal/nouvelles")
	// the short guide of players follows
	progs, err := r.h.play.Programmes(r.h.viewer(r.ctx, german), []string{multi.EPGKey()}, now, now.Add(time.Minute), 1)
	if err != nil || len(progs) != 1 || progs[0].Title != "Der Film" {
		t.Errorf("the short guide of the German line: %+v, %v", progs, err)
	}
	// a second import keeps them (the guide before is replaced with its texts)
	load()
	check("after the next import", anyone, "multi=The film/story plain=Le journal/nouvelles")
	// nothing ticked any more: at once as before, whatever the channel says
	kept = nil
	check("no language ticked", german, "multi=Le film/histoire plain=Le journal/nouvelles")
	load()
	if err := r.st.Pool().QueryRow(r.ctx, `SELECT count(*) FROM epg_programme_texts WHERE source_id = $1 AND start >= $2`, r.src, now).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("texts kept with nothing ticked: %d (%v)", rows, err)
	}
}

// TestGuidePlaceholder: a channel without a guide, in a category that asks
// for it, gets a placeholder programme in a line's guide, and only there.
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestGuidePlaceholder(t *testing.T) {
	r := newXMLTVRig(t)
	now := time.Now().UTC().Truncate(time.Second)
	cat, err := r.st.CreateCategory(r.ctx, "fill"+r.tag, "live", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.st.DeleteCategory(r.ctx, cat.ID) })
	in := func(s *store.Stream, guide string) *store.Stream {
		t.Helper()
		s, err := r.st.UpdateStream(r.ctx, s.ID, store.StreamPatch{CategoryID: &cat.ID, EPGChannelID: &guide})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	listed, stale, none := r.channel("listed", 0), r.channel("stale", 0), r.channel("none", 0)
	listed, stale, none = in(listed, listed.EPGChannelID), in(stale, stale.EPGChannelID), in(none, "")
	r.show(listed, "Listed-now", now.Add(-time.Minute))
	u := r.line("viewer", listed, stale, none)
	if got := r.titles(u, now); got != "listed=Listed-now/a < b" {
		t.Fatalf("without a placeholder: %q", got)
	}
	hours, text := 2, "On air: {channel}"
	if err := r.st.SetCategoryGuide(r.ctx, cat.ID, nil, &hours, &text); err != nil {
		t.Fatal(err)
	}
	none, err = r.st.StreamByID(r.ctx, none.ID)
	if err != nil {
		t.Fatal(err)
	}
	key := store.NoGuidePrefix + strconv.FormatInt(none.ID, 10)
	if none.EPGKey() != key {
		t.Fatalf("the guide id players get for a channel without one: %q, want %q", none.EPGKey(), key)
	}
	if got, want := r.titles(u, now), "stale=On air: stale/ "+key+"=On air: none/ listed=Listed-now/a < b"; got != want {
		t.Errorf("with a placeholder: %q, want %q", got, want)
	}
	// for a module's app and the API of the panel's owner the channel has no guide
	if none.GuideKey() != "" {
		t.Errorf("the guide id outside players: %q, want none", none.GuideKey())
	}
	catalog, err := r.h.LineCatalog(httptest.NewRequest("GET", "http://panel.example.com/", nil), u)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range catalog["live"].(map[string]any)["streams"].([]map[string]any) {
		if e["stream_id"] == none.ID && (e["has_epg"] != false || e["epg_channel_id"] != "") {
			t.Errorf("the catalogue of a module's app: has_epg %v, id %v, want no guide", e["has_epg"], e["epg_channel_id"])
		}
		if e["stream_id"] == listed.ID && e["has_epg"] != true {
			t.Errorf("the catalogue of a module's app: a channel with a guide has none")
		}
	}
	// blocks of two hours on even hours, whatever is asked for
	progs, err := r.h.play.Programmes(r.h.viewer(r.ctx, u), []string{key, stale.EPGKey(), listed.EPGKey()}, now, now.Add(5*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range progs {
		if p.ChannelID != key {
			continue
		}
		n++
		if p.Stop.Sub(p.Start) != 2*time.Hour || p.Start.UTC().Hour()%2 != 0 || p.Start.Minute() != 0 || p.Title != "On air: none" {
			t.Errorf("a block: %+v", p)
		}
	}
	if n < 3 || n > 4 {
		t.Errorf("%d blocks in five hours", n)
	}
	// the panel's own work sees the guide as it is: nothing for recordings or the editor's preview
	if progs, err := r.h.play.Programmes(r.ctx, []string{key, stale.EPGKey()}, now, now.Add(5*time.Hour), 0); err != nil || len(progs) != 0 {
		t.Errorf("without a viewer: %+v, %v", progs, err)
	}
	if progs, err := r.st.Programmes(r.ctx, []string{key, stale.EPGKey()}, now, now.Add(5*time.Hour), 0); err != nil || len(progs) != 0 {
		t.Errorf("stored: %+v, %v", progs, err)
	}
	// switched off: gone at once
	hours = 0
	if err := r.st.SetCategoryGuide(r.ctx, cat.ID, nil, &hours, nil); err != nil {
		t.Fatal(err)
	}
	if got := r.titles(u, now); got != "listed=Listed-now/a < b" {
		t.Errorf("switched off: %q", got)
	}
}
