package epg

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestAutoMapSkips247: "Map channels automatically" leaves a 24/7 channel
// alone – its generated guide id stays even when a source knows a channel of
// the same name, and it is no "no match" either (IPT-322).
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestAutoMapSkips247(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'automap-247-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name = 'Automap 247 test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Automap 247 test'`)
	}
	clean()
	defer clean()

	var src int
	if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url) VALUES ('Automap 247 test', 'http://epg.example/a.xml') RETURNING id`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, 'SampleOne', 'Sample One'), ($1, 'SampleTwo', 'Sample Two')`, src); err != nil {
		t.Fatal(err)
	}
	own, err := st.CreateStream(ctx, store.NewStream{Name: "Sample One", Slug: "automap-247-own", SourceURL: "playout:", StreamType: "live", Category: "Automap 247 test", EPGChannelID: "247.automap-247-own"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateStream(ctx, store.NewStream{Name: "Sample Nothing", Slug: "automap-247-none", SourceURL: "playout:", StreamType: "live", Category: "Automap 247 test", EPGChannelID: "247.automap-247-none"}); err != nil {
		t.Fatal(err)
	}
	live, err := st.CreateStream(ctx, store.NewStream{Name: "Sample Two", Slug: "automap-247-live", SourceURL: "http://src.example/2.ts", StreamType: "live", Category: "Automap 247 test"})
	if err != nil {
		t.Fatal(err)
	}

	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	res, err := New(st, i18n.NewLogger(b, "en", slog.Default())).AutoMap(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(res.Unmatched, "Sample Nothing") {
		t.Error("a 24/7 channel must not be listed as no match")
	}
	for _, sm := range res.Samples {
		if sm.Stream == "Sample One" {
			t.Errorf("the 24/7 channel was mapped to %s", sm.ChannelID)
		}
	}
	got, err := st.StreamByID(ctx, own.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EPGChannelID != "247.automap-247-own" {
		t.Errorf("the 24/7 channel's guide id became %q", got.EPGChannelID)
	}
	if got, err = st.StreamByID(ctx, live.ID); err != nil {
		t.Fatal(err)
	}
	if got.EPGChannelID != "SampleTwo" {
		t.Errorf("the live channel was mapped to %q, want SampleTwo", got.EPGChannelID)
	}
}

// TestAutoMapUnknownIDs: a channel whose id no source has, as playlists bring
// them, gets a guide by the same rules as one without an id. An id chosen by
// hand stays, by itself and through the button; one of a disabled source and
// one of an enabled source stay too. Runs against IPTVOS_TEST_DATABASE_URL.
func TestAutoMapUnknownIDs(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'automap-unk-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name LIKE 'Automap unk %'`)
	}
	clean()
	defer clean()
	source := func(name string, enabled bool, ids ...string) {
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url, enabled) VALUES ('Automap unk ' || $1, 'http://epg.example/' || $1, $2) RETURNING id`, name, enabled).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(ids); i += 2 {
			if _, err := pool.Exec(ctx, `INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, $2, $3)`, id, ids[i], ids[i+1]); err != nil {
				t.Fatal(err)
			}
		}
	}
	source("on", true, "unk.one", "Sample Unk One", "unk.two", "Sample Unk Two", "unk.three", "Sample Unk Three", "unk.four", "Sample Unk Four", "other.id", "Something Else",
		"unk.country", "Sample Unk Country", "UnkCountry.fr", "Sample Unk Country", "UnkNeighbour.de", "Sample Unk Neighbour", "unk.quality", "Sample Unk Quality",
		"unk.sharp", "Sample Unk Sharp", "UnkForeign.fr", "Sample Unk Foreign", "UnkForeign.4k", "Sample Unk Elsewhere")
	source("off", false, "unk.off", "Sample Unk Three")
	ids := map[string]int64{}
	add := func(name, slug, epg string) {
		s, err := st.CreateStream(ctx, store.NewStream{Name: name, Slug: "automap-unk-" + slug, SourceURL: "http://src.example/" + slug, StreamType: "live", EPGChannelID: epg})
		if err != nil {
			t.Fatal(err)
		}
		ids[slug] = s.ID
	}
	add("Sample Unk One", "playlist", "provider-id-1")
	add("Sample Unk Two", "hand", "")
	add("Sample Unk Three", "off", "unk.off")
	add("Sample Unk Four", "known", "other.id")
	add("Sample Unk Nobody", "nobody", "provider-id-9")
	add("Sample Unk Country", "country", "sampleunkcountry.fr")     // its id names France: the French one, not the first of that name
	add("Sample Unk Country", "abroad", "sampleunkcountry.es")      // and Spain: the one that names no country, not the French one
	add("FR: Sample Unk Foreign", "foreign", "sampleunkforeign.es") // only a French one: none
	add("Sample Unk Sharp", "sharp", "sampleunksharp.4k")           // no country
	add("DE: Sample Unk Neighbour", "contra", "unkneighbour.at")    // the name and the id differ: no guess
	add("DE: Sample Unk Neighbour", "agree", "unkneighbour.de")     // they agree
	add("Sample Unk Quality", "quality", "sampleunkquality.hd")     // no country
	hand := "typed-by-hand"
	if _, err := st.UpdateStream(ctx, ids["hand"], store.StreamPatch{EPGChannelID: &hand}); err != nil {
		t.Fatal(err)
	}
	same, name := "provider-id-1", "Sample Unk One"
	if _, err := st.UpdateStream(ctx, ids["playlist"], store.StreamPatch{EPGChannelID: &same, Name: &name}); err != nil { // the editor sends every field: no choice
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, i18n.NewLogger(b, "en", slog.Default()))
	check := func(when string, want map[string]string) {
		t.Helper()
		for slug, w := range want {
			got, err := st.StreamByID(ctx, ids[slug])
			if err != nil {
				t.Fatal(err)
			}
			if got.EPGChannelID != w {
				t.Errorf("%s: %s has %q, want %q", when, slug, got.EPGChannelID, w)
			}
		}
	}
	s.MapNew(ctx)
	check("after an import", map[string]string{"playlist": "unk.one", "hand": hand, "off": "unk.off", "known": "other.id", "nobody": "provider-id-9",
		"country": "UnkCountry.fr", "abroad": "unk.country", "foreign": "sampleunkforeign.es", "sharp": "unk.sharp", "contra": "unkneighbour.at", "agree": "UnkNeighbour.de", "quality": "unk.quality"})
	if _, err := s.AutoMap(ctx, true); err != nil {
		t.Fatal(err)
	}
	check("after the button", map[string]string{"playlist": "unk.one", "hand": hand, "off": "unk.three", "known": "unk.four", "nobody": "provider-id-9"})
}

// TestAutoMapWaitsForAMissingID: one import without a channel's id does not
// move the channel to another source. It is matched again once the id is
// missing for 3 days and 3 imports; an import that is not whole counts as
// none. Runs against IPTVOS_TEST_DATABASE_URL.
func TestAutoMapWaitsForAMissingID(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug = 'automap-gone'`)
		_, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name LIKE 'Automap gone %'`)
	}
	clean()
	defer clean()
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(answer)) }))
	defer srv.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, i18n.NewLogger(b, "en", slog.Default()))
	s.client = srv.Client()
	source := func(name string, prio int) *store.EPGSource {
		src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &name, URL: &srv.URL, Priority: &prio})
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	prog := func(ch, name string, h int) string {
		return `<channel id="` + ch + `"><display-name>` + name + `</display-name></channel><programme channel="` + ch + `" start="` +
			time.Now().UTC().Add(time.Duration(h)*time.Hour).Format("20060102150405") + `"><title>A</title></programme>`
	}
	read := func(src *store.EPGSource, body string) {
		t.Helper()
		answer = body
		if _, _, err := s.Import(ctx, src); err != nil {
			t.Fatal(err)
		}
	}
	own, other := source("Automap gone own", 1), source("Automap gone other", 2)
	with := "<tv>" + prog("gone.one", "Sample Gone", 1) + prog("gone.two", "Sample Stays", 1) + "</tv>"
	without := "<tv>" + prog("gone.two", "Sample Stays", 1) + "</tv>"
	read(own, with)
	str, err := st.CreateStream(ctx, store.NewStream{Name: "Sample Gone", Slug: "automap-gone", SourceURL: "http://src.example/g", StreamType: "live", EPGChannelID: "gone.one"})
	if err != nil {
		t.Fatal(err)
	}
	read(other, "<tv>"+prog("else.one", "Sample Gone", 1)+"</tv>")
	id := func(when, want string) {
		t.Helper()
		got, err := st.StreamByID(ctx, str.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.EPGChannelID != want {
			t.Fatalf("%s: the channel has %q, want %q", when, got.EPGChannelID, want)
		}
	}
	id("at first", "gone.one")
	for range 4 { // several in a day
		read(own, without)
	}
	id("after a day without it", "gone.one")
	later := func() {
		if _, err := pool.Exec(ctx, `UPDATE epg_ids_missing SET since = since - interval '4 days' WHERE source_id = $1`, own.ID); err != nil {
			t.Fatal(err)
		}
	}
	read(own, with)
	read(own, without)
	later()
	read(own, without)
	id("days later, but only twice", "gone.one")
	if _, err := pool.Exec(ctx, `UPDATE epg_programmes SET stop = now() - interval '1 hour', start = now() - interval '2 hours' WHERE source_id = $1`, own.ID); err != nil {
		t.Fatal(err)
	}
	read(own, strings.TrimSuffix(without, "</tv>")) // damaged, taken because the guide before has run out
	id("a third time, but not a whole guide", "gone.one")
	read(own, without)
	id("days later and three times", "else.one")
}

// Channels named in another script get the guide of their own name only, not
// that of any channel of their country.
func TestAutoMapOtherScripts(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'automap-ru-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name = 'Automap RU test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Automap RU test'`)
	}
	clean()
	defer clean()
	var src int
	if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url) VALUES ('Automap RU test', 'http://epg.example/ru.xml') RETURNING id`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, 'gorod.ru', 'Город Новости'), ($1, 'sport1.ru', 'Спорт 1'), ($1, 'sign.ru', '★'), ($1, 'Seven.RU', 'Another name')`, src); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"RU: Кино Мир": "", "RU: ГОРОД Новости HD": "gorod.ru", "RU: Кино 1": "", "RU: Спорт 1": "sport1.ru", "RU: ★★": "", "RU: Седьмой": "Seven.RU"}
	ids := map[int64]string{}
	i := 0
	for name := range want {
		i++
		s, err := st.CreateStream(ctx, store.NewStream{Name: name, Slug: "automap-ru-" + string(rune('a'+i)), SourceURL: "http://src.example/ru.ts", StreamType: "live", Category: "Automap RU test"})
		if name == "RU: Седьмой" { // the source writes the id in small letters
			_, err = pool.Exec(ctx, `UPDATE streams SET epg_channel_id = 'seven.ru' WHERE id = $1`, s.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		ids[s.ID] = name
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(st, i18n.NewLogger(b, "en", slog.Default())).AutoMapNew(ctx); err != nil {
		t.Fatal(err)
	}
	metas, err := st.StreamMetas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range metas {
		if name := ids[m.ID]; name != "" && m.EPGID != want[name] {
			t.Errorf("%s: guide %q, want %q", name, m.EPGID, want[name])
		}
	}
}
