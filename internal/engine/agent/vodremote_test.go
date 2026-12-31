package agent

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
)

// A title of a playlist plays from the stream server it is assigned to: the
// token opens a session, seeks stay in it, its bytes are reported, and the
// viewer never sees the source.
func TestRemoteTitle(t *testing.T) {
	data := movie()
	var from atomic.Value
	from.Store("/old.mkv")
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/new.mkv" { // the playlist gave the title a new address since
			http.Error(w, "x", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "", time.Unix(1, 0), bytes.NewReader(data))
	}))
	t.Cleanup(provider.Close)
	m := newTestMain(t)
	var asked atomic.Int32
	ch := uplink.VODChannel(100_000_007)
	m.hub.OnVODSource = func(_ context.Context, lb uint32, req uplink.VODSourceRequest) (uplink.VODSource, error) {
		if lb != 3 || req.Channel != ch || req.Nonce == 0 || req.Session == "" {
			return uplink.VODSource{}, uplink.ErrNoTitle
		}
		asked.Add(1)
		return uplink.VODSource{Source: vodremote.Source{URL: provider.URL + from.Load().(string), Private: true}}, nil
	}
	r := newLBRig(t, m, 3, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	base := r.srv.URL + "/vod/remote/100000007.mkv"
	if c := status(t, base); c != http.StatusForbidden {
		t.Fatalf("without a token: %d", c)
	}
	if c := status(t, base+"?t="+m.token(3, 1, testNum, "127.0.0.1")); c != http.StatusForbidden {
		t.Fatalf("a channel's token: %d", c)
	}
	resp, _ := get(t, noRedirect, base+"?t="+m.token(3, 7, ch, "127.0.0.1"))
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(loc, "100000007.mkv?s=") && !strings.Contains(loc, "/100000007.mkv?s=") {
		t.Fatalf("%d %q", resp.StatusCode, loc)
	}
	u := base + loc[strings.Index(loc, "?"):]
	if c := status(t, u); c != http.StatusBadGateway {
		t.Fatalf("a refusing source: %d", c)
	}
	from.Store("/new.mkv")
	r.a.remote.mu.Lock()
	for _, s := range r.a.remote.srcs {
		s.at = time.Now().Add(-time.Minute)
	}
	r.a.remote.mu.Unlock()
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	req.Header.Set("Range", "bytes=1000000-1999999")
	resp, body := do(t, req)
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, data[1_000_000:2_000_000]) || resp.Header.Get("Content-Type") != "video/x-matroska" {
		t.Fatalf("%d %v %d", resp.StatusCode, resp.Header, len(body))
	}
	n := asked.Load()
	if _, body := do(t, req); len(body) != 1_000_000 || asked.Load() != n {
		t.Fatalf("a seek asked Main again: %d → %d", n, asked.Load())
	}
	waitUntil(t, "the session and its bytes in the report", 5*time.Second, func() bool {
		rep, ok := m.lastReport(3)
		return ok && len(rep.Sessions) == 1 && rep.Sessions[0].Line == 7 && rep.Sessions[0].Channel == ch && rep.Sessions[0].Bytes >= 2_000_000
	})
	// a kick ends a running download, and the session stays closed
	done := make(chan int, 1)
	go func() {
		resp, err := http.Get(u)
		if err != nil {
			done <- -1
			return
		}
		defer resp.Body.Close()
		buf := make([]byte, 32<<10)
		total := 0
		for {
			n, err := resp.Body.Read(buf)
			total += n
			if err != nil {
				done <- total
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	time.Sleep(200 * time.Millisecond)
	for _, s := range r.lb.sess.Snapshot() {
		r.lb.endSession(s.ID)
	}
	select {
	case n := <-done:
		if n >= len(data) {
			t.Fatal("the whole film came after the kick")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the download goes on after the kick")
	}
	if c := status(t, u); c != http.StatusForbidden {
		t.Fatalf("after the kick: %d", c)
	}
	r.a.remote.mu.Lock()
	defer r.a.remote.mu.Unlock()
	if len(r.a.remote.srcs) != 0 {
		t.Fatalf("%d sources kept", len(r.a.remote.srcs))
	}
}

func do(t *testing.T, req *http.Request) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
	return resp, b.Bytes()
}

// A title of a limited provider holds a connection while it is read: it is in
// the report, stays for a seek, and goes back when the session ends.
func TestRemoteTitleSlot(t *testing.T) {
	data := movie()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "", time.Unix(1, 0), bytes.NewReader(data))
	}))
	t.Cleanup(provider.Close)
	m := newTestMain(t)
	var asked, full atomic.Int32
	var back atomic.Value
	m.hub.OnVODSource = func(_ context.Context, _ uint32, req uplink.VODSourceRequest) (uplink.VODSource, error) {
		if full.Load() == 1 {
			return uplink.VODSource{}, uplink.ErrSlotFull
		}
		asked.Add(1)
		return uplink.VODSource{Source: vodremote.Source{URL: provider.URL, Private: true}, Holder: "vod/3/" + req.Session, Provider: 3, Account: 7}, nil
	}
	m.hub.OnSlot = func(_ uint32, req uplink.SlotRequest) (uplink.SlotGrant, error) {
		if req.Release {
			back.Store(req.Holder)
		}
		return uplink.SlotGrant{}, nil
	}
	r := newLBRig(t, m, 3, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	ch := uplink.VODChannel(100_000_007)
	base := r.srv.URL + "/vod/remote/100000007.mp4"
	resp, _ := get(t, noRedirect, base+"?t="+m.token(3, 7, ch, "127.0.0.1"))
	loc := resp.Header.Get("Location")
	u := base + loc[strings.Index(loc, "?"):]
	sid := u[strings.Index(u, "?s=")+3:]
	full.Store(1)
	if c := status(t, u); c != http.StatusServiceUnavailable {
		t.Fatalf("a full provider: %d", c)
	}
	full.Store(0)
	for range 3 { // seeks
		if c := status(t, u); c != http.StatusOK {
			t.Fatalf("%d", c)
		}
	}
	if asked.Load() != 1 {
		t.Fatalf("Main asked %d times", asked.Load())
	}
	waitUntil(t, "the connection in the report", 5*time.Second, func() bool {
		rep, ok := m.lastReport(3)
		return ok && len(rep.Slots) == 1 && rep.Slots[0] == uplink.SlotHeld{Holder: "vod/3/" + sid, Provider: 3, Account: 7}
	})
	r.lb.endSession(sid)
	waitUntil(t, "the connection back", 5*time.Second, func() bool { return back.Load() == "vod/3/"+sid && len(r.a.slotReport()) == 0 })
}
