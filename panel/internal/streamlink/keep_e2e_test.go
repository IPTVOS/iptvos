package streamlink

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
)

// TestKeepProgramme: a part of a running recording becomes a film and an
// episode on the server that recorded it; a part that is not recorded, still
// on air or too long is refused.
func TestKeepProgramme(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	library := func(kind string) (id int) {
		if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, $2, 'remote') RETURNING id`,
			fmt.Sprintf("Kept %s %d", kind, time.Now().UnixNano()%1e9), kind).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, id) })
		return id
	}
	films, shows := library("movie"), library("series")
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`) })
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, testFrame))
	t.Cleanup(src.Close)
	var ch int64
	if err := pool.QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, archive_days) VALUES ($1, $1, $2, 1) RETURNING id`,
		fmt.Sprintf("keep-%d", time.Now().UnixNano()%1e9), src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })

	dir, open := t.TempDir(), make(chan struct{})
	close(open)
	lb := r.addVODServer("keeper", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), Media: fakeMedia{gate: open}, VariantPrebuild: -1})
	lb.a.RecordTuning = agent.RecordTuning{Retry: 100 * time.Millisecond, Options: record.Options{ChunkSpan: 2 * time.Second, HoleMin: time.Second, MaxGOP: time.Second,
		Disk: record.DiskOptions{FloorBytes: 1}}}
	if err := lb.a.StartRecording(agent.RecordConfig{Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("/api/admin/engine/channels/%d/recording", ch)
	var spans struct{ Spans []keptSpan }
	waitUntil(t, "some seconds recorded", 20*time.Second, func() bool {
		spans.Spans = nil
		return r.call("GET", url, nil, &spans) == http.StatusOK && len(spans.Spans) == 1 && spans.Spans[0].To.Sub(spans.Spans[0].From) > 4*time.Second
	})
	s := spans.Spans[0]
	if s.Server != lb.id || s.Name != "keeper" || s.Why != "" {
		t.Fatalf("span %+v", s)
	}
	// the guide's programmes the recording holds whole, moved by the channel's offset
	var epg int64
	guide := fmt.Sprintf("keep.%d", ch)
	if err := pool.QueryRow(r.ctx, `INSERT INTO epg_sources (name, url) VALUES ($1, 'http://guide.example.test/x.xml') RETURNING id`, guide).Scan(&epg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM epg_sources WHERE id = $1`, epg) })
	for _, q := range []struct {
		sql  string
		args []any
	}{{`UPDATE streams SET epg_channel_id = $1, epg_offset = 60 WHERE id = $2`, []any{guide, ch}},
		{`INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, $2, 'x')`, []any{epg, guide}},
		{`INSERT INTO epg_programmes (source_id, channel_id, start, stop, title) VALUES ($1, $2, $3::timestamptz - interval '1 hour', $4::timestamptz - interval '1 hour', 'Whole'),
			($1, $2, $3::timestamptz - interval '3 hours', $3::timestamptz - interval '1 hour', 'Before')`, []any{epg, guide, s.From.Add(time.Second), s.From.Add(2 * time.Second)}}} {
		if _, err := pool.Exec(r.ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	var list struct {
		Programmes []keptProgramme
		Libraries  []vodLibrary
	}
	if c := r.call("GET", url, nil, &list); c != http.StatusOK || len(list.Programmes) != 1 || list.Programmes[0].Title != "Whole" ||
		!list.Programmes[0].Start.Equal(s.From.Add(time.Second)) || len(list.Libraries) < 2 {
		t.Fatalf("list: %d %+v", c, list)
	}
	part := func(lib int, from, to time.Time, more map[string]any) map[string]any {
		m := map[string]any{"library_id": lib, "from": from, "to": to, "title": "A Night: Part 1/2", "year": 2026}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	from, to := s.From.Add(time.Second), s.From.Add(3*time.Second)
	for name, c := range map[string]struct {
		body map[string]any
		want int
	}{
		"before the recording": {part(films, s.From.Add(-time.Hour), to, nil), http.StatusConflict},
		"still on air":         {part(films, from, time.Now().Add(time.Minute), nil), http.StatusConflict},
		"backwards":            {part(films, to, from, nil), http.StatusBadRequest},
		"too long":             {part(films, from, from.Add(13*time.Hour), nil), http.StatusBadRequest},
		"no title":             {part(films, from, to, map[string]any{"title": " "}), http.StatusBadRequest},
		"no episode":           {part(shows, from, to, nil), http.StatusBadRequest},
		"no library":           {part(0, from, to, nil), http.StatusBadRequest},
	} {
		if got := r.call("POST", url, c.body, nil); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	var film, ep VODFile
	if c := r.call("POST", url, part(films, from, to, nil), &film); c != http.StatusCreated {
		t.Fatalf("keep: %d", c)
	}
	if c := r.call("POST", url, part(shows, from, to.Add(time.Second), map[string]any{"title": "Some Show", "year": 0, "season": 2, "episode": 5}), &ep); c != http.StatusCreated {
		t.Fatalf("keep an episode: %d", c)
	}
	for _, f := range []VODFile{film, ep} {
		waitUntil(t, f.Name+" a title", 15*time.Second, func() bool {
			v := r.vodFile(f.ID)
			if v.State == vodFailed || v.Error != "" {
				t.Fatalf("%s: %+v", f.Name, v.VODFile)
			}
			return v.State == vodReady && v.ItemID != nil && v.Size > 0 && v.Home != nil && *v.Home == lb.id
		})
	}
	items, err := r.st.CatalogItems(r.ctx, films)
	if err != nil || len(items) != 1 || items[0].Title != "A Night: Part 1 2" {
		t.Errorf("film %+v %v", items, err)
	}
	if v := r.vodFile(ep.ID); v.EpisodeID == nil {
		t.Errorf("episode %+v", v.VODFile)
	}
	waitUntil(t, "the copy beside the library gone", 10*time.Second, func() bool {
		left, _ := os.ReadDir(filepath.Join(dir, "state", "incoming"))
		return len(left) == 0
	})
}

func TestKeepName(t *testing.T) {
	for _, c := range []struct {
		title        string
		year, se, ep int
		series       bool
		want         string
	}{{"Film", 2020, 0, 0, false, "Film (2020).ts"}, {" a / b ", 0, 0, 0, false, "a b.ts"}, {"Show", 0, 1, 12, true, "Show S01E12.ts"},
		{"Show", 0, 1, 0, true, ""}, {"", 2020, 0, 0, false, ""}, {"Film", 20, 0, 0, false, ""}} {
		if got, ok := keepName(c.title, c.year, c.se, c.ep, c.series); got != c.want || ok != (c.want != "") {
			t.Errorf("%+v: %q %v", c, got, ok)
		}
	}
}
