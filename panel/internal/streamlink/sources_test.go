package streamlink

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestForProtocol(t *testing.T) {
	c := uplink.Channel{ID: "c1", Sources: []uplink.Source{{URL: "udp://239.1.1.1:5000"}, {URL: "http://h/live.ts"},
		{URL: "rtmp://h/app/key"}, {URL: "https://h/file.mp4"}, {URL: "srt://h:9000"}}}
	got, ok := forProtocol(c, 6)
	if !ok || len(got.Sources) != 1 || got.Sources[0].URL != "http://h/live.ts" {
		t.Fatalf("protocol 6: %v %+v", ok, got.Sources)
	}
	if len(c.Sources) != 5 {
		t.Fatal("the channel itself was changed")
	}
	if got, ok := forProtocol(c, sourcesProtocol); !ok || len(got.Sources) != 5 {
		t.Fatalf("protocol 8: %+v", got.Sources)
	}
	pl := uplink.Channel{ID: "c2", Sources: []uplink.Source{{URL: playoutPrefix, Playout: &uplink.Playout{Files: []uplink.PlayoutFile{{VOD: "f"}}}}}}
	if needProtocol(c) != 0 || needProtocol(pl) != sourcesProtocol || needProtocol(uplink.Channel{Sources: []uplink.Source{{URL: "srt://h:1"}}}) != sourcesProtocol {
		t.Fatal("needProtocol")
	}
	if _, ok := forProtocol(pl, 6); ok {
		t.Fatal("a playout channel went to an agent of protocol 6")
	}
	if _, ok := forProtocol(pl, 7); ok {
		t.Fatal("a playout channel went to an agent of protocol 7")
	}
	if _, ok := forProtocol(pl, sourcesProtocol); !ok {
		t.Fatal("a playout channel did not go to an agent of protocol 8")
	}
}

func TestHLSSourcesNeedProtocol9(t *testing.T) {
	c := uplink.Channel{ID: "c1", Sources: []uplink.Source{{URL: "https://h/live/index.m3u8"}, {URL: "rtmp://h/app/key"}, {URL: "http://h/live.ts"}}}
	if needProtocol(c) != 0 {
		t.Fatal("a TS backup lets every agent carry it")
	}
	if got, ok := forProtocol(c, 8); !ok || len(got.Sources) != 2 || got.Sources[0].URL != "rtmp://h/app/key" {
		t.Fatalf("protocol 8: %+v", got.Sources)
	}
	if got, _ := forProtocol(c, hlsProtocol); len(got.Sources) != 3 {
		t.Fatalf("protocol 9: %+v", got.Sources)
	}
	hls := uplink.Channel{Sources: []uplink.Source{{URL: "http://h/a.M3U8?t=1"}, {URL: "srt://h:1"}}}
	if needProtocol(hls) != sourcesProtocol {
		t.Fatal("HLS with an SRT backup: protocol 8 carries the backup")
	}
	if _, ok := forProtocol(uplink.Channel{Sources: hls.Sources[:1]}, 8); ok || needProtocol(uplink.Channel{Sources: hls.Sources[:1]}) != hlsProtocol {
		t.Fatal("an HLS-only channel went to an agent of protocol 8")
	}
}

// TestPlayoutChannelsMessage: a 24/7 channel goes to the servers as a
// playout list of its programmes' 2.0 library files, in order, with the
// loop's epoch and the files' durations; programmes without a ready file
// are left out, and a 24/7 channel without any is not sent.
func TestPlayoutChannelsMessage(t *testing.T) {
	r := newRig(t)
	ctx := r.ctx
	pool := r.st.Pool()
	tag := strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	q := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var lib int
	var movie, show, ep1, ep2, other int64
	q(&lib, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, "po-"+tag)
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	q(&movie, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', 'm', 'Example Movie') RETURNING id`, lib)
	q(&show, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', 's', 'Example Show') RETURNING id`, lib)
	q(&other, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', 'o', 'Not Imported') RETURNING id`, lib)
	q(&ep1, `INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, 1, 1) RETURNING id`, show)
	q(&ep2, `INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, 1, 2) RETURNING id`, show)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files WHERE source_ref LIKE $1`, "po-"+tag+"%")
	})
	var home int32
	q(&home, `INSERT INTO engine_servers (name, play_url, relay_addr, capacity) VALUES ($1, 'https://play.example', '', 0) RETURNING id`, "po-"+tag)
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM engine_servers WHERE id = $1`, home) })
	file := func(fileID, state string, dur float64, item, episode *int64) {
		exec(`INSERT INTO engine_vod_files (kind, source, source_ref, file_id, state, duration, item_id, episode_id, ready_at, home_lb)
			VALUES ($1, 'path', $2, $3, $4, $5, $6, $7, now(), $8)`,
			map[bool]string{true: "series", false: "movie"}[episode != nil], "po-"+tag+fileID, fileID, state, dur, item, episode, home)
	}
	file("mov1"+tag, "ready", 5400.5, &movie, nil)
	file("ep1"+tag, "ready", 1500, &show, &ep1)
	file("ep2"+tag, "importing", 1500, &show, &ep2) // not ready: left out

	var ch, empty int64
	q(&ch, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`, "po-"+tag, "playout:po-"+tag)
	q(&empty, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`, "po-empty-"+tag, "playout:po-empty-"+tag)
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE id IN ($1, $2)`, ch, empty) })
	epoch := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	exec(`INSERT INTO playout_channels (stream_id, epoch) VALUES ($1, $2), ($3, $2)`, ch, epoch, empty)
	exec(`INSERT INTO playout_items (stream_id, position, item_id, episode_id) VALUES ($1, 0, $2, $3), ($1, 1, $4, NULL), ($1, 2, $5, NULL), ($1, 3, $2, $6)`,
		ch, show, ep1, movie, other, ep2)
	exec(`INSERT INTO playout_items (stream_id, position, item_id) VALUES ($1, 0, $2)`, empty, other)

	if err := r.e.Build(ctx); err != nil {
		t.Fatal(err)
	}
	r.e.mu.Lock()
	list, info := r.e.chans, r.e.chanInfo
	r.e.mu.Unlock()
	if h := info[chanID(ch)].Playout.home; h != uint32(home) {
		t.Fatalf("the list's home: %d, want %d (the seed goes there)", h, home)
	}
	var got *uplink.Channel
	for i := range list {
		switch list[i].ID {
		case chanID(ch):
			got = &list[i]
		case chanID(empty):
			t.Fatal("a 24/7 channel without library files was sent")
		}
	}
	if got == nil {
		t.Fatal("the 24/7 channel was not sent")
	}
	if len(got.Sources) != 1 || got.Sources[0].URL != playoutPrefix || got.Sources[0].Playout == nil {
		t.Fatalf("sources: %+v", got.Sources)
	}
	pl := got.Sources[0].Playout
	want := []uplink.PlayoutFile{{VOD: "ep1" + tag, DurationMS: 1500000}, {VOD: "mov1" + tag, DurationMS: 5400500}}
	if fmt.Sprint(pl.Files) != fmt.Sprint(want) {
		t.Fatalf("files %+v, want %+v", pl.Files, want)
	}
	if !pl.Epoch.Equal(epoch) {
		t.Fatalf("epoch %v", pl.Epoch)
	}
}

// TestHLSMaxBandwidthChannelsMessage: hls_max_bandwidth set on the main
// source (streams) and on a backup (stream_sources) goes to the servers on
// the same source; a source without one sends none (#92).
func TestHLSMaxBandwidthChannelsMessage(t *testing.T) {
	r := newRig(t)
	ctx := r.ctx
	tag := strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	var id int64
	if err := r.st.Pool().QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		"bw-"+tag, "http://hls.example.com/live/master.m3u8").Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
	bw := int64(2_500_000)
	st, err := r.st.UpdateStream(ctx, id, store.StreamPatch{SourceHLSMaxBandwidth: &bw})
	if err != nil || st.SourceHLSMaxBandwidth == nil || *st.SourceHLSMaxBandwidth != bw {
		t.Fatalf("main source: %v %+v", err, st)
	}
	backupBW := int64(800_000)
	list, err := r.st.SetStreamSources(ctx, id, []store.StreamSource{
		{URL: "http://backup.example.com/a/index.m3u8", HLSMaxBandwidth: &backupBW},
		{URL: "http://backup.example.com/b/index.m3u8"},
	})
	if err != nil || len(list) != 2 || list[0].HLSMaxBandwidth == nil || *list[0].HLSMaxBandwidth != backupBW || list[1].HLSMaxBandwidth != nil {
		t.Fatalf("backups: %v %+v", err, list)
	}
	if err := r.e.Build(ctx); err != nil {
		t.Fatal(err)
	}
	r.e.mu.Lock()
	chans := r.e.chans
	r.e.mu.Unlock()
	var got *uplink.Channel
	for i := range chans {
		if chans[i].ID == chanID(id) {
			got = &chans[i]
		}
	}
	if got == nil || len(got.Sources) != 3 {
		t.Fatalf("channel: %+v", got)
	}
	if got.Sources[0].HLSMaxBandwidth != bw || got.Sources[1].HLSMaxBandwidth != backupBW || got.Sources[2].HLSMaxBandwidth != 0 {
		t.Fatalf("hls_max_bandwidth per source: %+v", got.Sources)
	}

	zero := int64(0) // 0 clears it
	if st, err = r.st.UpdateStream(ctx, id, store.StreamPatch{SourceHLSMaxBandwidth: &zero}); err != nil || st.SourceHLSMaxBandwidth != nil {
		t.Fatalf("cleared: %v %+v", err, st)
	}
}

// TestTenBackups: a channel's main source and its ten backups all reach the
// servers; an agent that takes ten sources at most gets the first ten.
func TestTenBackups(t *testing.T) {
	c := liveChannel{Source: "http://h.example/0.ts"}
	for i := 1; i <= 10; i++ {
		c.Backups = append(c.Backups, "http://h.example/"+strconv.Itoa(i)+".ts")
	}
	list, rows, off := channelSources(c, nil, nil, func(int64) bool { return false })
	if len(list) != 11 || list[10].URL != "http://h.example/10.ts" || rows != nil || off {
		t.Fatalf("%d sources, places %v, off %v", len(list), rows, off)
	}
	ch := uplink.Channel{Sources: list}
	if got, ok := forProtocol(ch, backupsProtocol); !ok || len(got.Sources) != 11 {
		t.Fatalf("a current agent gets %d", len(got.Sources))
	}
	if got, ok := forProtocol(ch, backupsProtocol-1); !ok || len(got.Sources) != 10 || got.Sources[9].URL != "http://h.example/9.ts" {
		t.Fatalf("an older agent gets %d", len(got.Sources))
	}
}
