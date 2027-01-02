package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func TestEventLogRing(t *testing.T) {
	l := newEventLog(3)
	for i := 0; i < 5; i++ {
		l.add(i, "ch", "connect", "peer")
	}
	ev, next := l.since(0)
	if next != 5 || len(ev) != 3 || ev[0].Ch != 2 || ev[2].Ch != 4 {
		t.Fatalf("since(0) = %v, %d", ev, next)
	}
	ev, next = l.since(4)
	if next != 5 || len(ev) != 1 || ev[0].Seq != 4 {
		t.Fatalf("since(4) = %v, %d", ev, next)
	}
	if ev, _ = l.since(9); len(ev) != 0 {
		t.Fatalf("since(9) = %v", ev)
	}
}

// The fault routes answer as the tool's description says (what the readers
// make of them is tested in internal/engine/source).
func TestFaultRoutes(t *testing.T) {
	s := &server{channels: 2, every: time.Minute, events: newEventLog(10),
		gen: func(n int) *tstest.Gen { return &tstest.Gen{Base: int64(n) * 1_000_000} }}
	srv := httptest.NewServer(s.routes(time.Minute))
	defer srv.Close()
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string, n int) (*http.Response, []byte) {
		t.Helper()
		resp, err := noRedirect.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b := make([]byte, n)
		if n > 0 {
			if _, err := io.ReadFull(resp.Body, b); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
		}
		return resp, b
	}
	if _, b := get("/wide192/0.ts", 3*192); b[4] != 0x47 || b[4+192] != 0x47 || b[4+2*192] != 0x47 {
		t.Error("/wide192: no packet every 192 bytes")
	}
	if _, b := get("/wide204/0.ts", 3*204); b[0] != 0x47 || b[204] != 0x47 || b[2*204] != 0x47 {
		t.Error("/wide204: no packet every 204 bytes")
	}
	for _, path := range []string{"/torn/0.ts", "/flip/0.ts", "/ch/0.ts"} {
		if resp, _ := get(path, 188); resp.StatusCode != 200 {
			t.Errorf("%s: status %d", path, resp.StatusCode)
		}
	}
	if resp, _ := get("/empty/0.ts", 0); resp.StatusCode != 200 || resp.ContentLength != 0 {
		t.Errorf("/empty: status %d, %d bytes", resp.StatusCode, resp.ContentLength)
	}
	if resp, _ := get("/cookied/0.ts", 0); resp.StatusCode != 403 {
		t.Errorf("/cookied without the cookie: status %d", resp.StatusCode)
	}
	if resp, _ := get("/cookie/0.ts", 0); resp.StatusCode != 302 || resp.Header.Get("Location") != "/cookied/0.ts" || len(resp.Cookies()) != 1 {
		t.Errorf("/cookie: status %d to %q with %d cookies", resp.StatusCode, resp.Header.Get("Location"), len(resp.Cookies()))
	}
	resp, _ := get("/token/0/master.m3u8?audio=1", 0)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "mpegurl") {
		t.Errorf("/token master: status %d, %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp, _ := get("/token/0/video.m3u8?tok=0.1", 0); resp.StatusCode != 403 {
		t.Errorf("/token with an old token: status %d", resp.StatusCode)
	}
	for _, mode := range []string{"number", "time", "periods", "edge", "drm", "static"} {
		resp, b := get("/dash/"+mode+"/0/manifest.mpd", 64)
		if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "dash+xml") || !strings.Contains(string(b), "<MPD") {
			t.Errorf("/dash/%s: status %d, %q", mode, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	if resp, _ := get("/dash/token/0/manifest.mpd", 0); resp.StatusCode != 302 || !strings.HasPrefix(resp.Header.Get("Location"), "/dash/tok-") {
		t.Errorf("/dash/token: status %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := get("/dash/tok-0.1/0/manifest.mpd", 0); resp.StatusCode != 403 {
		t.Errorf("/dash with an old token: status %d", resp.StatusCode)
	}
	if resp, b := get("/dash/time/0/v2/init.mp4", 8); resp.StatusCode != 200 || string(b[4:8]) != "ftyp" {
		t.Errorf("/dash init: status %d, %q", resp.StatusCode, b)
	}
	if resp, b := get("/dash/number/0/a1/00001.m4s", 8); resp.StatusCode != 200 || string(b[4:8]) != "styp" {
		t.Errorf("/dash segment: status %d, %q", resp.StatusCode, b)
	}
}
