package cache

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func content(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31) ^ seed
	}
	return b
}

// TestServeRanges: 200 with Accept-Ranges, Content-Length and ETag; a
// Range is 206 with Content-Range; a seek is a Range; a resumed download
// with the same ETag continues, with another ETag it starts over; a range
// past the end is 416.
func TestServeRanges(t *testing.T) {
	data := content(100_000, 1)
	m := Meta{Key: "f", Size: int64(len(data)), ETag: `"abc"`, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Serve(w, r, bytes.NewReader(data), m)
	}))
	defer srv.Close()
	do := func(h map[string]string) (*http.Response, []byte) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, b
	}
	resp, b := do(nil)
	if resp.StatusCode != 200 || resp.Header.Get("Accept-Ranges") != "bytes" || resp.Header.Get("ETag") != `"abc"` ||
		resp.ContentLength != 100_000 || !bytes.Equal(b, data) || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("full: %d %v", resp.StatusCode, resp.Header)
	}
	resp, b = do(map[string]string{"Range": "bytes=50000-50099"}) // a seek
	if resp.StatusCode != 206 || resp.Header.Get("Content-Range") != "bytes 50000-50099/100000" || !bytes.Equal(b, data[50000:50100]) {
		t.Fatalf("range: %d %v", resp.StatusCode, resp.Header)
	}
	resp, b = do(map[string]string{"Range": "bytes=60000-", "If-Range": `"abc"`}) // resume, same file
	if resp.StatusCode != 206 || !bytes.Equal(b, data[60000:]) {
		t.Fatalf("resume: %d", resp.StatusCode)
	}
	resp, b = do(map[string]string{"Range": "bytes=60000-", "If-Range": `"old"`}) // the file changed
	if resp.StatusCode != 200 || !bytes.Equal(b, data) {
		t.Fatalf("resume of another file: %d", resp.StatusCode)
	}
	resp, _ = do(map[string]string{"Range": "bytes=200000-"})
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("past the end: %d", resp.StatusCode)
	}
	resp, _ = do(map[string]string{"If-None-Match": `"abc"`})
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("if-none-match: %d", resp.StatusCode)
	}
}

func newStore(t *testing.T, hot, cold int64) *Store {
	t.Helper()
	dir := t.TempDir()
	c := Config{Hot: TierConfig{Dir: filepath.Join(dir, "ssd"), MaxMB: 1}}
	if cold > 0 {
		c.Cold = &TierConfig{Dir: filepath.Join(dir, "hdd"), MaxMB: 1}
	}
	s, err := Open(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.tiers[Hot].max = hot
	if cold > 0 {
		s.tiers[Cold].max = cold
	}
	return s
}

func put(t *testing.T, s *Store, key string, n int) {
	t.Helper()
	f, err := s.TempFile()
	if err != nil {
		t.Fatal(err)
	}
	f.Write(content(n, key[0]))
	f.Close()
	if err := s.Put(f.Name(), Meta{Key: key, Size: int64(n), ETag: `"` + key + `"`}); err != nil {
		t.Fatal(err)
	}
	s.Wait()
}

func use(t *testing.T, s *Store, key string) {
	t.Helper()
	f, _, ok := s.Open(key)
	if !ok {
		t.Fatalf("%s not cached", key)
	}
	f.Close()
	s.Wait()
}

// TestLRUTiersPins: the hot tier sends its least recently used file to the
// cold tier, the cold tier deletes its least recently used; a cold hit
// comes back to hot; pinned files are never evicted.
func TestLRUTiersPins(t *testing.T) {
	s := newStore(t, 3000, 2000)
	tick := time.Unix(0, 0)
	s.now = func() time.Time { tick = tick.Add(time.Second); return tick }
	put(t, s, "a", 1000)
	put(t, s, "b", 1000)
	put(t, s, "c", 1000)
	use(t, s, "a") // b is now the least recently used
	put(t, s, "d", 1000)
	if s.Tier("b") != Cold || s.Tier("a") != Hot || s.Tier("d") != Hot {
		t.Fatalf("tiers a %d b %d d %d", s.Tier("a"), s.Tier("b"), s.Tier("d"))
	}
	put(t, s, "e", 1000) // c goes cold
	put(t, s, "f", 1000) // a goes cold; cold holds b c a: b (oldest) is deleted
	if _, ok := s.Has("b"); ok {
		t.Fatal("b not evicted from the cold tier")
	}
	if s.Tier("c") != Cold || s.Tier("a") != Cold {
		t.Fatalf("c %d a %d", s.Tier("c"), s.Tier("a"))
	}
	use(t, s, "c") // a cold hit moves to hot; hot's LRU (d) goes cold, the cold LRU (a) is deleted
	if s.Tier("c") != Hot {
		t.Fatalf("c not promoted: %d", s.Tier("c"))
	}
	v := s.View()
	if v.Stats.Promoted != 1 || v.Tiers[Hot].Used > 3000 || v.Tiers[Cold].Used > 2000 {
		t.Fatalf("%+v", v)
	}

	// pinned: never evicted, never demoted
	s.Pin("p", true) // before it is cached
	put(t, s, "p", 1000)
	for i := range 6 {
		put(t, s, fmt.Sprintf("x%d", i), 1000)
	}
	if s.Tier("p") != Hot {
		t.Fatalf("pinned file moved: %d", s.Tier("p"))
	}
	s.SetPins(nil) // unpinned: it goes like any other
	for i := range 6 {
		put(t, s, fmt.Sprintf("y%d", i), 1000)
	}
	if _, ok := s.Has("p"); ok {
		t.Fatal("unpinned file still cached")
	}
}

// TestPinnedOverSize: a tier full of pinned files goes over its size
// rather than drop one.
func TestPinnedOverSize(t *testing.T) {
	s := newStore(t, 2000, 0)
	s.SetPins([]string{"a", "b", "c"})
	put(t, s, "a", 1000)
	put(t, s, "b", 1000)
	put(t, s, "c/hls/index.m3u8", 1000) // a derivative of a pinned id is pinned
	for _, k := range []string{"a", "b", "c/hls/index.m3u8"} {
		if _, ok := s.Has(k); !ok {
			t.Fatalf("pinned %s evicted", k)
		}
	}
	if v := s.View(); !v.Stats.OverPinned || v.Pinned != 3 {
		t.Fatalf("%+v", v)
	}
}

// TestReload: a restarted cache keeps its files (and pins) and drops
// partial downloads.
func TestReload(t *testing.T) {
	dir := t.TempDir()
	c := Config{Hot: TierConfig{Dir: filepath.Join(dir, "ssd"), MaxMB: 10}, Cold: &TierConfig{Dir: filepath.Join(dir, "hdd"), MaxMB: 10}}
	s, _ := Open(c, nil)
	s.Pin("a", true)
	put(t, s, "a", 500)
	put(t, s, "b", 700)
	leftover, _ := s.TempFile()
	leftover.Close()
	s2, err := Open(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := s2.Has("a"); !ok || !m.Pinned || m.Size != 500 {
		t.Fatalf("a %+v %v", m, ok)
	}
	if v := s2.View(); v.Tiers[Hot].Used != 1200 || v.Tiers[Hot].Files != 2 {
		t.Fatalf("%+v", v)
	}
	if _, err := os.Stat(leftover.Name()); !os.IsNotExist(err) {
		t.Fatal("partial download kept")
	}
}

// origin is a node serving files with Range support and counting requests.
type origin struct {
	srv   *httptest.Server
	files map[string][]byte
	etag  string
	hits  atomic.Int32
	mu    sync.Mutex
	gate  chan struct{} // full downloads wait for it when set
}

func newOrigin(t *testing.T, files map[string][]byte, etag string) *origin {
	o := &origin{files: files, etag: etag}
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.hits.Add(1)
		key := strings.TrimPrefix(r.URL.Path, "/o/")
		b, ok := o.files[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if o.gate != nil && r.Header.Get("Range") == "" {
			<-o.gate
		}
		Serve(w, r, bytes.NewReader(b), Meta{ETag: o.etag, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)})
	}))
	t.Cleanup(o.srv.Close)
	return o
}

func (o *origin) as(name string) Origin { return Origin{Name: name, URL: o.srv.URL + "/o/"} }

func get(t *testing.T, h http.HandlerFunc, rng string) (*http.Response, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/vod/x", nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	resp := rec.Result()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

// TestPullThrough: the first request goes through to the home node and
// fills the cache; the next ones come from the cache.
func TestPullThrough(t *testing.T) {
	data := content(300_000, 9)
	home := newOrigin(t, map[string][]byte{"film": data}, `"e1"`)
	home.gate = make(chan struct{})
	s := newStore(t, 1<<20, 0)
	p := &Puller{Store: s, Client: home.srv.Client()}
	h := func(w http.ResponseWriter, r *http.Request) {
		p.ServeHTTP(w, r, "film", []Origin{home.as("home")}, Want{ETag: `"e1"`})
	}
	resp, b := get(t, h, "bytes=1000-1999") // passed through while the fill waits
	if resp.StatusCode != 206 || !bytes.Equal(b, data[1000:2000]) || resp.Header.Get("ETag") != `"e1"` {
		t.Fatalf("first: %d %v", resp.StatusCode, resp.Header)
	}
	close(home.gate)
	p.Wait()
	before := home.hits.Load()
	resp, b = get(t, h, "bytes=299000-")
	if resp.StatusCode != 206 || !bytes.Equal(b, data[299000:]) || resp.Header.Get("ETag") != `"e1"` {
		t.Fatalf("cached: %d", resp.StatusCode)
	}
	if home.hits.Load() != before {
		t.Fatal("a cached file went to the origin")
	}
	if m, ok := s.Has("film"); !ok || m.ETag != `"e1"` || m.Size != 300_000 || m.ContentType != "video/mp4" {
		t.Fatalf("%+v", m)
	}
}

// TestFailover: 404 → the next mirror; a node that is down → the next;
// a stale copy (other ETag) → the next; all failing → 503, Retry-After and
// an alarm.
func TestFailover(t *testing.T) {
	data := content(50_000, 3)
	missing := newOrigin(t, map[string][]byte{}, `"e1"`)
	down := newOrigin(t, map[string][]byte{"film": data}, `"e1"`)
	down.srv.Close()
	stale := newOrigin(t, map[string][]byte{"film": content(50_000, 4)}, `"old"`)
	good := newOrigin(t, map[string][]byte{"film": data}, `"e1"`)
	s := newStore(t, 1<<20, 0)
	var alarms []Alarm
	var mu sync.Mutex
	p := &Puller{Store: s, RetryAfter: 17, OnAlarm: func(a Alarm) { mu.Lock(); alarms = append(alarms, a); mu.Unlock() }}
	origins := []Origin{missing.as("home"), down.as("m1"), stale.as("m2"), good.as("m3")}
	resp, b := get(t, func(w http.ResponseWriter, r *http.Request) {
		p.ServeHTTP(w, r, "film", origins, Want{ETag: `"e1"`})
	}, "bytes=0-99")
	if resp.StatusCode != 206 || !bytes.Equal(b, data[:100]) {
		t.Fatalf("%d", resp.StatusCode)
	}
	p.Wait()
	if m, ok := s.Has("film"); !ok || m.ETag != `"e1"` {
		t.Fatal("not filled from the good mirror")
	}
	if p.Alarms() != 0 {
		t.Fatal("alarm while a mirror served")
	}

	resp, _ = get(t, func(w http.ResponseWriter, r *http.Request) {
		p.ServeHTTP(w, r, "other", origins[:3], Want{ETag: `"e1"`})
	}, "")
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") != "17" {
		t.Fatalf("all down: %d %v", resp.StatusCode, resp.Header)
	}
	p.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(alarms) != 1 || alarms[0].Key != "other" || alarms[0].Origins != 3 || p.Alarms() != 1 {
		t.Fatalf("%+v", alarms)
	}
}

// TestPreparing: an origin making a variant answers "preparing"; it is
// passed on without an alarm.
func TestPreparing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(StateHeader, Preparing)
		w.Header().Set("Retry-After", "20")
		http.Error(w, "preparing", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	p := &Puller{Store: newStore(t, 1<<20, 0)}
	resp, _ := get(t, func(w http.ResponseWriter, r *http.Request) {
		p.ServeHTTP(w, r, "x/compat.mp4", []Origin{{Name: "home", URL: srv.URL + "/"}}, Want{})
	}, "")
	p.Wait()
	if resp.StatusCode != 503 || resp.Header.Get(StateHeader) != Preparing || resp.Header.Get("Retry-After") != "20" || p.Alarms() != 0 {
		t.Fatalf("%d %v alarms %d", resp.StatusCode, resp.Header, p.Alarms())
	}
}

// A quiet Get raises no alarm; NotOnAnyOrigin tells "no origin has it"
// from an origin that is away (#94: a subtitle list an older server lacks).
func TestQuietGetNotOnAnyOrigin(t *testing.T) {
	none := httptest.NewServer(http.NotFoundHandler())
	defer none.Close()
	p := &Puller{Store: newStore(t, 1<<20, 0)}
	_, _, err := p.Get(t.Context(), "x/subs.json", []Origin{{Name: "a", URL: none.URL + "/"}, {Name: "b", URL: none.URL + "/"}}, Want{Quiet: true})
	if err == nil || !NotOnAnyOrigin(err) || p.Alarms() != 0 {
		t.Fatalf("all 404: %v, alarms %d", err, p.Alarms())
	}
	_, _, err = p.Get(t.Context(), "x/subs.json", []Origin{{Name: "a", URL: none.URL + "/"}, {Name: "away", URL: "http://127.0.0.1:1/"}}, Want{Quiet: true})
	if err == nil || NotOnAnyOrigin(err) {
		t.Fatalf("one origin away: %v", err)
	}
}
