package admin

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/config"
)

const updatePlaylist = `#EXTM3U
#EXTINF:-1 tvg-id="list.one" group-title="News",Demo One
http://new.example/live/u/p/1.ts
#EXTINF:-1 tvg-id="list.two" group-title="News",Demo Two
http://new.example/live/u/p/2.ts
`

// TestImportUpdatesExisting: a playlist imported again changes an existing
// channel's source and nothing else, and needs no stream server for that;
// what the import sets on purpose is taken over; an entry can become a
// channel's backup.
func TestImportUpdatesExisting(t *testing.T) {
	r := newSourceRig(t, updatePlaylist)
	one, two := r.channel("one", "http://old.example/live/u/p/1.ts"), r.channel("two", "http://old.example/live/u/p/2.ts")
	db := r.st.Pool()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(r.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var servers [2]int
	for i := range servers {
		if err := db.QueryRow(r.ctx, `INSERT INTO engine_servers (name, status) VALUES ($1, 'active') RETURNING id`, string(rune('a'+i))+"-"+r.tag).Scan(&servers[i]); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { exec(`DELETE FROM engine_servers WHERE id = ANY($1)`, servers[:]) })
	exec(`UPDATE streams SET name = 'Demo One', provider_id = $2, archive_days = 7, epg_channel_id = 'my.one' WHERE id = $1`, one, r.prov)
	exec(`UPDATE streams SET name = 'Demo Two' WHERE id = $1`, two)
	exec(`INSERT INTO engine_channels (stream_id, timeshift_server) VALUES ($1, $2)`, one, servers[1])
	exec(`INSERT INTO engine_channel_servers (stream_id, server_id, position) VALUES ($1, $2, 0), ($1, $3, 1)`, one, servers[0], servers[1])

	type state struct {
		url, epg string
		days     int
		servers  []int32
		backups  int
	}
	expect := func(what string, id int64, want state) {
		t.Helper()
		var got state
		if err := db.QueryRow(r.ctx, `SELECT source_url, epg_channel_id, archive_days,
			COALESCE((SELECT array_agg(server_id ORDER BY position) FROM engine_channel_servers WHERE stream_id = s.id), '{}'),
			(SELECT count(*) FROM stream_sources WHERE stream_id = s.id) FROM streams s WHERE id = $1`, id).
			Scan(&got.url, &got.epg, &got.days, &got.servers, &got.backups); err != nil {
			t.Fatal(err)
		}
		if got.url != want.url || got.epg != want.epg || got.days != want.days || got.backups != want.backups || !slices.Equal(got.servers, want.servers) {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}
	run := func(body map[string]any, dup string) (int, string) {
		t.Helper()
		body["provider_id"] = r.prov
		body["mapping"] = []map[string]any{{"name": "News", "type": "live", "target_name": "News " + r.tag, "duplicates": dup}}
		return r.call("POST", 0, body, r.h.importRun)
	}
	t.Cleanup(func() { exec(`DELETE FROM categories WHERE name = $1`, "News "+r.tag) })
	a, b := int32(servers[0]), int32(servers[1])

	if code, body := run(map[string]any{}, "backup"); code != 200 {
		t.Fatalf("as backups: %d %s", code, body)
	}
	expect("one with a backup", one, state{"http://old.example/live/u/p/1.ts", "my.one", 7, []int32{a, b}, 1})
	// the backup that becomes the main source leaves the backups, another one stays
	exec(`INSERT INTO stream_sources (stream_id, sort_order, source_url) VALUES ($1, 1, 'http://spare.example/1.ts')`, one)
	headers := func(what, set string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRow(r.ctx, `SELECT count(*) FROM streams, jsonb_object_keys(source_headers) WHERE id = $1`, one).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d request headers, want %d (%v)", what, n, want, err)
		}
		exec(`UPDATE streams SET source_headers = $2 WHERE id = $1`, one, set)
	}
	headers("before the import", `{"Cookie":"a=1"}`, 1)
	if code, body := run(map[string]any{}, "update"); code != 200 {
		t.Fatalf("a plain update: %d %s", code, body)
	}
	headers("a source on another host does not get the old one's", `{"Cookie":"b=2"}`, 0)
	expect("one keeps its settings", one, state{"http://new.example/live/u/p/1.ts", "my.one", 7, []int32{a, b}, 1})
	expect("two's empty EPG id is filled", two, state{"http://new.example/live/u/p/2.ts", "list.two", 0, nil, 0})

	if code, _ := run(map[string]any{"update_servers": true}, "update"); code != 400 {
		t.Errorf("servers to set, none named: %d", code)
	}
	if code, _ := run(map[string]any{}, "add"); code != 400 {
		t.Errorf("new live channels without a server: %d", code)
	}
	if code, body := run(map[string]any{"update_servers": true, "update_archive": true, "update_epg": true, "server_ids": servers[1:], "archive_days": 2}, "update"); code != 200 {
		t.Fatalf("set on purpose: %d %s", code, body)
	}
	headers("a source on the same host keeps them", `{}`, 1)
	expect("one takes what is set", one, state{"http://new.example/live/u/p/1.ts", "list.one", 2, []int32{b}, 1})
}

// TestImportUpdateProvider: a playlist without a provider moves a channel to
// another host: the old provider's login limit and settings are not the new
// source's. On the same host the provider stays.
func TestImportUpdateProvider(t *testing.T) {
	r := newSourceRig(t, updatePlaylist)
	one, two := r.channel("one", "http://old.example/live/u/p/1.ts"), r.channel("two", "http://new.example/live/u0/p0/2.ts")
	db := r.st.Pool()
	for id, name := range map[int64]string{one: "Demo One", two: "Demo Two"} {
		if _, err := db.Exec(r.ctx, `UPDATE streams SET name = $2, provider_id = $3, name_sync = true WHERE id = $1`, id, name, r.prov); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = db.Exec(r.ctx, `DELETE FROM categories WHERE name = $1`, "News "+r.tag) })
	r.h.cfg = &config.Config{DataDir: t.TempDir()}
	const file = "0123456789abcdef0123456789abcdef"
	if err := errors.Join(os.MkdirAll(r.h.importDir(), 0o700), os.WriteFile(filepath.Join(r.h.importDir(), file+".m3u"), []byte(updatePlaylist), 0o600)); err != nil {
		t.Fatal(err)
	}
	if code, body := r.call("POST", 0, map[string]any{"url": uploadPrefix + file,
		"mapping": []map[string]any{{"name": "News", "type": "live", "target_name": "News " + r.tag, "duplicates": "update"}}}, r.h.importRun); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	for id, want := range map[int64]*int64{one: nil, two: &r.prov} {
		var url string
		var got *int64
		var sync bool
		if err := db.QueryRow(r.ctx, `SELECT source_url, provider_id, name_sync FROM streams WHERE id = $1`, id).Scan(&url, &got, &sync); err != nil {
			t.Fatal(err)
		}
		if url[:22] != "http://new.example/liv" || (got == nil) != (want == nil) || got != nil && *got != *want || sync != (want != nil) {
			t.Errorf("channel %d: %s provider %v name_sync %v, want provider %v", id, url, got, sync, want)
		}
	}
}
