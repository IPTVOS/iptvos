package epg

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestSuggestionsAndDecisions: what the matcher is not sure of is proposed and
// not linked; accepting links it by hand; a refusal and a choice are
// remembered under the channel's name, also for a channel made again later;
// forgetting a decision brings the suggestion back.
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestSuggestionsAndDecisions(t *testing.T) {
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
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'suggest-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name = 'Suggest test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Suggest test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM epg_aliases WHERE name_key LIKE 'us:zorb%' OR name_key LIKE 'us:vexo%' OR name_key LIKE 'us:quux%' OR name_key LIKE '%trix'`)
	}
	clean()
	defer clean()

	var src int
	if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url) VALUES ('Suggest test', 'http://epg.example/s.xml') RETURNING id`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO epg_channels (source_id, channel_id, name) VALUES
		($1, 'Zorb.us', 'Zorb'), ($1, 'Zorb.Kids.us', 'Zorb Kids'), ($1, 'Quux.One.us', 'Quux One'), ($1, 'Vexo.us', 'Vexo')`, src); err != nil {
		t.Fatal(err)
	}
	add := func(slug, name string) int64 {
		t.Helper()
		s, err := st.CreateStream(ctx, store.NewStream{Name: name, Slug: "suggest-" + slug, SourceURL: "http://src.example/" + slug + ".ts", StreamType: "live", Category: "Suggest test"})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	shifted, spelled, loose := add("shift", "US: Zorb +1"), add("spell", "US: Quux 1 HEVC"), add("loose", "US: Vexo East")
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	svc := New(st, i18n.NewLogger(b, "en", slog.Default()))
	guide := func(id int64) (string, bool) {
		t.Helper()
		var g string
		var hand bool
		if err := pool.QueryRow(ctx, `SELECT epg_channel_id, epg_by_hand FROM streams WHERE id = $1`, id).Scan(&g, &hand); err != nil {
			t.Fatal(err)
		}
		return g, hand
	}
	proposed := func(id int64) string {
		t.Helper()
		list, err := st.EPGSuggestionsOf(ctx, []int64{id}, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 0 {
			return ""
		}
		return list[0].ChannelID + " " + list[0].Why
	}

	// a preview neither links nor proposes
	res, err := svc.AutoMap(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Unsure < 2 || proposed(shifted) != "" {
		t.Fatalf("preview: unsure %d, proposed %q", res.Unsure, proposed(shifted))
	}
	if _, err := svc.AutoMapNew(ctx); err != nil {
		t.Fatal(err)
	}
	if g, hand := guide(spelled); g != "Quux.One.us" || hand {
		t.Errorf("a sure match: %q by hand %v, want Quux.One.us, linked by the panel", g, hand)
	}
	if g, _ := guide(shifted); g != "" {
		t.Errorf("an unsure match was linked: %q", g)
	}
	if got := proposed(shifted); got != "Zorb.us feed" {
		t.Errorf("proposed for the +1 channel: %q", got)
	}
	if got := proposed(loose); got != "Vexo.us feed" {
		t.Errorf("proposed for the East channel: %q", got)
	}

	// refused: not proposed again, and remembered for a channel of the same name made later
	if n, err := svc.Decide(ctx, []int64{loose}, false, ""); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := svc.AutoMapNew(ctx); err != nil {
		t.Fatal(err)
	}
	if got := proposed(loose); got != "" {
		t.Errorf("a refused suggestion came back: %q", got)
	}
	// accepted: the channel's guide, by hand
	if _, err := svc.Decide(ctx, []int64{shifted}, true, ""); err != nil {
		t.Fatal(err)
	}
	if g, hand := guide(shifted); g != "Zorb.us" || !hand {
		t.Errorf("accepted: %q by hand %v", g, hand)
	}
	// the playlist is imported again: the channels are new, the decisions are not
	if _, err := pool.Exec(ctx, `DELETE FROM streams WHERE id = ANY($1)`, []int64{shifted, loose}); err != nil {
		t.Fatal(err)
	}
	shifted, loose = add("shift2", "US: Zorb +1"), add("loose2", "US: Vexo East")
	if _, err := svc.AutoMapNew(ctx); err != nil {
		t.Fatal(err)
	}
	if g, _ := guide(shifted); g != "Zorb.us" {
		t.Errorf("the guide chosen before was not given to the channel made again: %q", g)
	}
	if g, _ := guide(loose); g != "" || proposed(loose) != "" {
		t.Errorf("the refusal was forgotten with the channel: guide %q, proposed %q", g, proposed(loose))
	}
	// choosing another guide refuses the proposed one
	other := add("other", "US: Zorb Kids +1")
	if _, err := svc.Suggest(ctx); err != nil {
		t.Fatal(err)
	}
	if got := proposed(other); got != "Zorb.Kids.us feed" {
		t.Fatalf("proposed: %q", got)
	}
	if _, err := svc.Decide(ctx, []int64{other}, false, "Vexo.us"); err != nil {
		t.Fatal(err)
	}
	if g, hand := guide(other); g != "Vexo.us" || !hand {
		t.Errorf("chosen: %q by hand %v", g, hand)
	}
	// forgotten: asked again
	list, _, err := st.ListEPGAliases(ctx, "Vexo East", 10, 0)
	if err != nil || len(list) != 1 || !list[0].Refused {
		t.Fatalf("the remembered refusal: %+v, %v", list, err)
	}
	if n, err := st.ForgetEPGAliases(ctx, []string{list[0].NameKey}, []string{list[0].ChannelID}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := svc.Suggest(ctx); err != nil {
		t.Fatal(err)
	}
	if got := proposed(loose); got != "Vexo.us feed" {
		t.Errorf("after forgetting the refusal: proposed %q", got)
	}

	// A choice by hand holds for the channel's name in its country. The same
	// name from another country, or where only one of the two tells its
	// country, is another channel: the choice is proposed there, not applied.
	if _, err := pool.Exec(ctx, `INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, 'Lumo.Sport.1.de', 'Lumo Sport 1')`, src); err != nil {
		t.Fatal(err)
	}
	named := func(slug, name, own string) int64 {
		t.Helper()
		id := add(slug, name)
		if _, err := pool.Exec(ctx, `UPDATE streams SET epg_channel_id = $2 WHERE id = $1`, id, own); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := add("first", "Trix")
	svc.Remember(ctx, first, "Trix", "", "Suggest test", "Lumo.Sport.1.de") // as the channel editor does
	again, abroad, home := add("again", "Trix HD"), named("abroad", "Trix HD", "trix.hu"), add("home", "DE: Trix")
	if _, err := svc.AutoMapNew(ctx); err != nil {
		t.Fatal(err)
	}
	if g, _ := guide(again); g != "Lumo.Sport.1.de" {
		t.Errorf("the same name again, as little known of its country: guide %q, want the chosen one", g)
	}
	for what, id := range map[string]int64{"another country's channel of the name": abroad, "a channel of the name with a country": home} {
		if g, _ := guide(id); g == "Lumo.Sport.1.de" {
			t.Errorf("%s got the guide chosen for the first, unseen", what)
		}
		if got := proposed(id); got != "Lumo.Sport.1.de other" {
			t.Errorf("%s: proposed %q, want the chosen guide as a suggestion", what, got)
		}
	}
}
