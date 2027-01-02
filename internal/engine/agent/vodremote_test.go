package agent

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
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
		return ok && len(rep.Sessions) == 1 && rep.Sessions[0].Line == 7 && rep.Sessions[0].Channel == ch && rep.Sessions[0].Bytes >= 2_000_000 &&
			rep.Sessions[0].Size == int64(len(data)) // the title's size, which only this server knows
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
	// once, and again only after a report said between two seeks that nobody reads (the reports are quick here)
	if n := asked.Load(); n < 1 || n > 3 {
		t.Fatalf("Main asked %d times", n)
	}
	r.a.slots.mu.Lock()
	r.a.slots.held["vod/3/"+sid].told = false
	r.a.slots.mu.Unlock()
	if release, ok := r.a.titleSlot("vod/3/"+sid, false); !ok {
		t.Fatal("a connection Main counts as read was asked for again")
	} else {
		release(false)
	}
	waitUntil(t, "the connection in the report", 5*time.Second, func() bool {
		rep, ok := m.lastReport(3)
		return ok && len(rep.Slots) == 1 && rep.Slots[0] == uplink.SlotHeld{Holder: "vod/3/" + sid, Provider: 3, Account: 7, Idle: true}
	})
	r.lb.endSession(sid)
	waitUntil(t, "the connection back", 5*time.Second, func() bool { return back.Load() == "vod/3/"+sid && len(r.a.slotReport()) == 0 })
}

// titleRig is a server with an agent, a provider and Main's answers for the
// titles of a limited provider; held is what Main counts.
func titleRig(t *testing.T, film http.HandlerFunc) (r *lbRig, m *testMain, held *sync.Map, open func(line, num uint64) string) {
	t.Helper()
	provider := httptest.NewServer(film)
	t.Cleanup(provider.Close)
	m, held = newTestMain(t), &sync.Map{}
	m.hub.OnVODSource = func(_ context.Context, _ uint32, req uplink.VODSourceRequest) (uplink.VODSource, error) {
		h := "vod/3/" + req.Session
		if _, full := held.Load("full"); full {
			return uplink.VODSource{}, uplink.ErrSlotFull
		}
		held.Store(h, true)
		return uplink.VODSource{Source: vodremote.Source{URL: provider.URL + "/" + strconv.FormatUint(req.Channel&^uplink.VODChannel(0), 10), Private: true}, Holder: h, Provider: 3, Account: 7}, nil
	}
	m.hub.OnSlot = func(_ uint32, req uplink.SlotRequest) (uplink.SlotGrant, error) {
		if req.Release {
			time.Sleep(20 * time.Millisecond) // on its way
			held.Delete(req.Holder)
		}
		return uplink.SlotGrant{}, nil
	}
	r = newLBRig(t, m, 3, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	return r, m, held, func(line, num uint64) string {
		base := r.srv.URL + "/vod/remote/" + strconv.FormatUint(num, 10) + ".mp4"
		resp, _ := get(t, noRedirect, base+"?t="+m.token(3, line, uplink.VODChannel(num), "127.0.0.1"))
		loc := resp.Header.Get("Location")
		return base + loc[strings.Index(loc, "?"):]
	}
}

func holders(held *sync.Map) (n int) {
	held.Range(func(k, _ any) bool {
		if k != "full" {
			n++
		}
		return true
	})
	return n
}

// A source that refuses is asked for anew: Main and the server agree on who
// holds a connection afterwards.
func TestTitleSlotAskedAnew(t *testing.T) {
	data := movie()
	var refuse atomic.Bool
	r, _, held, open := titleRig(t, func(w http.ResponseWriter, req *http.Request) {
		if refuse.CompareAndSwap(true, false) {
			http.Error(w, "x", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, req, "", time.Unix(1, 0), bytes.NewReader(data))
	})
	u := open(7, 100_000_007)
	for range 10 {
		if c := status(t, u); c != http.StatusOK {
			t.Fatalf("%d", c)
		}
		r.a.remote.mu.Lock()
		for _, s := range r.a.remote.srcs {
			s.mu.Lock()
			s.at = time.Now().Add(-time.Minute)
			s.mu.Unlock()
		}
		r.a.remote.mu.Unlock()
		refuse.Store(true)
		if c := status(t, u); c != http.StatusOK {
			t.Fatalf("asked anew: %d", c)
		}
		time.Sleep(30 * time.Millisecond)
		if here, main := len(r.a.slotReport()), holders(held); here != 1 || main != 1 {
			t.Fatalf("the server holds %d, Main counts %d", here, main)
		}
	}
}

// A viewer's next film gives back the connection of the last one, not the
// neighbour's behind the same address; when the provider is full, a few
// requests for a title that is read share its connection.
func TestTitleSlotsOfOneAddress(t *testing.T) {
	data := movie()
	r, _, held, open := titleRig(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, req, "", time.Unix(1, 0), bytes.NewReader(data))
	})
	for _, line := range []uint64{7, 8} {
		if c := status(t, open(line, 100_000_007)); c != http.StatusOK {
			t.Fatal(c)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := holders(held); n != 2 {
		t.Fatalf("two lines behind one address: %d connections", n)
	}
	if c := status(t, open(7, 100_000_008)); c != http.StatusOK {
		t.Fatal(c)
	}
	waitUntil(t, "the last film's connection back", 2*time.Second, func() bool { return holders(held) == 2 })

	resp, err := http.Get(open(9, 100_000_007)) // read slowly
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = resp.Body.Read(make([]byte, 10))
	held.Store("full", true)
	before := holders(held)
	for i := range titleShares {
		resp, err := http.Get(open(9, 100_000_007))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if want := i < titleShares-1; (resp.StatusCode == http.StatusOK) != want {
			t.Fatalf("request %d beside the first: %d", i+1, resp.StatusCode)
		}
	}
	if holders(held) != before {
		t.Fatalf("%d → %d connections", before, holders(held))
	}
	idle := 0
	for _, s := range r.a.slotReport() {
		if s.Idle {
			idle++
		}
	}
	if idle != 2 {
		t.Fatalf("%d idle connections in the report", idle)
	}
}

// A session is idle when nobody reads it: shortly after a file's response,
// after more than the pause between two segments for HLS.
func TestTitleIdle(t *testing.T) {
	now := time.Now()
	v := &vodConns{conns: map[string]map[*vodConn]struct{}{"read": {{}: {}}},
		last: map[string]vodLast{"file": {now.Add(-4 * time.Second), false}, "range": {now.Add(-time.Second), false}, "hls": {now.Add(-10 * time.Second), true}, "left": {now.Add(-time.Minute), true}, "read": {now, false}}}
	for sid, want := range map[string]bool{"read": false, "file": true, "range": false, "hls": false, "left": true} {
		if v.idle(sid, now.Add(-time.Hour), now) != want {
			t.Error(sid)
		}
	}
	if v.idle("new", now.Add(-time.Second), now) || !v.idle("never", now.Add(-time.Minute), now) {
		t.Error("a session without a request")
	}
	v.forget(map[string]bool{"file": true})
	if len(v.last) != 1 {
		t.Error(v.last)
	}
	h := heldSlot{src: uplink.VODSource{Source: vodremote.Source{URL: "http://p.example/movie/a/b/7.m3u8?x=1"}}}
	if !h.hls() {
		t.Error("an HLS title's slot")
	}
}
