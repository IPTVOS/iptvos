package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/tools/bench/report"
)

func TestParsePlaylist(t *testing.T) {
	m := parsePlaylist("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n7/index.m3u8?s=abc\n")
	if m.ok || m.variant != "7/index.m3u8?s=abc" {
		t.Fatalf("master: %+v", m)
	}
	p := parsePlaylist("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:100\n#EXTINF:2.0,\n100.ts?s=a\n#EXT-X-DISCONTINUITY\n#EXTINF:1.96,\n101.ts?s=a\n")
	if !p.ok || p.seq != 100 || p.target != 2 || len(p.segs) != 2 || p.segs[1] != "101.ts?s=a" {
		t.Fatalf("media: %+v", p)
	}
}

func TestLinePool(t *testing.T) {
	p, err := parseLines(strings.NewReader("# test lines\nu1 p1 2\nu2 p2\n"))
	if err != nil {
		t.Fatal(err)
	}
	if p.capacity() != 3 {
		t.Fatalf("capacity %d", p.capacity())
	}
	var got []*line
	for i := 0; i < 3; i++ {
		l := p.tryAcquire()
		if l == nil {
			t.Fatalf("slot %d not free", i)
		}
		got = append(got, l)
	}
	if got[0].user != "u1" || got[1].user != "u2" || got[2].user != "u1" {
		t.Fatalf("not round robin: %s %s %s", got[0].user, got[1].user, got[2].user)
	}
	if p.tryAcquire() != nil {
		t.Fatal("a fourth slot over the limits")
	}
	p.release(got[1], 50*time.Millisecond)
	if p.tryAcquire() != nil {
		t.Fatal("a released slot is free before its cooldown")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if l, err := p.acquire(ctx); err != nil || l != got[1] {
		t.Fatalf("the slot is not free after the cooldown: %v", err)
	}
	if _, err := parseLines(strings.NewReader("u1 p1 0\n")); err == nil {
		t.Fatal("limit 0 accepted")
	}
}

func TestRampLevels(t *testing.T) {
	l, err := rampLevels("", 100, 10000, 5)
	if err != nil || fmt.Sprint(l) != "[100 316 1000 3162 10000]" {
		t.Fatalf("%v %v", l, err)
	}
	l, err = rampLevels("10, 20,40", 0, 0, 0)
	if err != nil || fmt.Sprint(l) != "[10 20 40]" {
		t.Fatalf("%v %v", l, err)
	}
	if _, err := rampLevels("", 10, 5, 3); err == nil {
		t.Fatal("from > to accepted")
	}
}

func TestParseChannels(t *testing.T) {
	c, err := parseChannels("1-3,7,abc")
	if err != nil || strings.Join(c, " ") != "1 2 3 7 abc" {
		t.Fatalf("%v %v", c, err)
	}
	if _, err := parseChannels("5-1"); err == nil {
		t.Fatal("bad range accepted")
	}
	if s := sortIDs(map[string]bool{"10": true, "9": true, "b": true, "a": true}); strings.Join(s, " ") != "9 10 a b" {
		t.Fatal(s)
	}
}

func TestRedactCmdline(t *testing.T) {
	got := redactCmdline([]string{"bench", "upgrade", "-panel", "https://u:secret@panel.test", "-exec", "ssh root@host x", "-exec-at", "3m", "-exec=y"})
	if got != "bench upgrade -panel https://u:xxxxx@panel.test -exec … -exec-at 3m -exec=…" {
		t.Fatal(got)
	}
}

// fakeLB stands in for the panel and a load balancer: the Xtream URL
// redirects with a token, the token redirects to a session, the session
// serves a test channel (TS) or a master/media playlist with segments (HLS).
type fakeLB struct {
	srv      *httptest.Server
	tokens   atomic.Int64
	sessions atomic.Int64
	refuse   atomic.Bool
}

func newFakeLB(t *testing.T) *fakeLB {
	f := &fakeLB{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live/{user}/{pass}/{file}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("user") != "u1" || r.PathValue("pass") != "p1" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		f.tokens.Add(1)
		http.Redirect(w, r, "/live/"+r.PathValue("file")+"?t=tok", http.StatusFound)
	})
	mux.HandleFunc("GET /live/{file}", func(w http.ResponseWriter, r *http.Request) {
		if f.refuse.Load() {
			http.Error(w, "full", http.StatusServiceUnavailable)
			return
		}
		file := r.PathValue("file")
		if r.URL.Query().Get("t") == "tok" {
			if strings.HasSuffix(file, ".m3u8") {
				id := strings.TrimSuffix(file, ".m3u8")
				fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\n%s/index.m3u8?s=S1\n", id)
				return
			}
			http.Redirect(w, r, "/live/"+file+"?s=S1", http.StatusFound)
			return
		}
		if r.URL.Query().Get("s") != "S1" {
			http.Error(w, "no session", http.StatusForbidden)
			return
		}
		f.sessions.Add(1)
		tstest.Serve(&tstest.Gen{}, -1, 40*time.Millisecond)(w, r)
	})
	start := time.Now()
	mux.HandleFunc("GET /live/{id}/{file}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("s") != "S1" {
			http.Error(w, "no session", http.StatusForbidden)
			return
		}
		file := r.PathValue("file")
		now := int64(time.Since(start) / time.Second) // one 1 s segment per second
		if file == "index.m3u8" {
			first := max(0, now-5)
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:%d\n", first)
			for s := first; s < now; s++ {
				fmt.Fprintf(w, "#EXTINF:1.0,\n%d.ts?s=S1\n", s)
			}
			return
		}
		seq, err := strconv.ParseInt(strings.TrimSuffix(file, ".ts"), 10, 64)
		if err != nil || seq >= now {
			http.NotFound(w, r)
			return
		}
		g := &tstest.Gen{}
		g.Frames(int(seq) * 25)
		w.Write(g.Frames(25))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func testGen(t *testing.T, f *fakeLB) (*gen, *recWriter, string) {
	path := t.TempDir() + "/out.jsonl"
	w, err := newRecWriter(path, false)
	if err != nil {
		t.Fatal(err)
	}
	lines, _ := parseLines(strings.NewReader("u1 p1 4\n"))
	cfg := config{scenario: "smoke", name: "t", panel: f.srv.URL, lines: lines, channels: []string{"7"},
		levels: []int{1}, step: time.Second, jitter: 500 * time.Millisecond, joinRate: 10, tick: time.Second, watch: time.Minute}
	return newGen(cfg, w), w, path
}

func readPlays(t *testing.T, path string) []report.Play {
	d, err := report.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return d.Plays
}

func TestPanelRedirectsTS(t *testing.T) {
	f := newFakeLB(t)
	g, w, path := testGen(t, f)
	if !g.play(context.Background(), "7", false, false, 3*time.Second, nil) {
		t.Fatal("no picture")
	}
	w.close()
	p := readPlays(t, path)
	if len(p) != 1 || p[0].Zap < 0 || p[0].Zap > 1500 || p[0].Err != "" || p[0].Server == "" || p[0].Hot {
		t.Fatalf("play %+v", p)
	}
	if f.tokens.Load() != 1 || f.sessions.Load() != 1 {
		t.Fatalf("tokens %d sessions %d", f.tokens.Load(), f.sessions.Load())
	}
	if p[0].StallMS > p[0].Watch/5 { // a loaded machine is late by some milliseconds now and then
		t.Fatalf("stalls on a steady stream: %+v", p[0])
	}
}

func TestPanelRedirectsHLS(t *testing.T) {
	f := newFakeLB(t)
	time.Sleep(3100 * time.Millisecond) // three segments in the window
	g, w, path := testGen(t, f)
	if !g.play(context.Background(), "7", true, false, 4*time.Second, nil) {
		t.Fatal("no picture")
	}
	w.close()
	p := readPlays(t, path)
	if len(p) != 1 || p[0].Fmt != "hls" || p[0].Zap < 0 || p[0].Err != "" || p[0].Fatal || p[0].Watch < 2000 {
		t.Fatalf("play %+v", p)
	}
}

func TestRefusedIsAFailedZap(t *testing.T) {
	f := newFakeLB(t)
	f.refuse.Store(true)
	g, w, path := testGen(t, f)
	if g.play(context.Background(), "7", false, false, 3*time.Second, nil) {
		t.Fatal("picture from a refusing server")
	}
	w.close()
	p := readPlays(t, path)
	if len(p) != 1 || p[0].Zap != -1 || p[0].Status != 503 || p[0].Aborted {
		t.Fatalf("play %+v", p)
	}
}

func TestTrackerHot(t *testing.T) {
	tr := newTracker()
	if tr.hot("a/1") {
		t.Fatal("hot before any viewer")
	}
	tr.join("a/1")
	if !tr.hot("a/1") || tr.hot("b/1") {
		t.Fatal("hot is per server and channel")
	}
	tr.leave("a/1")
	if !tr.hot("a/1") {
		t.Fatal("cold right after the last viewer left (the agent keeps it 60 s)")
	}
	tr.left["a/1"] = time.Now().Add(-time.Minute)
	if tr.hot("a/1") {
		t.Fatal("hot a minute after the last viewer left")
	}
}
