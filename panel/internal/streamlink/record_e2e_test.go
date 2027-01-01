package streamlink

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
)

// notes collects the engine's notifications.
type notes struct {
	mu  sync.Mutex
	evs []alert.Event
}

func (n *notes) Notify(ev alert.Event) {
	n.mu.Lock()
	n.evs = append(n.evs, ev)
	n.mu.Unlock()
}

// count is how many notifications with key went out.
func (n *notes) count(key string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := 0
	for _, ev := range n.evs {
		if ev.Key == key {
			c++
		}
	}
	return c
}

// recordedOn is channel ch as server l records or delays it (nil: not there).
func recordedOn(l *testLB, ch int64) *agent.RecordChannelView {
	v := l.a.Status().Recording
	if v == nil {
		return nil
	}
	for _, c := range v.Channels {
		if c.ID == fmt.Sprintf("c%d", ch) && c.Here {
			return &c
		}
	}
	return nil
}

// panelGet asks the panel for path as a player at ip would; it returns the
// status and the redirect.
func (r *rig) panelGet(path, ip string) (int, string) {
	r.t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.RemoteAddr = net.JoinHostPort(ip, "40000")
	w := httptest.NewRecorder()
	r.xc.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		r.t.Logf("panel %s: %d %s", path, w.Code, strings.TrimSpace(w.Body.String()))
	}
	return w.Code, w.Header().Get("Location")
}

// TestRecordingOnTimeshiftServer runs the panel with two stream servers that
// record (IPTVOS_TEST_DATABASE_URL): the recording settings reach only the
// channel's timeshift server; a catch-up URL is redirected there with a
// token and plays the archive; a Minute Delay channel's viewers go there and
// play delayed; a new retention applies without stopping the recording; a
// full recording disk raises one alarm per state (and the recorder's
// failure), the all-clear follows; the timeshift server gone: the recording
// and the delayed viewers move to the other server.
func TestRecordingOnTimeshiftServer(t *testing.T) {
	n := &notes{}
	r := newRig(t, func(o *Options) { o.Notify, o.RecordAlarmAfter = n, time.Millisecond })
	var used sync.Map // server id → *atomic.Int64: used per mille of its recording disk
	r.setup = func(l *testLB, a *agent.Agent) {
		u, _ := used.LoadOrStore(l.id, &atomic.Int64{})
		pm := u.(*atomic.Int64)
		if pm.Load() == 0 {
			pm.Store(500)
		}
		a.RecordTuning = agent.RecordTuning{Minute: 100 * time.Millisecond, DelayLead: 50 * time.Millisecond, Retry: 100 * time.Millisecond,
			Options: record.Options{ChunkSpan: 2 * time.Second, HoleMin: time.Second, MaxGOP: time.Second,
				Disk: record.DiskOptions{Every: 50 * time.Millisecond, FloorBytes: 1, Usage: func(string) (record.Usage, error) {
					const total = 1 << 40
					return record.Usage{Total: total, Free: uint64(total - total/1000*pm.Load())}, nil
				}}}}
		if err := a.StartRecording(agent.RecordConfig{Dir: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, testFrame))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("rec-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, archive_days) VALUES ($1, $1, $2, 1) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	r.line("recviewer", "recpass", 0)
	l1, l2 := r.addServer("rec-one"), r.addServer("rec-two")
	waitUntil(t, "two servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[l1.id].Connected && s[l2.id].Connected
	})

	// the source on l1, the recording on l2: only l2 gets the settings
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l1.id}, {"id": l2.id}}, "timeshift_server": l2.id})
	waitUntil(t, "l2 records", 10*time.Second, func() bool {
		c := recordedOn(l2, ch)
		return c != nil && c.State == "recording" && c.TimeshiftDays == 1 && c.ArchiveSeconds >= 2
	})
	if recordedOn(l1, ch) != nil {
		t.Fatal("the source server records too")
	}
	var info delayConf
	if c := r.call("GET", fmt.Sprintf("/api/admin/engine/channels/%d/delay", ch), nil, &info); c != http.StatusOK ||
		info.RecordServer != l2.id || info.RecordServerName != "rec-two" || !info.RecordPinned || !info.RecordReady {
		t.Fatalf("recording server for the editor: %d %+v", c, info)
	}

	// catch-up: redirected to l2 with a token, plays the archive
	began := time.Now().Add(-30 * time.Second)
	code, loc := r.panelGet(fmt.Sprintf("/timeshift/recviewer/recpass/5/%d/%d.ts", began.Unix(), ch), "127.0.0.1")
	want := fmt.Sprintf("/timeshift/-/-/5/%d/%d.ts?t=", began.Unix(), ch)
	if code != http.StatusFound || !strings.HasPrefix(loc, "http://"+l2.v4) || !strings.Contains(loc, want) {
		t.Fatalf("catch-up: %d %s", code, loc)
	}
	v := r.play(loc, false)
	v.playing(t)
	if c := recordedOn(l2, ch); c.Timeshifts == 0 {
		t.Fatal("not played from the archive")
	}
	// the PHP form too
	code, loc = r.panelGet(fmt.Sprintf("/streaming/timeshift.php?username=recviewer&password=recpass&stream=%d&start=%d&duration=5", ch, began.Unix()), "127.0.0.1")
	if code != http.StatusFound || !strings.HasPrefix(loc, "http://"+l2.v4) || !strings.Contains(loc, want) {
		t.Fatalf("catch-up (timeshift.php): %d %s", code, loc)
	}

	// Minute Delay: bounded by the catch-up, then every viewer goes to l2
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d/delay", ch), map[string]any{"minute_delay": 1440}, nil); c != http.StatusBadRequest {
		t.Fatalf("a delay as long as the catch-up: %d", c)
	}
	var d delayConf
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d/delay", ch), map[string]any{"minute_delay": 10}, &d); c != http.StatusOK ||
		d.MinuteDelay != 10 || d.DelayFallback != "live" || d.ArchiveDays != 1 {
		t.Fatalf("delay: %d %+v", c, d)
	}
	waitUntil(t, "l2 delays", 10*time.Second, func() bool {
		c := recordedOn(l2, ch)
		return c != nil && c.MinuteDelay == 10
	})
	for i := range 3 {
		code, loc := r.panelPlay("recviewer", "recpass", ch, "127.0.0.1")
		if code != http.StatusFound || !strings.HasPrefix(loc, "http://"+l2.v4+"/live/") {
			t.Fatalf("delayed viewer %d: %d %s", i, code, loc)
		}
	}
	_, loc = r.panelPlay("recviewer", "recpass", ch, "127.0.0.1")
	dv := r.play(loc, false)
	dv.playing(t)
	if c := recordedOn(l2, ch); c.DelayViewers == 0 {
		t.Fatalf("not played delayed: %+v", c)
	}

	// a new retention: applied, the recording goes on
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE streams SET archive_days = 3 WHERE id = $1`, ch); err != nil {
		t.Fatal(err)
	}
	r.e.Replan(r.ctx)
	waitUntil(t, "retention 3 days", 10*time.Second, func() bool {
		c := recordedOn(l2, ch)
		return c != nil && c.TimeshiftDays == 3 && c.State == "recording"
	})
	dv.playing(t)

	// the recording disk fills up: one alarm per level, the recorder's
	// failure, then the all-clear
	pm, _ := used.Load(l2.id)
	pm.(*atomic.Int64).Store(930)
	waitUntil(t, "prune alarm", 10*time.Second, func() bool { return n.count("notify.record_disk_prune") == 1 })
	time.Sleep(300 * time.Millisecond)
	if c := n.count("notify.record_disk_prune"); c != 1 {
		t.Fatalf("prune alarm sent %d times", c)
	}
	pm.(*atomic.Int64).Store(980)
	waitUntil(t, "stop alarm and the recorder's failure", 10*time.Second, func() bool {
		return n.count("notify.record_disk_stop") == 1 && n.count("notify.record_failed") == 1
	})
	pm.(*atomic.Int64).Store(500)
	waitUntil(t, "all-clear", 10*time.Second, func() bool {
		return n.count("notify.record_disk_ok") == 1 && n.count("notify.record_resumed") == 1
	})
	if n.count("notify.record_disk_warn") != 0 || n.count("notify.record_disk_stop") != 1 {
		t.Fatalf("alarms: %+v", n.evs)
	}

	// the timeshift server gone: the recording moves to l1, delayed viewers follow
	l2.kill()
	waitUntil(t, "l1 records", 15*time.Second, func() bool {
		c := recordedOn(l1, ch)
		return c != nil && c.State == "recording" && c.MinuteDelay == 10
	})
	waitUntil(t, "delayed viewers on l1", 10*time.Second, func() bool {
		code, loc := r.panelPlay("recviewer", "recpass", ch, "127.0.0.1")
		return code == http.StatusFound && strings.HasPrefix(loc, "http://"+l1.v4+"/live/")
	})
	if p, _ := r.plan(ch); p.Roles.Timeshift != l1.id {
		t.Fatalf("timeshift role: %+v", p.Roles)
	}
	if r.call("GET", fmt.Sprintf("/api/admin/engine/channels/%d/delay", ch), nil, &info); info.RecordServer != l1.id || info.RecordPinned || !info.RecordReady {
		t.Fatalf("recording server after the move: %+v", info)
	}

	// fallback stop and no server left: refused, one alarm; back: the all-clear
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d/delay", ch), map[string]any{"minute_delay": 10, "delay_fallback": "stop"}, nil); c != http.StatusOK {
		t.Fatalf("fallback stop: %d", c)
	}
	l1.kill()
	waitUntil(t, "delayed viewers refused", 15*time.Second, func() bool {
		code, _ := r.panelPlay("recviewer", "recpass", ch, "127.0.0.1")
		return code == http.StatusServiceUnavailable
	})
	waitUntil(t, "no-server alarm", 10*time.Second, func() bool { return n.count("notify.delay_no_server_stop") == 1 })
	l1.restart()
	waitUntil(t, "delay restored", 15*time.Second, func() bool { return n.count("notify.delay_restored") == 1 })
	if c := n.count("notify.delay_no_server_stop"); c != 1 {
		t.Fatalf("no-server alarm sent %d times", c)
	}
}

// Without a pinned timeshift server the channel's source server records
// (the first of its list), not the least busy one.
func TestRecordingDefaultsToSourceServer(t *testing.T) {
	r := newRig(t)
	r.setup = func(l *testLB, a *agent.Agent) {
		a.RecordTuning = agent.RecordTuning{Minute: 100 * time.Millisecond, Retry: 100 * time.Millisecond,
			Options: record.Options{ChunkSpan: 2 * time.Second, HoleMin: time.Second, MaxGOP: time.Second,
				Disk: record.DiskOptions{Every: 50 * time.Millisecond, FloorBytes: 1, Usage: func(string) (record.Usage, error) {
					return record.Usage{Total: 1 << 40, Free: 1 << 39}, nil
				}}}}
		if err := a.StartRecording(agent.RecordConfig{Dir: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, testFrame))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("recdef-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, archive_days) VALUES ($1, $1, $2, 2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	l1, l2 := r.addServer("def-one"), r.addServer("def-two")
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l2.id}, {"id": l1.id}}})
	waitUntil(t, "the first of the list records", 10*time.Second, func() bool {
		c := recordedOn(l2, ch)
		return c != nil && c.TimeshiftDays == 2
	})
	time.Sleep(300 * time.Millisecond)
	if recordedOn(l1, ch) != nil {
		t.Fatal("the second server records too")
	}
}

// testFrame is the pause after each of a source's frames (25 a second): faster
// than real time, but not so fast that the source reader holds it back for
// more than a second, which these tests' recordings take for a stop.
const testFrame = 12 * time.Millisecond

// TestCatchupFollowsTheArchive: the timeshift role moves from l2 to l1 while
// l2 stays up (#31). The archive does not move: l2 keeps what it recorded
// and serves it, and the panel sends a catch-up whose start lies in l2's
// range to l2, one in l1's range to l1.
func TestCatchupFollowsTheArchive(t *testing.T) {
	r := newRig(t)
	r.setup = func(l *testLB, a *agent.Agent) {
		a.RecordTuning = agent.RecordTuning{Minute: 100 * time.Millisecond, Retry: 100 * time.Millisecond,
			Options: record.Options{ChunkSpan: 2 * time.Second, HoleMin: time.Second, MaxGOP: time.Second,
				Disk: record.DiskOptions{Every: 50 * time.Millisecond, FloorBytes: 1, Usage: func(string) (record.Usage, error) {
					return record.Usage{Total: 1 << 40, Free: 1 << 39}, nil
				}}}}
		if err := a.StartRecording(agent.RecordConfig{Dir: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, testFrame))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("recmove-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, archive_days) VALUES ($1, $1, $2, 1) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	r.line("moveviewer", "movepass", 0)
	l1, l2 := r.addServer("move-one"), r.addServer("move-two")
	waitUntil(t, "two servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[l1.id].Connected && s[l2.id].Connected
	})
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l1.id}, {"id": l2.id}}, "timeshift_server": l2.id})
	var oldFrom time.Time
	waitUntil(t, "l2 records 2 s", 10*time.Second, func() bool {
		c := recordedOn(l2, ch)
		if c == nil || c.ArchiveFirstUTC == nil || c.ArchiveSeconds < 2.5 || recordedOn(l1, ch) != nil {
			return false
		}
		// a whole second inside l2's range, after what l1 may have recorded
		// before the pin was applied
		from := c.ArchiveFirstUTC.UnixMilli()
		if v := l1.a.Status().Recording; v != nil {
			for _, k := range v.Kept {
				from = max(from, k.Last)
			}
		}
		oldFrom = time.UnixMilli(from).Truncate(time.Second).Add(time.Second)
		return c.ArchiveLastUTC.After(oldFrom.Add(500 * time.Millisecond))
	})

	// the role moves to l1; l2 stays up and keeps its archive
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l1.id}, {"id": l2.id}}, "timeshift_server": l1.id})
	waitUntil(t, "l1 records", 15*time.Second, func() bool {
		c := recordedOn(l1, ch)
		return c != nil && c.ArchiveFirstUTC != nil
	})
	var oldLast int64
	waitUntil(t, "l2 reports its kept archive", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		l := r.e.live[l2.id]
		if l == nil || l.rep.Record == nil {
			return false
		}
		for _, x := range l.rep.Record.Archives {
			if x.Channel == chanID(ch) && !x.Recording {
				oldLast = x.Last
				return true
			}
		}
		return false
	})
	if recordedOn(l2, ch) != nil {
		t.Fatal("l2 still records")
	}
	// a whole second after both l2's last and l1's first recording
	newFrom := time.UnixMilli(max(oldLast, recordedOn(l1, ch).ArchiveFirstUTC.UnixMilli())).Truncate(time.Second).Add(time.Second)
	waitUntil(t, "l1 records past it", 15*time.Second, func() bool {
		c := recordedOn(l1, ch)
		return c != nil && c.ArchiveLastUTC != nil && c.ArchiveLastUTC.After(newFrom.Add(500*time.Millisecond))
	})
	if oldFrom.UnixMilli() >= oldLast {
		t.Fatalf("l2's range ends at %v, before %v", time.UnixMilli(oldLast), oldFrom)
	}

	// the old range: l2, which plays it from its kept archive
	code, loc := r.panelGet(fmt.Sprintf("/timeshift/moveviewer/movepass/1/%d/%d.ts", oldFrom.Unix(), ch), "127.0.0.1")
	if code != http.StatusFound || !strings.HasPrefix(loc, "http://"+l2.v4) {
		t.Fatalf("old range: %d %s", code, loc)
	}
	old := r.play(loc, false) // the whole kept range, then the end (it is not recorded any more)
	old.waitEnded(t, 5*time.Second)
	if old.bytes.Load() < 100_000 {
		t.Fatalf("old range: %d bytes", old.bytes.Load())
	}
	// the new range: l1
	code, loc = r.panelGet(fmt.Sprintf("/timeshift/moveviewer/movepass/1/%d/%d.ts", newFrom.Unix(), ch), "127.0.0.1")
	if code != http.StatusFound || !strings.HasPrefix(loc, "http://"+l1.v4) {
		t.Fatalf("new range: %d %s", code, loc)
	}
	r.play(loc, false).playing(t)

	// its provider disabled: the channel stops, what was recorded still plays
	// (an agent before backupsProtocol goes on with the list it has, sources.go)
	if uplink.ProtocolVersion < backupsProtocol {
		return
	}
	var prov int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO providers (name, url_enc, enabled) VALUES ($1, '', false) RETURNING id`, slug).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, prov) })
	setProvider := func(id any) {
		if _, err := r.st.Pool().Exec(r.ctx, `UPDATE streams SET provider_id = $2 WHERE id = $1`, ch, id); err != nil {
			t.Fatal(err)
		}
	}
	setProvider(prov)
	waitUntil(t, "no longer recorded", 15*time.Second, func() bool { return recordedOn(l1, ch) == nil })
	code, loc = r.panelGet(fmt.Sprintf("/timeshift/moveviewer/movepass/1/%d/%d.ts", oldFrom.Unix(), ch), "127.0.0.1")
	if code != http.StatusFound || !strings.HasPrefix(loc, "http://"+l2.v4) {
		t.Fatalf("catch-up with the provider disabled: %d %s", code, loc)
	}
	r.play(loc, false).waitEnded(t, 5*time.Second)
	setProvider(nil)
	waitUntil(t, "recorded again", 15*time.Second, func() bool { return recordedOn(l1, ch) != nil })

	// l2 gone: its range has no server; the panel falls back to the timeshift server
	l2.kill()
	waitUntil(t, "old range to l1", 15*time.Second, func() bool {
		code, loc := r.panelGet(fmt.Sprintf("/timeshift/moveviewer/movepass/1/%d/%d.ts", oldFrom.Unix(), ch), "127.0.0.1")
		return code == http.StatusFound && strings.HasPrefix(loc, "http://"+l1.v4)
	})
}
