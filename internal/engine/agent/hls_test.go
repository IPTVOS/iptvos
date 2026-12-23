package agent

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// hlsAgent runs one test-pattern channel in real time (100 frames/s, a GOP
// of 0.25 s, one GOP per segment).
func hlsAgent(t *testing.T, tm channel.Timing) (*Agent, *httptest.Server, string) {
	t.Helper()
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	dir := t.TempDir()
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: dir},
		Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.URL}}}}}, tm, nil)
	a.HLSOptions.MinSegment = 250 * time.Millisecond
	a.HLSOptions.Linger = 1
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { srv.Close(); a.Close() })
	return a, srv, dir
}

func get(t *testing.T, c *http.Client, u string, hdr ...string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, b
}

// uris returns the URI lines of a playlist and its media sequence.
func uris(b []byte) (lines []string, seq int, firstDisc bool) {
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	disc := false
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "#EXT-X-MEDIA-SEQUENCE:"):
			seq, _ = strconv.Atoi(strings.TrimPrefix(l, "#EXT-X-MEDIA-SEQUENCE:"))
		case l == "#EXT-X-DISCONTINUITY":
			disc = true
		case l != "" && !strings.HasPrefix(l, "#"):
			if len(lines) == 0 {
				firstDisc = disc
			}
			lines = append(lines, l)
		}
	}
	return lines, seq, firstDisc
}

func resolve(t *testing.T, base, ref string) string {
	t.Helper()
	b, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	r, err := url.Parse(ref)
	if err != nil {
		t.Fatal(err)
	}
	return b.ResolveReference(r).String()
}

func TestHLSOverHTTP(t *testing.T) {
	a, srv, _ := hlsAgent(t, channel.Timing{})
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	master := srv.URL + "/live/demo.m3u8"
	resp, body := get(t, c, master)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != playlistType || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("master: %d %v", resp.StatusCode, resp.Header)
	}
	variants, _, _ := uris(body)
	if len(variants) != 1 || !strings.HasPrefix(variants[0], "demo/index.m3u8?s=") || !strings.Contains(string(body), "BANDWIDTH=") {
		t.Fatalf("master:\n%s", body)
	}
	media := resolve(t, master, variants[0])
	sid := strings.TrimPrefix(variants[0], "demo/index.m3u8?s=")

	// wait until the first segments have left the window and the linger
	_, body = get(t, c, media)
	segs, start, _ := uris(body)
	if start < int(time.Now().Unix())-60 {
		t.Fatalf("media sequence starts at %d, not at the agent's start time", start)
	}
	seq := start
	deadline := time.Now().Add(10 * time.Second)
	for seq < start+8 {
		if time.Now().After(deadline) {
			t.Fatalf("media sequence %d", seq)
		}
		time.Sleep(200 * time.Millisecond)
		resp, body = get(t, c, media)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != playlistType || resp.Header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("playlist: %d %v", resp.StatusCode, resp.Header)
		}
		segs, seq, _ = uris(body)
	}
	if !strings.Contains(string(body), "#EXT-X-INDEPENDENT-SEGMENTS") || len(segs) != 6 {
		t.Fatalf("playlist:\n%s", body)
	}
	if want := strconv.Itoa(seq) + ".ts?s=" + sid; segs[0] != want {
		t.Fatalf("first uri %q, want %q (relative, with the session)", segs[0], want)
	}

	// a whole segment, then a range of it on the same connection
	seg := resolve(t, media, segs[len(segs)-1])
	resp, whole := get(t, c, seg)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "video/mp2t" || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") ||
		!strings.Contains(resp.Header.Get("Cache-Control"), "max-age=") {
		t.Fatalf("segment: %d %v", resp.StatusCode, resp.Header)
	}
	if ts.PID(whole) != ts.PIDPAT {
		t.Fatal("the segment does not start with the PAT")
	}
	if rep, err := tstest.Check(whole, norm.OutFirstPID, 0x1B); err != nil || rep.Keyframes == 0 {
		t.Fatalf("segment: %v, %d keyframes", err, rep.Keyframes)
	}
	reused := false
	req, _ := http.NewRequest(http.MethodGet, seg, nil)
	req.Header.Set("Range", "bytes=188-375")
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { reused = i.Reused }}))
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(part) != string(whole[188:376]) || resp.Header.Get("Content-Range") == "" {
		t.Fatalf("range: %d, %d bytes, %q", resp.StatusCode, len(part), resp.Header.Get("Content-Range"))
	}
	if !reused || resp.ProtoMajor != 1 || resp.ProtoMinor != 1 {
		t.Fatalf("connection reused %v, protocol %s", reused, resp.Proto)
	}

	// a segment that left the window: rejoin the live playlist
	resp, _ = get(t, c, srv.URL+"/live/demo/"+strconv.Itoa(start)+".ts?s="+sid)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/live/demo/index.m3u8?s="+sid {
		t.Fatalf("old segment: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ = get(t, c, srv.URL+"/live/demo/"+strconv.Itoa(seq+1000)+".ts?s="+sid); resp.StatusCode != 404 {
		t.Fatalf("future segment: %d", resp.StatusCode)
	}
	for _, u := range []string{"/live/nope.m3u8", "/live/nope/index.m3u8", "/live/nope/1.ts", "/live/demo/x.ts"} {
		if resp, _ = get(t, c, srv.URL+u); resp.StatusCode != 404 {
			t.Fatalf("%s: %d", u, resp.StatusCode)
		}
	}

	// a player that requests the media playlist without a session, twice:
	// one session for its address
	for i := 0; i < 2; i++ {
		_, body = get(t, c, srv.URL+"/live/demo/index.m3u8")
		if segs, _, _ := uris(body); len(segs) == 0 || strings.Contains(segs[0], "?s=") {
			t.Fatalf("playlist without a session:\n%s", body)
		}
	}
	_, m := get(t, c, srv.URL+"/metrics")
	for _, want := range []string{`iptv_channel_hls_sessions{channel="demo"} 2`, `iptv_channel_hls_target_duration_seconds{channel="demo"} 1`,
		`iptv_channel_hls_segment_seconds{channel="demo"} 0.25`, `iptv_channel_viewers{channel="demo"} 2`} {
		if !strings.Contains(string(m), want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	if v := a.Status(); v.Channels[0].HLS == nil || v.Channels[0].HLS.Sessions != 2 || v.Channels[0].HLS.TargetDuration != 1 {
		t.Fatalf("status %+v", v.Channels[0].HLS)
	}
}

func TestHLSOnlyViewerKeepsTheChannelAlive(t *testing.T) {
	a, srv, dir := hlsAgent(t, channel.Timing{IdleStop: 300 * time.Millisecond})
	a.HLSSession = time.Second
	running := func() bool { return a.Status().Channels[0].Running }

	_, body := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8")
	variants, _, _ := uris(body)
	media := resolve(t, srv.URL+"/live/demo.m3u8", variants[0])
	end := time.Now().Add(2 * time.Second)
	var lastSeq int
	for time.Now().Before(end) { // a player: only the playlist and segments, no MPEG-TS viewer
		_, body = get(t, http.DefaultClient, media)
		var segs []string
		segs, lastSeq, _ = uris(body)
		get(t, http.DefaultClient, resolve(t, media, segs[len(segs)-1]))
		if !running() {
			t.Fatal("the channel stopped while an HLS session was alive")
		}
		time.Sleep(150 * time.Millisecond)
	}
	if v := a.Status().Channels[0]; v.Viewers != 1 {
		t.Fatalf("viewers %d, want the one HLS session", v.Viewers)
	}
	// the player leaves: the session ends after a second, the channel 300 ms later
	deadline := time.Now().Add(5 * time.Second)
	for running() {
		if time.Now().After(deadline) {
			t.Fatal("the channel did not stop after the session ended")
		}
		time.Sleep(50 * time.Millisecond)
	}
	waitEmpty := time.Now().Add(3 * time.Second)
	for {
		left, _ := filepath.Glob(filepath.Join(dir, "*"))
		if len(left) == 0 {
			break
		}
		if time.Now().After(waitEmpty) {
			t.Fatalf("segment directories left: %v", left)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// coming back: the numbering goes on, with a discontinuity
	_, body = get(t, http.DefaultClient, media)
	segs, seq, disc := uris(body)
	if len(segs) == 0 || seq <= lastSeq || !disc {
		t.Fatalf("after a restart: media sequence %d (before %d), discontinuity %v", seq, lastSeq, disc)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}
