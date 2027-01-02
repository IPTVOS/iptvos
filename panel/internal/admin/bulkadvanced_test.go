package admin

import (
	"context"
	"encoding/json"
	"errors"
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
)

// TestAdvancedChange: only the options named change, by the rules of one
// channel; what a channel cannot have is said instead of saved.
func TestAdvancedChange(t *testing.T) {
	raw := func(s string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	live := func(change func(*store.ChannelSettings)) store.ChannelSettings {
		s := store.ChannelSettings{ID: 1, StreamType: "live", SourceURL: "http://source.example/1", Options: store.DefaultChannelOptions(), Fallback: "live"}
		if change != nil {
			change(&s)
		}
		return s
	}
	// null is not "leave it": an option is named with its value or not at all
	for _, bad := range []string{`{"custom_sid":"1"}`, `{"nosuch":true}`, `{"gen_pts":"yes"}`, `{"probesize":"big"}`, `{"transcode":null}`, `{"gen_pts":true,"keep_running": null}`} {
		if _, err := advancedOf(&bulkIn{Advanced: raw(bad)}); err == nil {
			t.Errorf("%s passed", bad)
		}
	}
	if _, err := advancedOf(&bulkIn{}); err == nil {
		t.Error("nothing to change passed")
	}

	c, err := advancedOf(&bulkIn{Advanced: raw(`{"transcode":"720p","gen_pts":false}`)})
	if err != nil {
		t.Fatal(err)
	}
	p, code, err := c.plan(live(func(s *store.ChannelSettings) { s.Options.LLOD, s.Options.Probesize = "v3", 1000 }))
	if err != nil || code != "" || p.Options == nil || p.Options.Transcode != "720p" || p.Options.GenPTS || p.Options.LLOD != "v3" || p.Options.Probesize != 1000 || p.Delay {
		t.Fatalf("two options of a channel with its own: %+v %q %v", p.Options, code, err)
	}
	// it has them already
	if p, _, _ := c.plan(live(func(s *store.ChannelSettings) { s.Options.Transcode, s.Options.GenPTS = "720p", false })); p.changes() {
		t.Fatalf("nothing to change: %+v", p)
	}
	// a direct source has no transcoding: it is refused with that reason, not counted as "has it
	// already", and nothing of the change is made on it
	p, code, err = c.plan(live(func(s *store.ChannelSettings) { s.Options.DirectSource = true }))
	if err != nil || code != advNoTranscode || p.changes() {
		t.Fatalf("a direct source: %+v %q %v", p, code, err)
	}
	// asked to have none: that it has
	c0, _ := advancedOf(&bulkIn{Advanced: raw(`{"transcode":""}`)})
	if p, code, _ := c0.plan(live(func(s *store.ChannelSettings) { s.Options.DirectSource = true })); code != "" || p.changes() {
		t.Fatalf("no transcoding for a direct source: %+v %q", p, code)
	}
	// a Direct Stream cannot be kept running; hours need the channel to be kept running
	c0, _ = advancedOf(&bulkIn{Advanced: raw(`{"keep_running":true}`)})
	if p, code, _ := c0.plan(live(func(s *store.ChannelSettings) { s.Options.DirectStream = true })); code != advNoKeep || p.changes() {
		t.Fatalf("keeping a Direct Stream running: %+v %q", p, code)
	}
	c0, _ = advancedOf(&bulkIn{Advanced: raw(`{"keep_from":"18:00","keep_to":"01:00"}`)})
	if _, code, _ := c0.plan(live(nil)); code != advNoKeepTimes {
		t.Fatalf("hours for a channel that is not kept running: %q", code)
	}
	if p, code, _ := c0.plan(live(func(s *store.ChannelSettings) { s.Options.KeepRunning = true })); code != "" || p.Options == nil || p.Options.KeepFrom != "18:00" {
		t.Fatalf("hours for a channel that is kept running: %+v %q", p.Options, code)
	}
	// any other option a channel does not hold as asked names the option
	c0, _ = advancedOf(&bulkIn{Advanced: raw(`{"fps_threshold":70}`)})
	if p, code, _ := c0.plan(live(nil)); code != "" || p.Options == nil || p.Options.FPSThreshold != 70 {
		t.Fatalf("a threshold: %+v %q", p.Options, code)
	}
	// a title and a channel made of files are not for this
	for _, s := range []store.ChannelSettings{live(func(s *store.ChannelSettings) { s.StreamType = "vod" }), live(func(s *store.ChannelSettings) { s.SourceURL = "playout:1" })} {
		if _, code, _ := c.plan(s); code != advNotSourced {
			t.Errorf("%s %s: %q", s.StreamType, s.SourceURL, code)
		}
	}
	// switching to a direct source takes the transcoding a channel has away
	c, _ = advancedOf(&bulkIn{Advanced: raw(`{"direct_source":true,"direct_stream":false}`)})
	p, _, err = c.plan(live(func(s *store.ChannelSettings) { s.Options.Transcode, s.Options.KeepRunning = "480p", true }))
	if err != nil || p.Options == nil || !p.Options.DirectSource || p.Options.Transcode != "" || !p.Options.KeepRunning {
		t.Fatalf("to a direct source: %+v %v", p.Options, err)
	}
	// lower qualities in the order that was asked for; none for a direct source
	c, _ = advancedOf(&bulkIn{Advanced: raw(`{"qualities":["720p","480p"]}`)})
	if p, code, err = c.plan(live(nil)); err != nil || code != "" || p.Options == nil || len(p.Options.Qualities) != 2 {
		t.Fatalf("lower qualities: %q %v %+v", code, err, p.Options)
	}
	if p, _, _ = c.plan(live(func(s *store.ChannelSettings) { s.Options.Qualities = []string{"720p", "480p"} })); p.changes() {
		t.Fatalf("the qualities it has: %+v", p)
	}
	if _, code, _ = c.plan(live(func(s *store.ChannelSettings) { s.Options.DirectSource = true })); code != advNoTranscode {
		t.Fatalf("lower qualities of a direct source: %q", code)
	}
	// a Direct Stream has no channel to keep running
	c, _ = advancedOf(&bulkIn{Advanced: raw(`{"direct_source":false,"direct_stream":true}`)})
	if p, _, _ = c.plan(live(func(s *store.ChannelSettings) { s.Options.KeepRunning = true })); p.Options == nil || p.Options.KeepRunning {
		t.Fatalf("to a Direct Stream: %+v", p.Options)
	}
	// a value no channel can have is refused for the channel
	c, _ = advancedOf(&bulkIn{Advanced: raw(`{"keep_running":true,"keep_from":"18:00","keep_to":"18:00"}`)})
	if _, _, err := c.plan(live(nil)); err == nil {
		t.Fatal("a window without a length passed")
	}
	c, _ = advancedOf(&bulkIn{Advanced: raw(`{"keep_running":true,"keep_from":"18:00","keep_to":"01:00"}`)})
	if p, _, err := c.plan(live(nil)); err != nil || p.Options == nil || !p.Options.KeepRunning || p.Options.KeepFrom != "18:00" {
		t.Fatalf("keep running: %+v %v", p.Options, err)
	}

	// Minute Delay: only with catch-up that is longer; ending the recording ends it
	five, stop := 5, "stop"
	c, _ = advancedOf(&bulkIn{MinuteDelay: &five})
	if _, code, _ := c.plan(live(nil)); code != advNoCatchup {
		t.Fatalf("a delay without catch-up: %q", code)
	}
	p, code, _ = c.plan(live(func(s *store.ChannelSettings) { s.ArchiveDays = 1 }))
	if code != "" || !p.Delay || p.Minutes != 5 || p.Fallback != "live" || p.Options != nil {
		t.Fatalf("a delay: %+v %q", p, code)
	}
	if p, _, _ := c.plan(live(func(s *store.ChannelSettings) { s.ArchiveDays, s.MinuteDelay = 1, 5 })); p.changes() {
		t.Fatalf("the delay it has: %+v", p)
	}
	c, _ = advancedOf(&bulkIn{MinuteDelay: &five, Advanced: raw(`{"allow_recording":false}`)})
	if _, code, _ := c.plan(live(func(s *store.ChannelSettings) { s.ArchiveDays = 1 })); code != advNoCatchup {
		t.Fatalf("a delay with the recording switched off: %q", code)
	}
	c, _ = advancedOf(&bulkIn{DelayFallback: &stop})
	if p, code, _ := c.plan(live(nil)); code != "" || !p.Delay || p.Minutes != 0 || p.Fallback != "stop" {
		t.Fatalf("the fallback alone: %+v %q", p, code)
	}
	bad := "never"
	if _, err := advancedOf(&bulkIn{DelayFallback: &bad}); err == nil {
		t.Fatal("an unknown fallback passed")
	}
}

// TestBulkAdvanced runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): the advanced options of many channels change
// through the channel's own PATCH, the preview counts the same channels, and
// a job takes the action.
func TestBulkAdvanced(t *testing.T) {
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
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'bulkadv%'`) }
	clean()
	defer clean()
	mk := func(slug, typ string) int64 {
		s, err := st.CreateStream(ctx, store.NewStream{Name: "Title " + slug, Slug: slug, SourceURL: "http://source.example/" + slug, StreamType: typ, Category: "Bulk advanced test"})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	plain, direct, recorded, vod := mk("bulkadv1", "live"), mk("bulkadv2", "live"), mk("bulkadv3", "live"), mk("bulkadv4", "vod")
	o := store.DefaultChannelOptions()
	o.DirectSource, o.Probesize = true, 4096
	if _, err := st.UpdateStream(ctx, direct, store.StreamPatch{EngineOptions: &o}); err != nil {
		t.Fatal(err)
	}
	seven := 7
	if _, err := st.UpdateStream(ctx, recorded, store.StreamPatch{ArchiveDays: &seven}); err != nil {
		t.Fatal(err)
	}
	ids := fmt.Sprintf(`"ids":[%d,%d,%d,%d]`, plain, direct, recorded, vod)
	call := func(fn http.HandlerFunc, body string, out any) int {
		t.Helper()
		rr := httptest.NewRecorder()
		fn(rr, httptest.NewRequest(http.MethodPost, "/api/admin/streams/bulk", strings.NewReader("{"+ids+","+body+"}")))
		if rr.Code == http.StatusOK || rr.Code == http.StatusAccepted {
			if err := json.Unmarshal(rr.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return rr.Code
	}
	opts := func(id int64) store.ChannelOptions {
		t.Helper()
		s, err := st.StreamByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return s.EngineOptions
	}

	// the preview says what would change, and changes nothing
	body := `"action":"advanced","advanced":{"transcode":"720p","keep_running":true,"keep_from":"18:00","keep_to":"01:00"}`
	var pre advancedPreview
	// the direct source cannot be transcoded: refused by name with that reason, like the title
	if code := call(h.previewBulkStreams, body, &pre); code != http.StatusOK || pre.Change != 2 || pre.Unchanged != 0 || pre.RefusedCount != 2 ||
		len(pre.Refused) != 2 || pre.Refused[0].ID != direct || pre.Refused[0].Message != h.b.T("en", advNoTranscode) ||
		pre.Refused[1].ID != vod || pre.Refused[1].Name != "Title bulkadv4" || pre.Refused[1].Message == "" {
		t.Fatalf("preview: %d %+v", code, pre)
	}
	if !opts(plain).Equal(store.DefaultChannelOptions()) {
		t.Fatal("the preview changed a channel")
	}
	var res bulkResult
	if code := call(h.bulkStreams, body, &res); code != http.StatusOK || res.OK != 2 || res.Unchanged != 0 || len(res.Failed) != 2 || res.Failed[0].ID != direct || res.Failed[1].ID != vod {
		t.Fatalf("advanced: %d %+v", code, res)
	}
	if o := opts(plain); o.Transcode != "720p" || !o.KeepRunning || o.KeepFrom != "18:00" || o.KeepTo != "01:00" || !o.GenPTS {
		t.Fatalf("a plain channel: %+v", o)
	}
	// the refused direct source is as it was: no half of the change
	if o := opts(direct); o.Transcode != "" || !o.DirectSource || o.Probesize != 4096 || o.KeepRunning {
		t.Fatalf("a direct source: %+v", o)
	}
	// again: the two have it, the refused stay refused
	if code := call(h.previewBulkStreams, body, &pre); code != http.StatusOK || pre.Change != 0 || pre.Unchanged != 2 || pre.RefusedCount != 2 {
		t.Fatalf("preview of the same: %d %+v", code, pre)
	}
	res = bulkResult{}
	if code := call(h.bulkStreams, body, &res); code != http.StatusOK || res.OK != 0 || res.Unchanged != 2 || len(res.Failed) != 2 {
		t.Fatalf("the same again: %d %+v", code, res)
	}

	// a channel's options are saved only while they are what was read: another change in between stays
	was, next := store.DefaultChannelOptions(), opts(plain)
	next.Probesize = 8192
	if _, err := st.UpdateStream(ctx, plain, store.StreamPatch{EngineOptions: &next, EngineOptionsWas: &was}); !errors.Is(err, store.ErrChangedMeanwhile) {
		t.Fatalf("options changed since they were read: %v", err)
	}
	patch, _ := json.Marshal(map[string]any{"engine_options": next, "engine_options_was": was})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/admin/streams/1", strings.NewReader(string(patch)))
	req.SetPathValue("id", strconv.FormatInt(plain, 10))
	if h.updateStream(rr, req); rr.Code != http.StatusConflict || opts(plain).Probesize == 8192 {
		t.Fatalf("a PATCH with stale options: %d %s", rr.Code, rr.Body)
	}
	was = opts(plain)
	if _, err := st.UpdateStream(ctx, plain, store.StreamPatch{EngineOptions: &next, EngineOptionsWas: &was}); err != nil || opts(plain).Probesize != 8192 {
		t.Fatalf("options as they were read: %v", err)
	}

	// Minute Delay: the engine's rules, one replan for all; switching the recording off ends the catch-up
	eng.noCatchup[plain], eng.noCatchup[direct] = true, true
	res = bulkResult{}
	if code := call(h.bulkStreams, `"action":"advanced","minute_delay":10,"delay_fallback":"stop"`, &res); code != http.StatusOK || res.OK != 1 || len(res.Failed) != 3 {
		t.Fatalf("delay: %d %+v", code, res)
	}
	if want := []string{fmt.Sprintf("delay %d 10 stop", recorded), "replan"}; !slices.Equal(eng.calls, want) {
		t.Fatalf("the engine heard %v, want %v", eng.calls, want)
	}
	res = bulkResult{}
	if code := call(h.bulkStreams, `"action":"advanced","advanced":{"allow_recording":false}`, &res); code != http.StatusOK || res.OK != 3 {
		t.Fatalf("recording off: %d %+v", code, res)
	}
	if s, _ := st.StreamByID(ctx, recorded); s.ArchiveDays != 0 || s.EngineOptions.AllowRecording || s.EngineOptions.Transcode != "720p" {
		t.Fatalf("a channel whose recording was switched off: %+v", s)
	}

	// what no channel can have, and what is not an option, is refused as a whole
	for _, bad := range []string{`"action":"advanced"`, `"action":"advanced","advanced":{"custom_sid":"x"}`, `"action":"advanced","advanced":{"transcode":7}`, `"action":"advanced","minute_delay":-1`} {
		if code := call(h.bulkStreams, bad, &res); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
		if code := call(h.previewBulkStreams, bad, &pre); code != http.StatusBadRequest {
			t.Errorf("preview of %s: %d", bad, code)
		}
	}
	// a value the channels refuse one by one, the direct source too
	res = bulkResult{}
	if code := call(h.bulkStreams, `"action":"advanced","advanced":{"transcode":"4k"}`, &res); code != http.StatusOK || res.OK != 0 || res.Unchanged != 0 || len(res.Failed) != 4 {
		t.Fatalf("an unknown profile: %d %+v", code, res)
	}

	// as a background job, for selections of any size
	var started struct {
		ID    string `json:"id"`
		Total int    `json:"total"`
	}
	if code := call(h.bulkJob("streams", h.bulkStreams), `"action":"advanced","advanced":{"gen_pts":false}`, &started); code != http.StatusAccepted || started.Total != 4 {
		t.Fatalf("job: %d %+v", code, started)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		v := bulkJobList.get(started.ID).view()
		if v.State == "done" {
			if v.OK != 3 || v.FailedCount != 1 || v.Done != 4 {
				t.Fatalf("job: %+v", v)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the job did not end: %+v", v)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if opts(plain).GenPTS || opts(direct).GenPTS {
		t.Fatal("the job changed nothing")
	}
}
