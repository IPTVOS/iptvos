package streamlink

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestPlayoutGuideIsTheServersList: the guide of a custom channel is what its
// source server plays. The programmes are the files the server is sent, in
// their order and with their exact length; a title whose file is on another
// server, one without a copy and one with other codecs than the list are in
// neither, and the check says why.
func TestPlayoutGuideIsTheServersList(t *testing.T) {
	r := newRig(t)
	ctx, pool := r.ctx, r.st.Pool()
	tag := strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	q := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	bg := func(sql string, args ...any) {
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), sql, args...) })
	}
	var lib int
	q(&lib, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, "pg-"+tag)
	bg(`DELETE FROM vod_libraries WHERE id = $1`, lib)
	bg(`DELETE FROM engine_vod_files WHERE source_ref LIKE $1`, "pg-"+tag+"%")
	server := func(name string) (id int) {
		q(&id, `INSERT INTO engine_servers (name, play_url, relay_addr, capacity, status) VALUES ($1, 'https://play.example', '', 0, 'active') RETURNING id`, name+tag)
		bg(`DELETE FROM engine_servers WHERE id = $1`, id)
		return id
	}
	a, b := server("pg-a"), server("pg-b")
	title := func(name string) (id int64) {
		q(&id, `INSERT INTO vod_items (library_id, kind, folder, title, runtime) VALUES ($1, 'movie', $2, $2, 90) RETURNING id`, lib, name)
		return id
	}
	file := func(id int64, home int, name, codec string, dur float64) {
		t.Helper()
		media := any(nil)
		if codec != "" {
			media = `{"video":{"codec":"` + codec + `","width":1920,"height":1080},"audio":[{"codec":"aac","lang":""}]}`
		}
		if _, err := pool.Exec(ctx, `INSERT INTO engine_vod_files (kind, source, source_ref, file_id, state, duration, item_id, ready_at, home_lb, media)
			VALUES ('movie', 'path', $1, $2, 'ready', $3, $4, now(), $5, $6)`, "pg-"+tag+name, name+tag, dur, id, home, media); err != nil {
			t.Fatal(err)
		}
	}
	first, both, elsewhere, none, codec, last := title("First"), title("Both"), title("Elsewhere"), title("None"), title("Codec"), title("Last")
	file(first, a, "first", "h264", 5400.5)
	file(both, a, "both-a", "h264", 61.234)
	file(both, b, "both-b", "h264", 61.5) // newer, but not on the source server
	file(elsewhere, b, "else", "h264", 1000)
	file(codec, a, "codec", "hevc", 1000)
	file(last, a, "last", "", 30.75) // its server has not reported what is in it
	// the way the library stores it: whole minutes
	if _, err := r.st.Pool().Exec(ctx, `INSERT INTO vod_files (rel_path, size, mtime, item_id, container, source_url, duration_ms)
		SELECT '', 0, 0, item_id, 'mp4', 'engine://' || id, 90 * 60000 FROM engine_vod_files WHERE source_ref LIKE $1`, "pg-"+tag+"%"); err != nil {
		t.Fatal(err)
	}

	slug := "247-pg-" + tag
	st, err := r.st.CreateStream(ctx, store.NewStream{Name: slug, Slug: slug, SourceURL: playout.SourcePrefix, StreamType: "live", EPGChannelID: playout.EPGPrefix + slug})
	if err != nil {
		t.Fatal(err)
	}
	bg(`DELETE FROM streams WHERE id = $1`, st.ID)
	if ok, err := r.st.SetChannelStreamServers(ctx, st.ID, []int{b, a}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	var items []store.PlayoutItem
	for _, id := range []int64{first, both, elsewhere, none, codec, last} {
		items = append(items, store.PlayoutItem{ItemID: id})
	}
	if err := r.st.SavePlayout(ctx, st.ID, items, true); err != nil {
		t.Fatal(err)
	}

	sent := func() *uplink.Playout {
		t.Helper()
		if err := r.e.Build(ctx); err != nil {
			t.Fatal(err)
		}
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		for _, c := range r.e.chans {
			if c.ID == chanID(st.ID) {
				return c.Sources[0].Playout
			}
		}
		return nil
	}
	pl := sent() // a has most of the files, though b is first in the list
	want := []uplink.PlayoutFile{{VOD: "first" + tag, DurationMS: 5400500}, {VOD: "both-a" + tag, DurationMS: 61234}, {VOD: "last" + tag, DurationMS: 30750}}
	if pl == nil || fmt.Sprint(pl.Files) != fmt.Sprint(want) {
		t.Fatalf("sent %+v, want %+v", pl, want)
	}

	svc := playout.New(r.st, nil, nil)
	guide, err := svc.Programmes(ctx, []string{playout.EPGPrefix + slug}, pl.Epoch, pl.Epoch.Add(24*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(guide) < 2*len(want) {
		t.Fatalf("%d programmes in the guide of a day", len(guide))
	}
	names, at := []string{"First", "Both", "Last"}, pl.Epoch
	for i, p := range guide {
		f := pl.Files[i%len(want)]
		stop := at.Add(time.Duration(f.DurationMS) * time.Millisecond)
		if p.Title != names[i%len(want)] || !p.Start.Equal(at) || !p.Stop.Equal(stop) {
			t.Fatalf("programme %d: %s %v – %v, the server plays %s %v – %v", i, p.Title, p.Start, p.Stop, names[i%len(want)], at, stop)
		}
		at = stop
	}
	ch, entries, err := svc.Load(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	if ch.DurationMS != 5400500+61234+30750 || ch.Items != len(items) {
		t.Errorf("the loop: %d titles, %d ms", ch.Items, ch.DurationMS)
	}
	var got []string
	for _, e := range entries {
		got = append(got, fmt.Sprint(e.Check.Status, e.Check.Reasons))
	}
	if w := "[ok[] ok[] skip[other_server] skip[no_file] skip[codec] ok[]]"; fmt.Sprint(got) != w {
		t.Errorf("checks %v, want %s", got, w)
	}

	// the operator's source server decides, even when most files are elsewhere
	if _, err := pool.Exec(ctx, `UPDATE engine_channel_servers SET is_source = true WHERE stream_id = $1 AND server_id = $2`, st.ID, b); err != nil {
		t.Fatal(err)
	}
	want = []uplink.PlayoutFile{{VOD: "both-b" + tag, DurationMS: 61500}, {VOD: "else" + tag, DurationMS: 1000000}}
	if pl = sent(); pl == nil || fmt.Sprint(pl.Files) != fmt.Sprint(want) {
		t.Fatalf("with a source server: sent %+v, want %+v", pl, want)
	}
	// titles not saved yet are checked the same way
	draft, err := r.st.CheckPlayout(ctx, items, []int{a, b}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var skips []string
	for _, e := range draft {
		skips = append(skips, e.Skip)
	}
	if w := []string{"", "", "other_server", "no_file", "codec", ""}; fmt.Sprintf("%q", skips) != fmt.Sprintf("%q", w) {
		t.Errorf("before saving: %q, want %q", skips, w)
	}
}
