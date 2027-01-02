package xtream

import (
	"compress/gzip"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/alicebob/miniredis/v2"
)

type xmltvRig struct {
	*testing.T
	ctx context.Context
	st  *store.Store
	h   *Handler
	tag string
	src int
}

func newXMLTVRig(t *testing.T) *xmltvRig {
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
	st := store.New(pool)
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	set.Get().PlaylistPerHour = 0
	r := &xmltvRig{T: t, ctx: ctx, st: st, tag: strconv.FormatInt(time.Now().UnixNano()%1e9, 10)}
	r.h = &Handler{st: st, b: b, set: set, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))),
		cfg: &config.Config{}, play: playout.New(st, nil, nil), guides: newGuideCache(t.TempDir())}
	r.exec(`DELETE FROM epg_sources WHERE name LIKE 'xmltv test%'`)
	if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url, last_ok_at) VALUES ('xmltv test ' || $1, 'http://epg.example/' || $1, now()) RETURNING id`, r.tag).Scan(&r.src); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.exec(`DELETE FROM epg_sources WHERE name LIKE 'xmltv test%'`) })
	return r
}

func (r *xmltvRig) exec(sql string, args ...any) {
	r.Helper()
	if _, err := r.st.Pool().Exec(r.ctx, sql, args...); err != nil {
		r.Fatal(err)
	}
}

func (r *xmltvRig) channel(name string, archive int) *store.Stream {
	r.Helper()
	s, err := r.st.CreateStream(r.ctx, store.NewStream{Name: name, Slug: name + r.tag, SourceURL: "http://src.example/" + name + r.tag, StreamType: "live", EPGChannelID: name + r.tag})
	if err == nil && archive > 0 {
		s, err = r.st.UpdateStream(r.ctx, s.ID, store.StreamPatch{ArchiveDays: &archive})
	}
	if err != nil {
		r.Fatal(err)
	}
	r.Cleanup(func() { _ = r.st.DeleteStream(context.Background(), s.ID) })
	r.exec(`INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, $2, $2)`, r.src, s.EPGChannelID)
	return s
}

func (r *xmltvRig) line(name string, streams ...*store.Stream) *store.User {
	r.Helper()
	bq := r.bouquet(name)
	for _, s := range streams {
		if err := r.st.SetStreamBouquets(r.ctx, s.ID, append(r.bouquetsOf(s.ID), bq)); err != nil {
			r.Fatal(err)
		}
	}
	u, err := r.st.CreateUser(r.ctx, store.NewUser{Username: name + r.tag, Status: "active", MaxConnections: 1, BouquetIDs: []int{bq}}, nil)
	if err != nil {
		r.Fatal(err)
	}
	r.Cleanup(func() { _, _ = r.st.DeleteUser(context.Background(), u.ID) })
	return u
}

func (r *xmltvRig) bouquet(name string) (id int) {
	r.Helper()
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, name+r.tag).Scan(&id); err != nil {
		r.Fatal(err)
	}
	r.Cleanup(func() { _ = r.st.DeleteBouquet(context.Background(), id) })
	return id
}

func (r *xmltvRig) bouquetsOf(id int64) (out []int) {
	r.Helper()
	if err := r.st.Pool().QueryRow(r.ctx, `SELECT COALESCE(array_agg(bouquet_id), '{}') FROM bouquet_streams WHERE stream_id = $1`, id).Scan(&out); err != nil {
		r.Fatal(err)
	}
	return out
}

func (r *xmltvRig) show(s *store.Stream, title string, start time.Time) {
	r.Helper()
	r.exec(`INSERT INTO epg_programmes (source_id, channel_id, start, stop, title, description) VALUES ($1, $2, $3, $4, $5, 'a < b')`,
		r.src, s.EPGChannelID, start, start.Add(time.Hour), title)
}

// get asks for a line's guide and returns the names of its channels and the
// titles of its programmes.
func (r *xmltvRig) get(u *store.User, header ...string) (*httptest.ResponseRecorder, string, string) {
	r.Helper()
	req := httptest.NewRequest("GET", "http://panel.example.com/xmltv.php", nil)
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	r.h.xmltvFor(w, req, u)
	if w.Code != 200 {
		return w, "", ""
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
		Channels []struct {
			Name string `xml:"display-name"`
		} `xml:"channel"`
		Programmes []struct {
			Title string `xml:"title"`
			Desc  string `xml:"desc"`
		} `xml:"programme"`
	}
	if err := xml.NewDecoder(body).Decode(&doc); err != nil {
		r.Fatal(err)
	}
	var names, titles []string
	for _, c := range doc.Channels {
		names = append(names, c.Name)
	}
	for _, p := range doc.Programmes {
		if p.Desc != "a < b" {
			r.Fatalf("description %q", p.Desc)
		}
		titles = append(titles, p.Title)
	}
	return w, strings.Join(names, " "), strings.Join(titles, " ")
}

// TestXMLTVCache: a line's guide comes from its own channels, packed or not,
// and is kept as a file until something in it changes: the guide, the channel's
// name, the line's channels, the sources. Lines with other channels never get
// it. Runs against IPTVOS_TEST_DATABASE_URL.
func TestXMLTVCache(t *testing.T) {
	r := newXMLTVRig(t)
	now := time.Now().UTC().Truncate(time.Second)
	one, two, empty := r.channel("one", 0), r.channel("two", 0), r.channel("empty", 0)
	r.show(one, "One-now", now)
	r.show(two, "Two-now", now)
	a, same, b := r.line("a", one, empty), r.line("same", one, empty), r.line("b", two)

	want := func(u *store.User, names, titles string, header ...string) *httptest.ResponseRecorder {
		t.Helper()
		w, n, p := r.get(u, header...)
		if w.Code != 200 || n != names || p != titles {
			t.Fatalf("%d: channels %q programmes %q, want %q and %q", w.Code, n, p, names, titles)
		}
		return w
	}
	files := func() int {
		l, _ := filepath.Glob(filepath.Join(r.h.guides.dir, "*"))
		return len(l)
	}
	want(a, "one", "One-now")
	first := want(a, "one", "One-now", "Accept-Encoding", "gzip")
	if first.Header().Get("Content-Encoding") != "gzip" || first.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("packed: %v", first.Header())
	}
	want(same, "one", "One-now")
	want(b, "two", "Two-now")
	if n := files(); n != 2 {
		t.Fatalf("%d files for two different guides", n)
	}
	tag := first.Header().Get("ETag")
	if w, _, _ := r.get(a, "Accept-Encoding", "gzip", "If-None-Match", tag); w.Code != 304 {
		t.Fatalf("the same guide again: %d", w.Code)
	}
	if w, _, _ := r.get(b, "Accept-Encoding", "gzip", "If-None-Match", tag); w.Code != 200 {
		t.Fatalf("another line with that tag: %d", w.Code)
	}

	// an import
	if _, _, err := r.st.ReplaceEPGParts(r.ctx, r.src, func(p *store.EPGParts) error {
		return p.Add([]store.EPGChannel{{ChannelID: one.EPGChannelID, Name: "x"}}, []store.EPGProgramme{{ChannelID: one.EPGChannelID, Start: now, Stop: now.Add(time.Hour), Title: "New", Description: "a < b"}})
	}); err != nil {
		t.Fatal(err)
	}
	want(a, "one", "New")
	if w, _, _ := r.get(a, "Accept-Encoding", "gzip", "If-None-Match", tag); w.Code != 200 {
		t.Fatalf("after an import: %d", w.Code)
	}
	// the channel's name
	name := "renamed"
	if _, err := r.st.UpdateStream(r.ctx, one.ID, store.StreamPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	want(a, "renamed", "New")
	// the line's channels
	if err := r.st.SetStreamBouquets(r.ctx, one.ID, nil); err != nil {
		t.Fatal(err)
	}
	want(a, "", "")
	// the source
	if err := r.st.SetStreamBouquets(r.ctx, one.ID, r.bouquetsOf(empty.ID)); err != nil {
		t.Fatal(err)
	}
	want(a, "renamed", "New")
	off := false
	if _, err := r.st.UpdateEPGSource(r.ctx, r.src, store.EPGSourceInput{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	want(a, "", "")
}

// TestXMLTVCustomChannel: a custom channel's own programmes are in the guide,
// and an edit of its programme makes a new document.
func TestXMLTVCustomChannel(t *testing.T) {
	r := newXMLTVRig(t)
	one := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := r.st.Pool().QueryRow(r.ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	var lib, srv int
	one(&lib, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, "xc-"+r.tag)
	one(&srv, `INSERT INTO engine_servers (name, play_url, relay_addr, capacity, status) VALUES ($1, 'https://play.example', '', 0, 'active') RETURNING id`, "xc-"+r.tag)
	t.Cleanup(func() {
		r.exec(`DELETE FROM engine_vod_files WHERE source_ref LIKE $1`, "xc-"+r.tag+"%")
		r.exec(`DELETE FROM vod_libraries WHERE id = $1`, lib)
		r.exec(`DELETE FROM engine_servers WHERE id = $1`, srv)
	})
	var items []store.PlayoutItem
	for _, name := range []string{"Alpha", "Beta"} {
		var id int64
		one(&id, `INSERT INTO vod_items (library_id, kind, folder, title, overview) VALUES ($1, 'movie', $2, $2, 'a < b') RETURNING id`, lib, name)
		r.exec(`INSERT INTO engine_vod_files (kind, source, source_ref, file_id, state, duration, item_id, ready_at, home_lb)
			VALUES ('movie', 'path', $1, $1, 'ready', 90000, $2, now(), $3)`, "xc-"+r.tag+name, id, srv)
		items = append(items, store.PlayoutItem{ItemID: id})
	}
	slug := "247-xc-" + r.tag
	s, err := r.st.CreateStream(r.ctx, store.NewStream{Name: "loop", Slug: slug, SourceURL: playout.SourcePrefix, StreamType: "live", EPGChannelID: playout.EPGPrefix + slug})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.st.DeleteStream(context.Background(), s.ID) })
	if _, err := r.st.SetChannelStreamServers(r.ctx, s.ID, []int{srv}); err != nil {
		t.Fatal(err)
	}
	u := r.line("a", s)
	for _, c := range []struct {
		items []store.PlayoutItem
		first string
	}{{items, "Alpha"}, {items[1:], "Beta"}} {
		if err := r.st.SavePlayout(r.ctx, s.ID, c.items, true, "UTC"); err != nil {
			t.Fatal(err)
		}
		r.h.play.(*playout.Service).Invalidate()
		if _, names, titles := r.get(u); names != "loop" || !strings.HasPrefix(titles, c.first) || strings.Contains(titles, "Alpha") != (len(c.items) == 2) {
			t.Fatalf("%q: %q, want %s first", names, titles, c.first)
		}
	}
}

// TestXMLTVCacheOff: without a place for the file the guide comes from memory.
func TestXMLTVCacheOff(t *testing.T) {
	r := newXMLTVRig(t)
	r.h.guides = newGuideCache("")
	one := r.channel("one", 0)
	r.show(one, "One-now", time.Now())
	u := r.line("a", one)
	for _, enc := range []string{"", "gzip"} {
		if w, n, p := r.get(u, "Accept-Encoding", enc); n != "one" || p != "One-now" {
			t.Fatalf("%q: %d %q %q", enc, w.Code, n, p)
		}
	}
}

// TestGuidePast: players get the programmes of the last days of a channel
// with catch-up, as many days as it has and at most seven; of others the last
// twelve hours. xmltv.php and get_simple_data_table say the same.
func TestGuidePast(t *testing.T) {
	r := newXMLTVRig(t)
	now := time.Now().UTC().Truncate(time.Second)
	want := map[string]string{"none": "6h now", "three": "2d 6h now", "month": "6d 2d 6h now"}
	for name, days := range map[string]int{"none": 0, "three": 3, "month": 30} {
		s := r.channel(name, days)
		for title, ago := range map[string]time.Duration{"8d": 8 * 24 * time.Hour, "6d": 6 * 24 * time.Hour, "2d": 48 * time.Hour, "6h": 6 * time.Hour, "now": 0} {
			r.show(s, title, now.Add(-ago))
		}
		u := r.line("l"+name, s)
		if _, _, titles := r.get(u); titles != want[name] {
			t.Errorf("xmltv.php, %d days: %q, want %q", days, titles, want[name])
		}
		req := httptest.NewRequest("GET", fmt.Sprintf("http://panel.example.com/player_api.php?stream_id=%d", s.ID), nil)
		_ = req.ParseForm()
		w := httptest.NewRecorder()
		r.h.shortEPG(w, req, u, "get_simple_data_table")
		if n := strings.Count(w.Body.String(), `"title"`); n != len(strings.Fields(want[name])) {
			t.Errorf("get_simple_data_table, %d days: %d programmes, want %q", days, n, want[name])
		}
	}
}

// TestGuideCacheTogether: requests for the same document at the same time
// make it once, and one that hangs up does not stop it for the others.
func TestGuideCacheTogether(t *testing.T) {
	c := newGuideCache(t.TempDir())
	var made atomic.Int32
	start := make(chan struct{})
	render := func(ctx context.Context, w io.Writer) error {
		made.Add(1)
		<-start
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_, err := io.WriteString(w, "guide")
		return err
	}
	gone, hangUp := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	var ok atomic.Int32
	for i := range 8 {
		wg.Go(func() {
			ctx := context.Background()
			if i == 0 {
				ctx = gone
			}
			f, err := c.open(ctx, strings.Repeat("a", 64), "", render)
			if err == nil {
				f.Close()
				ok.Add(1)
			}
		})
	}
	time.Sleep(100 * time.Millisecond)
	hangUp()
	time.Sleep(50 * time.Millisecond)
	close(start)
	wg.Wait()
	if made.Load() != 1 || ok.Load() != 7 {
		t.Fatalf("made %d times, %d got it, want 1 and 7", made.Load(), ok.Load())
	}
	// old files go when a new one comes
	c.mu.Lock()
	for _, g := range c.files {
		g.made = g.made.Add(-guideCacheAge - time.Second)
	}
	c.mu.Unlock()
	f, err := c.open(context.Background(), strings.Repeat("b", 64), "", func(_ context.Context, w io.Writer) error { _, err := io.WriteString(w, "x"); return err })
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if l, _ := filepath.Glob(filepath.Join(c.dir, "*")); len(l) != 1 {
		t.Fatalf("files: %v", l)
	}
}

// TestScaleXMLTV measures one line's guide with many channels. Off unless
// asked for: XMLTV_SCALE=5000x240 (channels x programmes); with
// XMLTV_SCALE_FILL=2 the channels have no guide but a placeholder programme.
func TestScaleXMLTV(t *testing.T) {
	a, b, ok := strings.Cut(os.Getenv("XMLTV_SCALE"), "x")
	if !ok {
		t.Skip("XMLTV_SCALE is not set (a measurement, not a check)")
	}
	channels, _ := strconv.Atoi(a)
	programmes, _ := strconv.Atoi(b)
	r := newXMLTVRig(t)
	bq := r.bouquet("scale")
	defer func() {
		r.exec(`DELETE FROM streams WHERE stream_slug LIKE 'xscale-%'`)
	}()
	if fill, _ := strconv.Atoi(os.Getenv("XMLTV_SCALE_FILL")); fill > 0 { // channels without a guide, with a placeholder in blocks of so many hours
		cat, err := r.st.CreateCategory(r.ctx, "xscale"+r.tag, "live", nil, false, "")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.st.DeleteCategory(r.ctx, cat.ID) }()
		if err := r.st.SetCategoryGuide(r.ctx, cat.ID, nil, &fill, nil); err != nil {
			t.Fatal(err)
		}
		r.exec(`INSERT INTO streams (name, stream_slug, source_url, category_id) SELECT 'Channel ' || i, 'xscale-' || i, 'http://src.example/xscale/' || i, $2 FROM generate_series(1, $1) i`, channels, cat.ID)
		channels = 0
	}
	r.exec(`INSERT INTO streams (name, stream_slug, source_url, epg_channel_id) SELECT 'Channel ' || i, 'xscale-' || i, 'http://src.example/xscale/' || i, 'xscale.' || i FROM generate_series(1, $1) i`, channels)
	r.exec(`INSERT INTO bouquet_streams (bouquet_id, stream_id) SELECT $1, id FROM streams WHERE stream_slug LIKE 'xscale-%'`, bq)
	r.exec(`INSERT INTO epg_channels (source_id, channel_id, name) SELECT $1, 'xscale.' || i, 'x' FROM generate_series(1, $2) i`, r.src, channels)
	r.exec(`INSERT INTO epg_programmes (source_id, channel_id, start, stop, title, description)
		SELECT $1, 'xscale.' || i, date_trunc('hour', now()) + make_interval(mins => 40 * n), date_trunc('hour', now()) + make_interval(mins => 40 * (n + 1)), 'Sample show ' || n, repeat('Sample text ', 8)
		FROM generate_series(1, $2) i, generate_series(0, $3 - 1) n`, r.src, channels, programmes)
	r.exec(`ANALYZE epg_programmes`)
	u, err := r.st.CreateUser(r.ctx, store.NewUser{Username: "scale" + r.tag, Status: "active", MaxConnections: 1, BouquetIDs: []int{bq}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.st.DeleteUser(r.ctx, u.ID) }()
	if _, err := r.st.StreamsForUser(r.ctx, u.ID, "live"); err != nil { // cached before and after alike
		t.Fatal(err)
	}
	for _, what := range []string{"first", "again", "unpacked"} {
		runtime.GC()
		var before, m runtime.MemStats
		runtime.ReadMemStats(&before)
		var peak uint64
		done, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			for {
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapInuse)
				select {
				case <-done:
					return
				case <-time.After(10 * time.Millisecond):
				}
			}
		}()
		req := httptest.NewRequest("GET", "http://panel.example.com/xmltv.php", nil)
		if what != "unpacked" {
			req.Header.Set("Accept-Encoding", "gzip")
		}
		w := &countWriter{ResponseRecorder: httptest.NewRecorder()}
		start := time.Now()
		r.h.xmltvFor(w, req, u)
		took := time.Since(start)
		close(done)
		<-stopped
		runtime.ReadMemStats(&m)
		t.Logf("%s: %s, heap at most +%d MB, %d MB allocated, %.1f MB sent", what, took.Round(time.Millisecond),
			(int64(peak)-int64(before.HeapInuse))>>20, (m.TotalAlloc-before.TotalAlloc)>>20, float64(w.n)/(1<<20))
	}
}

type countWriter struct {
	*httptest.ResponseRecorder
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// blockedWriter is a player that reads nothing until release.
type blockedWriter struct {
	*httptest.ResponseRecorder
	writing chan struct{}
	once    sync.Once
	release chan struct{}
}

func (b *blockedWriter) Write(p []byte) (int, error) {
	b.once.Do(func() { close(b.writing) })
	<-b.release
	return b.ResponseRecorder.Write(p)
}

// TestSlowPlayersHoldNoConnection: without a place for files too, players
// that read slowly leave the database alone, and share one document.
func TestSlowPlayersHoldNoConnection(t *testing.T) {
	r := newXMLTVRig(t) // 4 connections
	r.h.guides = newGuideCache("")
	one := r.channel("one", 0)
	r.show(one, "One-now", time.Now())
	r.exec(`UPDATE epg_programmes SET description = (SELECT string_agg(md5(i::text), '') FROM generate_series(1, 20000) i) WHERE source_id = $1`, r.src) // more than any buffer on the way
	u := r.line("a", one)
	release := make(chan struct{})
	var wg sync.WaitGroup
	for range 6 {
		w := &blockedWriter{ResponseRecorder: httptest.NewRecorder(), writing: make(chan struct{}), release: release}
		wg.Go(func() {
			r.h.xmltvFor(w, httptest.NewRequest("GET", "http://panel.example.com/xmltv.php", nil), u)
			if !strings.HasSuffix(w.Body.String(), "</tv>\n") {
				t.Errorf("a slow player got %d, %d bytes", w.Code, w.Body.Len())
			}
		})
		select {
		case <-w.writing:
		case <-time.After(10 * time.Second):
			t.Fatal("a player waits for the ones before it")
		}
	}
	if n := r.st.Pool().Stat().AcquiredConns(); n != 0 {
		t.Errorf("slow players hold %d database connections", n)
	}
	close(release)
	wg.Wait()
}

// TestGuideMemoryBounded: when the players that read now fill the memory for
// guides, the next one is asked to come back; the space is free again after
// them.
func TestGuideMemoryBounded(t *testing.T) {
	c := newGuideCache("")
	noise := make([]byte, guideMemBytes*2/3) // does not pack
	x := uint32(1)
	for i := range noise {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		noise[i] = byte(x)
	}
	render := func(_ context.Context, w io.Writer) error { _, err := w.Write(noise); return err }
	a, err := c.open(context.Background(), strings.Repeat("a", 64), "", render)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.open(context.Background(), strings.Repeat("b", 64), "", render); !errors.Is(err, errGuideBusy) {
		t.Fatalf("a second one: %v, want errGuideBusy", err)
	}
	a.Close()
	b, err := c.open(context.Background(), strings.Repeat("b", 64), "", render)
	if err != nil {
		t.Fatalf("after the first one: %v", err)
	}
	b.Close()
	// and as the answer
	r := newXMLTVRig(t)
	one := r.channel("one", 0)
	r.show(one, "One-now", time.Now())
	defer func(d time.Duration) { guideWait = d }(guideWait)
	guideWait = 10 * time.Millisecond
	for range guideRenders {
		r.h.guides.slots <- struct{}{}
	}
	w := httptest.NewRecorder()
	r.h.xmltvFor(w, httptest.NewRequest("GET", "http://panel.example.com/xmltv.php", nil), r.line("a", one))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("no place free: %d %v", w.Code, w.Header())
	}
	// coming back as asked does not use up the guides of the hour
	kv, err := cache.New(r.ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer kv.Close()
	r.h.c = kv
	r.h.set.Get().PlaylistPerHour = 2
	defer func() { r.h.set.Get().PlaylistPerHour = 0 }()
	u := r.line("b", one)
	ask := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		if r.h.xmltvFor(w, httptest.NewRequest("GET", "http://panel.example.com/xmltv.php", nil), u); w.Code != want {
			t.Fatalf("answer %d, want %d", w.Code, want)
		}
	}
	for range 5 {
		ask(http.StatusServiceUnavailable)
	}
	for range guideRenders {
		<-r.h.guides.slots
	}
	ask(http.StatusOK)
	ask(http.StatusOK)
	ask(http.StatusTooManyRequests)
}

// TestGuideMemoryShared: many players that ask for different guides at once
// each get theirs: a finished guide stays until those who wait for it have it,
// and one nobody reads goes only when its space is needed.
func TestGuideMemoryShared(t *testing.T) {
	c := newGuideCache("")
	var made atomic.Int64
	ask := func(k int) (string, error) {
		d, err := c.open(context.Background(), strings.Repeat(strconv.Itoa(k), 64), "", func(_ context.Context, w io.Writer) error {
			made.Add(1)
			_, err := fmt.Fprint(w, "guide ", k)
			return err
		})
		if err != nil {
			return "", err
		}
		defer d.Close()
		gz, err := gzip.NewReader(d)
		if err != nil {
			return "", err
		}
		b, err := io.ReadAll(gz)
		return string(b), err
	}
	const guides = 8
	var wg sync.WaitGroup
	var wrong atomic.Int64
	for i := range 1200 {
		wg.Go(func() {
			if got, err := ask(i % guides); err != nil || got != fmt.Sprint("guide ", i%guides) {
				wrong.Add(1)
			}
		})
	}
	wg.Wait()
	if n := wrong.Load(); n != 0 {
		t.Errorf("%d of 1200 players got no guide", n)
	}
	if n := made.Load(); n != guides {
		t.Errorf("%d guides made, want %d", n, guides)
	}
}

// TestGuideCacheDisk: no file on a disk that is nearly full; a folder that
// was removed is made again; the change is told once.
func TestGuideCacheDisk(t *testing.T) {
	c := newGuideCache(t.TempDir())
	free, told := uint64(guideFreeBytes-1), 0
	c.free = func(string) uint64 { return free }
	c.noFiles = func(error) { told++ }
	files := func() int { l, _ := filepath.Glob(filepath.Join(c.dir, "*.gz")); return len(l) }
	open := func(key string) {
		t.Helper()
		d, err := c.open(context.Background(), strings.Repeat(key, 64), "", func(_ context.Context, w io.Writer) error { _, err := io.WriteString(w, key); return err })
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
	}
	open("a")
	open("b")
	if files() != 0 || told != 1 {
		t.Fatalf("%d files on a full disk, told %d times", files(), told)
	}
	free = guideFreeBytes
	if err := os.RemoveAll(c.dir); err != nil {
		t.Fatal(err)
	}
	open("c")
	if files() != 1 || told != 1 {
		t.Fatalf("%d files after the folder was removed, told %d times", files(), told)
	}
	_ = os.RemoveAll(c.dir)
	open("c")
	if files() != 1 {
		t.Fatal("the file was not made again")
	}
}
