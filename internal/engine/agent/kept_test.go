package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
)

// everything is an update to a program that knows all this one does.
var everything = Freezing{Sources: true, Workers: true, Past: true, Ingest: true, Keep: time.Minute}

// keptRig is an agent in LB mode with one viewer over TLS, and the agent an
// update starts beside it (both in this process).
type keptRig struct {
	*lbRig
	m     *testMain
	tls   *httptest.Server
	conns func() int32 // of the source
	over  *tsViewer
}

func newKeptRig(t *testing.T) *keptRig {
	t.Helper()
	src, hits := countedEvery(t, 12*time.Millisecond)
	m := newTestMain(t)
	r := &keptRig{lbRig: newLBRig(t, m, 31, uplink.Policy{}, func(a *Agent) {
		a.ApplyChannels([]channel.Config{{ID: "c501", Num: 501, Sources: []source.Spec{{URL: src.URL}}}})
	}), m: m, conns: hits.Load}
	waitUntil(t, "connected", 5*time.Second, connected(r.lbRig))
	r.tls = httptest.NewTLSServer(r.a.Handler())
	t.Cleanup(r.tls.Close)
	r.over = r.watch(t, 5)
	return r
}

func (r *keptRig) watch(t *testing.T, line uint64) *tsViewer {
	t.Helper()
	v := watchWith(t, r.tls.Client(), r.tls.URL+"/live/501.ts?t="+r.m.token(31, line, 501, "127.0.0.1"))
	r.more(t, "data over TLS", v)
	return v
}

func (r *keptRig) more(t *testing.T, what string, v *tsViewer) {
	t.Helper()
	n, now := v.videoFrames(), 0
	began := time.Now()
	for now <= n+60 {
		if now = v.videoFrames(); time.Since(began) > 10*time.Second {
			t.Fatalf("timed out: %s: %d pictures after %d, %d bytes, ended: %v", what, now-n, n, len(v.bytes()), v.ended())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// next starts the agent that takes over.
func (r *keptRig) next(t *testing.T, res FreezeResult, lb uint32) *lbRig {
	t.Helper()
	n := newLBRig(t, r.m, lb, uplink.Policy{})
	waitUntil(t, "the next one connected", 5*time.Second, connected(n))
	if err := n.a.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	return n
}

// whole checks that the viewer's stream has every picture once.
func (v *tsViewer) whole(t *testing.T) {
	t.Helper()
	rep, err := tstest.Check(v.bytes(), norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	for i := 2; i < len(rep.DTS); i++ {
		if d := rep.DTS[i] - rep.DTS[i-1]; d != rep.DTS[1]-rep.DTS[0] {
			t.Fatalf("picture %d of %d comes %d after the one before", i, len(rep.DTS), d)
		}
	}
}

// TestKeptViewer: a viewer over TLS stays with the old process, without a
// joint, and counts in the new one until its session is closed there.
func TestKeptViewer(t *testing.T) {
	r := newKeptRig(t)
	second := r.watch(t, 6)
	res, err := r.a.Freeze(everything)
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept != 2 || res.Viewers != 0 || res.TLSLeft != 0 {
		t.Fatalf("kept %d, handed %d, left %d", res.Kept, res.Viewers, res.TLSLeft)
	}
	n := r.next(t, res, 32)
	r.a.HandedOver()
	stayed := make(chan bool, 1)
	go func() { stayed <- r.a.Stay(nil) }()
	r.more(t, "data after the update", r.over)
	if o := n.a.Older(); o == nil || o.Viewers != 2 {
		t.Fatalf("older %+v", o)
	}
	var sid string
	waitUntil(t, "both in the new process's report, with what they got", 15*time.Second, func() bool {
		rep, _ := r.m.lastReport(32)
		if len(rep.Sessions) != 2 || rep.Viewers != 2 {
			return false
		}
		for _, s := range rep.Sessions {
			if s.Bytes < 500_000 || s.Idle || s.NeedBytes < 500_000 || s.LagMS > 3000 {
				return false
			}
			if s.Line == 5 {
				sid = s.Session
			}
		}
		return true
	})
	r.m.hub.Send(32, uplink.Message{Type: uplink.MsgClose, Close: []uplink.SessionClose{{Session: sid, At: time.Now()}}})
	eventually(t, "the kicked viewer's end", 5*time.Second, func() bool { return r.over.ended() != nil })
	r.more(t, "data for the other one", second)
	if o := n.a.Older(); o == nil || o.Viewers != 1 || n.a.viewers.Load() != 1 {
		t.Fatalf("older %+v, %d viewers", o, n.a.viewers.Load())
	}
	r.m.hub.Send(32, uplink.Message{Type: uplink.MsgRevoke, Revoke: map[uint64]time.Time{6: time.Now()}})
	eventually(t, "the expired line's end", 5*time.Second, func() bool { return second.ended() != nil })
	select {
	case now := <-stayed:
		if now {
			t.Error("ended as if the new process had gone")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the old process does not end")
	}
	if n.a.viewers.Load() != 0 || r.conns() != 1 {
		t.Errorf("%d viewers left, %d source connections", n.a.viewers.Load(), r.conns())
	}
	r.over.whole(t)
	second.whole(t)
}

// TestKeptViewerRollback: the new process fails after the handoff. The
// viewer over TLS plays on, and the update that follows keeps it too.
func TestKeptViewerRollback(t *testing.T) {
	r := newKeptRig(t)
	for range 2 {
		res, err := r.a.Freeze(everything)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Conns {
			c.File.Close()
		}
		r.a.Thaw()
		r.more(t, "data after the rollback", r.over)
		if c := r.a.runningChannel("c501"); c == nil || c.Status().Viewers != 1 {
			t.Fatalf("the channel does not count its viewer: %+v", c)
		}
	}
	res, err := r.a.Freeze(everything)
	if err != nil {
		t.Fatal(err)
	}
	n := r.next(t, res, 32)
	r.a.HandedOver()
	r.more(t, "data after the update", r.over)
	if err := r.over.ended(); err != nil {
		t.Fatal(err)
	}
	if o := n.a.Older(); o == nil || o.Viewers != 1 {
		t.Fatalf("older %+v", o)
	}
	// each rollback closed the source's connection before it opened it again
	if got := r.conns(); got != 3 {
		t.Errorf("%d source connections", got)
	}
}

// TestKeptViewerRollbacks: a viewer does not stay through any number of
// failed updates; the halted channels between it and the running one go.
func TestKeptViewerRollbacks(t *testing.T) {
	r := newKeptRig(t)
	for i := range maxBacks + 1 {
		if err := r.over.ended(); err != nil {
			t.Fatalf("ended after %d: %v", i, err)
		}
		res, err := r.a.Freeze(everything)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Conns {
			c.File.Close()
		}
		r.a.Thaw()
		if i < maxBacks {
			r.more(t, "data after the rollback", r.over)
		}
	}
	eventually(t, "the viewer's end", 5*time.Second, func() bool { return r.over.ended() != nil })
	eventually(t, "the halted channels' end", 5*time.Second, func() bool {
		r.a.kept.mu.Lock()
		defer r.a.kept.mu.Unlock()
		return len(r.a.kept.reads) == 0 && len(r.a.kept.feeds) == 0 && len(r.a.kept.all) == 0
	})
}

// TestKeptViewerMemory: the old process gives up when the machine is short of
// memory, and when the new one is gone.
func TestKeptViewerMemory(t *testing.T) {
	was := memEvery
	defer func() { memEvery = was }()
	memEvery = 100 * time.Millisecond
	for _, short := range []bool{true, false} {
		r := newKeptRig(t)
		r.a.kept.short = func() bool { return short }
		res, err := r.a.Freeze(everything)
		if err != nil {
			t.Fatal(err)
		}
		n := r.next(t, res, 32)
		r.a.HandedOver()
		if !short {
			r.more(t, "data after the update", r.over)
			go n.a.stopOlder()
		}
		if now := r.a.Stay(nil); now == short {
			t.Errorf("memory short %v: at once %v", short, now)
		}
		eventually(t, "the viewer's end", 5*time.Second, func() bool { return r.over.ended() != nil })
		r.a.kept.link.conn.Close() // it exits
		waitUntil(t, "nobody counted", 5*time.Second, func() bool { return n.a.viewers.Load() == 0 })
	}
}

// TestHandoverWithoutCaps: an older next program knows none of the new
// fields, so none are sent, and the update works as it did before; a state
// with the fields whose descriptors are missing works like that too.
func TestHandoverWithoutCaps(t *testing.T) {
	for _, c := range []struct {
		name string
		f    Freezing
		drop bool
	}{{"older program", Freezing{}, false}, {"descriptors missing", everything, true}} {
		t.Run(c.name, func(t *testing.T) {
			r := newKeptRig(t)
			plain := watchURL(t, r.srv.URL+"/live/501.ts?t="+r.m.token(31, 7, 501, "127.0.0.1"))
			r.more(t, "data over HTTP", plain)
			res, err := r.a.Freeze(c.f)
			if err != nil {
				t.Fatal(err)
			}
			if !c.drop {
				var st map[string]json.RawMessage
				_ = json.Unmarshal(res.State, &st)
				for _, f := range []string{"sources", "slots", "routes", "kept"} {
					if st[f] != nil {
						t.Errorf("an older program gets %q", f)
					}
				}
				if len(res.Conns) != 1 || res.Viewers != 1 || res.TLSLeft != 1 || res.Kept != 0 {
					t.Errorf("handed %d connections: %+v", len(res.Conns), res)
				}
			}
			var left []upgrade.HandedConn
			for _, h := range res.Conns {
				var m connMeta
				_ = json.Unmarshal(h.Meta, &m)
				if m.Source != "" || m.Feed != "" || m.Link {
					h.File.Close()
					continue
				}
				left = append(left, h)
			}
			res.Conns = left
			r.next(t, res, 32)
			r.a.HandedOver()
			r.a.Stay(nil) // returns: nothing can stay
			eventually(t, "the end over TLS", 5*time.Second, func() bool { return r.over.ended() != nil })
			r.more(t, "data over HTTP after the update", plain)
			if err := plain.ended(); err != nil {
				t.Error(err)
			}
			if got := r.conns(); got != 2 {
				t.Errorf("%d source connections", got)
			}
		})
	}
}

// TestKeptFilm: a film goes on from the old process to its end; a revoked
// line's ends at once although the new process sends none of it.
func TestKeptFilm(t *testing.T) {
	data := movie()
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.Serve(w, r, bytes.NewReader(data), cache.Meta{ETag: `"e"`, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)})
	}))
	defer home.Close()
	m := newTestMain(t)
	r, _ := newVODRig(t, m, 21)
	r.a.VOD().SetCatalog([]vod.File{{ID: "f1", Num: 5, Size: int64(len(data)), ETag: `"e"`,
		Origins: []cache.Origin{{Name: "home", URL: home.URL + "/o/"}}}}, nil, true)
	if _, b := get(t, http.DefaultClient, r.srv.URL+"/vod/5.mp4?t="+m.token(21, 9, uplink.VODChannel(5), "127.0.0.1")); len(b) != len(data) { // in the cache now
		t.Fatalf("%d bytes", len(b))
	}
	r.lb.sess.CloseLine(9)
	open := func(line uint64) io.ReadCloser {
		resp, err := http.Get(r.srv.URL + "/vod/5.mp4?t=" + m.token(21, line, uplink.VODChannel(5), "127.0.0.1"))
		if err != nil || resp.StatusCode != 200 {
			t.Fatal(resp, err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp.Body
	}
	whole, revoked := open(3), open(4)
	eventually(t, "two films", 5*time.Second, func() bool { return r.a.kept.count() == 2 })
	res, err := r.a.Freeze(everything)
	if err != nil || res.Kept != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	n, _ := newVODRig(t, m, 22)
	if err := n.a.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	r.a.HandedOver()
	waitUntil(t, "both reported by the new process", 5*time.Second, func() bool { rep, _ := m.lastReport(22); return len(rep.Sessions) == 2 })
	m.hub.Send(22, uplink.Message{Type: uplink.MsgRevoke, Revoke: map[uint64]time.Time{4: time.Now()}})
	eventually(t, "the revoked film's end", 5*time.Second, func() bool { return r.a.kept.count() == 1 })
	if b, err := io.ReadAll(revoked); err == nil && len(b) == len(data) {
		t.Error("the revoked film came whole")
	}
	if b, err := io.ReadAll(whole); err != nil || !bytes.Equal(b, data) {
		t.Errorf("the other film: %d of %d bytes, %v", len(b), len(data), err)
	}
	r.a.Stay(nil)
	waitUntil(t, "nobody in the old process", 5*time.Second, func() bool { o := n.a.Older(); return o == nil || o.Viewers == 0 })
}

// TestStandInNumbers: every kind of answer counts in the new process while it
// lasts, and leaves nothing behind.
func TestStandInNumbers(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{})
	a := r.a
	ip := netip.MustParseAddr("127.0.0.1")
	numbers := func() [5]int64 {
		n := [5]int64{a.viewers.Load(), a.recViewers.Load(), a.lb.fwd.active.Load()}
		if c := a.runningChannel("demo"); c != nil {
			n[3] = int64(c.Status().Viewers)
		}
		r.lb.mu.Lock()
		n[4] = int64(len(r.lb.conns))
		r.lb.mu.Unlock()
		return n
	}
	for _, c := range []struct {
		v    keptView
		want [5]int64
	}{
		{keptView{Kind: keptLive, Channel: "demo"}, [5]int64{1, 0, 0, 1, 1}},
		{keptView{Kind: keptArchive, Channel: "demo"}, [5]int64{1, 1, 0, 0, 1}},
		{keptView{Kind: keptRelay, Channel: "demo"}, [5]int64{0, 0, 0, 1, 0}},
		{keptView{Kind: keptForward}, [5]int64{0, 0, 1, 0, 0}},
		{keptView{Kind: keptFilm}, [5]int64{}},
	} {
		if c.v.Kind != keptRelay && c.v.Kind != keptForward {
			c.v.SID, c.v.Num, c.v.IP = r.lb.sess.Open(access.Claims{Line: 5, Channel: testNum, IP: ip}).ID, testNum, ip.String()
		}
		before := numbers()
		if before != [5]int64{} {
			t.Fatalf("%s: before %v", c.v.Kind, before)
		}
		ctx, leave, ok := a.standIn(c.v)
		if !ok {
			t.Fatalf("%s: refused", c.v.Kind)
		}
		if got := numbers(); got != c.want {
			t.Errorf("%s: %v, want %v", c.v.Kind, got, c.want)
		}
		if c.v.SID != "" {
			r.lb.closeAt(c.v.SID, time.Now())
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				t.Errorf("%s: the closed session's viewer stays", c.v.Kind)
			}
		}
		leave()
		if got := numbers(); got != [5]int64{} {
			t.Errorf("%s: left behind %v", c.v.Kind, got)
		}
		if c.v.SID == "" {
			continue
		}
		if _, _, ok := a.standIn(c.v); ok {
			t.Errorf("%s: a session that is gone was taken", c.v.Kind)
		}
	}
}

func TestUpgradeKeepConfig(t *testing.T) {
	for secs, want := range map[int]time.Duration{0: time.Hour, 60: time.Minute, 999999: time.Hour, -1: 0} {
		if got := (Config{UpgradeKeepSeconds: secs}).UpgradeKeep(); got != want {
			t.Errorf("%d: %s", secs, got)
		}
	}
}

// TestKeptForwardBlocked: a viewer of a proxy server stays connected and reads
// nothing any more. The old process ends at its time all the same.
func TestKeptForwardBlocked(t *testing.T) {
	src, _ := countedEvery(t, 2*time.Millisecond)
	m, stream, proxy, proxyURL := proxyPair(t)
	stream.a.ApplyChannels([]channel.Config{{ID: "c501", Num: 501, Sources: []source.Spec{{URL: src.URL}}}})
	m.hub.Send(13, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Upstreams: []uplink.ProxyUpstream{{LB: 12, Addr: relayFront(t, stream)}}}})
	waitUntil(t, "proxy settings", 5*time.Second, func() bool { st := proxy.lb.proxy.Load(); return st != nil && st.ups[12] != "" })
	resp, _ := get(t, noRedirect, proxyURL+"/x/12/live/501.ts?t="+m.token(12, 3, 501, "::1"))
	c, err := net.Dial("tcp", strings.TrimPrefix(proxyURL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.(*net.TCPConn).SetReadBuffer(4096)
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: x\r\n\r\n", resp.Header.Get("Location"))
	b := make([]byte, 400)
	if _, err := io.ReadAtLeast(c, b, 100); err != nil || !strings.HasPrefix(string(b), "HTTP/1.1 200") {
		t.Fatalf("%v %s", err, b)
	}
	for last, same := int64(-1), 0; same < 20; time.Sleep(50 * time.Millisecond) { // until nothing goes out any more
		n := proxy.lb.fwd.bytes.Load()
		if same++; n != last {
			last, same = n, 0
		}
	}
	f := everything
	f.Keep = 2 * time.Second
	res, err := proxy.a.Freeze(f)
	if err != nil || res.Kept != 1 {
		t.Fatalf("kept %d: %v", res.Kept, err)
	}
	next := newLBRig(t, m, 14, uplink.Policy{})
	if err := next.a.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	proxy.a.HandedOver()
	began := time.Now()
	proxy.a.Stay(nil)
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("the old process ended %s after the update", d)
	}
}

// TestKeptLateAnswer: an answer that began while an update failed is taken
// along by the next one, which hears of its end.
func TestKeptLateAnswer(t *testing.T) {
	r := newKeptRig(t)
	failed, err := r.a.Freeze(everything)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range failed.Conns {
		c.File.Close()
	}
	k := r.a.keepAnswer(keptView{Kind: keptForward}, nil, func() {}) // a request on a connection that was open
	r.a.Thaw()
	r.more(t, "after the rollback", r.over)
	res, err := r.a.Freeze(everything)
	if err != nil {
		t.Fatal(err)
	}
	n := r.next(t, res, 32)
	r.a.HandedOver()
	viewers := func() int { o := n.a.Older(); return o.Viewers }
	waitUntil(t, "two stand-ins", 5*time.Second, func() bool { return n.a.Older() != nil && viewers() == 2 })
	k.drop()
	waitUntil(t, "its end", 5*time.Second, func() bool { return viewers() == 1 && n.lb.fwd.active.Load() == 0 })
}

// TestKeptFilmPulled: a film the server still fetches from its home server
// while it sends it goes on whole over an update.
func TestKeptFilmPulled(t *testing.T) {
	data := bytes.Repeat(movie(), 3)
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.Serve(slowly{w}, r, bytes.NewReader(data), cache.Meta{ETag: `"e"`, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)})
	}))
	defer home.Close()
	m := newTestMain(t)
	r, _ := newVODRig(t, m, 21)
	r.a.VOD().SetCatalog([]vod.File{{ID: "f1", Num: 5, Size: int64(len(data)), ETag: `"e"`,
		Origins: []cache.Origin{{Name: "home", URL: home.URL + "/o/"}}}}, nil, true)
	resp, err := http.Get(r.srv.URL + "/vod/5.mp4?t=" + m.token(21, 3, uplink.VODChannel(5), "127.0.0.1"))
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(resp, err)
	}
	defer resp.Body.Close()
	head := make([]byte, 64<<10)
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		t.Fatal(err)
	}
	res, err := r.a.Freeze(everything)
	if err != nil || res.Kept != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	n, _ := newVODRig(t, m, 22)
	if err := n.a.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	r.a.HandedOver()
	if b, err := io.ReadAll(resp.Body); err != nil || !bytes.Equal(append(head, b...), data) {
		t.Errorf("got %d of %d bytes: %v", len(head)+len(b), len(data), err)
	}
}

// slowly sends 64 KB every 4 ms.
type slowly struct{ http.ResponseWriter }

func (s slowly) Write(b []byte) (n int, err error) {
	for len(b) > 0 && err == nil {
		var k int
		k, err = s.ResponseWriter.Write(b[:min(len(b), 64<<10)])
		_ = http.NewResponseController(s.ResponseWriter).Flush()
		n, b = n+k, b[k:]
		time.Sleep(4 * time.Millisecond)
	}
	return n, err
}
