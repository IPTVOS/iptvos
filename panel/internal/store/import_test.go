package store

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestImportSourceHeaders: a playlist's user agent / referer reach the
// channel, and a re-import refreshes them only when the playlist has one.
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestImportSourceHeaders(t *testing.T) {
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
	s := New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE source_url LIKE 'http://hdr-test.example/%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name = 'Header test'`)
	}
	clean()
	defer clean()

	res, err := s.Import(ctx, []ImportEntry{
		{Name: "Header One", Group: "Header test", Type: "live", URL: "http://hdr-test.example/1.ts", UserAgent: "Agent/1", Referer: "https://ref.example/", EPGShift: -90},
		{Name: "Header Two", Group: "Header test", Type: "live", URL: "http://hdr-test.example/2.ts"},
	}, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 2 {
		t.Fatalf("created %d", res.Created)
	}
	one, err := s.StreamByID(ctx, res.CreatedIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if one.SourceUserAgent != "Agent/1" || one.SourceReferer != "https://ref.example/" {
		t.Fatalf("headers %q %q", one.SourceUserAgent, one.SourceReferer)
	}
	if one.EPGOffset != -90 {
		t.Fatalf("epg offset %d (tvg-shift)", one.EPGOffset)
	}
	two, err := s.StreamByID(ctx, res.CreatedIDs[1])
	if err != nil {
		t.Fatal(err)
	}
	if two.SourceUserAgent != "" || two.SourceReferer != "" {
		t.Fatalf("headers without a playlist value: %q %q", two.SourceUserAgent, two.SourceReferer)
	}

	// re-import: a new user agent replaces the old one, an empty referer keeps it
	if _, err := s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{
		{ID: one.ID, URL: "http://hdr-test.example/1b.ts", UserAgent: "Agent/2"},
	}}); err != nil {
		t.Fatal(err)
	}
	one, err = s.StreamByID(ctx, one.ID)
	if err != nil {
		t.Fatal(err)
	}
	if one.SourceURL != "http://hdr-test.example/1b.ts" || one.SourceUserAgent != "Agent/2" || one.SourceReferer != "https://ref.example/" {
		t.Fatalf("after update: %q %q %q", one.SourceURL, one.SourceUserAgent, one.SourceReferer)
	}

	// the source moved to another host: the old one's headers do not go with it
	const moved = "http://hdr-test.example:8080/1c.ts"
	if _, err := s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{{ID: one.ID, URL: moved, UserAgent: "Agent/3"}}}); err != nil {
		t.Fatal(err)
	}
	if one, err = s.StreamByID(ctx, one.ID); err != nil || one.SourceUserAgent != "Agent/3" || one.SourceReferer != "" {
		t.Fatalf("after a move: %q %q %v", one.SourceUserAgent, one.SourceReferer, err)
	}

	// the EPG id: an empty one is filled, another only replaced on purpose
	for _, x := range []struct {
		u    ImportUpdate
		want string
	}{
		{ImportUpdate{TvgID: "one.de"}, "one.de"}, {ImportUpdate{TvgID: "other.de"}, "one.de"}, {ImportUpdate{}, "one.de"},
		{ImportUpdate{TvgID: "other.de", SetTvgID: true}, "other.de"},
	} {
		x.u.ID, x.u.URL = one.ID, moved
		if _, err := s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{x.u}}); err != nil {
			t.Fatal(err)
		}
		if one, err = s.StreamByID(ctx, one.ID); err != nil || one.EPGChannelID != x.want {
			t.Fatalf("EPG id after %+v: %q %v", x.u, one.EPGChannelID, err)
		}
	}

	// backups: in order, not twice, not the main source, ten at most
	b := func(n int) ImportBackup {
		return ImportBackup{ID: one.ID, URL: "http://hdr-test.example/b" + strconv.Itoa(n) + ".ts"}
	}
	res, err = s.Import(ctx, nil, ImportOptions{Backups: []ImportBackup{b(2), b(1), b(2), {ID: one.ID, URL: moved}}})
	if err != nil || res.Backups != 2 || res.Skipped != 2 {
		t.Fatalf("backups: %+v %v", res, err)
	}
	more := []ImportBackup{}
	for n := 1; n <= 12; n++ {
		more = append(more, b(n))
	}
	if res, err = s.Import(ctx, nil, ImportOptions{Backups: more}); err != nil || res.Backups != 8 {
		t.Fatalf("more backups: %+v %v", res, err)
	}
	if l, err := s.StreamSources(ctx, one.ID); err != nil || len(l) != 10 || l[0].URL != b(2).URL || l[1].URL != b(1).URL || l[2].URL != b(3).URL || l[9].URL != b(10).URL {
		t.Fatalf("backup list: %+v %v", l, err)
	}

	// a backup that becomes the main source leaves the backups, by an import
	// and by an edit; the others keep their order
	if _, err := s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{{ID: one.ID, URL: b(1).URL}}}); err != nil {
		t.Fatal(err)
	}
	if l, err := s.StreamSources(ctx, one.ID); err != nil || len(l) != 9 || l[0].URL != b(2).URL || l[1].URL != b(3).URL {
		t.Fatalf("backups after the import made one the main source: %+v %v", l, err)
	}
	main := b(3).URL
	if _, err := s.UpdateStream(ctx, one.ID, StreamPatch{SourceURL: &main}); err != nil {
		t.Fatal(err)
	}
	if l, err := s.StreamSources(ctx, one.ID); err != nil || len(l) != 8 || l[0].URL != b(2).URL || l[1].URL != b(4).URL {
		t.Fatalf("backups after the edit made one the main source: %+v %v", l, err)
	}

	// the channel editor clears them
	empty := ""
	if _, err := s.UpdateStream(ctx, one.ID, StreamPatch{SourceUserAgent: &empty, SourceReferer: &empty}); err != nil {
		t.Fatal(err)
	}
	one, err = s.StreamByID(ctx, one.ID)
	if err != nil {
		t.Fatal(err)
	}
	if one.SourceUserAgent != "" || one.SourceReferer != "" {
		t.Fatalf("after clearing: %q %q", one.SourceUserAgent, one.SourceReferer)
	}
}

// TestImportAdultByType: an adult group flags the category of its type only,
// not a category of the other type with the same name.
func TestImportAdultByType(t *testing.T) {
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
	s := New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE source_url LIKE 'http://adult-test.example/%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name = 'Adult type test'`)
	}
	clean()
	defer clean()
	if _, err := s.Import(ctx, []ImportEntry{
		{Name: "Film", Group: "Adult type test", Type: "vod", URL: "http://adult-test.example/1.mp4"},
	}, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(ctx, []ImportEntry{
		{Name: "Channel", Group: "Adult type test", Type: "live", URL: "http://adult-test.example/2.ts"},
	}, ImportOptions{AdultGroups: map[CategoryRef]bool{{Name: "Adult type test", Type: "live"}: true}}); err != nil {
		t.Fatal(err)
	}
	adult := map[string]bool{}
	rows, err := pool.Query(ctx, `SELECT category_type, is_adult FROM categories WHERE name = 'Adult type test'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var typ string
		var a bool
		if err := rows.Scan(&typ, &a); err != nil {
			t.Fatal(err)
		}
		adult[typ] = a
	}
	rows.Close()
	if !adult["live"] || adult["vod"] {
		t.Fatalf("adult flags %v", adult)
	}
}

// TestMoveToSeriesHelpers: DeleteVODStreams leaves live channels alone, and
// CopyCategoryBouquets puts a category into the bouquets of another.
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestMoveToSeriesHelpers(t *testing.T) {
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
	s := New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE source_url LIKE 'http://move-test.example/%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE name = 'Move test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name LIKE 'Move test%'`)
	}
	clean()
	defer clean()
	res, err := s.Import(ctx, []ImportEntry{
		{Name: "Move Show S01 E01", Group: "Move test", Type: "vod", URL: "http://move-test.example/movie/1.mp4"},
		{Name: "Move Live", Group: "Move test", Type: "live", URL: "http://move-test.example/2.ts"},
	}, ImportOptions{Bouquets: map[string][]CategoryRef{"Move test": {{Name: "Move test", Type: "vod"}}}})
	if err != nil || res.Created != 2 {
		t.Fatalf("import %+v %v", res, err)
	}
	if n, err := s.DeleteVODStreams(ctx, res.CreatedIDs); err != nil || n != 1 {
		t.Fatalf("deleted %d %v", n, err)
	}
	if _, err := s.StreamByID(ctx, res.CreatedIDs[1]); err != nil {
		t.Fatalf("the live channel went too: %v", err)
	}
	var from, to, n int
	if err := pool.QueryRow(ctx, `SELECT id FROM categories WHERE name = 'Move test' AND category_type = 'vod'`).Scan(&from); err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateCategory(ctx, "Move test series", "series", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	to = c.ID
	for range 2 { // twice: no duplicate
		if err := s.CopyCategoryBouquets(ctx, from, to); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM bouquet_categories bc JOIN bouquets b ON b.id = bc.bouquet_id WHERE b.name = 'Move test' AND bc.category_id = $1`, to).Scan(&n); err != nil || n != 1 {
		t.Fatalf("series category in %d bouquets (%v)", n, err)
	}
}

// TestImportNameSync: an import from a provider with title sync writes the
// flag on the new channels; without a provider it stays off; CreateStream
// (one entry added from the provider page) does the same.
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestImportNameSync(t *testing.T) {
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
	s := New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE source_url LIKE 'http://sync-test.example/%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name = 'Sync test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM providers WHERE name = 'sync-test'`)
	}
	clean()
	defer clean()

	name, host := "sync-test", "sync-test.example.invalid"
	p, err := s.CreateProvider(ctx, ProviderInput{Name: &name, Host: &host})
	if err != nil {
		t.Fatal(err)
	}
	flag := func(id int64) bool {
		st, err := s.StreamByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return st.NameSync
	}
	res, err := s.Import(ctx, []ImportEntry{
		{Name: "Sync One", Group: "Sync test", Type: "live", URL: "http://sync-test.example/1.ts"},
	}, ImportOptions{ProviderID: &p.ID, NameSync: true})
	if err != nil || res.Created != 1 {
		t.Fatalf("import with provider: %v %+v", err, res)
	}
	if !flag(res.CreatedIDs[0]) {
		t.Fatal("title sync not set on a provider import")
	}
	res, err = s.Import(ctx, []ImportEntry{
		{Name: "Sync Two", Group: "Sync test", Type: "live", URL: "http://sync-test.example/2.ts"},
	}, ImportOptions{NameSync: true})
	if err != nil || res.Created != 1 {
		t.Fatalf("import without provider: %v %+v", err, res)
	}
	if flag(res.CreatedIDs[0]) {
		t.Fatal("title sync set without a provider")
	}
	res, err = s.Import(ctx, []ImportEntry{
		{Name: "Sync Three", Group: "Sync test", Type: "live", URL: "http://sync-test.example/3.ts"},
	}, ImportOptions{ProviderID: &p.ID})
	if err != nil || res.Created != 1 {
		t.Fatalf("import without sync: %v %+v", err, res)
	}
	if flag(res.CreatedIDs[0]) {
		t.Fatal("title sync set although not asked for")
	}
	st, err := s.CreateStream(ctx, NewStream{Name: "Sync Four", Slug: "sync-test-four", SourceURL: "http://sync-test.example/4.ts", StreamType: "live", ProviderID: &p.ID, NameSync: true})
	if err != nil {
		t.Fatal(err)
	}
	if !flag(st.ID) {
		t.Fatal("title sync not set on a single add")
	}
}
