package agent

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

// providerUse is what the last report says of provider id.
func providerUse(m *testMain, lb uint32, id int64) (uplink.ProviderUse, bool) {
	rep, ok := m.lastReport(lb)
	if !ok {
		return uplink.ProviderUse{}, false
	}
	for _, p := range rep.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return uplink.ProviderUse{ID: id}, true
}

// channelState is channel id in the last report (false: not in it).
func reportedState(m *testMain, lb uint32, id string) (uplink.ChannelState, bool) {
	rep, _ := m.lastReport(lb)
	for _, cs := range rep.ChannelStates {
		if cs.ID == id {
			return cs, true
		}
	}
	return uplink.ChannelState{}, false
}

// TestDirectStreamProviderLimit (#114): every Direct Stream viewer is one
// connection of the channel's provider and counts against Main's share of
// its limit, together with a normal channel reading the same provider; a
// viewer over it is refused in plain words, and gets in once a connection
// is free. The connections are reported per provider, and the Direct
// Stream channel shows as running with its viewers.
func TestDirectStreamProviderLimit(t *testing.T) {
	gen := func() *httptest.Server {
		s := httptest.NewServer(tstest.Serve(&tstest.Gen{PMTPID: 0x1000, VideoPID: 0x100, AudioPID: 0x101}, -1, 4*time.Millisecond))
		t.Cleanup(s.Close) // after the agent's (cleanups run last first): its running channel reads it
		return s
	}
	direct, normal := gen(), gen()
	m := newTestMain(t)
	r := newLBRig(t, m, 12, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	if !m.hub.Send(12, uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{
		{ID: "c301", Num: 301, Sources: []uplink.Source{{URL: direct.URL, Provider: 7}}, DirectStream: true},
		{ID: "c302", Num: 302, Sources: []uplink.Source{{URL: normal.URL, Provider: 7}}}}}) ||
		!m.hub.Send(12, uplink.Message{Type: uplink.MsgProviders, Providers: []uplink.ProviderShare{{ID: 7, Conns: 2}}}) {
		t.Fatal("not sent")
	}
	waitUntil(t, "list and shares applied", 5*time.Second, func() bool {
		return r.a.tab().configs["c301"].DirectStream && len(r.a.providerLimits()) == 1
	})
	watch := func(line uint64, ch uint64) *viewer {
		// not play(): the test source's generator is shared by its connections, so two direct viewers' counters skip
		u := r.srv.URL + "/live/" + strconv.FormatUint(ch, 10) + ".ts?t=" + m.token(12, line, ch, "127.0.0.1")
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			cancel()
			t.Fatalf("%s: %v %v", u, err, resp)
		}
		v := &viewer{cancel: cancel, ended: make(chan error, 1)}
		go func() {
			defer resp.Body.Close()
			b := make([]byte, 32*1024)
			for {
				n, err := resp.Body.Read(b)
				v.bytes.Add(int64(n))
				if err != nil {
					v.ended <- err
					return
				}
			}
		}()
		t.Cleanup(cancel)
		waitUntil(t, "viewer data", 5*time.Second, func() bool { return v.bytes.Load() > 10*ts.PacketSize })
		return v
	}
	refused := func(line uint64) {
		t.Helper()
		resp, b := get(t, http.DefaultClient, r.srv.URL+"/live/301.ts?t="+m.token(12, line, 301, "127.0.0.1"))
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b), "provider") || !strings.Contains(string(b), "in use") {
			t.Fatalf("viewer over the provider's limit: %d %q", resp.StatusCode, b)
		}
	}

	v1, v2 := watch(1, 301), watch(2, 301)
	refused(3)
	waitUntil(t, "two direct connections reported", 5*time.Second, func() bool {
		u, _ := providerUse(m, 12, 7)
		return u.Conns == 2 && u.Direct == 2
	})
	waitUntil(t, "the direct channel reported running", 5*time.Second, func() bool {
		cs, ok := reportedState(m, 12, "c301")
		return ok && cs.State == uplink.ChannelRunning && cs.Viewers == 2 && cs.Source == 0
	})
	v1.stillPlaying(t)
	v2.stillPlaying(t)

	// one leaves: the next gets in
	v2.cancel()
	v3 := watch(3, 301)
	v3.stillPlaying(t)

	// a normal channel of the same provider takes the other connection
	v1.cancel()
	waitUntil(t, "one direct connection", 5*time.Second, func() bool { _, n := r.a.prov.counts(7); return n == 1 })
	n := watch(4, 302)
	waitUntil(t, "the channel's connection counted", 5*time.Second, func() bool { open, direct := r.a.prov.counts(7); return open == 2 && direct == 1 })
	refused(5)
	waitUntil(t, "a channel and a viewer reported", 5*time.Second, func() bool {
		u, _ := providerUse(m, 12, 7)
		return u.Conns == 2 && u.Direct == 1
	})
	n.stillPlaying(t)
	v3.stillPlaying(t)

	// a larger share lets the next one in at once; no share: no limit
	m.hub.Send(12, uplink.Message{Type: uplink.MsgProviders, Providers: []uplink.ProviderShare{{ID: 7, Conns: 3}}})
	waitUntil(t, "share 3", 5*time.Second, func() bool { l := r.a.providerLimits(); return len(l) == 1 && l[0].Conns == 3 })
	watch(6, 301)
	m.hub.Send(12, uplink.Message{Type: uplink.MsgProviders})
	waitUntil(t, "no shares", 5*time.Second, func() bool { return len(r.a.providerLimits()) == 0 })
	watch(7, 301)

	// the viewers gone: nothing counted, the channel not reported
	for _, v := range []*viewer{v3, n} {
		v.cancel()
	}
}

// TestDirectStreamHandover (#114): an agent upgrade hands a Direct Stream
// viewer's connection over like a channel viewer's: the new process takes
// over the worker session the old one left (HTTPS: no new provider
// connection) and writes on from a whole packet, so the player keeps one
// connection and an unbroken packet stream.
func TestDirectStreamHandover(t *testing.T) {
	bin := buildWorker(t)
	src := newHTTPSSource(t)
	rt, err := os.MkdirTemp("", "iw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(rt)
	cfg := Config{BufferBudgetMB: 64,
		Channels: []channel.Config{{ID: "d", Sources: []source.Spec{{URL: src.srv.URL + "/ch/1.ts"}}, Options: channel.Options{DirectStream: true}}},
		Workers:  worker.Config{Binary: bin, RuntimeDir: rt, CAFile: src.ca}}
	a1 := New(cfg, channel.Timing{}, nil)
	s1 := httptest.NewServer(a1.Handler())
	v := watchURL(t, s1.URL+"/live/d.ts")
	eventually(t, "viewer data", 5*time.Second, func() bool { return len(v.bytes()) > 200*ts.PacketSize })

	s1.Listener.Close()
	res, err := a1.Freeze(Freezing{Sources: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conns) != 1 {
		t.Fatalf("handed %d connections, want the direct viewer's", len(res.Conns))
	}
	atHandover := len(v.bytes())
	if atHandover%ts.PacketSize != 0 {
		t.Fatalf("handed over inside a packet: %d bytes", atHandover)
	}
	a2 := New(cfg, channel.Timing{}, nil)
	defer a2.StopWorkers()
	defer a2.Close()
	if err := a2.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	s1.Close()
	a1.Close()

	eventually(t, "data from the new agent", 10*time.Second, func() bool { return len(v.bytes()) > atHandover+200*ts.PacketSize })
	if err := v.ended(); err != nil {
		t.Fatalf("viewer connection ended: %v", err)
	}
	out := v.bytes()
	for i := 0; i+ts.PacketSize <= len(out)-ts.PacketSize; i += ts.PacketSize {
		if out[i] != 0x47 {
			t.Fatalf("no sync byte at %d (handover at %d)", i, atHandover)
		}
	}
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("source connections %d, want 1 (the worker session taken over)", n)
	}
	if st := a2.direct.snapshot(); len(st) != 1 || st[0].playing != 1 {
		t.Fatalf("direct viewers after the handover: %+v", st)
	}
}

// TestPacketWriter: whole packets only, the rest kept for the next batch;
// resync leaves out what comes before three packets in a row.
func TestPacketWriter(t *testing.T) {
	src := (&tstest.Gen{Base: 1_000_000}).Frames(50)
	var got []byte
	pw := &packetWriter{write: func(b []byte) error {
		if len(b)%ts.PacketSize != 0 {
			t.Fatalf("wrote %d bytes", len(b))
		}
		got = append(got, b...)
		return nil
	}}
	for i := 0; i < len(src); i += 1000 {
		if err := pw.add(src[i:min(i+1000, len(src))]); err != nil {
			t.Fatal(err)
		}
	}
	whole := len(src) / ts.PacketSize * ts.PacketSize
	if !bytes.Equal(got, src[:whole]) {
		t.Fatalf("passed %d of %d bytes, or changed them", len(got), whole)
	}

	got = nil
	pw = &packetWriter{resync: true, write: pw.write}
	in := append([]byte{1, 2, 0x47, 3}, src[100*ts.PacketSize+5:]...) // starts inside a packet
	for i := 0; i < len(in); i += 333 {
		_ = pw.add(in[i:min(i+333, len(in))])
	}
	if len(got) == 0 || got[0] != 0x47 || !bytes.Equal(got, src[101*ts.PacketSize:101*ts.PacketSize+len(got)]) {
		t.Fatal("resync did not start at the next whole packet")
	}
}

// TestDirectStreamSourceChange (#114): Main's list with another source for
// a Direct Stream channel ends its viewers (as a running channel restarts
// at once on a source change); the next viewer reads the new source.
func TestDirectStreamSourceChange(t *testing.T) {
	var oldHits, newHits atomic.Int32
	serve := func(hits *atomic.Int32) *httptest.Server {
		h := tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); h.ServeHTTP(w, r) }))
		t.Cleanup(s.Close)
		return s
	}
	oldSrc, newSrc := serve(&oldHits), serve(&newHits)
	m := newTestMain(t)
	r := newLBRig(t, m, 13, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	send := func(u string) {
		if !m.hub.Send(13, uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{
			{ID: "c401", Num: 401, Sources: []uplink.Source{{URL: u}}, DirectStream: true}}}) {
			t.Fatal("not sent")
		}
		waitUntil(t, "list applied", 5*time.Second, func() bool {
			c := r.a.tab().configs["c401"]
			return len(c.Sources) == 1 && c.Sources[0].URL == u
		})
	}
	send(oldSrc.URL)
	open := func() (*http.Response, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.srv.URL+"/live/401.ts?t="+m.token(13, 9, 401, "127.0.0.1"), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("viewer: %v %v", err, resp)
		}
		return resp, cancel
	}
	resp, _ := open()
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, resp.Body); done <- err }()
	waitUntil(t, "the old source read", 5*time.Second, func() bool { return oldHits.Load() == 1 })
	send(newSrc.URL)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer of the old source still plays")
	}
	resp2, _ := open()
	buf := make([]byte, 10*ts.PacketSize)
	if _, err := io.ReadFull(resp2.Body, buf); err != nil {
		t.Fatal(err)
	}
	if newHits.Load() != 1 {
		t.Fatalf("new source requests %d", newHits.Load())
	}
}
