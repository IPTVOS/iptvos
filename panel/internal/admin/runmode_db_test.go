package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

func TestRunModeOf(t *testing.T) {
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		in bulkIn
		ok bool
	}{
		{bulkIn{RunMode: "live"}, true},
		{bulkIn{RunMode: "on_demand"}, true},
		{bulkIn{RunMode: "stopped"}, true},
		{bulkIn{}, false},
		{bulkIn{RunMode: "always"}, false},
		{bulkIn{RunMode: "live", KeepFrom: str("18:00"), KeepTo: str("01:00")}, true},
		{bulkIn{RunMode: "live", KeepFrom: str(""), KeepTo: str("")}, true},
		{bulkIn{RunMode: "live", KeepFrom: str("18:00")}, false},
		{bulkIn{RunMode: "live", KeepFrom: str("18:00"), KeepTo: str("18:00")}, false},
		{bulkIn{RunMode: "live", KeepFrom: str("24:00"), KeepTo: str("18:00")}, false},
		{bulkIn{RunMode: "on_demand", KeepFrom: str("18:00"), KeepTo: str("01:00")}, false},
	} {
		if _, _, msg := runModeOf(&c.in); (msg == "") != c.ok {
			t.Errorf("%+v: %q", c.in, msg)
		}
	}
}

// TestRunMode runs against a throwaway database (IPTVOS_TEST_DATABASE_URL):
// the three modes of a channel through create, PATCH and the mass action; a
// stop remembers the mode; what runs anyway cannot be on demand; the preview
// names the providers with too few connections.
func TestRunMode(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st, h.c = st, c
	eng := &fakeEngine2{noCatchup: map[int64]bool{}}
	h.engine2 = eng
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'runmode%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM providers WHERE name = 'Run mode test'`)
	}
	clean()
	defer clean()

	call := func(fn http.HandlerFunc, id int64, body string, out any) int {
		t.Helper()
		rr := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/admin/streams", strings.NewReader(body))
		r.SetPathValue("id", strconv.FormatInt(id, 10))
		fn(rr, r)
		if rr.Code < 300 && out != nil {
			if err := json.Unmarshal(rr.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return rr.Code
	}
	get := func(id int64) *store.Stream {
		t.Helper()
		s, err := st.StreamByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := func(id int64, mode, held string, keep bool) {
		t.Helper()
		if s := get(id); s.RunMode != mode || s.RunHeld != held || s.EngineOptions.KeepRunning != keep || (s.StoppedAt != nil) != (mode == store.RunStopped) {
			t.Fatalf("mode %q held %q keep %v stopped %v; want %q %q %v", s.RunMode, s.RunHeld, s.EngineOptions.KeepRunning, s.StoppedAt, mode, held, keep)
		}
	}

	var made store.Stream
	create := func(slug, extra string) int64 {
		t.Helper()
		made = store.Stream{}
		if code := call(h.createStream, 0, `{"name":"`+slug+`","stream_slug":"`+slug+`","source_url":"http://source.example/`+slug+`"`+extra+`}`, &made); code != http.StatusCreated {
			t.Fatalf("create %s: %d", slug, code)
		}
		return made.ID
	}
	one := create("runmode1", "")
	want(one, "on_demand", "", false)
	want(create("runmode2", `,"run_mode":"live"`), "live", "", true)
	want(create("runmode3", `,"run_mode":"stopped"`), "stopped", "", false)
	if code := call(h.createStream, 0, `{"name":"x","stream_slug":"runmode9","source_url":"http://source.example/x","run_mode":"on"}`, nil); code != http.StatusBadRequest {
		t.Fatalf("an unknown mode: %d", code)
	}

	// a stop remembers Live; Live and On demand end it
	patch := func(id int64, body string) int { t.Helper(); return call(h.updateStream, id, body, nil) }
	for _, x := range []struct {
		body, mode string
		keep       bool
	}{
		{`{"run_mode":"live"}`, "live", true}, {`{"run_mode":"stopped"}`, "stopped", true}, {`{"run_mode":"live"}`, "live", true},
		{`{"run_mode":"stopped"}`, "stopped", true}, {`{"run_mode":"on_demand"}`, "on_demand", false},
		{`{"engine_options":{"keep_running":true}}`, "live", true}, {`{"engine_options":{"keep_running":true},"run_mode":"on_demand"}`, "on_demand", false},
		{`{"engine_options":{"keep_running":true,"keep_from":"18:00","keep_to":"01:00"},"run_mode":"live"}`, "live", true},
	} {
		if code := patch(one, x.body); code != http.StatusOK {
			t.Fatalf("%s: %d", x.body, code)
		}
		want(one, x.mode, "", x.keep)
	}
	if o := get(one).EngineOptions; o.KeepFrom != "18:00" || o.KeepTo != "01:00" {
		t.Fatalf("the times: %+v", o)
	}

	// catch-up runs all the time: Live, and not on demand; a stop still stops it
	if code := patch(one, `{"run_mode":"on_demand","archive_days":3}`); code != http.StatusConflict {
		t.Fatalf("on demand with catch-up: %d", code)
	}
	want(one, "live", "", true) // nothing was saved
	if code := patch(one, `{"run_mode":"on_demand"}`); code != http.StatusOK {
		t.Fatal(code)
	}
	if code := patch(one, `{"archive_days":3}`); code != http.StatusOK {
		t.Fatal(code)
	}
	want(one, "live", "catchup", false)
	if code := patch(one, `{"run_mode":"stopped"}`); code != http.StatusOK {
		t.Fatal(code)
	}
	want(one, "stopped", "catchup", false)
	if code := patch(one, `{"run_mode":"on_demand"}`); code != http.StatusConflict {
		t.Fatalf("a stopped channel with catch-up: %d", code)
	}
	if code := patch(one, `{"run_mode":"on_demand","archive_days":0}`); code != http.StatusOK {
		t.Fatal(code)
	}
	want(one, "on_demand", "", false)

	// a channel sent to other platforms, while that is on
	if _, err := pool.Exec(ctx, `INSERT INTO engine_channel_pushes (stream_id, name, url, stream_key_enc) VALUES ($1, 'x', 'rtmp://push.example/live', 'x')`, one); err != nil {
		t.Fatal(err)
	}
	want(one, "live", "push", false)
	if code := patch(one, `{"run_mode":"on_demand"}`); code != http.StatusConflict {
		t.Fatalf("on demand while it is sent on: %d", code)
	}
	if _, err := pool.Exec(ctx, `UPDATE engine_channel_pushes SET enabled = false WHERE stream_id = $1`, one); err != nil {
		t.Fatal(err)
	}
	want(one, "on_demand", "", false)

	// many at once: three channels of a provider with two connections, one with
	// catch-up, a direct stream, a title
	var prov int64
	if err := pool.QueryRow(ctx, `INSERT INTO providers (name, url_enc, host, max_connections) VALUES ('Run mode test', '', '', 1) RETURNING id`).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO provider_accounts (provider_id, username, password_enc, max_connections) VALUES ($1, 'second', 'x', 1)`, prov); err != nil {
		t.Fatal(err)
	}
	p := fmt.Sprintf(`,"provider_id":%d`, prov)
	a, b, rec, direct := create("runmodea", p), create("runmodeb", p), create("runmodec", p+`,"archive_days":2`), create("runmoded", p)
	if code := patch(direct, `{"engine_options":{"direct_stream":true}}`); code != http.StatusOK {
		t.Fatal(code)
	}
	vod, err := st.CreateStream(ctx, store.NewStream{Name: "Title", Slug: "runmodev", SourceURL: "http://source.example/v.mp4", StreamType: "vod"})
	if err != nil {
		t.Fatal(err)
	}
	if vod.RunMode != "" {
		t.Fatalf("a title has a mode: %q", vod.RunMode)
	}
	bulk := func(more string) string {
		return fmt.Sprintf(`{"ids":[%d,%d,%d,%d,%d,999999999],"action":"run_mode",%s}`, a, b, rec, direct, vod.ID, more)
	}
	var pre advancedPreview
	if code := call(h.previewBulkStreams, 0, bulk(`"run_mode":"live"`), &pre); code != http.StatusOK || pre.Change != 3 || pre.Unchanged != 0 || pre.RefusedCount != 2 {
		t.Fatalf("preview: %d %+v", code, pre)
	}
	want(a, "on_demand", "", false)
	var res bulkResult
	if code := call(h.bulkStreams, 0, bulk(`"run_mode":"live","keep_from":"18:00","keep_to":"01:00"`), &res); code != http.StatusOK || res.OK != 3 || len(res.Failed) != 3 {
		t.Fatalf("live: %d %+v", code, res)
	}
	want(a, "live", "", true)
	want(rec, "live", "catchup", true)
	want(direct, "on_demand", "", false)
	if o := get(b).EngineOptions; o.KeepFrom != "18:00" || o.KeepTo != "01:00" || !o.GenPTS {
		t.Fatalf("the times of many: %+v", o)
	}
	res = bulkResult{}
	if code := call(h.bulkStreams, 0, bulk(`"run_mode":"live"`), &res); code != http.StatusOK || res.OK != 0 || res.Unchanged != 3 {
		t.Fatalf("live again keeps the times: %d %+v", code, res)
	}
	res = bulkResult{}
	if code := call(h.bulkStreams, 0, bulk(`"run_mode":"on_demand"`), &res); code != http.StatusOK || res.OK != 2 || res.Unchanged != 1 || len(res.Failed) != 3 || res.Failed[0].ID != rec {
		t.Fatalf("on demand: %d %+v", code, res)
	}
	res = bulkResult{}
	if code := call(h.bulkStreams, 0, bulk(`"run_mode":"stopped"`), &res); code != http.StatusOK || res.OK != 4 || len(res.Failed) != 2 {
		t.Fatalf("stopped: %d %+v", code, res)
	}
	want(a, "stopped", "", false)
	want(rec, "stopped", "catchup", true)
	res = bulkResult{}

	// what the channels do now: by the servers, a stop goes first
	eng.states = map[int64]streamlink.RunState{one: {State: "down", Reason: "update_agent"}, a: {State: "running"}, b: {State: "idle"}}
	rr := httptest.NewRecorder()
	h.listStreams(rr, httptest.NewRequest(http.MethodGet, "/api/admin/streams", nil))
	var list []store.Stream
	if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	state := func(id int64) string {
		return list[slices.IndexFunc(list, func(s store.Stream) bool { return s.ID == id })].RunState
	}
	if state(one) != "down" || state(a) != "stopped" || state(vod.ID) != "" {
		t.Fatalf("states: %q %q %q", state(one), state(a), state(vod.ID))
	}
	// the states cost a look at every channel the servers report: a change of
	// many leaves them out, a saved channel asks once, for itself
	eng.stateAsks = 0
	if code := call(h.bulkStreams, 0, fmt.Sprintf(`{"ids":[%d,%d,%d,%d],"action":"name_sync_on"}`, one, a, b, rec), &res); code != http.StatusOK || res.OK != 4 || eng.stateAsks != 0 {
		t.Fatalf("a change of many: %d %+v, asked %d times", code, res, eng.stateAsks)
	}
	var saved store.Stream
	if code := call(h.updateStream, one, `{"notes":"x"}`, &saved); code != http.StatusOK || saved.RunState != "down" || saved.RunReason != "update_agent" || eng.stateAsks != 1 {
		t.Fatalf("one saved: %d %q %q, asked %d times", code, saved.RunState, saved.RunReason, eng.stateAsks)
	}
	var now struct{ Down map[string][]int64 }
	if code := call(h.runStates, 0, ``, &now); code != http.StatusOK || len(now.Down) != 1 || !slices.Equal(now.Down["update_agent"], []int64{one}) {
		t.Fatalf("run states: %d %+v", code, now)
	}
}
