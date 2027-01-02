package streamlink

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
)

// TestPlannedRecordingOnAServer: a channel without catch-up and without a
// viewer is started and recorded for a plan by a real agent, the part
// becomes a film of the library, and afterwards the channel is not recorded
// any more. Two plans at the same time on one channel give two whole titles;
// a cancelled one gives none.
func TestPlannedRecordingOnAServer(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	for _, q := range []string{`DELETE FROM planned_recordings`, `DELETE FROM recording_rules`} {
		if _, err := pool.Exec(r.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var films int
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`,
		fmt.Sprintf("Planned films %d", time.Now().UnixNano()%1e9)).Scan(&films); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, q := range []string{`DELETE FROM planned_recordings`, `DELETE FROM recording_rules`, `DELETE FROM engine_vod_files`} {
			_, _ = pool.Exec(context.Background(), q)
		}
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, films)
	})
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, testFrame))
	t.Cleanup(src.Close)
	var ch int64
	if err := pool.QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		fmt.Sprintf("planned-%d", time.Now().UnixNano()%1e9), src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })

	dir, open := t.TempDir(), make(chan struct{})
	close(open)
	lb := r.addVODServer("recorder", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), Media: fakeMedia{gate: open}, VariantPrebuild: -1})
	lb.a.RecordTuning = agent.RecordTuning{Retry: 100 * time.Millisecond, Options: record.Options{ChunkSpan: 2 * time.Second, HoleMin: time.Second, MaxGOP: time.Second,
		Disk: record.DiskOptions{FloorBytes: 1}}}
	if err := lb.a.StartRecording(agent.RecordConfig{Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	// the server's recorders, as it reports them
	recorders := func() (out []uplink.RecordChannel) {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		if l := r.e.live[lb.id]; l != nil && l.rep.Record != nil {
			out = slices.Clone(l.rep.Record.Channels)
		}
		return out
	}
	records := func() bool {
		return slices.ContainsFunc(recorders(), func(c uplink.RecordChannel) bool { return c.Channel == chanID(ch) && c.State == "recording" })
	}
	waitUntil(t, "the server's first report", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		l := r.e.live[lb.id]
		return l != nil && l.connected && l.rep.VOD != nil && l.rep.VOD.Library
	})
	if records() {
		t.Fatal("a channel without catch-up is recorded before any plan")
	}

	const url = "/api/admin/engine/recordings"
	body := func(title string, start, end time.Time, more map[string]any) map[string]any {
		m := map[string]any{"stream_id": ch, "library_id": films, "title": title, "starts_at": start, "ends_at": end, "pre_min": 0, "post_min": 0}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	now := time.Now()
	for name, c := range map[string]struct {
		body map[string]any
		want int
	}{
		"over":        {body("x", now.Add(-time.Hour), now.Add(-time.Minute), nil), http.StatusConflict},
		"backwards":   {body("x", now.Add(time.Hour), now.Add(time.Minute), nil), http.StatusBadRequest},
		"too long":    {body("x", now.Add(time.Hour), now.Add(14*time.Hour), nil), http.StatusBadRequest},
		"no title":    {body(" ", now.Add(time.Hour), now.Add(2*time.Hour), nil), http.StatusBadRequest},
		"no library":  {body("x", now.Add(time.Hour), now.Add(2*time.Hour), map[string]any{"library_id": 0}), http.StatusBadRequest},
		"no channel":  {body("x", now.Add(time.Hour), now.Add(2*time.Hour), map[string]any{"stream_id": 1 << 40}), http.StatusConflict},
		"long margin": {body("x", now.Add(time.Hour), now.Add(2*time.Hour), map[string]any{"pre_min": 600}), http.StatusBadRequest},
	} {
		if got := r.call("POST", url, c.body, nil); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	// the check says what may go wrong and saves nothing
	var checked plannedRec
	if c := r.call("POST", url+"/check", body("x", now.Add(time.Hour), now.Add(2*time.Hour), nil), &checked); c != http.StatusOK || checked.ID != 0 || len(checked.Warnings) != 0 {
		t.Fatalf("check: %d %+v", c, checked)
	}

	list := func() (out struct {
		Plans []plannedRec `json:"plans"`
		Limit int          `json:"max_per_server"`
	}) {
		t.Helper()
		if c := r.call("GET", url, nil, &out); c != http.StatusOK {
			t.Fatalf("list: %d", c)
		}
		return out
	}
	plan := func(id int64) plannedRec {
		for _, p := range list().Plans {
			if p.ID == id {
				return p
			}
		}
		return plannedRec{}
	}
	if l := list(); len(l.Plans) != 0 || l.Limit != planLimitDefault {
		t.Fatalf("list before: %+v", l)
	}

	// two plans over the same seconds
	var first, second plannedRec
	start := time.Now().Add(2 * time.Second)
	if c := r.call("POST", url, body("Planned One", start, start.Add(5*time.Second), nil), &first); c != http.StatusCreated {
		t.Fatalf("plan: %d", c)
	}
	if c := r.call("POST", url, body("Planned Two", start.Add(2*time.Second), start.Add(7*time.Second), nil), &second); c != http.StatusCreated ||
		!slices.Contains(second.Warnings, planWarning{Code: planErrOverlap, Arg: "Planned One"}) {
		t.Fatalf("second plan: %d %+v", c, second.Warnings)
	}
	waitUntil(t, "the channel recorded for the plan, without a viewer", 15*time.Second, records)
	if p := plan(first.ID); p.State != planRecording {
		t.Fatalf("while it records: %+v", p)
	}
	r.e.mu.Lock()
	asked := r.e.chanInfo[chanID(ch)]
	r.e.mu.Unlock()
	if !asked.Plan.on() || asked.Rec.Days != 0 || asked.Timeshift {
		t.Fatalf("the channel's own recording setting changed: %+v", asked)
	}
	for _, id := range []int64{first.ID, second.ID} {
		waitUntil(t, "a title", 40*time.Second, func() bool {
			p := plan(id)
			if p.State == planFailed {
				t.Fatalf("failed: %+v", p)
			}
			return p.State == planDone && p.ItemID != nil && p.Server != nil && *p.Server == lb.id
		})
	}
	items, err := r.st.CatalogItems(r.ctx, films)
	if err != nil || len(items) != 2 {
		t.Fatalf("titles: %+v %v", items, err)
	}
	titles := []string{items[0].Title, items[1].Title}
	slices.Sort(titles)
	if titles[0] != "Planned One" || titles[1] != "Planned Two" {
		t.Errorf("titles %q", titles)
	}
	for _, id := range []int64{first.ID, second.ID} {
		if f := r.vodFile(*plan(id).FileID); f.Size == 0 || f.Duration < 2 {
			t.Errorf("file of plan %d: %d bytes, %.1f s", id, f.Size, f.Duration)
		}
	}
	// afterwards the channel is what it was: not recorded
	waitUntil(t, "the recording stopped after the plans", 15*time.Second, func() bool {
		return !slices.ContainsFunc(recorders(), func(c uplink.RecordChannel) bool { return c.Channel == chanID(ch) })
	})

	// a plan that is cancelled while it records: the recording stops, no title
	var third plannedRec
	start = time.Now().Add(time.Second)
	if c := r.call("POST", url, body("Planned Three", start, start.Add(time.Minute), map[string]any{"viewers_first": true}), &third); c != http.StatusCreated {
		t.Fatalf("third plan: %d", c)
	}
	waitUntil(t, "recording again", 15*time.Second, records)
	// while it records only its end can be changed
	var edited plannedRec
	if c := r.call("PUT", fmt.Sprintf("%s/%d", url, third.ID), body("Another Title", start, start.Add(2*time.Minute), map[string]any{"post_min": 3}), &edited); c != http.StatusOK ||
		edited.Title != "Planned Three" || edited.End.Sub(start) < 119*time.Second || edited.Post != 3 {
		t.Fatalf("edit while recording: %d %+v", c, edited)
	}
	if c := r.call("DELETE", fmt.Sprintf("%s/%d", url, third.ID), nil, nil); c != http.StatusConflict {
		t.Errorf("deleted while recording: %d", c)
	}
	if c := r.call("POST", fmt.Sprintf("%s/%d/cancel", url, third.ID), nil, nil); c != http.StatusOK {
		t.Fatalf("cancel: %d", c)
	}
	waitUntil(t, "the recording stopped after the cancel", 15*time.Second, func() bool {
		return !slices.ContainsFunc(recorders(), func(c uplink.RecordChannel) bool { return c.Channel == chanID(ch) })
	})
	if p := plan(third.ID); p.State != planCancelled || p.FileID != nil {
		t.Fatalf("cancelled: %+v", p)
	}
	if c := r.call("POST", fmt.Sprintf("%s/%d/cancel", url, third.ID), nil, nil); c != http.StatusConflict {
		t.Errorf("cancelled twice: %d", c)
	}
	if c := r.call("DELETE", fmt.Sprintf("%s/%d", url, third.ID), nil, nil); c != http.StatusNoContent {
		t.Errorf("remove from the list: %d", c)
	}
	if items, _ := r.st.CatalogItems(r.ctx, films); len(items) != 2 {
		t.Errorf("%d titles after the cancelled plan", len(items))
	}

	// the limit
	if c := r.call("PUT", url+"/settings", map[string]any{"max_per_server": 0}, nil); c != http.StatusBadRequest {
		t.Errorf("limit 0: %d", c)
	}
	if c := r.call("PUT", url+"/settings", map[string]any{"max_per_server": 3}, nil); c != http.StatusOK || list().Limit != 3 {
		t.Errorf("limit: %d %d", c, list().Limit)
	}
}

// TestPlannedRulesAPI: a rule is previewed before it is saved, plans the
// guide's episodes when it is, and takes its plans along when it is changed
// or deleted.
func TestPlannedRulesAPI(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	clean := func() {
		for _, q := range []string{`DELETE FROM planned_recordings`, `DELETE FROM recording_rules`} {
			_, _ = pool.Exec(context.Background(), q)
		}
	}
	clean()
	t.Cleanup(clean)
	var shows int
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'series', 'remote') RETURNING id`,
		fmt.Sprintf("Planned shows %d", time.Now().UnixNano()%1e9)).Scan(&shows); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, shows) })
	var ch, epg int64
	if err := pool.QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'http://source.example.test/x.ts') RETURNING id`,
		fmt.Sprintf("rules-%d", time.Now().UnixNano()%1e9)).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	guide := fmt.Sprintf("rules.%d", ch)
	if err := pool.QueryRow(r.ctx, `INSERT INTO epg_sources (name, url) VALUES ($1, 'http://guide.example.test/x.xml') RETURNING id`, guide).Scan(&epg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM epg_sources WHERE id = $1`, epg) })
	day := time.Now().Truncate(time.Hour).Add(24 * time.Hour)
	for _, q := range []struct {
		sql  string
		args []any
	}{{`UPDATE streams SET epg_channel_id = $1 WHERE id = $2`, []any{guide, ch}},
		{`INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, $2, 'x')`, []any{epg, guide}},
		{`INSERT INTO epg_programmes (source_id, channel_id, start, stop, title, sub_title, season, episode, shown) VALUES
			($1, $2, $3, $3::timestamptz + interval '1 hour', 'The Show', 'One', 2, 4, 1),
			($1, $2, $3::timestamptz + interval '1 day', $3::timestamptz + interval '25 hours', 'The Show', 'Old', 1, 9, 2),
			($1, $2, $3::timestamptz + interval '2 days', $3::timestamptz + interval '49 hours', 'The Show', 'Two', 2, 5, 1),
			($1, $2, $3::timestamptz + interval '3 hours', $3::timestamptz + interval '4 hours', 'The News', '', 0, 0, 0)`, []any{epg, guide, day}}} {
		if _, err := pool.Exec(r.ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	const url = "/api/admin/engine/recordings"
	var info struct {
		Why        string
		HasGuide   bool `json:"has_guide"`
		Repeats    bool
		Episodes   bool
		Programmes []struct{ Title string }
	}
	if c := r.call("GET", fmt.Sprintf("%s/guide?stream_id=%d", url, ch), nil, &info); c != http.StatusOK || info.Why != "" || !info.HasGuide || !info.Repeats || !info.Episodes || len(info.Programmes) != 4 {
		t.Fatalf("guide: %d %+v", c, info)
	}
	rule := map[string]any{"stream_id": ch, "guide_title": "the show", "library_id": shows, "title": "The Show", "season": 1, "pre_min": 2, "post_min": 10,
		"only_new": true, "keep": "last", "keep_n": 5, "weekdays": []int{}}
	var preview struct{ Hits []ruleHit }
	if c := r.call("POST", url+"/rules/preview", rule, &preview); c != http.StatusOK || len(preview.Hits) != 3 {
		t.Fatalf("preview: %d %+v", c, preview)
	}
	if h := preview.Hits; h[0].Skip != "" || h[0].Plan.Season != 2 || h[0].Plan.Episode != 4 || h[1].Skip != "repeat" || h[2].Plan.Episode != 5 {
		t.Fatalf("preview hits: %+v", h)
	}
	var n int
	if err := pool.QueryRow(r.ctx, `SELECT count(*) FROM planned_recordings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the preview saved %d plans", n)
	}
	for name, bad := range map[string]map[string]any{"keep": {"keep": "some"}, "keep_n": {"keep_n": 0}, "weekday": {"weekdays": []int{7}}, "window": {"from_minute": 60},
		"title": {"guide_title": " "}, "season": {"season": -1}} {
		b := map[string]any{}
		for k, v := range rule {
			b[k] = v
		}
		for k, v := range bad {
			b[k] = v
		}
		if c := r.call("POST", url+"/rules", b, nil); c != http.StatusBadRequest {
			t.Errorf("bad %s: %d", name, c)
		}
	}
	var saved recRule
	if c := r.call("POST", url+"/rules", rule, &saved); c != http.StatusCreated || saved.ID == 0 {
		t.Fatalf("rule: %d", c)
	}
	count := func(where string) (n int) {
		t.Helper()
		if err := pool.QueryRow(r.ctx, `SELECT count(*) FROM planned_recordings WHERE rule_id = $1 AND `+where, saved.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("state = 'planned'") != 2 {
		t.Fatalf("%d plans of the rule", count("true"))
	}
	// one episode is cancelled; the rule, changed to take repeats too, plans the repeat and leaves the cancelled one
	var first int64
	if err := pool.QueryRow(r.ctx, `SELECT id FROM planned_recordings WHERE rule_id = $1 ORDER BY starts_at LIMIT 1`, saved.ID).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if c := r.call("POST", fmt.Sprintf("%s/%d/cancel", url, first), nil, nil); c != http.StatusOK {
		t.Fatalf("cancel: %d", c)
	}
	rule["only_new"] = false
	if c := r.call("PUT", fmt.Sprintf("%s/rules/%d", url, saved.ID), rule, nil); c != http.StatusOK {
		t.Fatalf("change the rule: %d", c)
	}
	if count("state = 'planned'") != 2 || count("state = 'cancelled'") != 1 {
		t.Fatalf("after the change: %d planned, %d cancelled", count("state = 'planned'"), count("state = 'cancelled'"))
	}
	// an episode whose time was set by hand: it no longer follows the guide, and a change of the rule leaves it as it is
	var last plannedRec
	if err := pool.QueryRow(r.ctx, `SELECT id FROM planned_recordings WHERE rule_id = $1 AND state = 'planned' ORDER BY starts_at DESC LIMIT 1`, saved.ID).Scan(&last.ID); err != nil {
		t.Fatal(err)
	}
	if c := r.call("GET", url, nil, nil); c != http.StatusOK {
		t.Fatalf("list: %d", c)
	}
	last, err := r.e.d.plan(r.ctx, last.ID)
	if err != nil || !last.follows() {
		t.Fatalf("a rule's plan follows the guide: %+v %v", last, err)
	}
	edit := map[string]any{"stream_id": ch, "library_id": shows, "title": last.Title, "season": last.Season, "episode": last.Episode, "guide_title": last.GuideTitle,
		"starts_at": last.Start.Add(-15 * time.Minute), "ends_at": last.End, "pre_min": 0, "post_min": 30, "viewers_first": true, "version": last.Version}
	if c := r.call("PUT", fmt.Sprintf("%s/%d", url, last.ID), edit, nil); c != http.StatusOK {
		t.Fatalf("edit a plan: %d", c)
	}
	if c := r.call("PUT", fmt.Sprintf("%s/%d", url, last.ID), edit, nil); c != http.StatusConflict { // as somebody else read it before
		t.Fatalf("an edit of what was changed meanwhile: %d", c)
	}
	rule["post_min"] = 20
	if c := r.call("PUT", fmt.Sprintf("%s/rules/%d", url, saved.ID), rule, nil); c != http.StatusOK {
		t.Fatalf("change the rule again: %d", c)
	}
	if got, err := r.e.d.plan(r.ctx, last.ID); err != nil || !got.Fixed || !got.Edited || got.follows() || got.Post != 30 || !got.Start.Equal(last.Start.Add(-15*time.Minute)) {
		t.Fatalf("the plan changed by hand: %+v %v", got, err)
	}
	if count("state = 'planned'") != 2 || count("state = 'planned' AND post_min = 20") != 1 {
		t.Fatalf("after the second change: %d planned, %d anew", count("state = 'planned'"), count("state = 'planned' AND post_min = 20"))
	}
	stale := map[string]any{"version": 999}
	for k, v := range rule {
		stale[k] = v
	}
	if c := r.call("PUT", fmt.Sprintf("%s/rules/%d", url, saved.ID), stale, nil); c != http.StatusConflict {
		t.Fatalf("a rule somebody else changed: %d", c)
	}

	// "keep" is changed: what the rule recorded before is deleted only when the operator says so, with the number he was shown
	for i := 1; i <= 3; i++ {
		name, _ := keepName("The Show", 0, 1, i, true)
		f, err := r.e.d.addVOD(r.ctx, VODFile{State: vodReady, Source: "record", SourceRef: "{}", Name: name, Kind: "series", LibraryID: &shows})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files WHERE id = $1`, f.ID) })
		at := time.Now().Add(-time.Duration(10-i) * 24 * time.Hour)
		if _, err := pool.Exec(r.ctx, `INSERT INTO planned_recordings (stream_id, channel_name, rule_id, library_id, title, season, episode, starts_at, ends_at, state, file_id, finished_at)
			VALUES ($1, 'x', $2, $3, 'The Show', 1, $4, $5, $5::timestamptz + interval '1 hour', 'done', $6, $5::timestamptz + interval '1 hour')`, ch, saved.ID, shows, i, at, f.ID); err != nil {
			t.Fatal(err)
		}
	}
	rule["keep_n"] = 1
	var older struct {
		KeepOlder int `json:"keep_older"`
	}
	rule["id"] = saved.ID
	if c := r.call("POST", url+"/rules/preview", rule, &older); c != http.StatusOK || older.KeepOlder != 2 {
		t.Fatalf("preview of a changed keep: %d %+v", c, older)
	}
	if c := r.call("PUT", fmt.Sprintf("%s/rules/%d", url, saved.ID), rule, nil); c != http.StatusConflict {
		t.Fatalf("keep changed without an answer: %d", c)
	}
	rule["older"], rule["older_n"] = "delete", 5
	if c := r.call("PUT", fmt.Sprintf("%s/rules/%d", url, saved.ID), rule, nil); c != http.StatusConflict {
		t.Fatalf("keep changed with another number than shown: %d", c)
	}
	rule["older"], rule["older_n"] = "keep", 0
	if c := r.call("PUT", fmt.Sprintf("%s/rules/%d", url, saved.ID), rule, nil); c != http.StatusOK || count("expires") != 0 {
		t.Fatalf("keep them: %d, %d may go", c, count("expires"))
	}
	rule["keep_n"], rule["older"], rule["older_n"] = 2, "delete", 1
	if c := r.call("PUT", fmt.Sprintf("%s/rules/%d", url, saved.ID), rule, nil); c != http.StatusOK || count("expires") != 1 || count("expires AND episode = 1") != 1 {
		t.Fatalf("delete the one named: %d, %d may go", c, count("expires"))
	}
	delete(rule, "older")
	delete(rule, "older_n")
	delete(rule, "id")
	if _, err := pool.Exec(r.ctx, `DELETE FROM planned_recordings WHERE rule_id = $1 AND state = 'done'`, saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(r.ctx, `DELETE FROM planned_recordings WHERE id = $1`, last.ID); err != nil {
		t.Fatal(err)
	}
	if c := r.call("DELETE", fmt.Sprintf("%s/rules/%d", url, saved.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete the rule: %d", c)
	}
	if err := pool.QueryRow(r.ctx, `SELECT count(*) FROM planned_recordings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d plans after the rule was deleted", n)
	}
}
