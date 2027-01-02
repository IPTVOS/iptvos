package agent

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
)

// Films go out at about watching speed once Main said so: a line's viewer
// of a file is on a budget, whatever the number of its requests; a staff
// preview, a line Main named free and a file whose length Main does not
// know are not.
func TestVODPace(t *testing.T) {
	data := make([]byte, 34<<20) // 2 MiB more than the fast start of a thin film
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.Serve(w, r, bytes.NewReader(data), cache.Meta{ETag: `"e"`, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)})
	}))
	defer home.Close()
	m := newTestMain(t)
	r, _ := newVODRig(t, m, 21)
	// 200 s of film in 34 MiB (1.4 Mbit/s): 32 MiB go out at once. The second file's length is not known.
	origins := []cache.Origin{{Name: "home", URL: home.URL + "/o/"}}
	r.a.VOD().SetCatalog([]vod.File{{ID: "f1", Num: 5, Size: int64(len(data)), ETag: `"e"`, DurationMS: 200_000, Origins: origins},
		{ID: "f2", Num: 6, Size: int64(len(data)), ETag: `"e"`, Origins: origins}}, nil, true)
	ch := uplink.VODChannel(5)
	openFile := func(num, line uint64) string {
		t.Helper()
		n := strconv.FormatUint(num, 10)
		resp, _ := get(t, noRedirect, r.srv.URL+"/vod/"+n+".mp4?t="+m.token(21, line, uplink.VODChannel(num), "127.0.0.1"))
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("line %d: %d", line, resp.StatusCode)
		}
		return r.srv.URL + "/vod/" + n + ".mp4?s=" + strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1]
	}
	open := func(line uint64) string { t.Helper(); return openFile(5, line) }
	_ = ch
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
	// ten times 1.4 Mbit/s: the 2 MiB after the start take a second
	r.lb.onMessage(uplink.Message{Type: uplink.MsgPolicy, VODPace: &uplink.VODPace{Multiple: 10, Free: []uint64{8}}})
	whole := open(3)
	if d := fetch(whole); d < 500*time.Millisecond || budgets() != 1 {
		t.Fatalf("a paced film came in %v on %d budgets", d, budgets())
	}
	// Main hears which parts of the file the session got
	sid := whole[strings.Index(whole, "?s=")+3:]
	if v, ok := r.lb.parts.Load(sid); !ok || v.(*atomic.Uint64).Load() != ^uint64(0) {
		t.Fatalf("the parts of a file fetched whole: %v", v)
	}
	if fetch(openFile(6, 3)); budgets() != 1 {
		t.Fatalf("a file of unknown length is paced: %d budgets", budgets())
	}
	// asked for again on a new session: the same budget, and not a full one
	again := open(3)
	if resp, _ := get(t, noRedirect, again, "Range", "bytes=0-99999"); resp.StatusCode != http.StatusPartialContent || budgets() != 1 {
		t.Fatalf("a new session got a budget of its own: %d", budgets())
	}
	if v, ok := r.lb.parts.Load(again[strings.Index(again, "?s=")+3:]); !ok || v.(*atomic.Uint64).Load() != 1 {
		t.Fatalf("the parts of a file's first 100 kB: %v", v)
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

// Skipping through a film with the remote: every skip is a new Range
// request whose predecessor is dropped. With a pace the picture comes as
// fast as without, also for a viewer who read all the fast start gave.
func TestVODPaceSkips(t *testing.T) {
	const mib = 1 << 20
	data := make([]byte, 64*mib) // 1.2 Mbit/s: 448 s of film, 32 MiB at once
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.Serve(w, r, bytes.NewReader(data), cache.Meta{ETag: `"e"`, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)})
	}))
	defer home.Close()
	m := newTestMain(t)
	r, _ := newVODRig(t, m, 21)
	r.a.VOD().SetCatalog([]vod.File{{ID: "f1", Num: 5, Size: int64(len(data)), ETag: `"e"`, DurationMS: 448_000,
		Origins: []cache.Origin{{Name: "home", URL: home.URL + "/o/"}}}}, nil, true)
	ch := uplink.VODChannel(5)
	const picture = 375 << 10 // 2.5 s of film: what a player needs to show it
	median := map[int]time.Duration{}
	for _, mult := range []int{0, 3, 8} {
		r.lb.onMessage(uplink.Message{Type: uplink.MsgPolicy, VODPace: &uplink.VODPace{Multiple: mult}})
		resp, _ := get(t, noRedirect, r.srv.URL+"/vod/5.mp4?t="+m.token(21, uint64(10+mult), ch, "127.0.0.1"))
		u := r.srv.URL + "/vod/5.mp4?s=" + strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1]
		// reads from off for at most d, or until n bytes came; says when the picture was there
		read := func(off, n int, d time.Duration) time.Duration {
			t.Helper()
			req, _ := http.NewRequest("GET", u, nil)
			req.Header.Set("Range", "bytes="+strconv.Itoa(off)+"-")
			start := time.Now()
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			buf := make([]byte, 64<<10)
			got, ready := 0, time.Duration(-1)
			for time.Since(start) < d && got < n {
				k, err := resp.Body.Read(buf)
				if got += k; ready < 0 && got >= picture {
					ready = time.Since(start)
				}
				if err != nil {
					break
				}
			}
			return ready
		}
		read(0, 33*mib, time.Minute) // the player's buffer and more: the budget is empty
		var ready []time.Duration
		for skip := 0; skip < 12; skip++ {
			at := time.Now()
			d := read((34+2*skip)*mib, 8*mib, 250*time.Millisecond)
			if d < 0 || d > time.Second {
				t.Fatalf("pace %d, skip %d: no picture within %v", mult, skip, d)
			}
			ready = append(ready, d)
			time.Sleep(time.Until(at.Add(250 * time.Millisecond)))
		}
		slices.Sort(ready)
		median[mult] = ready[len(ready)/2]
		t.Logf("pace %d: the picture after a skip, fastest to slowest: %v", mult, ready)
	}
	for _, mult := range []int{3, 8} {
		if median[mult] > median[0]+100*time.Millisecond {
			t.Errorf("pace %d: a skip takes %v, without a pace %v", mult, median[mult], median[0])
		}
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
