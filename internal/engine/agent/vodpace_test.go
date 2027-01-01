package agent

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
)

// Films go out at about watching speed once Main said so: a line's viewer
// of a file is on a budget, whatever the number of its requests; a staff
// preview, a line Main named free and the playlists of a film are not.
func TestVODPace(t *testing.T) {
	data := make([]byte, 34<<20) // 2 MiB more than the fast start of a thin film
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.Serve(w, r, bytes.NewReader(data), cache.Meta{ETag: `"e"`, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)})
	}))
	defer home.Close()
	m := newTestMain(t)
	r, _ := newVODRig(t, m, 21)
	// an hour of film in 34 MiB: paced like a film of pace.MinBitrate
	r.a.VOD().SetCatalog([]vod.File{{ID: "f1", Num: 5, Size: int64(len(data)), ETag: `"e"`, DurationMS: 3600_000,
		Origins: []cache.Origin{{Name: "home", URL: home.URL + "/o/"}}}}, nil, true)
	ch := uplink.VODChannel(5)
	open := func(line uint64) string {
		t.Helper()
		resp, _ := get(t, noRedirect, r.srv.URL+"/vod/5.mp4?t="+m.token(21, line, ch, "127.0.0.1"))
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("line %d: %d", line, resp.StatusCode)
		}
		return r.srv.URL + "/vod/5.mp4?s=" + strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1]
	}
	fetch := func(u string) time.Duration {
		t.Helper()
		start := time.Now()
		resp, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if n, err := io.Copy(io.Discard, resp.Body); err != nil || n != int64(len(data)) {
			t.Fatalf("%d bytes, %v", n, err)
		}
		return time.Since(start)
	}
	budgets := func() int { return r.a.vodPace.set.Len() }

	fetch(open(3)) // Main has not said anything: as fast as it is read
	if budgets() != 0 {
		t.Fatalf("paced without a word of Main: %d budgets", budgets())
	}
	// ten times 2 Mbit/s: the 2 MiB after the start take most of a second
	r.lb.onMessage(uplink.Message{Type: uplink.MsgPolicy, VODPace: &uplink.VODPace{Multiple: 10, Free: []uint64{8}}})
	if d := fetch(open(3)); d < 500*time.Millisecond || budgets() != 1 {
		t.Fatalf("a paced film came in %v on %d budgets", d, budgets())
	}
	// asked for again on a new session: the same budget, and not a full one
	if resp, _ := get(t, noRedirect, open(3), "Range", "bytes=0-99999"); resp.StatusCode != http.StatusPartialContent || budgets() != 1 {
		t.Fatalf("a new session got a budget of its own: %d", budgets())
	}
	// a viewer that takes nothing: its answer ends after the write timeout, paced or not
	r.a.WriteTimeout = 300 * time.Millisecond
	stalled, err := http.Get(open(5))
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Body.Close()
	waitUntil(t, "the stalled viewer's answer ended", 10*time.Second, func() bool {
		r.a.vodConns.mu.Lock()
		defer r.a.vodConns.mu.Unlock()
		return len(r.a.vodConns.conns) == 0
	})
	r.a.WriteTimeout = 30 * time.Second
	budgetsBefore := budgets()
	fetch(open(8)) // a line Main named free
	fetch(open(0)) // a staff preview
	if budgets() != budgetsBefore {
		t.Fatalf("a free line or a preview is paced: %d budgets", budgets())
	}
	r.lb.onMessage(uplink.Message{Type: uplink.MsgPolicy, VODPace: &uplink.VODPace{}})
	fetch(open(4))
	if budgets() != budgetsBefore {
		t.Fatalf("paced after Main switched it off: %d budgets", budgets())
	}
}

func TestVODSegments(t *testing.T) {
	for name, want := range map[string]bool{"hls/v0_00012.ts": true, "hls/a1_3.m4s": true, "hls/init_v0.mp4": true,
		"hls/master.m3u8": false, "hls/s0.vtt": false, "hls/trick/0001.jpg": false, "subs/0-en.vtt": false, "poster.jpg": false} {
		if vod.Segment(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
