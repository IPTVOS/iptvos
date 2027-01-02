package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// recTuning shortens time: a "minute" of minute_delay and timeshift_days is
// 100 ms; the test source runs ten times faster than real time (a 1 s GOP
// every 100 ms), so a 4 s segment is 400 ms of wall time.
func recTuning() RecordTuning {
	return RecordTuning{Minute: 100 * time.Millisecond, DelayLead: 50 * time.Millisecond, Retry: 100 * time.Millisecond,
		Options: record.Options{ChunkSpan: 2 * time.Second, HoleMin: time.Second, MaxGOP: time.Second,
			Disk: record.DiskOptions{Every: 50 * time.Millisecond, FloorBytes: 1,
				Usage: func(string) (record.Usage, error) { return record.Usage{Total: 1 << 40, Free: 1 << 39}, nil }}}}
}

// xtreamStart is the Xtream start (whole minute, UTC) at or before t.
func xtreamStart(t time.Time) string { return t.UTC().Format(record.XtreamTimeLayout) }

func fetch(t *testing.T, u string) (*http.Response, []byte) {
	t.Helper()
	return get(t, http.DefaultClient, u)
}

// firstDTS is the first video DTS in an output stream.
func firstDTS(t *testing.T, b []byte) int64 {
	t.Helper()
	rep, err := tstest.Check(b, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.DTS) == 0 {
		t.Fatal("no video DTS")
	}
	return rep.DTS[0]
}

// readTS reads n packets from u.
func readTS(t *testing.T, u string, n int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "video/mp2t" {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s: %d %s", u, resp.StatusCode, b)
	}
	b := make([]byte, n*ts.PacketSize)
	if _, err := io.ReadFull(resp.Body, b); err != nil {
		t.Fatal(err)
	}
	if ts.PID(b) != ts.PIDPAT {
		t.Fatalf("%s: does not start at a start point", u)
	}
	return b
}

func TestRecordingCatchupAndMinuteDelay(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	spec := []source.Spec{{URL: src.URL}}
	rec := record.Settings{Record: true, TimeshiftDays: 1, MinuteDelay: 10} // 1 s behind
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, Channels: []channel.Config{
		{ID: "rec", Sources: spec, Settings: rec},
		// recorded on another node: a delay here falls back
		{ID: "away", Sources: spec, Settings: record.Settings{Record: true, TimeshiftDays: 1, MinuteDelay: 10, RecordNode: "n2"}},
		{ID: "gone", Sources: spec, Settings: record.Settings{Record: true, TimeshiftDays: 1, MinuteDelay: 10, RecordNode: "n2", DelayFallback: "stop"}},
	}}, channel.Timing{}, nil)
	a.RecordTuning = recTuning()
	began := time.Now()
	if err := a.StartRecording(RecordConfig{Dir: t.TempDir(), Node: "n1"}); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	arch := a.recr().archive("rec")
	if arch == nil || a.recr().archive("away") != nil {
		t.Fatal("only rec is recorded on n1")
	}

	// the recorder keeps the channel running without counting a viewer
	waitUntil(t, "2 s recorded", 10*time.Second, func() bool {
		f, l, ok := arch.Span()
		return ok && l-f >= 2000
	})
	a.mu.Lock()
	st := a.running["rec"].Status()
	a.mu.Unlock()
	if !st.Running || st.Viewers != 0 {
		t.Fatalf("recorded channel: running %v viewers %d", st.Running, st.Viewers)
	}

	// catch-up while the programme runs: EVENT, segments start at a keyframe
	base := srv.URL + "/timeshift/u/p/5/" + xtreamStart(began) + "/rec"
	resp, body := fetch(t, base+".m3u8")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != playlistType {
		t.Fatalf("catch-up playlist: %d %s", resp.StatusCode, body)
	}
	pl := string(body)
	if !strings.Contains(pl, "#EXT-X-PLAYLIST-TYPE:EVENT") || strings.Contains(pl, "ENDLIST") {
		t.Fatalf("running programme:\n%s", pl)
	}
	var segURI string
	for _, l := range strings.Split(pl, "\n") {
		if strings.HasSuffix(l, ".ts") {
			segURI = l
			break
		}
	}
	if segURI == "" {
		t.Fatalf("no segment:\n%s", pl)
	}
	resp, seg := fetch(t, resolve(t, base+".m3u8", segURI))
	if resp.StatusCode != 200 || ts.PID(seg) != ts.PIDPAT {
		t.Fatalf("segment %s: %d", segURI, resp.StatusCode)
	}
	if _, err := tstest.Check(seg, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	if c := status(t, resolve(t, base+".m3u8", "rec/999999.ts")); c != http.StatusNotFound {
		t.Fatalf("unknown segment: %d", c)
	}

	// catch-up as one TS stream from the archive's start
	readTS(t, base+".ts", 300)

	// a span before the archive: 404; a bad URL: 400; a channel not
	// recorded here: 404
	if c := status(t, srv.URL+"/timeshift/u/p/5/"+xtreamStart(began.Add(-2*time.Hour))+"/rec.ts"); c != http.StatusNotFound {
		t.Fatalf("before the archive: %d", c)
	}
	if c := status(t, srv.URL+"/timeshift/u/p/x/"+xtreamStart(began)+"/rec.ts"); c != http.StatusBadRequest {
		t.Fatalf("bad duration: %d", c)
	}
	if c := status(t, srv.URL+"/timeshift/u/p/5/"+xtreamStart(began)+"/away.ts"); c != http.StatusNotFound {
		t.Fatalf("not recorded here: %d", c)
	}

	// Minute Delay: the stream comes from the recording, about 1 s (10 s of
	// media at the source's speed) behind live
	delayed := readTS(t, srv.URL+"/live/rec.ts", 100) // rec has minute_delay
	a.mu.Lock()
	ch := a.running["rec"]
	a.mu.Unlock()
	rd, release, err := ch.Attach(context.Background(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 100*ts.PacketSize)
	n, _ := rd.Read(context.Background(), buf, time.Second)
	release()
	behind := ts.Diff(firstDTS(t, buf[:n]), firstDTS(t, delayed))
	t.Logf("delayed stream: %.1f s of media behind live", float64(behind)/ts.ClockHz)
	if behind < 4*ts.ClockHz || behind > 20*ts.ClockHz {
		t.Fatalf("delayed stream is %.1f s of media behind live, want about 10", float64(behind)/ts.ClockHz)
	}

	// delayed HLS: master → delay playlist → segment
	resp, body = fetch(t, srv.URL+"/live/rec.m3u8")
	if resp.StatusCode != 200 || !strings.Contains(string(body), "rec/delay.m3u8?s=") {
		t.Fatalf("delayed master: %d %s", resp.StatusCode, body)
	}
	for _, f := range []string{"index.m3u8", "480p.m3u8"} { // a lower quality is no way around it
		if c := status(t, srv.URL+"/live/rec/"+f); c != http.StatusForbidden {
			t.Fatalf("live playlist %s of a delayed channel: %d", f, c)
		}
	}
	resp, body = fetch(t, srv.URL+"/live/rec/delay.m3u8")
	if resp.StatusCode != 200 || strings.Contains(string(body), "PLAYLIST-TYPE") || !strings.Contains(string(body), "#EXT-X-MEDIA-SEQUENCE:") {
		t.Fatalf("delay playlist: %d\n%s", resp.StatusCode, body)
	}
	for _, l := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(l, "d") && strings.HasSuffix(l, ".ts") {
			resp, seg := fetch(t, srv.URL+"/live/rec/"+l)
			if resp.StatusCode != 200 || ts.PID(seg) != ts.PIDPAT {
				t.Fatalf("delay segment %s: %d", l, resp.StatusCode)
			}
			break
		}
	}

	// the recording node of "away" is not this one: live, with an alarm;
	// "gone" stops instead
	readTS(t, srv.URL+"/live/away.ts", 50)
	if c := status(t, srv.URL+"/live/gone.ts"); c != http.StatusServiceUnavailable {
		t.Fatalf("delay with fallback stop: %d", c)
	}

	// metrics and status
	_, m := fetch(t, srv.URL+"/metrics")
	for _, want := range []string{`iptv_record_recording{channel="rec"} 1`, `iptv_record_delay_fallbacks_total{channel="away"} 1`,
		`iptv_record_delay_fallbacks_total{channel="gone"} 1`, "iptv_record_disk_level 0", "iptv_record_disk_free_bytes"} {
		if !strings.Contains(string(m), want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	_, sj := fetch(t, srv.URL+"/status.json")
	var sv StatusView
	if err := json.Unmarshal(sj, &sv); err != nil {
		t.Fatal(err)
	}
	if sv.Recording == nil || sv.Recording.Disk == nil || len(sv.Recording.Channels) != 3 || sv.Recording.Channels[2].State != "recording" ||
		sv.Recording.Channels[2].ArchiveSeconds < 2 {
		t.Fatalf("status: %+v", sv.Recording)
	}
	// the HTML status page shows the recording: the disk and each channel
	_, page := fetch(t, srv.URL+"/status")
	for _, want := range []string{">Recording</h2>", "Recording disk", "% used", `<td>rec</td>`, `<span class="on">recording</span>`,
		"recorded elsewhere", "1 days", "10 min <span class=\"mute\">fallback stop"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("status page lacks %q", want)
		}
	}

	// recording stops: the span has not ended, so still EVENT, now with
	// the last segment (complete) listed and served; the delayed channel
	// falls back to live once the recording is stale
	a.recr().close()
	_, body = fetch(t, base+".m3u8")
	if !strings.Contains(string(body), "#EXT-X-PLAYLIST-TYPE:EVENT") || strings.Contains(string(body), "#EXT-X-ENDLIST") {
		t.Fatalf("after the recording stopped:\n%s", body)
	}
	for _, l := range strings.Split(string(body), "\n") {
		if strings.HasSuffix(l, ".ts") {
			if resp, _ := fetch(t, resolve(t, base+".m3u8", l)); resp.StatusCode != 200 {
				t.Fatalf("listed segment %s: %d", l, resp.StatusCode)
			}
		}
	}
	time.Sleep(1500 * time.Millisecond) // past the stale time (1 s here; 30 s in production)
	readTS(t, srv.URL+"/live/rec.ts", 50)
	if a.recr().delayed("rec").fallbacks.Load() == 0 {
		t.Fatal("no fallback counted after the recording stopped")
	}
}

func TestRecordingNeedsADirectory(t *testing.T) {
	a := New(Config{Channels: []channel.Config{{ID: "x", Sources: []source.Spec{{URL: "http://127.0.0.1:1/"}},
		Settings: record.Settings{Record: true, TimeshiftDays: 1, RecordNode: "n1"}}}}, channel.Timing{}, nil)
	defer a.Close()
	if err := a.StartRecording(RecordConfig{Node: "n1"}); err == nil {
		t.Fatal("a recorded channel without record.dir")
	}
	if err := a.StartRecording(RecordConfig{Node: "n2"}); err != nil {
		t.Fatalf("recorded elsewhere: %v", err)
	}
}

// LB mode: the catch-up is admitted like live (token → session, line login
// only while Main is away).
func TestTimeshiftAdmissionInLBMode(t *testing.T) {
	m := newTestMain(t)
	state := t.TempDir()
	id, err := uplink.Enroll(context.Background(), m.enrollS.URL, m.enroll.NewCode(9), state)
	if err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, Channels: []channel.Config{{ID: "demo", Num: testNum,
		Sources: []source.Spec{{URL: src.URL}}, Settings: record.Settings{Record: true, TimeshiftDays: 1}}}}, channel.Timing{}, nil)
	lb, err := a.EnableLB(LBOptions{Identity: id, CertDir: state + "/play", PlayNames: []string{"play.test"},
		ReportEvery: 100 * time.Millisecond, Tick: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	a.RecordTuning = recTuning()
	began := time.Now()
	if err := a.StartRecording(RecordConfig{Dir: t.TempDir()}); err != nil { // node: the LB id
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(a.Handler())
	defer func() { cancel(); srv.Close(); a.Close() }()
	go lb.Run(ctx)
	r := &lbRig{m: m, a: a, lb: lb, srv: srv, id: 9}
	waitUntil(t, "connected", 5*time.Second, connected(r))
	arch := a.recr().archive("demo")
	if arch == nil {
		t.Fatal("not recorded on the LB (node = LB id)")
	}
	waitUntil(t, "recorded", 10*time.Second, func() bool { f, l, ok := arch.Span(); return ok && l-f >= 1500 })

	path := "/timeshift/u/p/5/" + xtreamStart(began) + "/101"
	if c := status(t, srv.URL+path+".ts"); c != http.StatusForbidden {
		t.Fatalf("line login while Main is there: %d", c)
	}
	if c := status(t, srv.URL+path+".ts?s=nosuchsession1"); c != http.StatusForbidden {
		t.Fatalf("unknown session: %d", c)
	}
	if c := status(t, srv.URL+path+".ts?t="+m.token(9, 45, testNum, "127.0.0.1")); c != http.StatusForbidden {
		t.Fatalf("live grant on archive: %d", c)
	}
	tok := m.token(9, 5, testNum, "127.0.0.1", true)
	resp, _ := get(t, noRedirect, srv.URL+path+".ts?t="+tok)
	if resp.StatusCode != http.StatusFound || !strings.Contains(resp.Header.Get("Location"), "101.ts?s=") {
		t.Fatalf("token: %d %v", resp.StatusCode, resp.Header)
	}
	sid := strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1]
	readTS(t, srv.URL+path+".ts?s="+sid, 100)
	if c := status(t, srv.URL+path+".ts?t="+tok); c != http.StatusForbidden {
		t.Fatalf("replayed token: %d", c)
	}
	// HLS with a token: the segments carry the session
	tok = m.token(9, 6, testNum, "127.0.0.1", true)
	resp, body := get(t, http.DefaultClient, srv.URL+path+".m3u8?t="+tok)
	if resp.StatusCode != 200 || !strings.Contains(string(body), ".ts?s=") || !strings.Contains(resp.Request.URL.RawQuery, "s=") {
		t.Fatalf("HLS catch-up: %d\n%s", resp.StatusCode, body)
	}
	// the player reloads the playlist from the URL it ended up at
	if resp2, _ := get(t, http.DefaultClient, resp.Request.URL.String()); resp2.StatusCode != 200 {
		t.Fatalf("playlist reload: %d", resp2.StatusCode)
	}
	var seg string
	for _, l := range strings.Split(string(body), "\n") {
		if strings.Contains(l, ".ts?s=") {
			seg = l
			break
		}
	}
	if resp, b := get(t, http.DefaultClient, resolve(t, srv.URL+path+".m3u8", seg)); resp.StatusCode != 200 || ts.PID(b) != ts.PIDPAT {
		t.Fatalf("segment: %d", resp.StatusCode)
	}
	noSess := strings.SplitN(seg, "?", 2)[0]
	if c := status(t, resolve(t, srv.URL+path+".m3u8", noSess)); c != http.StatusForbidden {
		t.Fatalf("segment without a session: %d", c)
	}

	// catch-up through Caddy on the panel's own server (#69): the proxy
	// listener, the token's address from X-Forwarded-For, the redirect to
	// the session through the proxy again
	backend := httptest.NewServer(lb.ProxyServer("").Handler)
	defer backend.Close()
	front := caddyFront(t, backend.URL)
	readTS(t, front.URL+path+".ts?t="+m.token(9, 7, testNum, "127.0.0.1", true), 100)
	resp, body = get(t, http.DefaultClient, front.URL+path+".m3u8?t="+m.token(9, 8, testNum, "127.0.0.1", true))
	if resp.StatusCode != 200 || !strings.Contains(string(body), ".ts?s=") {
		t.Fatalf("HLS catch-up through the proxy: %d\n%s", resp.StatusCode, body)
	}

	// the recording moves to another server (Main's list here no longer has
	// the channel, #31): the archive stays and its range is still served,
	// found by the channel's number; the report names it for Main
	a.ApplyChannels(nil)
	waitUntil(t, "recorder stopped", 5*time.Second, func() bool { return !arch.Status().Recording })
	if a.recr().recorded("demo") != nil {
		t.Fatal("still recorded here")
	}
	readTS(t, srv.URL+path+".ts?t="+m.token(9, 10, testNum, "127.0.0.1", true), 100)
	resp, body = get(t, http.DefaultClient, srv.URL+path+".m3u8?t="+m.token(9, 11, testNum, "127.0.0.1", true))
	if resp.StatusCode != 200 || !strings.Contains(string(body), ".ts?s=") {
		t.Fatalf("kept archive as HLS: %d\n%s", resp.StatusCode, body)
	}
	for _, l := range strings.Split(string(body), "\n") {
		if strings.Contains(l, ".ts?s=") {
			if resp, b := get(t, http.DefaultClient, resolve(t, srv.URL+path+".m3u8", l)); resp.StatusCode != 200 || ts.PID(b) != ts.PIDPAT {
				t.Fatalf("kept archive's segment: %d", resp.StatusCode)
			}
			break
		}
	}
	waitUntil(t, "archive reported", 5*time.Second, func() bool {
		rep, ok := m.lastReport(9)
		if !ok || rep.Record == nil {
			return false
		}
		for _, x := range rep.Record.Archives {
			if x.Channel == "demo" && !x.Recording && x.Last > x.First {
				return true
			}
		}
		return false
	})
	_, page := fetch(t, srv.URL+"/status")
	if !strings.Contains(string(page), "not recorded here") {
		t.Fatalf("status page lacks the kept archive:\n%s", page)
	}
	// a channel number without an archive here: 404, only after admission
	// (no token: 403, so numbers with an archive cannot be probed)
	if c := status(t, srv.URL+"/timeshift/u/p/5/"+xtreamStart(began)+"/9999.ts"); c != http.StatusForbidden {
		t.Fatalf("unknown channel without a token: %d", c)
	}
	if resp, _ := get(t, http.DefaultClient, srv.URL+"/timeshift/u/p/5/"+xtreamStart(began)+"/9999.ts?t="+m.token(9, 12, 9999, "127.0.0.1", true)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown channel: %d", resp.StatusCode)
	}
}

// newRecordingRig is an LB rig whose channel "demo" (num 101) is recorded,
// with a Minute Delay of delay test minutes; it waits for 1.5 s of
// recording. began is a start inside the archive.
func newRecordingRig(t *testing.T, delay int) (r *lbRig, began time.Time) {
	t.Helper()
	m := newTestMain(t)
	state := t.TempDir()
	id, err := uplink.Enroll(context.Background(), m.enrollS.URL, m.enroll.NewCode(9), state)
	if err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, Channels: []channel.Config{{ID: "demo", Num: testNum,
		Sources: []source.Spec{{URL: src.URL}}, Settings: record.Settings{Record: true, TimeshiftDays: 1, MinuteDelay: delay}}}}, channel.Timing{}, nil)
	lb, err := a.EnableLB(LBOptions{Identity: id, CertDir: state + "/play", PlayNames: []string{"play.test"},
		ReportEvery: 100 * time.Millisecond, Tick: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	a.RecordTuning = recTuning()
	began = time.Now()
	if err := a.StartRecording(RecordConfig{Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { cancel(); srv.Close(); a.Close() })
	go lb.Run(ctx)
	r = &lbRig{m: m, a: a, lb: lb, srv: srv, id: 9}
	waitUntil(t, "connected", 5*time.Second, connected(r))
	arch := a.recr().archive("demo")
	waitUntil(t, "recorded", 10*time.Second, func() bool { f, l, ok := arch.Span(); return ok && l-f >= 1500 })
	return r, began
}

// firstSegment is the address of a playlist's first segment.
func firstSegment(t *testing.T, playlist string, body []byte) string {
	t.Helper()
	for _, l := range strings.Split(string(body), "\n") {
		if strings.Contains(l, ".ts") {
			return resolve(t, playlist, l)
		}
	}
	t.Fatalf("no segment:\n%s", body)
	return ""
}

// Viewers of the recording (catch-up and Minute Delay, MPEG-TS and HLS)
// report what was sent to them, like live viewers; only catch-up is marked.
func TestRecordingViewersReportBytes(t *testing.T) {
	r, began := newRecordingRig(t, 10)
	path := r.srv.URL + "/timeshift/u/p/5/" + xtreamStart(began) + "/101"
	catchup := func(line uint64) string { return "?t=" + r.m.token(9, line, testNum, "127.0.0.1", true) }
	live := func(line uint64) string { return "?t=" + r.m.token(9, line, testNum, "127.0.0.1") }

	readTS(t, path+".ts"+catchup(1), 100)
	resp, body := get(t, http.DefaultClient, path+".m3u8"+catchup(2))
	if resp, b := get(t, http.DefaultClient, firstSegment(t, resp.Request.URL.String(), body)); resp.StatusCode != 200 || len(b) == 0 {
		t.Fatalf("catch-up segment: %d", resp.StatusCode)
	}
	waitUntil(t, "the delay's start", 10*time.Second, func() bool { return r.a.recr().archive("demo").DelayReady(time.Second) })
	readTS(t, r.srv.URL+"/live/101.ts"+live(3), 100)
	resp, body = get(t, http.DefaultClient, r.srv.URL+"/live/101.m3u8"+live(4))
	variant := ""
	for _, l := range strings.Split(string(body), "\n") {
		if strings.Contains(l, "delay.m3u8") {
			variant = resolve(t, resp.Request.URL.String(), l)
		}
	}
	waitUntil(t, "a delayed segment", 10*time.Second, func() bool {
		resp, body = get(t, http.DefaultClient, variant)
		return resp.StatusCode == 200 && strings.Contains(string(body), ".ts")
	})
	if resp, b := get(t, http.DefaultClient, firstSegment(t, variant, body)); resp.StatusCode != 200 || len(b) == 0 {
		t.Fatalf("delayed segment: %d", resp.StatusCode)
	}
	waitUntil(t, "four sessions with data", 5*time.Second, func() bool {
		rep, _ := r.m.lastReport(9)
		n := 0
		for _, s := range rep.Sessions {
			if s.Bytes > 0 {
				n++
			}
			if catchup := s.Line <= 2; s.Archive != catchup {
				t.Fatalf("line %d: marked as catch-up %v", s.Line, s.Archive)
			}
		}
		return n == 4
	})
}

// A drain waits for the viewers of the recording too: catch-up and Minute
// Delay, over MPEG-TS and HLS.
func TestDrainWaitsForRecordingViewers(t *testing.T) {
	r, began := newRecordingRig(t, 10)
	waitUntil(t, "the delay's start", 10*time.Second, func() bool { return r.a.recr().archive("demo").DelayReady(time.Second) })
	if n := r.a.Viewers(); n != 0 {
		t.Fatalf("%d viewers before the first", n)
	}
	path := r.srv.URL + "/timeshift/u/p/5/" + xtreamStart(began) + "/101"
	one := func(what, u string, want int) *viewer {
		t.Helper()
		v := play(t, u)
		if n := r.a.Viewers(); n != want {
			t.Fatalf("%s: %d viewers, want %d", what, n, want)
		}
		return v
	}
	v1 := one("catch-up", path+".ts?t="+r.m.token(9, 1, testNum, "127.0.0.1", true), 1)
	v2 := one("Minute Delay", r.srv.URL+"/live/101.ts?t="+r.m.token(9, 2, testNum, "127.0.0.1"), 2)
	if left := r.a.WaitDrained(200 * time.Millisecond); left != 2 {
		t.Fatalf("the drain left %d viewers, want 2", left)
	}
	v1.cancel()
	v2.cancel()
	if left := r.a.WaitDrained(5 * time.Second); left != 0 {
		t.Fatalf("%d viewers after both left", left)
	}
	get(t, http.DefaultClient, path+".m3u8?t="+r.m.token(9, 3, testNum, "127.0.0.1", true))
	get(t, http.DefaultClient, r.srv.URL+"/live/101.m3u8?t="+r.m.token(9, 4, testNum, "127.0.0.1"))
	if n := r.a.Viewers(); n != 2 {
		t.Fatalf("HLS: %d viewers, want 2", n)
	}
}
