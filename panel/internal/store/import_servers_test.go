package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestImportStreamServers (#132): an import's server ids name 2.0 stream
// servers. The enrolled ones become a live channel's server list (in order,
// the catch-up server its timeshift server), the others are dropped; an
// import that names none leaves a channel's list as it is; a VOD stream
// gets none. Catch-up follows the channel's recording settings.
func TestImportStreamServers(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	tag := words.Digits(8)
	src := func(n string) string { return "http://lists-" + tag + ".example/" + n + ".ts" }
	server := func(name, status string) int {
		t.Helper()
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, status) VALUES ($1, $2) RETURNING id`, name+"-"+tag, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a1, a2 := server("active-1", "active"), server("active-2", "active")
	pending, cancelled := server("pending", "pending"), server("cancelled", "cancelled")
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM streams WHERE source_url LIKE $1`, "http://lists-"+tag+".example/%")
		_, _ = pool.Exec(bg, `DELETE FROM categories WHERE name = $1`, "Lists "+tag)
		_, _ = pool.Exec(bg, `DELETE FROM engine_servers WHERE id = ANY($1)`, []int{a1, a2, pending, cancelled})
	})
	list := func(id int64) ([]int, int) {
		t.Helper()
		var servers []int32
		var ts *int32
		if err := pool.QueryRow(ctx, `SELECT COALESCE((SELECT array_agg(server_id ORDER BY position) FROM engine_channel_servers WHERE stream_id = $1), '{}'),
			(SELECT timeshift_server FROM engine_channels WHERE stream_id = $1)`, id).Scan(&servers, &ts); err != nil {
			t.Fatal(err)
		}
		out := []int{}
		for _, v := range servers {
			out = append(out, int(v))
		}
		if ts == nil {
			return out, 0
		}
		return out, int(*ts)
	}
	days := func(id int64) int {
		t.Helper()
		var d int
		if err := pool.QueryRow(ctx, `SELECT archive_days FROM streams WHERE id = $1`, id).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}

	res, err := s.Import(ctx, []ImportEntry{
		// enrolled servers in the given order, the others dropped; the catch-up server is one of them
		{Name: "Lists A", Group: "Lists " + tag, Type: "live", URL: src("a"),
			Delivery: &ImportDelivery{ServerIDs: []int{a2, pending, 999999, a1, a2}, ArchiveDays: 3, ArchiveServerID: a1}},
		// none enrolled: no list (every server carries it)
		{Name: "Lists B", Group: "Lists " + tag, Type: "live", URL: src("b"), Delivery: &ImportDelivery{ServerIDs: []int{pending, cancelled}, RunMode: RunLive}},
		// the options' servers; a catch-up server that is not in the list is dropped
		{Name: "Lists C", Group: "Lists " + tag, Type: "live", URL: src("c"), Delivery: &ImportDelivery{ServerIDs: []int{a1}, ArchiveDays: 1, ArchiveServerID: a2, RunMode: RunStopped}},
		// a VOD stream plays from its source: no servers
		{Name: "Lists Film", Group: "Lists " + tag, Type: "vod", URL: "http://lists-" + tag + ".example/film.mp4", Delivery: &ImportDelivery{Direct: true, ServerIDs: []int{a1}, RunMode: RunLive}},
	}, ImportOptions{})
	if err != nil || res.Created != 4 {
		t.Fatalf("import: %+v %v", res, err)
	}
	a, b, c, film := res.CreatedIDs[0], res.CreatedIDs[1], res.CreatedIDs[2], res.CreatedIDs[3]
	if l, ts := list(a); !slices.Equal(l, []int{a2, a1}) || ts != a1 || days(a) != 3 {
		t.Fatalf("A: servers %v timeshift %d days %d", l, ts, days(a))
	}
	// their modes: what records is Live anyway, a film has none
	for id, want := range map[int64]string{a: RunLive, b: RunLive, c: RunStopped, film: ""} {
		if x, err := s.StreamByID(ctx, id); err != nil || x.RunMode != want || x.EngineOptions.KeepRunning != (id == b) {
			t.Fatalf("%s: mode %q keep %v %v, want %q", x.Name, x.RunMode, x.EngineOptions.KeepRunning, err, want)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM engine_channels WHERE stream_id = $1`, b).Scan(&n); err != nil || n != 0 {
		t.Fatalf("B: %d engine_channels rows (%v), want none", n, err)
	}
	if l, ts := list(c); !slices.Equal(l, []int{a1}) || ts != 0 {
		t.Fatalf("C: servers %v timeshift %d", l, ts)
	}
	if l, _ := list(film); len(l) != 0 {
		t.Fatalf("film: servers %v", l)
	}
	if f, err := s.StreamByID(ctx, film); err != nil || !f.Delivery.Direct || f.ArchiveDays != 0 {
		t.Fatalf("film: %+v %v", f, err)
	}

	// set on the Servers card: a2 holds the source, a1 pulls from it, a thumbnail server
	if _, err := pool.Exec(ctx, `UPDATE engine_channel_servers SET is_source = (server_id = $2), parent_id = CASE WHEN server_id = $3 THEN $2::int END WHERE stream_id = $1`, a, a2, a1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE engine_channels SET thumbnail_server = $2 WHERE stream_id = $1`, a, a1); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SetChannelStreamServers(ctx, a, []int{a1, a2}); err != nil || !ok {
		t.Fatalf("A reordered: %v %v", ok, err)
	}
	var srcID, parent, thumb int
	if err := pool.QueryRow(ctx, `SELECT (SELECT server_id FROM engine_channel_servers WHERE stream_id = $1 AND is_source),
		(SELECT COALESCE(parent_id, 0) FROM engine_channel_servers WHERE stream_id = $1 AND server_id = $2),
		(SELECT COALESCE(thumbnail_server, 0) FROM engine_channels WHERE stream_id = $1)`, a, a1).Scan(&srcID, &parent, &thumb); err != nil ||
		srcID != a2 || parent != a2 || thumb != a1 {
		t.Fatalf("A's settings after a new order: source %d parent %d thumbnail %d %v", srcID, parent, thumb, err)
	}
	if l, _ := list(a); !slices.Equal(l, []int{a1, a2}) {
		t.Fatalf("A reordered: %v", l)
	}

	// the playlist again: everything the import does not set stays
	if _, err := s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{
		{ID: a, URL: src("a"), Delivery: &ImportDelivery{ServerIDs: []int{a2}}},
	}}); err != nil {
		t.Fatal(err)
	}
	if l, ts := list(a); !slices.Equal(l, []int{a1, a2}) || ts != a1 || days(a) != 3 {
		t.Fatalf("A after a plain update: servers %v timeshift %d days %d", l, ts, days(a))
	}
	// only the servers: the catch-up and its server stay
	if _, err := s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{
		{ID: a, URL: src("a"), SetServers: true, Delivery: &ImportDelivery{ServerIDs: []int{a2, a1}}},
	}}); err != nil {
		t.Fatal(err)
	}
	if l, ts := list(a); !slices.Equal(l, []int{a2, a1}) || ts != a1 || days(a) != 3 {
		t.Fatalf("A with new servers: servers %v timeshift %d days %d", l, ts, days(a))
	}

	// set on purpose: A gets a new list (its timeshift server is not in it: gone), B none named
	// enrolled (unchanged), C catch-up off
	up, err := s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{
		{ID: a, URL: src("a"), SetServers: true, SetArchive: true, Delivery: &ImportDelivery{ServerIDs: []int{a2}, ArchiveDays: 3}},
		{ID: b, URL: src("b"), SetServers: true, SetArchive: true, Delivery: &ImportDelivery{ServerIDs: []int{cancelled}}},
		{ID: c, URL: src("c"), SetServers: true, SetArchive: true, Delivery: &ImportDelivery{}},
	}})
	if err != nil || up.Updated != 3 || len(up.UpdatedIDs) != 3 {
		t.Fatalf("update: %+v %v", up, err)
	}
	if l, ts := list(a); !slices.Equal(l, []int{a2}) || ts != 0 {
		t.Fatalf("A after update: servers %v timeshift %d", l, ts)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(thumbnail_server, 0) FROM engine_channels WHERE stream_id = $1`, a).Scan(&thumb); err != nil || thumb != 0 {
		t.Fatalf("A's thumbnail server that left the list: %d %v", thumb, err)
	}
	if l, _ := list(b); len(l) != 0 {
		t.Fatalf("B after update: servers %v", l)
	}
	if l, _ := list(c); !slices.Equal(l, []int{a1}) || days(c) != 0 {
		t.Fatalf("C after update: servers %v days %d", l, days(c))
	}

	// Allow Recording off (#114): an import that refreshes the channel gives it no catch-up
	off := DefaultChannelOptions()
	off.AllowRecording = false
	if _, err := s.UpdateStream(ctx, b, StreamPatch{EngineOptions: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{
		{ID: b, URL: src("b"), SetArchive: true, Delivery: &ImportDelivery{ArchiveDays: 5}},
	}}); err != nil {
		t.Fatal(err)
	}
	if d := days(b); d != 0 {
		t.Fatalf("B without recording after an import with catch-up: %d days", d)
	}

	// the API's server_ids of a single channel
	if ok, err := s.SetChannelStreamServers(ctx, b, []int{pending}); err != nil || ok {
		t.Fatalf("B, none enrolled: %v %v", ok, err)
	}
	if ok, err := s.SetChannelStreamServers(ctx, b, []int{a1, a2}); err != nil || !ok {
		t.Fatalf("B: %v %v", ok, err)
	}
	if l, _ := list(b); !slices.Equal(l, []int{a1, a2}) {
		t.Fatalf("B after SetChannelStreamServers: %v", l)
	}

	// a channel fed by the operator's own encoder: an import that names it
	// leaves its source, and its servers, which are where the encoder sends to
	if _, err := pool.Exec(ctx, `UPDATE streams SET source_url = 'ingest:srt' WHERE id = $1`, b); err != nil {
		t.Fatal(err)
	}
	up, err = s.Import(ctx, nil, ImportOptions{Updates: []ImportUpdate{
		{ID: b, URL: src("b2"), Name: "Other", SetServers: true, Delivery: &ImportDelivery{ServerIDs: []int{a2}}},
	}})
	if err != nil || up.Updated != 0 {
		t.Fatalf("an import over an own encoder: %+v %v", up, err)
	}
	if st, err := s.StreamByID(ctx, b); err != nil || st.SourceURL != "ingest:srt" || st.Name == "Other" {
		t.Fatalf("the channel of an own encoder after an import: %+v %v", st, err)
	}
	if l, _ := list(b); !slices.Equal(l, []int{a1, a2}) {
		t.Fatalf("the servers of an own encoder after an import: %v", l)
	}
}
