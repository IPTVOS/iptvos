package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// collectMux is a muxer whose waits are over, with a reader that keeps what
// comes out.
func collectMux() (*flvMux, *[]byte) {
	out := new([]byte)
	p := barePublisher(func(b []byte) { *out = append(*out, b...); source.PutBatch(b) })
	return &flvMux{p: p, since: time.Now().Add(-time.Minute)}, out
}

// again is the channel's next session after the streams changed: the old
// one was ended; the new one gets everything from the last keyframe on.
func again(t *testing.T, m *flvMux, out *[]byte) {
	t.Helper()
	if m.p.reader.Load() != nil {
		t.Fatal("the reader of the old streams was not sent away")
	}
	*out = (*out)[:0]
	m.p.attach(&reader{sink: func(b []byte) { *out = append(*out, b...); source.PutBatch(b) }})
}

// A stream that joins later is in the output from the next keyframe on:
// the sound after the picture, the picture after the sound.
func TestFLVLateTrack(t *testing.T) {
	m, out := collectMux()
	m.video(0, avcConfig())
	for i := uint32(0); i < 10; i++ {
		m.video(i*40, frame(i == 0, 0, 200))
	}
	if r := probe.Probe(*out); r.Video == nil || len(r.Audio) != 0 {
		t.Fatalf("pictures alone: %+v", r)
	}
	*out = (*out)[:0]
	m.audio(400, []byte{0xAF, 0, 0x11, 0x90})
	m.audio(400, []byte{0xAF, 1, 1, 2, 3}) // waits for the keyframe
	for i := uint32(10); i < 20; i++ {
		m.video(i*40, frame(i == 12, 0, 200))
		m.audio(i*40, []byte{0xAF, 1, 1, 2, 3})
	}
	again(t, m, out)
	m.video(800, frame(false, 0, 200))
	m.p.flush()
	if r := probe.Probe(*out); r.Video == nil || len(r.Audio) != 1 {
		t.Errorf("the sound joined: %+v", r)
	}
	if pts, _ := times(*out, flvVideoPID); len(pts) != 9 {
		t.Errorf("%d pictures from the keyframe on, want 9", len(pts))
	}

	m, out = collectMux()
	m.audio(0, []byte{0xAF, 0, 0x11, 0x90})
	for i := uint32(0); i < 5; i++ {
		m.audio(i*21, []byte{0xAF, 1, 1, 2, 3})
	}
	if r := probe.Probe(*out); r.Video != nil || len(r.Audio) != 1 {
		t.Fatalf("sound alone: %+v", r)
	}
	*out = (*out)[:0]
	m.video(120, avcConfig())
	m.video(120, frame(false, 0, 200)) // not before a keyframe
	m.audio(130, []byte{0xAF, 1, 1, 2, 3})
	for i := uint32(4); i < 14; i++ {
		m.video(i*40, frame(i == 4, 0, 200))
		m.audio(i*40, []byte{0xAF, 1, 1, 2, 3})
	}
	again(t, m, out)
	m.video(560, frame(false, 0, 200))
	m.p.flush()
	if r := probe.Probe(*out); r.Video == nil || len(r.Audio) != 1 {
		t.Errorf("the picture joined: %+v", r)
	}
	if pts, _ := times(*out, flvVideoPID); len(pts) != 11 {
		t.Errorf("%d pictures from the keyframe on, want 11", len(pts))
	}
}

// Sound whose settings change goes out with the new ones from the next
// keyframe on, not with the first ones for ever.
func TestFLVSoundSettingsChange(t *testing.T) {
	m, out := collectMux()
	m.video(0, avcConfig())
	m.audio(0, []byte{0xAF, 0, 0x11, 0x90}) // 48 kHz, two channels
	for i := uint32(0); i < 10; i++ {
		m.video(i*40, frame(i == 0, 0, 200))
		m.audio(i*40, []byte{0xAF, 1, 1, 2, 3})
	}
	m.p.flush()
	if r := probe.Probe(*out); len(r.Audio) != 1 || r.Audio[0].SampleRate != 48000 {
		t.Fatalf("before: %+v", r.Audio)
	}
	*out = (*out)[:0]
	m.audio(400, []byte{0xAF, 0, 0x12, 0x08}) // 44.1 kHz, one channel
	for i := uint32(10); i < 30; i++ {
		m.video(i*40, frame(i == 15, 0, 200))
		m.audio(i*40, []byte{0xAF, 1, 1, 2, 3})
	}
	again(t, m, out)
	m.audio(1200, []byte{0xAF, 1, 1, 2, 3})
	m.p.flush()
	if r := probe.Probe(*out); len(r.Audio) != 1 || r.Audio[0].SampleRate != 44100 || r.Audio[0].Channels != 1 {
		t.Errorf("after: %+v", r.Audio)
	}
}

// A run between keyframes that is longer than what is kept is not kept:
// the reader waits for the next keyframe, and the memory stays bounded.
func TestFLVKeepsABoundedRun(t *testing.T) {
	p := barePublisher(nil)
	p.reader.Store(nil)
	p.mu.Lock()
	p.probed = true
	p.mu.Unlock()
	m := &flvMux{p: p, since: time.Now().Add(-time.Minute)}
	m.video(0, avcConfig())
	big := frame(false, 0, 1<<20)
	m.video(0, frame(true, 0, 1<<20))
	for i := uint32(1); i < 12; i++ {
		m.video(i*40, big)
		if cap(m.gop) > 2*flvGOPMax {
			t.Fatalf("%d bytes kept", cap(m.gop))
		}
	}
	if m.gopOK || m.gop != nil {
		t.Errorf("a run of 12 MB is kept: %d bytes", len(m.gop))
	}
	m.video(480, frame(true, 0, 1000))
	if !m.gopOK || len(m.gopIdx) != 1 {
		t.Error("the next keyframe does not start a new run")
	}
}

// A second encoder with the channel's key is refused as often as it
// comes, and the address is not shut out for it; wrong keys are. The log
// takes only some of the refusals.
func TestRefusalsThatCount(t *testing.T) {
	var logged strings.Builder
	s := bareServer()
	s.log = logTo(&logged)
	c := &chanState{Entry: rtmpEntry()}
	s.byKey[RTMP+" "+testKey], s.byChan["c1"] = c, c
	addr := netipAddr("192.0.2.9")
	if _, err := s.admit(claim{proto: RTMP, key: testKey, addr: addr}); err != nil {
		t.Fatal(err)
	}
	for range 3 * maxRefused {
		if _, err := s.admit(claim{proto: RTMP, key: testKey, addr: addr}); err == nil {
			t.Fatal("a second encoder was let in")
		}
	}
	if s.lim.blocked(addr) {
		t.Error("an address with the right key is shut out for coming while the channel's encoder sends")
	}
	if n := strings.Count(logged.String(), "a sender was refused"); n != maxRefusedLogged {
		t.Errorf("%d refusals in the log, want %d", n, maxRefusedLogged)
	}
	for range maxRefused {
		_, _ = s.admit(claim{proto: RTMP, key: "wrong", addr: addr})
	}
	if !s.lim.blocked(addr) {
		t.Error("an address with many wrong keys is not shut out")
	}
	if strings.Contains(logged.String(), testKey) || strings.Contains(logged.String(), "wrong") {
		t.Error("a key is in the log")
	}
}

// An encoder whose media cannot be written (another sound codec here) is not
// "sending" for ever: the channel's backups get their turn.
func TestRunEndsWhenNothingComesOut(t *testing.T) {
	old := nothingOut
	nothingOut = 400 * time.Millisecond
	defer func() { nothingOut = old }()
	s := testServer(t, rtmpEntry())
	k := rtmpDial(t, s.Addr(RTMP))
	if code := k.publish("live", testKey); code != "NetStream.Publish.Start" {
		t.Fatal(code)
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for i := uint32(0); ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				_, _ = k.c.Write(chunked(0, 5, 128, 8, 1, i*20, []byte{0x2F, 1, 2, 3})) // MP3
			}
		}
	}()
	waitFor(t, "the encoder", func() bool { return stateOf(s, "c1").Receiving })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.Run(ctx, "c1", func() time.Duration { return 200 * time.Millisecond }, func(b []byte) { source.PutBatch(b) })
	if !errors.Is(err, ErrNothingOut) {
		t.Errorf("Run ended with %v", err)
	}
}

// Addresses whose key was accepted lately keep their place in a full table.
func TestLimiterKeepsGoodAddresses(t *testing.T) {
	var l limiter
	enc := netipAddr("192.0.2.77")
	l.good(enc)
	for i := range 4 * maxAddrs {
		a := netipAddr("198.18.0.0").As4()
		a[1], a[2], a[3] = 18+byte(i>>16), byte(i>>8), byte(i)
		l.refused(netipFrom4(a))
	}
	if !l.isGood(enc) {
		t.Error("the encoder's address was put out of the table by strangers")
	}
	if len(l.m) > maxAddrs {
		t.Errorf("%d addresses kept", len(l.m))
	}
}

func logTo(w io.Writer) *slog.Logger  { return slog.New(slog.NewTextHandler(w, nil)) }
func netipAddr(s string) netip.Addr   { return netip.MustParseAddr(s) }
func netipFrom4(a [4]byte) netip.Addr { return netip.AddrFrom4(a) }

// A reader that comes while a picture is being written (here: for the look
// at the streams) gets nothing of it: what it gets starts at the keyframe.
func TestFLVReaderComesDuringAPicture(t *testing.T) {
	p := barePublisher(nil)
	p.reader.Store(nil)
	m := &flvMux{p: p, since: time.Now().Add(-time.Minute)}
	m.video(0, avcConfig())
	for i := uint32(0); i < 5; i++ {
		m.video(i*40, frame(i == 0, 0, 200))
	}
	var out []byte
	p.mu.Lock() // the look at the streams holds the picture up
	done := make(chan struct{})
	go func() { m.video(200, frame(false, 0, 200)); close(done) }()
	time.Sleep(100 * time.Millisecond)
	p.attach(&reader{sink: func(b []byte) { out = append(out, b...); source.PutBatch(b) }})
	p.mu.Unlock()
	<-done
	p.flush()
	if len(out) > 0 {
		t.Errorf("%d bytes from the middle of the stream", len(out))
	}
	m.video(240, frame(false, 0, 200))
	p.flush()
	if _, dts := times(out, flvVideoPID); len(dts) != 7 || dts[0] != flvBase {
		t.Errorf("the reader got the pictures %v, want all seven from the keyframe on", dts)
	}
}
