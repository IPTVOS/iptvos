package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// sourceRig is a handler on a throwaway database with a provider whose
// playlist a test server serves.
type sourceRig struct {
	t    *testing.T
	ctx  context.Context
	h    *Handler
	st   *store.Store
	eng  *fakeEngine2
	prov int64
	tag  string
}

func newSourceRig(t *testing.T, playlist string) *sourceRig {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("source apply test secret")
	if err != nil {
		t.Fatal(err)
	}
	webhooks.AllowPrivateSources = true // the test server is on loopback
	t.Cleanup(func() { webhooks.AllowPrivateSources = false })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, playlist) }))
	t.Cleanup(srv.Close)
	r := &sourceRig{t: t, ctx: ctx, h: testHandler(t), st: store.New(pool), eng: &fakeEngine2{running: true, live: map[int64]streamlink.ChannelLive{}}, tag: words.Digits(8)}
	r.h.st, r.h.c, r.h.set = r.st, c, settings.New(r.st)
	r.h.prov = provider.New(r.st, box, c, r.h.log)
	r.h.guard = &adminauth.Service{}
	r.h.SetStreamEngine(r.eng)
	if err := pool.QueryRow(ctx, `INSERT INTO providers (name, url_enc, user_agent) VALUES ($1, $2, 'provider/1') RETURNING id`, "apply-"+r.tag, box.Seal(srv.URL+"/list.m3u")).Scan(&r.prov); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, r.prov) })
	return r
}

// channel makes a channel with a main source and backups.
func (r *sourceRig) channel(name, source string, backups ...string) int64 {
	r.t.Helper()
	var id int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, source_user_agent, source_referer, source_headers)
		VALUES ($1, $1, $2, 'old/1', 'http://old.example/', '{"Cookie":"a=1"}') RETURNING id`, name+"-"+r.tag, source).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
	list := make([]store.StreamSource, len(backups))
	for i, u := range backups {
		list[i].URL = u
	}
	if _, err := r.st.SetStreamSources(r.ctx, id, list); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// call runs a handler as a team member; body is sent as JSON.
func (r *sourceRig) call(method string, id int64, body any, f http.HandlerFunc) (int, string) {
	r.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	req := httptest.NewRequest(method, "/x", strings.NewReader(string(b)))
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	req = req.WithContext(adminauth.WithPrincipal(req.Context(), &adminauth.Principal{Role: "admin"}))
	rr := httptest.NewRecorder()
	f(rr, req)
	return rr.Code, rr.Body.String()
}

const applyPlaylist = `#EXTM3U
#EXTINF:-1 group-title="News",Demo One
#EXTVLCOPT:http-user-agent=list/1
#EXTVLCOPT:http-referrer=http://list.example/
http://new.example/live/1.ts
#EXTINF:-1 group-title="News",Demo Two
http://new.example/live/2.ts
`

// TestReplaceSourceHeaders: a source taken from a provider's playlist
// brings its own user agent and referer; the ones of the source it
// replaces go, and so do that host's extra headers. A new channel made from
// an entry has them too. With "restart" the servers get the new source
// before they read it again.
func TestReplaceSourceHeaders(t *testing.T) {
	r := newSourceRig(t, applyPlaylist)
	ch := r.channel("replace", "http://old.example/live/1.ts")
	for _, c := range []struct {
		url, ua, ref string
	}{
		{"http://new.example/live/1.ts", "list/1", "http://list.example/"},
		{"http://new.example/live/2.ts", "", ""}, // names none: the provider's user agent
	} {
		r.eng.calls = nil
		if code, body := r.call("POST", r.prov, map[string]any{"url": c.url, "stream_id": ch, "restart": true}, r.h.applyProviderEntry); code != 200 {
			t.Fatalf("apply: %d %s", code, body)
		}
		s, err := r.st.StreamByID(r.ctx, ch)
		if err != nil {
			t.Fatal(err)
		}
		if s.SourceURL != c.url || s.SourceUserAgent != c.ua || s.SourceReferer != c.ref || len(s.SourceHeaders) != 0 {
			t.Errorf("source %q user agent %q referer %q headers %v", s.SourceURL, s.SourceUserAgent, s.SourceReferer, s.SourceHeaders)
		}
		if want := []string{"refresh", "restart " + strconv.FormatInt(ch, 10)}; !slices.Equal(r.eng.calls, want) {
			t.Errorf("the servers were told %v, want %v", r.eng.calls, want)
		}
	}
	code, body := r.call("POST", r.prov, map[string]any{"url": "http://new.example/live/1.ts", "create": map[string]any{"name": "Made " + r.tag}}, r.h.applyProviderEntry)
	var out struct{ Stream store.Stream }
	if err := json.Unmarshal([]byte(body), &out); err != nil || code != 201 {
		t.Fatalf("create: %d %s", code, body)
	}
	t.Cleanup(func() { _ = r.st.DeleteStream(context.Background(), out.Stream.ID) })
	if out.Stream.SourceUserAgent != "list/1" || out.Stream.SourceReferer != "http://list.example/" {
		t.Errorf("a new channel: %q %q", out.Stream.SourceUserAgent, out.Stream.SourceReferer)
	}
}

// TestSaveSourcesAtOnce: the main source and the backups are stored in one
// step, so a channel never loses a source that moves between them.
func TestSaveSourcesAtOnce(t *testing.T) {
	r := newSourceRig(t, applyPlaylist)
	ch := r.channel("swap", "http://a.example/1.ts", "http://b.example/1.ts", "http://c.example/1.ts")
	list := func() string {
		s, err := r.st.StreamByID(r.ctx, ch)
		if err != nil {
			t.Fatal(err)
		}
		b, err := r.st.StreamSources(r.ctx, ch)
		if err != nil {
			t.Fatal(err)
		}
		out := s.SourceURL
		for _, x := range b {
			out += " " + x.URL
		}
		return out
	}
	src := func(urls ...string) []map[string]any {
		out := []map[string]any{}
		for _, u := range urls {
			out = append(out, map[string]any{"source_url": u})
		}
		return out
	}
	code, body := r.call("PATCH", ch, map[string]any{"source_url": "http://b.example/1.ts", "backup_sources": src("http://a.example/1.ts", "http://b.example/1.ts", "http://c.example/1.ts")}, r.h.updateStream)
	if code != 200 || list() != "http://b.example/1.ts http://a.example/1.ts http://c.example/1.ts" {
		t.Fatalf("%d %s: %s", code, body, list())
	}
	was := list()
	if code, _ := r.call("PATCH", ch, map[string]any{"source_url": "http://d.example/1.ts", "backup_sources": src("nonsense")}, r.h.updateStream); code != 400 || list() != was {
		t.Fatalf("a bad backup: %d, stored %s", code, list())
	}
	if code, _ := r.call("PATCH", ch, map[string]any{"backup_sources": src()}, r.h.updateStream); code != 200 || list() != "http://b.example/1.ts" {
		t.Fatalf("no backups: %d, stored %s", code, list())
	}
}

// TestOwnEncoderIsLiveOnly: "ingest:" is a live channel's main source. A
// movie does not take it, whether the change names the type or not, and a
// channel that has it does not become a movie.
func TestOwnEncoderIsLiveOnly(t *testing.T) {
	r := newSourceRig(t, applyPlaylist)
	film := r.channel("film", "http://a.example/film.mp4")
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE streams SET stream_type = 'vod' WHERE id = $1`, film); err != nil {
		t.Fatal(err)
	}
	live := r.channel("live", "http://a.example/1.ts")
	src := func(id int64) string {
		s, err := r.st.StreamByID(r.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return s.StreamType + " " + s.SourceURL
	}
	for _, body := range []map[string]any{
		{"source_url": "ingest:srt"},
		{"source_url": "ingest:rtmp", "stream_type": "vod"},
	} {
		if code, out := r.call("PATCH", film, body, r.h.updateStream); code != 400 || src(film) != "vod http://a.example/film.mp4" {
			t.Fatalf("a movie with %v: %d %s, stored %s", body, code, out, src(film))
		}
	}
	if code, out := r.call("PATCH", live, map[string]any{"source_url": "ingest:srt"}, r.h.updateStream); code != 200 || src(live) != "live ingest:srt" {
		t.Fatalf("a live channel: %d %s, stored %s", code, out, src(live))
	}
	if code, out := r.call("PATCH", live, map[string]any{"stream_type": "vod"}, r.h.updateStream); code != 400 || src(live) != "live ingest:srt" {
		t.Fatalf("an own encoder's channel as a movie: %d %s, stored %s", code, out, src(live))
	}
	if code, out := r.call("PATCH", live, map[string]any{"backup_sources": []map[string]any{{"source_url": "ingest:rtmp"}}}, r.h.updateStream); code != 400 {
		t.Fatalf("an own encoder as a backup: %d %s", code, out)
	}
}

// TestCheckSource: a disabled provider's source is not checked, and a
// source counts as working without a check only while the channel plays
// that one, not another.
func TestCheckSource(t *testing.T) {
	r := newSourceRig(t, applyPlaylist)
	dead := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(dead.Close)
	ch := r.channel("check", dead.URL+"/main.ts", dead.URL+"/backup.ts")
	type answer struct {
		OK      bool `json:"ok"`
		Running bool `json:"running"`
	}
	check := func(u string) (int, answer, string) {
		code, body := r.call("POST", ch, map[string]any{"url": u}, r.h.checkStream)
		var a answer
		_ = json.Unmarshal([]byte(body), &a)
		return code, a, body
	}
	r.eng.live[ch] = streamlink.ChannelLive{Online: true, Source: 1, Sources: 2} // on its backup
	if code, a, body := check(dead.URL + "/main.ts"); code != 200 || a.OK || a.Running {
		t.Errorf("the main source while the backup plays: %d %s", code, body)
	}
	if code, a, body := check(dead.URL + "/backup.ts"); code != 200 || !a.Running {
		t.Errorf("the playing backup: %d %s", code, body)
	}
	r.eng.live = map[int64]streamlink.ChannelLive{}
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE streams SET provider_id = $2 WHERE id = $1`, ch, r.prov); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE providers SET enabled = false WHERE id = $1`, r.prov); err != nil {
		t.Fatal(err)
	}
	if code, _, body := check(""); code != 409 || !strings.Contains(body, "disabled") {
		t.Errorf("a disabled provider's source: %d %s", code, body)
	}
}
