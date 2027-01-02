package store

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestImportXUICatalog: a dry run writes nothing, an import keeps free XUI
// ids, links sources to providers and channels to categories and bouquets,
// and a second import skips what the first one created.
func TestImportXUICatalog(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)

	// the panel already has a channel with the id of XUI channel 910002, and a category "XUI Test News"
	const taken = 910002
	var catID int64
	if err := pool.QueryRow(ctx, `INSERT INTO categories (name, category_type) VALUES ('XUI Test News', 'live') RETURNING id`).Scan(&catID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO streams (id, name, stream_slug, source_url) VALUES ($1, 'Existing', 'xui-test-existing', 'https://other.example.com/x.ts')`, taken); err != nil {
		t.Fatal(err)
	}
	// a channel with the source of XUI channel 910004, and a provider with the name of XUI's
	var dupID int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('Dup', 'xui-test-dup', 'https://dup.example.com/x.ts') RETURNING id`).Scan(&dupID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO providers (name, url_enc) VALUES ('XUI Test Up', 'x')`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE id IN (910001, 910002, 910003, 910004) OR stream_slug LIKE 'xui-test-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name LIKE 'XUI Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM providers WHERE name LIKE 'XUI Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name LIKE 'XUI Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE name LIKE 'XUI Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_import_map WHERE source LIKE 'xui.one:test%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_imports WHERE source LIKE 'xui.one:test%'`)
	}()

	c := XUICatalog{
		Source: "xui.one:test", FileName: "backup.sql", Sections: []string{"categories", "live"},
		Categories: []XUICategory{
			{XUIID: 1, Name: "XUI Test news", Type: "live", Order: 1},     // joins the existing one (case-insensitive)
			{XUIID: 4, Name: "XUI Test Radio", Type: "live", Order: 2},    // new
			{XUIID: 7, Name: "XUI Test Adult", Type: "live", Adult: true}, // new, adult
		},
		Providers:  []XUIProvider{{XUIID: 1, Name: "XUI Test Up", URLEnc: "sealed", Host: "https://up.example.com", Enabled: true}},
		EPGSources: []XUIEPGSource{{XUIID: 1, Name: "XUI Test Guide", URL: "https://epg.example.com/xui-test.xml", Offset: 60}},
		Channels: []XUIChannel{
			{XUIID: 910001, Name: "XUI Test A", Sources: []string{"https://up.example.com/live/u/p/1.ts", "https://backup.example.com/1.ts"},
				ProviderIDs: []int{1, 0}, Categories: []int{1, 4}, Order: 3, EPGID: "a.example", EPGOffset: 30, ArchiveDays: 7, UserAgent: "Agent/1.0"},
			{XUIID: taken, Name: "XUI Test B", Sources: []string{"https://up.example.com/live/u/p/2.ts"}, ProviderIDs: []int{1}, Categories: []int{4}},
			{XUIID: 910003, Name: "XUI Test A", Sources: []string{"http://radio.example.com/stream"}, Categories: []int{99}}, // unknown category, same name
			{XUIID: 910004, Name: "XUI Test Dup", Sources: []string{"https://dup.example.com/x.ts"}, Categories: []int{4}},   // here already
		},
		Bouquets: []XUIBouquet{{XUIID: 1, Name: "XUI Test Full", Channels: []int64{910001, taken, 910003, 910004, 424242}}},
	}

	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// dry run: the same counts, nothing stays
	c.DryRun = true
	dry, err := s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || dry.ImportID != 0 || dry.Counts["live"]["created"] != 3 || dry.Counts["live"]["kept_id"] != 2 || dry.Counts["live"]["new_id"] != 1 {
		t.Fatalf("dry run %+v", dry)
	}
	if n := count(`SELECT count(*) FROM streams WHERE id IN (910001, 910003)`) + count(`SELECT count(*) FROM xui_imports WHERE source = 'xui.one:test'`) +
		count(`SELECT count(*) FROM providers WHERE name = 'XUI Test Up (XUI)'`); n != 0 {
		t.Fatalf("the dry run left %d rows", n)
	}

	c.DryRun = false
	res, err := s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]int{
		"categories": {"merged": 1, "created": 2},
		"providers":  {"created": 1, "renamed": 1},
		"epg":        {"created": 1},
		"live":       {"created": 3, "kept_id": 2, "new_id": 1, "backup_sources": 1, "existing": 1},
		"bouquets":   {"created": 1, "channels": 4},
	}
	for sec, m := range want {
		for k, v := range m {
			if res.Counts[sec][k] != v {
				t.Errorf("%s %s: %d, want %d (%v)", sec, k, res.Counts[sec][k], v, res.Counts)
			}
		}
	}
	if n := count(`SELECT count(*) FROM streams WHERE id = 910004`) + count(`SELECT count(*) FROM bouquet_streams WHERE stream_id = $1`, dupID); n != 1 {
		t.Fatal("the channel that was here already: created again, or not in the bouquet")
	}
	if n := count(`SELECT count(*) FROM providers WHERE name = 'XUI Test Up (XUI)' AND max_connections = 0 AND NOT enforce_limit`); n != 1 {
		t.Fatal("provider with a taken name")
	}
	if res.ImportID == 0 || res.Counts["live"]["created"] != dry.Counts["live"]["created"] {
		t.Fatalf("import %+v", res)
	}

	// channel A kept its id, has both categories (main: the existing "News"), its provider and a backup source
	var name, ua string
	var cat, epgOff, arch int
	var prov *int64
	if err := pool.QueryRow(ctx, `SELECT name, category_id, provider_id, epg_offset, archive_days, source_user_agent FROM streams WHERE id = 910001`).
		Scan(&name, &cat, &prov, &epgOff, &arch, &ua); err != nil {
		t.Fatal(err)
	}
	if name != "XUI Test A" || int64(cat) != catID || prov == nil || epgOff != 30 || arch != 7 || ua != "Agent/1.0" {
		t.Fatalf("channel A: %s cat %d prov %v off %d arch %d ua %q", name, cat, prov, epgOff, arch, ua)
	}
	if n := count(`SELECT count(*) FROM stream_categories WHERE stream_id = 910001`); n != 2 {
		t.Fatalf("channel A in %d categories", n)
	}
	if n := count(`SELECT count(*) FROM stream_sources WHERE stream_id = 910001 AND provider_id IS NULL AND source_url = 'https://backup.example.com/1.ts'`); n != 1 {
		t.Fatal("channel A without its backup source")
	}
	// B got a new id (its XUI id was taken), mapped
	var bID int64
	if err := pool.QueryRow(ctx, `SELECT local_id FROM xui_import_map WHERE source = 'xui.one:test' AND kind = 'stream' AND xui_id = $1`, taken).Scan(&bID); err != nil {
		t.Fatal(err)
	}
	if bID == taken || count(`SELECT count(*) FROM streams WHERE id = $1 AND name = 'XUI Test B'`, bID) != 1 {
		t.Fatalf("channel B at %d", bID)
	}
	// the second "XUI Test A" got its own slug; the adult category is adult
	if n := count(`SELECT count(*) FROM streams WHERE id = 910003 AND stream_slug <> (SELECT stream_slug FROM streams WHERE id = 910001)`); n != 1 {
		t.Fatal("same name, same slug")
	}
	if n := count(`SELECT count(*) FROM categories WHERE name = 'XUI Test Adult' AND is_adult`); n != 1 {
		t.Fatal("adult flag lost")
	}
	if n := count(`SELECT count(*) FROM epg_sources WHERE name = 'XUI Test Guide' AND time_offset = 60`); n != 1 {
		t.Fatal("EPG source")
	}
	// the sequence is past the kept ids: a new channel does not collide
	if _, err := s.CreateStream(ctx, NewStream{Name: "XUI Test after", Slug: "xui-test-after", StreamType: "live", SourceURL: "https://after.example.com/x.ts"}); err != nil {
		t.Fatalf("a channel after the import: %v", err)
	}

	// a second run skips everything
	again, err := s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if again.Counts["live"]["already"] != 4 || again.Counts["live"]["created"] != 0 || again.Counts["categories"]["already"] != 3 ||
		again.Counts["bouquets"]["already"] != 1 || again.Counts["bouquets"]["channels"] != 0 || again.Counts["providers"]["already"] != 1 {
		t.Fatalf("second run %v", again.Counts)
	}
	if n := count(`SELECT count(*) FROM xui_imports WHERE source = 'xui.one:test'`); n != 2 {
		t.Fatalf("%d import records", n)
	}

	// a channel deleted since is imported again, with its XUI id
	if _, err := pool.Exec(ctx, `DELETE FROM streams WHERE id = 910003`); err != nil {
		t.Fatal(err)
	}
	third, err := s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if third.Counts["live"]["created"] != 1 || third.Counts["live"]["kept_id"] != 1 || third.Counts["live"]["already"] != 3 || third.Counts["bouquets"]["channels"] != 1 {
		t.Fatalf("after a delete %v", third.Counts)
	}

	// keep_all: one taken id, nothing imported; new: no channel keeps its XUI id
	c.Source = "xui.one:test-ids"
	for i := range c.Channels { // other sources: not mapped to the channels of the runs above
		c.Channels[i].Sources = []string{c.Channels[i].Sources[0] + "?ids"}
		c.Channels[i].ProviderIDs = nil
	}
	c.IDs = XUIIDsKeepAll
	var tk *XUIIDsTaken
	if _, err := s.ImportXUICatalog(ctx, c); !errors.As(err, &tk) || tk.N != 3 {
		t.Fatalf("keep_all with taken ids: %v", err)
	}
	c.IDs, c.DryRun = XUIIDsNew, true
	fresh, err := s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Counts["live"]["kept_id"] != 0 || fresh.Counts["live"]["new_id"] != 4 {
		t.Fatalf("new ids %v", fresh.Counts)
	}
	c.IDs, c.DryRun = "", false

	// separate runs: the first gives a channel a new id past every XUI id of
	// the backup, so the second keeps the id of its channel
	split := XUICatalog{Source: "xui.one:test-split", MaxChannelID: 910100, Channels: []XUIChannel{
		{XUIID: taken, Name: "XUI Test split 1", Sources: []string{"https://split.example.com/1.ts"}},
	}}
	r1, err := s.ImportXUICatalog(ctx, split)
	if err != nil || r1.Counts["live"]["new_id"] != 1 {
		t.Fatalf("split run 1: %v %v", err, r1)
	}
	if n := count(`SELECT count(*) FROM streams WHERE name = 'XUI Test split 1' AND id > 910100`); n != 1 {
		t.Fatal("the new id is not past the backup's XUI ids")
	}
	split.Channels = []XUIChannel{{XUIID: 910100, Name: "XUI Test split 2", Sources: []string{"https://split.example.com/2.ts"}}}
	split.IDs = XUIIDsKeepAll
	if r2, err := s.ImportXUICatalog(ctx, split); err != nil || r2.Counts["live"]["kept_id"] != 1 {
		t.Fatalf("split run 2: %v %v", err, r2)
	}
	_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE id = 910100`)

}

// TestImportXUITitles: movies and series go to remote libraries of the
// source, keep their first category, join bouquets by it and are found by
// their XUI id; a second run adds only the new episodes.
func TestImportXUITitles(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	const src = "xui.one:test-vod"
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id IN (SELECT local_id FROM xui_import_map WHERE source = $1 AND kind = 'library')`, src)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name LIKE 'XUI VOD Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE name LIKE 'XUI VOD Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_import_map WHERE source = $1`, src)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_imports WHERE source = $1`, src)
	}()
	ep := func(season, n int, url string) RemoteEpisode {
		return RemoteEpisode{Season: season, Episode: n, Title: "Episode", URL: url}
	}
	c := XUICatalog{
		Source: src, Sections: []string{"categories", "movies", "series", "bouquets"}, VODMode: "relay",
		Categories: []XUICategory{
			{XUIID: 2, Name: "XUI VOD Test Films", Type: "vod"},
			{XUIID: 6, Name: "XUI VOD Test Kids", Type: "vod"},
			{XUIID: 3, Name: "XUI VOD Test Shows", Type: "series"},
		},
		Movies: []XUITitle{
			{XUIID: 10, Categories: []int{2, 6}, Title: RemoteTitle{Title: "XUI VOD Test A", TMDB: 1, URL: "https://vod.example.com/10.mkv"}},
			{XUIID: 11, Categories: []int{99}, Title: RemoteTitle{Title: "XUI VOD Test B", URL: "https://vod.example.com/11.mp4"}},
		},
		Series: []XUITitle{{XUIID: 1, Categories: []int{3}, Title: RemoteTitle{Title: "XUI VOD Test Show",
			Episodes: []RemoteEpisode{ep(1, 1, "https://vod.example.com/20.mkv")}}, EpisodeIDs: []int64{20}}},
		Bouquets: []XUIBouquet{{XUIID: 1, Name: "XUI VOD Test Full", Movies: []int64{10, 11}, Series: []int64{1}}},
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// a dry run counts, writes nothing
	c.DryRun = true
	res, err := s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["movies"]["created"] != 2 || res.Counts["series"]["episodes"] != 1 ||
		count(`SELECT count(*) FROM vod_items WHERE title LIKE 'XUI VOD Test %'`) != 0 {
		t.Fatalf("dry run %v", res.Counts)
	}

	c.DryRun = false
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	m, se, bq := res.Counts["movies"], res.Counts["series"], res.Counts["bouquets"]
	if m["created"] != 2 || m["library_created"] != 1 || m["extra_categories"] != 1 || m["no_category"] != 1 ||
		se["created"] != 1 || se["episodes"] != 1 || bq["title_categories"] != 2 || !res.NewTitles {
		t.Fatalf("import %v", res.Counts)
	}
	// two remote libraries, relay
	if n := count(`SELECT count(*) FROM vod_libraries l JOIN xui_import_map m ON m.local_id = l.id AND m.kind = 'library' AND m.source = $1
		WHERE l.source = 'remote' AND l.remote_mode = 'relay'`, src); n != 2 {
		t.Fatalf("%d libraries", n)
	}
	// movie 10 in Films (its first category), 11 without one
	movieA, err := s.XUIMapped(ctx, XUIKindMovie, 10)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM vod_item_categories ic JOIN categories c ON c.id = ic.category_id
		WHERE ic.item_id = $1 AND c.name = 'XUI VOD Test Films' AND c.category_type = 'vod'`, movieA); n != 1 {
		t.Fatal("movie A is not in Films")
	}
	// the bouquet has Films and Shows
	if n := count(`SELECT count(*) FROM bouquet_categories bc JOIN bouquets b ON b.id = bc.bouquet_id WHERE b.name = 'XUI VOD Test Full'`); n != 2 {
		t.Fatalf("bouquet has %d categories", n)
	}
	// the episode by its XUI stream id
	epID, err := s.XUIMapped(ctx, XUIKindEpisode, 20)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM vod_files WHERE episode_id = $1 AND source_url = 'https://vod.example.com/20.mkv'`, epID); n != 1 {
		t.Fatal("episode file missing")
	}
	if _, err := s.XUIMapped(ctx, XUIKindMovie, 424242); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}

	// the operator moves movie A to Kids; a second run with a new episode keeps that
	if _, err := pool.Exec(ctx, `UPDATE vod_item_categories SET category_id = (SELECT id FROM categories WHERE name = 'XUI VOD Test Kids') WHERE item_id = $1`, movieA); err != nil {
		t.Fatal(err)
	}
	c.Series[0].Title.Episodes = append(c.Series[0].Title.Episodes, ep(1, 2, "https://vod.example.com/21.mkv"))
	c.Series[0].EpisodeIDs = append(c.Series[0].EpisodeIDs, 21)
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	m, se = res.Counts["movies"], res.Counts["series"]
	if m["already"] != 2 || m["created"] != 0 || se["updated"] != 1 || se["episodes"] != 1 || se["created"] != 0 || m["library_created"] != 0 {
		t.Fatalf("second run %v", res.Counts)
	}
	if n := count(`SELECT count(*) FROM vod_item_categories ic JOIN categories c ON c.id = ic.category_id WHERE ic.item_id = $1 AND c.name = 'XUI VOD Test Kids'`, movieA); n != 1 {
		t.Fatal("the operator's category was replaced")
	}
	// a third run: nothing new
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["series"]["already"] != 1 || res.NewTitles {
		t.Fatalf("third run %v", res.Counts)
	}

	// two XUI episodes with one season and number: one episode, both XUI ids lead to it
	c.Series[0].Title.Episodes = append(c.Series[0].Title.Episodes, ep(1, 3, "https://vod.example.com/22.mkv"), ep(1, 3, "https://vod.example.com/23.mkv"))
	c.Series[0].EpisodeIDs = append(c.Series[0].EpisodeIDs, 22, 23)
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.XUIMapped(ctx, XUIKindEpisode, 22)
	b, _ := s.XUIMapped(ctx, XUIKindEpisode, 23)
	if res.Counts["series"]["episodes"] != 1 || a == 0 || a != b {
		t.Fatalf("duplicate episode %v %d %d", res.Counts, a, b)
	}
}

// TestImportXUILines: packages and lines with their bouquets, a MAG box, no
// credits; a taken user name or MAC and a line without bouquets do not move.
func TestImportXUILines(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	const src = "xui.one:test-lines"
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE username LIKE 'xuitl-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM packages WHERE name LIKE 'XUI Lines Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE name LIKE 'XUI Lines Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_import_map WHERE source = $1`, src)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_imports WHERE source = $1`, src)
	}()
	// here already: a line with the name of XUI's line 4, a box with the MAC of line 5
	if _, err := s.CreateUser(ctx, NewUser{Username: "xuitl-taken", PasswordHash: "x", Status: "active", Kind: "mag", MACs: []string{"00:1A:79:00:00:55"}}, nil); err != nil {
		t.Fatal(err)
	}
	// a package here with the name of the XUI trial variant, not a trial: not merged
	if _, err := pool.Exec(ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled, sort_order)
		VALUES ('XUI Lines Test Month Trial', 30, 1, 0, false, true, 999)`); err != nil {
		t.Fatal(err)
	}
	exp := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	created := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	var hashed atomic.Int32
	c := XUICatalog{
		LineAdultMode: "hide", LineLang: "de",
		HashPassword: func(p string) (string, error) { hashed.Add(1); return "hash:" + p, nil },
		Source:       src, Sections: []string{"categories", "bouquets", "packages", "lines"},
		Bouquets: []XUIBouquet{{XUIID: 1, Name: "XUI Lines Test Full"}, {XUIID: 2, Name: "XUI Lines Test Kids"}},
		Packages: []XUIPackage{
			{XUIID: 1, Name: "XUI Lines Test Month", DurationDays: 30, Credits: 3, MaxConnections: 2, Enabled: true, Bouquets: []int{1, 9}},
			{XUIID: 1, Trial: true, Name: "XUI Lines Test Month Trial", DurationDays: 1, TrialHours: 24, Enabled: true, Bouquets: []int{1}},
			{XUIID: 2, Name: "XUI Lines Test Empty", DurationDays: 30, Enabled: true, Bouquets: []int{88}},
		},
		Lines: []XUILine{
			{XUIID: 1, Username: "xuitl-one", Password: "pass1", PasswordEnc: "e1", Status: "active", ExpDate: &exp, MaxConnections: 2,
				Bouquets: []int{2, 1, 2}, PackageXUIID: 1, Kind: "line", AllowedIPs: []string{"192.0.2.1"}, ISPLock: true, ISPASN: 64500,
				ISPName: "Example ISP", Notes: "shop A", AdminNotes: "Imported", CreatedAt: &created, ResellerLine: true, SettingsDropped: []string{"forced country DE"}},
			{XUIID: 2, Username: "xuitl-trial", Password: "pass2", PasswordEnc: "e2", Status: "disabled", Trial: true, Bouquets: []int{1}, PackageXUIID: 1, Kind: "line"},
			{XUIID: 3, Username: "xuitl-box", Password: "pass3", PasswordEnc: "e3", Status: "active", Bouquets: []int{1}, Kind: "mag", MAC: "00:1A:79:00:00:03", MACModel: "MAG250", ExtraBoxes: []string{"00:1A:79:00:00:33"}},
			{XUIID: 4, Username: "xuitl-taken", Password: "pass4", PasswordEnc: "e4", Status: "active", Bouquets: []int{1}, Kind: "line"},
			{XUIID: 5, Username: "xuitl-boxtaken", Password: "pass5", PasswordEnc: "e5", Status: "active", Bouquets: []int{1}, Kind: "mag", MAC: "00:1A:79:00:00:55"},
			{XUIID: 6, Username: "xuitl-nobouquet", Password: "pass6", PasswordEnc: "e6", Status: "active", Bouquets: []int{77}, Kind: "line"},
			{XUIID: 7, Username: "xuitl-restream", Password: "pass7", PasswordEnc: "e7", Status: "banned", Bouquets: []int{1}, PackageXUIID: 1, Kind: "restream"},
		},
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	c.DryRun = true
	res, err := s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["lines"]["created"] != 4 || count(`SELECT count(*) FROM users WHERE username LIKE 'xuitl-%'`) != 1 || hashed.Load() != 0 {
		t.Fatalf("dry run %v, %d hashed", res.Counts, hashed.Load())
	}
	c.DryRun = false
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	l, p := res.Counts["lines"], res.Counts["packages"]
	if l["created"] != 4 || l["username_taken"] != 1 || l["mac_taken"] != 1 || l["no_bouquets"] != 1 || l["mag"] != 1 || l["restream"] != 1 ||
		l["for_operator"] != 1 || p["created"] != 3 || p["merged"] != 0 || p["renamed"] != 1 || p["bouquets_missing"] != 2 || p["disabled_no_bouquets"] != 1 {
		t.Fatalf("import %v", res.Counts)
	}
	// what a line lost in the move is named in the report
	var lost []string
	for _, it := range res.Items {
		if it.What == "settings_dropped" || it.What == "extra_boxes" {
			lost = append(lost, it.Name+": "+it.Detail)
		}
	}
	if l["settings_dropped"] != 1 || l["extra_boxes"] != 1 || strings.Join(lost, "; ") != "xuitl-one: forced country DE; xuitl-box: 00:1A:79:00:00:33" {
		t.Fatalf("left out: %v %v", l, lost)
	}
	// only the lines created were hashed
	if hashed.Load() != 4 || count(`SELECT count(*) FROM users WHERE username LIKE 'xuitl-%' AND password LIKE 'hash:pass%'`) != 4 {
		t.Fatalf("%d hashed", hashed.Load())
	}
	// a package whose bouquets are all missing is off: lines made from it would see every channel
	if n := count(`SELECT count(*) FROM packages WHERE name = 'XUI Lines Test Empty' AND NOT enabled`); n != 1 {
		t.Fatal("empty package enabled")
	}
	// the panel's defaults; a restream line without a package
	if n := count(`SELECT count(*) FROM users WHERE username = 'xuitl-one' AND adult_mode = 'hide' AND lang_preference = 'de' AND notes = 'shop A' AND admin_notes = 'Imported'`); n != 1 {
		t.Fatal("adult mode or language")
	}
	if n := count(`SELECT count(*) FROM users WHERE username = 'xuitl-restream' AND kind = 'restream' AND package_id IS NULL`); n != 1 {
		t.Fatal("restream line")
	}
	// line one: package, both bouquets, ISP lock, created date, no owner, no credits booked
	var pkgName, isp string
	var asn int64
	var lock bool
	var made time.Time
	var owner *int64
	if err := pool.QueryRow(ctx, `SELECT p.name, u.isp_lock, u.isp_asn, u.isp_name, u.created_at, u.owner_id FROM users u JOIN packages p ON p.id = u.package_id
		WHERE u.username = 'xuitl-one'`).Scan(&pkgName, &lock, &asn, &isp, &made, &owner); err != nil {
		t.Fatal(err)
	}
	if pkgName != "XUI Lines Test Month" || !lock || asn != 64500 || isp != "Example ISP" || !made.Equal(created) || owner != nil {
		t.Fatalf("line one: %s %v %d %s %v %v", pkgName, lock, asn, isp, made, owner)
	}
	if n := count(`SELECT count(*) FROM user_bouquets ub JOIN users u ON u.id = ub.user_id WHERE u.username = 'xuitl-one'`); n != 2 {
		t.Fatalf("line one has %d bouquets", n)
	}
	// the trial line has the trial package, the box its MAC and model
	if n := count(`SELECT count(*) FROM users u JOIN packages p ON p.id = u.package_id WHERE u.username = 'xuitl-trial' AND p.name = 'XUI Lines Test Month Trial (XUI)' AND p.is_trial AND p.trial_hours = 24 AND u.status = 'disabled'`); n != 1 {
		t.Fatal("trial line")
	}
	if n := count(`SELECT count(*) FROM stb_devices d JOIN users u ON u.id = d.user_id WHERE u.username = 'xuitl-box' AND u.kind = 'mag' AND d.mac = '00:1A:79:00:00:03' AND d.model = 'MAG250'`); n != 1 {
		t.Fatal("MAG box")
	}
	// a second run: everything there
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["lines"]["already"] != 4 || res.Counts["packages"]["already"] != 3 || res.Counts["lines"]["created"] != 0 || hashed.Load() != 4 {
		t.Fatalf("second run %v", res.Counts)
	}

	// the day of the move: XUI renewed line one (new expiry, password and
	// connections), enabled the trial line and moved it to the kids bouquet,
	// deleted the restream line. Here the operator gave line one 4
	// connections and the trial line 5 meanwhile: XUI changed the first, not the second.
	c.OpenPassword = func(s string) (string, error) { return "pass" + strings.TrimPrefix(s, "e"), nil }
	if _, err := pool.Exec(ctx, `UPDATE users SET max_connections = CASE username WHEN 'xuitl-one' THEN 4 ELSE 5 END WHERE username IN ('xuitl-one', 'xuitl-trial')`); err != nil {
		t.Fatal(err)
	}
	// line one got an add-on here meanwhile, paid to the end it had
	if _, err := pool.Exec(ctx, `WITH a AS (INSERT INTO packages (name, duration_days, credits, enabled, is_addon) VALUES ('XUI Lines Test Add-on', 30, 10, true, true) RETURNING id)
		INSERT INTO line_addons (user_id, addon_id) SELECT u.id, a.id FROM users u, a WHERE u.username = 'xuitl-one'`); err != nil {
		t.Fatal(err)
	}
	exp2 := exp.AddDate(1, 0, 0)
	c.Lines = slices.Clone(c.Lines[:6])
	c.Lines[0].ExpDate, c.Lines[0].Password, c.Lines[0].PasswordEnc, c.Lines[0].MaxConnections = &exp2, "pass1b", "e1b", 3
	c.Lines[1].Status, c.Lines[1].Bouquets = "active", []int{2}
	for range 2 { // the second time nothing changed
		if res, err = s.ImportXUICatalog(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if l := res.Counts["lines"]; l["changed"] != 0 || l["already"] != 3 || l["gone"] != 1 || hashed.Load() != 5 {
		t.Fatalf("fourth run %v, %d hashed", res.Counts["lines"], hashed.Load())
	}
	runs, err := s.XUIImportRuns(ctx, 2)
	if err != nil || len(runs) != 2 || runs[1].Counts["lines"]["changed"] != 2 || runs[1].Counts["lines"]["already"] != 1 || runs[1].Counts["lines"]["gone"] != 1 {
		t.Fatalf("third run %v %+v", err, runs)
	}
	run, err := s.XUIImportRun(ctx, runs[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]string{}
	for _, it := range run.Items {
		if it.Section == "lines" {
			items[it.What+" "+it.Name] = it.Detail
		}
	}
	if items["changed xuitl-one"] != "password, expiry, connections" || items["changed xuitl-trial"] != "status, bouquets" || items["gone xuitl-restream"] != "" ||
		len(items) != 6 { // and the three skipped
		t.Fatalf("items %v", items)
	}
	if n := count(`SELECT count(*) FROM users WHERE username = 'xuitl-one' AND password = 'hash:pass1b' AND password_enc = 'e1b' AND exp_date = $1 AND max_connections = 3`, exp2); n != 1 {
		t.Fatal("line one not renewed")
	}
	// the end that came with the import is not the add-on's: it ends where it was paid to
	if n := count(`SELECT count(*) FROM line_addons la JOIN users u ON u.id = la.user_id WHERE u.username = 'xuitl-one' AND la.ends_at = $1`, exp); n != 1 {
		t.Fatal("the add-on of line one followed the imported end")
	}
	if n := count(`SELECT count(*) FROM users WHERE username = 'xuitl-trial' AND max_connections = 5`); n != 1 {
		t.Fatal("the operator's change was overwritten")
	}
	if n := count(`SELECT count(*) FROM users u JOIN user_bouquets ub ON ub.user_id = u.id JOIN bouquets b ON b.id = ub.bouquet_id
		WHERE u.username = 'xuitl-trial' AND u.status = 'active' AND b.name = 'XUI Lines Test Kids'`); n != 1 || count(`SELECT count(*) FROM user_bouquets ub JOIN users u ON u.id = ub.user_id WHERE u.username = 'xuitl-trial'`) != 1 {
		t.Fatal("trial line not updated")
	}
	if n := count(`SELECT count(*) FROM users WHERE username = 'xuitl-restream'`); n != 1 {
		t.Fatal("a line XUI deleted was deleted here")
	}
	// a line that does not move now (no bouquet here) is not gone from XUI
	c.LineIDs = []int64{1, 2, 3, 4, 5, 6, 7}
	if res, err = s.ImportXUICatalog(ctx, c); err != nil || res.Counts["lines"]["gone"] != 0 {
		t.Fatalf("lines skipped by the mapping counted gone: %v %v", err, res.Counts["lines"])
	}

	// XUI turned the trial line into a paid one, moved the box to a package
	// not imported yet and changed line one's password again. A dry run
	// counts it and hashes nothing.
	c.Lines[1].Trial = false
	c.Lines[2].PackageXUIID = 3
	c.Lines[0].Password, c.Lines[0].PasswordEnc = "pass1c", "e1c"
	c.DryRun = true
	if res, err = s.ImportXUICatalog(ctx, c); err != nil || res.Counts["lines"]["changed"] != 2 || hashed.Load() != 5 {
		t.Fatalf("dry run: %v %v, %d hashed", err, res.Counts["lines"], hashed.Load())
	}
	c.DryRun = false
	if res, err = s.ImportXUICatalog(ctx, c); err != nil || res.Counts["lines"]["changed"] != 2 || hashed.Load() != 6 {
		t.Fatalf("trial to paid: %v %v, %d hashed", err, res.Counts["lines"], hashed.Load())
	}
	if n := count(`SELECT count(*) FROM users u JOIN packages p ON p.id = u.package_id WHERE u.username = 'xuitl-trial' AND NOT u.is_trial AND p.name = 'XUI Lines Test Month'`); n != 1 {
		t.Fatal("the paid line kept the trial package")
	}
	// a line with a bouquet not imported here: the operator's bouquets stay
	c.Lines[2].Bouquets = []int{1, 77}
	if res, err = s.ImportXUICatalog(ctx, c); err != nil || res.Counts["lines"]["changed"] != 0 {
		t.Fatalf("bouquet 77: %v %v", err, res.Counts["lines"])
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_bouquets (user_id, bouquet_id) SELECT u.id, b.id FROM users u, bouquets b
		WHERE u.username = 'xuitl-box' AND b.name = 'XUI Lines Test Kids'`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if res, err = s.ImportXUICatalog(ctx, c); err != nil || res.Counts["lines"]["changed"] != 0 {
			t.Fatalf("bouquet 77 again: %v %v", err, res.Counts["lines"])
		}
	}
	if n := count(`SELECT count(*) FROM user_bouquets ub JOIN users u ON u.id = ub.user_id WHERE u.username = 'xuitl-box'`); n != 2 {
		t.Fatalf("the operator's bouquet was taken: %d", n)
	}
	// the package is imported later: the box takes it then
	c.Packages = append(c.Packages, XUIPackage{XUIID: 3, Name: "XUI Lines Test Later", DurationDays: 30, Enabled: true, Bouquets: []int{1}})
	if res, err = s.ImportXUICatalog(ctx, c); err != nil || res.Counts["lines"]["changed"] != 1 {
		t.Fatalf("package imported later: %v %v", err, res.Counts["lines"])
	}
	if n := count(`SELECT count(*) FROM users u JOIN packages p ON p.id = u.package_id WHERE u.username = 'xuitl-box' AND p.name = 'XUI Lines Test Later'`); n != 1 {
		t.Fatal("the box did not take the package imported later")
	}
}
