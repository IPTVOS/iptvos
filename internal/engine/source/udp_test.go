package source

import (
	"context"
	"net"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func TestValidateSchemes(t *testing.T) {
	good := []Spec{
		{URL: "http://h/x.ts"}, {URL: "https://h/x.mp4"}, {URL: "rtsp://h/x"}, {URL: "rtsps://h/x"},
		{URL: "rtmp://h/app/key"}, {URL: "rtmps://h:443/app/key"}, {URL: "srt://h:9000?streamid=x"},
		{URL: "udp://239.1.1.1:5000"}, {URL: "udp://@239.1.1.1:5000?iface=eth1"}, {URL: "udp://:5000"},
		{URL: "udp://0.0.0.0:5000"}, {URL: "udp://10.0.0.5:5000"}, {URL: "udp://[ff15::1]:5000"},
		{URL: "rtp://239.1.1.1:5000"}, {URL: "rtp://@239.1.1.1:5000?iface=eth1"},
		{URL: "udp://@239.1.1.1:5000?pkt_size=1316&fifo_size=1000000&overrun_nonfatal=1&localaddr=10.0.0.1"},
		{URL: "rtmp://h/app/key", UserAgent: "ignored but checked"},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{VOD: "ab12-c_d"}, {Path: "shows/a b.mp4", DurationMS: 1000}}}},
	}
	for _, s := range good {
		if err := s.Validate(); err != nil {
			t.Errorf("%s: %v", s.URL, err)
		}
	}
	bad := []Spec{
		{URL: "ftp://h/x"}, {URL: "file:///etc/passwd"}, {URL: "rtmp:///x"}, {URL: "srt://h"}, {URL: "pipe:1"},
		{URL: "rtp://example.com:5000"}, {URL: "rtp://239.1.1.1"},
		{URL: "udp://example.com:5000"}, {URL: "udp://239.1.1.1"}, {URL: "udp://239.1.1.1:0"}, {URL: "udp://239.1.1.1:70000"},
		{URL: "udp://239.1.1.1:5000?foo=1"}, {URL: "udp://10.0.0.5:5000?iface=eth0"},
		{URL: "udp://10.0.0.5:5000?localaddr=10.0.0.5"}, {URL: "udp://239.1.1.1:5000?localaddr=eth0"},
		{URL: "udp://239.1.1.1:5000?iface=eth0&localaddr=10.0.0.1"}, {URL: "udp://239.1.1.1:5000?ttl=1&ttl=2"}, {URL: "udp://239.1.1.1:5000/x"},
		{URL: "udp://239.1.1.1:5000?iface=a/b"}, {URL: "udp://user@239.1.1.1:5000"},
		{URL: "rtmp://h/x", Cookie: "a\nb"},
		{URL: "playout:"}, {URL: "http://h/x", Playout: &Playout{Files: []PlayoutFile{{VOD: "a"}}}},
		{URL: "playout:", Playout: &Playout{}},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{VOD: "a", Path: "b"}}}},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{VOD: "../a"}}}},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{Path: "../etc/passwd"}}}},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{Path: "/etc/passwd"}}}},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{Path: "a/../../b"}}}},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{Path: "a/./b"}}}},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{Path: "a\\..\\b"}}}},
		{URL: "playout:", Playout: &Playout{Files: []PlayoutFile{{Path: "a", DurationMS: -1}}}},
	}
	for _, s := range bad {
		if s.Validate() == nil {
			t.Errorf("%s %+v: accepted", s.URL, s.Playout)
		}
	}
	via := map[string]bool{"rtmp://h/a": true, "rtmps://h/a": true, "srt://h:1": true, "http://h/a.MP4": true,
		"https://h/a.flv?x=1": true, "http://h/a.mov": true, "http://h/a.ts": false, "https://h/live": false,
		"udp://:1": false, "rtp://:1": false, "rtsp://h/a.mp4": false, "playout:": true}
	for u, want := range via {
		if ViaFFmpeg(Spec{URL: u}) != want {
			t.Errorf("ViaFFmpeg(%s) != %v", u, want)
		}
	}
}

// udpSend sends g's packets to addr in datagrams of 7, in real time-ish;
// rtp wraps them in RTP. It stops when stop is set.
func udpSend(t *testing.T, addr string, rtp bool, stop *atomic.Bool) {
	t.Helper()
	c, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer c.Close()
		g := &tstest.Gen{}
		var pend []byte
		seq := uint16(0)
		for !stop.Load() {
			pend = append(pend, g.Next()...)
			for len(pend) >= 7*ts.PacketSize {
				d := pend[:7*ts.PacketSize]
				if rtp {
					h := []byte{0x80, 33, byte(seq >> 8), byte(seq), 0, 0, 0, 0, 0, 0, 0, 1}
					seq++
					d = append(h, d...)
				}
				_, _ = c.Write(d)
				pend = pend[7*ts.PacketSize:]
			}
			time.Sleep(4 * time.Millisecond)
		}
	}()
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func TestUDPUnicastAndRTP(t *testing.T) {
	for _, rtp := range []bool{false, true} {
		port, scheme := freeUDPPort(t), map[bool]string{false: "udp", true: "rtp"}[rtp]
		var stop atomic.Bool
		ctx, cancel := context.WithCancel(context.Background())
		var got atomic.Int64
		done := make(chan error, 1)
		go func() {
			done <- NewReader().Run(ctx, Spec{URL: scheme + "://127.0.0.1:" + strconv.Itoa(port)}, func() time.Duration { return time.Second },
				func(b []byte) {
					for i := 0; i < len(b); i += ts.PacketSize {
						if b[i] != ts.SyncByte {
							t.Error("unaligned packet")
						}
					}
					got.Add(int64(len(b) / ts.PacketSize))
					PutBatch(b)
				})
		}()
		time.Sleep(100 * time.Millisecond) // the socket is open
		udpSend(t, "127.0.0.1:"+strconv.Itoa(port), rtp, &stop)
		deadline := time.Now().Add(5 * time.Second)
		for got.Load() < 500 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if got.Load() < 500 {
			t.Fatalf("rtp=%v: %d packets", rtp, got.Load())
		}
		// the sender stops: a stall
		stop.Store(true)
		select {
		case err := <-done:
			if KindOf(err) != KindStall {
				t.Fatalf("rtp=%v: %v, want a stall", rtp, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no stall")
		}
		cancel()
	}
}

func TestUDPStopAndPortInUse(t *testing.T) {
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	port := c.LocalAddr().(*net.UDPAddr).Port
	err = NewReader().Run(context.Background(), Spec{URL: "udp://127.0.0.1:" + strconv.Itoa(port)}, func() time.Duration { return time.Second }, func(b []byte) {})
	if KindOf(err) != KindTransient {
		t.Fatalf("port in use: %v, want transient", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err = NewReader().Run(ctx, Spec{URL: "udp://127.0.0.1:" + strconv.Itoa(freeUDPPort(t))}, func() time.Duration { return time.Minute }, func(b []byte) {})
	if KindOf(err) != KindStopped {
		t.Fatalf("stopped: %v", err)
	}
}

// TestUDPMulticast joins a group on the default interface and on the
// loopback interface (iface); the default one gets datagrams sent to the
// group from this host (multicast loop). Hosts without a multicast route
// skip the delivery part.
func TestUDPMulticast(t *testing.T) {
	port := freeUDPPort(t)
	group := "239.255.81.1:" + strconv.Itoa(port)
	if ifi, err := loopbackIface(); err == nil { // interface selection: the join on a named interface works
		a, err := parseUDP(mustURL(t, "udp://@"+group+"?iface="+ifi.Name))
		if err != nil {
			t.Fatal(err)
		}
		if c, err := listenUDP(a); err == nil {
			c.Close()
		} else {
			t.Logf("join on %s: %v", ifi.Name, err)
		}
	}
	if _, err := parseUDP(mustURL(t, "udp://@"+group+"?iface=nosuchif0")); err != nil {
		t.Fatal(err)
	}
	if err := NewReader().Run(context.Background(), Spec{URL: "udp://@" + group + "?iface=nosuchif0"}, func() time.Duration { return time.Second }, func([]byte) {}); KindOf(err) != KindTransient {
		t.Fatalf("missing interface: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got atomic.Int64
	go func() {
		_ = NewReader().Run(ctx, Spec{URL: "udp://" + group}, func() time.Duration { return 5 * time.Second },
			func(b []byte) { got.Add(int64(len(b) / ts.PacketSize)); PutBatch(b) })
	}()
	time.Sleep(200 * time.Millisecond)
	sc, err := net.Dial("udp4", group)
	if err != nil {
		t.Skip("no multicast route:", err)
	}
	defer sc.Close()
	g := &tstest.Gen{}
	deadline := time.Now().Add(3 * time.Second)
	for got.Load() < 200 && time.Now().Before(deadline) {
		b := g.Next()
		for len(b) > 0 {
			k := min(len(b), 7*ts.PacketSize)
			_, _ = sc.Write(b[:k])
			b = b[k:]
		}
		time.Sleep(2 * time.Millisecond)
	}
	if got.Load() < 200 {
		t.Skipf("multicast not looped back on this host (%d packets)", got.Load())
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func loopbackIface() (*net.Interface, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for i := range ifs {
		if ifs[i].Flags&net.FlagLoopback != 0 && ifs[i].Flags&net.FlagUp != 0 {
			return &ifs[i], nil
		}
	}
	return nil, net.UnknownNetworkError("loopback")
}

func TestRTPPadding(t *testing.T) {
	ts7 := make([]byte, 2*ts.PacketSize)
	ts7[0], ts7[ts.PacketSize] = ts.SyncByte, ts.SyncByte
	d := append([]byte{0xA0, 33, 0, 1, 0, 0, 0, 0, 0, 0, 0, 1}, ts7...)
	d = append(d, 0, 0, 3) // three bytes of padding
	if got := rtpPayload(d); len(got) != len(ts7) {
		t.Fatalf("payload %d bytes, want %d", len(got), len(ts7))
	}
}

// TestUDPMulticastGroupsShareAPort: two channels on two groups of one port
// get only their own group's packets (headends put many groups on a port).
func TestUDPMulticastGroupsShareAPort(t *testing.T) {
	port := strconv.Itoa(freeUDPPort(t))
	groups := []string{"239.255.81.2:" + port, "239.255.81.3:" + port}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got [2]atomic.Int64
	var foreign [2]atomic.Int64
	for i, g := range groups {
		go func() {
			_ = NewReader().Run(ctx, Spec{URL: "udp://" + g}, func() time.Duration { return 10 * time.Second }, func(b []byte) {
				for k := 0; k+ts.PacketSize <= len(b); k += ts.PacketSize {
					pid := ts.PID(b[k : k+ts.PacketSize])
					if pid == 0x1FFF {
						continue
					}
					if (pid >= 0x1000) != (i == 1) {
						foreign[i].Add(1)
					} else {
						got[i].Add(1)
					}
				}
				PutBatch(b)
			})
		}()
	}
	time.Sleep(300 * time.Millisecond)
	var conns [2]net.Conn
	for i, g := range groups {
		c, err := net.Dial("udp4", g)
		if err != nil {
			t.Skip("no multicast route:", err)
		}
		defer c.Close()
		conns[i] = c
	}
	g := &tstest.Gen{}
	deadline := time.Now().Add(3 * time.Second)
	for (got[0].Load() < 200 || got[1].Load() < 200) && time.Now().Before(deadline) {
		b := g.Next()
		b2 := append([]byte(nil), b...)
		for k := 0; k+ts.PacketSize <= len(b2); k += ts.PacketSize { // group 2: other PIDs
			p := b2[k : k+ts.PacketSize]
			if pid := ts.PID(p); pid != 0x1FFF {
				ts.SetPID(p, pid|0x1000)
			}
		}
		for i, data := range [][]byte{b, b2} {
			for len(data) > 0 {
				n := min(len(data), 7*ts.PacketSize)
				_, _ = conns[i].Write(data[:n])
				data = data[n:]
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	if got[0].Load() < 200 || got[1].Load() < 200 {
		t.Skipf("multicast not looped back on this host (%d, %d packets)", got[0].Load(), got[1].Load())
	}
	if foreign[0].Load() != 0 || foreign[1].Load() != 0 {
		t.Fatalf("packets of the other group: %d, %d", foreign[0].Load(), foreign[1].Load())
	}
}
