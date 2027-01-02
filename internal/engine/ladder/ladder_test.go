package ladder

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// rig is a channel's output fed by the test.
type rig struct {
	t   *testing.T
	buf *buffer.Buffer
	n   *norm.Normalizer
	out *hls.Output
}

func newRig(t *testing.T, opt hls.Options) *rig {
	t.Helper()
	r := &rig{t: t, buf: buffer.New(time.Minute, 256<<20)}
	r.n = norm.New(norm.Options{AllStreams: true}, func(pkt []byte, start bool) { r.buf.Append(pkt, start) })
	opt.Dir = filepath.Join(t.TempDir(), "out")
	ctx, cancel := context.WithCancel(context.Background())
	r.out = hls.Start(ctx, opt, func(ctx context.Context) (*buffer.Reader, error) {
		for ctx.Err() == nil {
			if rd, ok := r.buf.NewReader(); ok {
				return rd, nil
			}
			time.Sleep(time.Millisecond)
		}
		return nil, ctx.Err()
	})
	t.Cleanup(func() { cancel(); <-r.out.Done() })
	return r
}

// write feeds b a little at a time: the output reads it meanwhile.
func (r *rig) write(b []byte) {
	for len(b) > 0 {
		k := min(len(b), 64*ts.PacketSize)
		r.n.Write(bytes.Clone(b[:k]))
		r.buf.Flush()
		b = b[k:]
		time.Sleep(2 * time.Millisecond)
	}
}

// joint: what comes next is another source.
func (r *rig) joint() { r.n.NewSession(); r.buf.MarkJoint() }

func (r *rig) ready() {
	r.t.Helper()
	select {
	case <-r.out.Ready():
	case <-time.After(10 * time.Second):
		r.t.Fatal("no first segment")
	}
}

// script is a program that stands for FFmpeg. "exec cat" makes a conversion
// that changes nothing.
func script(t *testing.T, body string) *ffsrc.Runner {
	t.Helper()
	f := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(f, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := ffsrc.New(ffsrc.Config{FFmpeg: f, RuntimeDir: t.TempDir(), RlimitASMB: -1}, slog.New(slog.DiscardHandler))
	t.Cleanup(r.StopAll)
	return r
}

func startLadder(t *testing.T, r *rig, run *ffsrc.Runner, qs ...Quality) *Ladder {
	t.Helper()
	l := Start(Options{Out: r.out, Runner: run, Channel: "test", Log: slog.New(slog.DiscardHandler), Retry: 300 * time.Millisecond}, qs)
	t.Cleanup(l.Close)
	return l
}

func q720() Quality { return Quality{Key: "720p", Profile: ffsrc.Profiles["720p"]} }
func q480() Quality { return Quality{Key: "480p", Profile: ffsrc.Profiles["480p"]} }

// content is what a player gets of a segment.
type content struct {
	pts   []int64 // of the pictures, in decoding order
	dts   []int64
	rest  []byte // every packet that is neither a picture nor a table nor only a clock
	pcrs  int
	vtype uint8
}

func contentOf(b []byte) content {
	var c content
	var tb tables
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if tb.read(p) {
			continue
		}
		if _, ok := ts.PCR(p); ok {
			c.pcrs++
		}
		if ts.PID(p) != tb.vid {
			c.rest = append(c.rest, p...)
			continue
		}
		c.vtype = tb.typ
		if ts.PUSI(p) {
			if pts, dts, ok := ts.PESTimes(p); ok {
				c.pts, c.dts = append(c.pts, pts), append(c.dts, dts)
			}
		}
	}
	return c
}

// own waits for the quality's own segment seq.
func own(t *testing.T, v *hls.Variant, seq uint64, d time.Duration) []byte {
	t.Helper()
	for end := time.Now().Add(d); ; time.Sleep(5 * time.Millisecond) {
		if p := v.Own(seq); p != "" {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		if time.Now().After(end) {
			return nil
		}
	}
}

// uris are the segments a playlist lists.
func uris(b []byte) (out []string) {
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" && l[0] != '#' {
			out = append(out, l)
		}
	}
	return out
}

// sameButNames tells whether two playlists differ in the segments' names only.
func sameButNames(a, b []byte, key string) bool {
	return string(a) == strings.ReplaceAll(string(b), "\n"+key+"-", "\n")
}

func TestOwnSegmentsKeepTheChannelsTimeline(t *testing.T) {
	r := newRig(t, hls.Options{Window: 100, MinSegment: 900 * time.Millisecond, SlateAfter: time.Hour})
	g := &tstest.Gen{ADTS: true, Base: 1<<33 - 5*ts.ClockHz} // the clock wraps on the way
	r.write(g.Frames(80))
	r.ready()
	l := startLadder(t, r, script(t, "exec cat"), q480(), q720())
	for range 20 {
		r.write(g.Frames(10))
		time.Sleep(5 * time.Millisecond)
	}
	r.joint() // and the source changes
	g2 := &tstest.Gen{ADTS: true, Base: 77, KeySize: 5000}
	for range 20 {
		r.write(g2.Frames(10))
		time.Sleep(5 * time.Millisecond)
	}
	newest, _, _ := r.out.Newest()
	first := uint64(0)
	for _, key := range []string{"720p", "480p"} {
		v := l.Variant(key)
		n := 0
		for seq := first; seq < newest.Seq; seq++ {
			b := own(t, v, seq, 2*time.Second)
			if b == nil {
				if n > 0 {
					t.Errorf("%s: segment %d is missing", key, seq)
				}
				continue
			}
			n++
			src, ok := r.out.Read(seq)
			if !ok {
				t.Fatal("the channel's segment is gone")
			}
			a, c := contentOf(src), contentOf(b)
			if fmt.Sprint(a.pts) != fmt.Sprint(c.pts) || fmt.Sprint(a.dts) != fmt.Sprint(c.dts) {
				t.Errorf("%s %d: pictures at\n%v, the channel's at\n%v", key, seq, c.pts, a.pts)
			}
			if !bytes.Equal(a.rest, c.rest) || len(a.rest) == 0 {
				t.Errorf("%s %d: the sound is not the channel's own packets", key, seq)
			}
			if c.pcrs < a.pcrs || c.vtype != 0x1B {
				t.Errorf("%s %d: %d clocks for %d, type %#x", key, seq, c.pcrs, a.pcrs, c.vtype)
			}
		}
		if n < 12 {
			t.Errorf("%s has %d segments of its own of %d", key, n, newest.Seq)
		}
		pl, ok := v.Playlist("")
		// the newest segment joins the list once it is converted
		for until := time.Now().Add(2 * time.Second); time.Now().Before(until) && !(ok && sameButNames(r.out.Playlist(""), pl, key)); pl, ok = v.Playlist("") {
			time.Sleep(5 * time.Millisecond)
		}
		if !ok || !sameButNames(r.out.Playlist(""), pl, key) {
			t.Errorf("%s: playlist\n%s\nthe channel's\n%s", key, pl, r.out.Playlist(""))
		}
	}
	for _, s := range l.States() {
		if !s.On || !s.Measured || s.Encoder != "cpu" {
			t.Errorf("state %+v", s)
		}
	}
}

// A quality that cannot run is left out, and a player that has its playlist
// goes on with the channel's own segments.
func TestFailedQuality(t *testing.T) {
	r := newRig(t, hls.Options{Window: 6, MinSegment: 900 * time.Millisecond, SlateAfter: time.Hour})
	g := &tstest.Gen{ADTS: true}
	r.write(g.Frames(80))
	r.ready()
	l := startLadder(t, r, script(t, "echo 'the encoder is missing' >&2; exit 1"), q720())
	deadline := time.Now().Add(5 * time.Second)
	for l.States()[0].On {
		if time.Now().After(deadline) {
			t.Fatal("still offered")
		}
		r.write(g.Frames(10))
		time.Sleep(10 * time.Millisecond)
	}
	if s := l.States()[0]; s.Note != ffsrc.NoteFailed || s.Detail != "the encoder is missing" {
		t.Errorf("state %+v", s)
	}
	pl, ok := l.Variant("720p").Playlist("?s=abc")
	if !ok || !sameButNames(r.out.Playlist("?s=abc"), pl, "720p") {
		t.Errorf("playlist\n%s", pl)
	}
	newest, want, _ := r.out.Newest()
	if path, state, self := l.Variant("720p").Lookup(newest.Seq); path != want || state != hls.Found || self {
		t.Errorf("lookup: %s %d %v", path, state, self)
	}
}

// What a playlist named once stays the same, though the quality's own segment
// comes later.
func TestStandInStays(t *testing.T) {
	r := newRig(t, hls.Options{Window: 6, MinSegment: 900 * time.Millisecond, SlateAfter: time.Hour})
	g := &tstest.Gen{ADTS: true}
	r.write(g.Frames(30))
	r.ready()
	v := r.out.NewVariant("720p")
	v.Stand = func(s hls.Segment) string { return s.Path() }
	waits := atomic.Bool{}
	waits.Store(true)
	v.Wait = func(hls.Segment) bool { return waits.Load() }
	seg, path, _ := r.out.Newest()
	if pl, ok := v.Playlist(""); !ok || len(uris(pl)) != 1 { // rather a stand-in than an empty list
		t.Fatalf("playlist %s", pl)
	}
	if _, ok := v.Put(seg.Seq, []byte("own")); !ok {
		t.Fatal("not taken")
	}
	if got, _, self := v.Lookup(seg.Seq); got != path || self {
		t.Errorf("the choice changed to %s", got)
	}
	r.write(g.Frames(25))
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if s, _, _ := r.out.Newest(); s.Seq > seg.Seq {
			seg = s
			break
		}
		if time.Now().After(end) {
			t.Fatal("no second segment")
		}
	}
	if pl, _ := v.Playlist(""); len(uris(pl)) != 1 { // the second one is waited for
		t.Errorf("playlist %s", pl)
	}
	v.Put(seg.Seq, []byte("own"))
	if pl, _ := v.Playlist(""); len(uris(pl)) != 2 {
		t.Errorf("playlist %s", pl)
	}
	if _, _, self := v.Lookup(seg.Seq); !self {
		t.Error("the own segment is not used")
	}
	v.Remove()
	if _, ok := v.Put(seg.Seq, []byte("own")); ok {
		t.Error("a removed quality takes a segment")
	}
}

func TestSetKeepsWhatStays(t *testing.T) {
	r := newRig(t, hls.Options{Window: 6, MinSegment: 900 * time.Millisecond, SlateAfter: time.Hour})
	g := &tstest.Gen{ADTS: true}
	r.write(g.Frames(80))
	r.ready()
	run := script(t, "exec cat")
	l := startLadder(t, r, run, q720(), q480())
	was := l.Variant("480p")
	l.Set([]Quality{q480()})
	if l.Variant("480p") != was || l.Variant("720p") != nil {
		t.Error("the quality that stays was started again, or the other one is there")
	}
	if n := len(l.States()); n != 1 {
		t.Errorf("%d qualities", n)
	}
	l.Close()
	if n := len(run.State(time.Now()).Jobs); n != 0 {
		t.Errorf("%d conversions are left", n)
	}
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("short")
	}
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " is not installed")
		}
	}
}
