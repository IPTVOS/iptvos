package hls

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func waitOpen(ctx context.Context) (*buffer.Reader, error) { <-ctx.Done(); return nil, ctx.Err() }

// TestWindowCarriedAcrossOutputs: an output that ends with KeepFiles hands
// its window to the next one, which serves the same playlist and files from
// its own directory and numbers on.
func TestWindowCarriedAcrossOutputs(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "old.hls")
	os.MkdirAll(old, 0o750)
	w := Window{Dir: old, NextSeq: 110, DiscSeq: 4, MaxDur: 2 * 90000}
	for seq := uint64(100); seq < 110; seq++ {
		name := filepath.Join(old, strconv.FormatUint(seq, 10)+".ts")
		os.WriteFile(name, []byte("segment "+strconv.FormatUint(seq, 10)), 0o640)
		w.Segments = append(w.Segments, WindowSegment{Seq: seq, Duration: 180000, Disc: seq == 106, Size: 11, Full: true})
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := Start(ctx, Options{Dir: filepath.Join(root, "a.hls"), Carry: &w}, waitOpen)
	select {
	case <-a.Ready():
	default:
		t.Fatal("a carried window is ready at once")
	}
	pl := string(a.Playlist("?s=x"))
	if !strings.Contains(pl, "#EXT-X-MEDIA-SEQUENCE:104\n") || !strings.Contains(pl, "#EXT-X-DISCONTINUITY-SEQUENCE:4\n") ||
		!strings.Contains(pl, "109.ts?s=x") || strings.Count(pl, "#EXT-X-DISCONTINUITY\n") != 1 || !strings.Contains(pl, "#EXT-X-TARGETDURATION:2\n") {
		t.Fatalf("playlist:\n%s", pl)
	}
	p, st := a.Lookup(101) // lingering, still served
	if st != Found {
		t.Fatalf("lingering segment: %d", st)
	}
	if b, _ := os.ReadFile(p); string(b) != "segment 101" {
		t.Fatalf("file %q", b)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old directory left")
	}
	if _, st := a.Lookup(110); st != NotYet {
		t.Fatal("next segment")
	}
	a.KeepFiles()
	cancel()
	<-a.Done()
	kept, ok := a.Kept()
	if !ok || len(kept.Segments) != 10 || kept.NextSeq != 110 {
		t.Fatalf("kept %+v %v", kept, ok)
	}
	// the files of the playlist's first two segments are lost: the
	// discontinuity sequence still names the first segment in the playlist
	os.Remove(filepath.Join(kept.Dir, "104.ts"))
	b := Start(context.Background(), Options{Dir: filepath.Join(root, "b.hls"), Carry: &kept}, waitOpen)
	pl = string(b.Playlist(""))
	if !strings.Contains(pl, "#EXT-X-MEDIA-SEQUENCE:105\n") || !strings.Contains(pl, "#EXT-X-DISCONTINUITY-SEQUENCE:4\n") {
		t.Fatalf("after a lost file:\n%s", pl)
	}
	if seq, disc := b.Resume(); seq != 110 || disc != 5 {
		t.Fatalf("resume %d %d", seq, disc)
	}
}

// TestOpenSegmentGoesOn cuts a channel's output inside a segment: the next
// output goes on with that segment, and no picture is missing or there twice.
func TestOpenSegmentGoesOn(t *testing.T) {
	c := startChannel(t, &gapSource{g: &tstest.Gen{FPS: testFPS, GOP: testFPS, ADTS: true}})
	rd, err := c.Tap(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	type packet struct {
		b     []byte
		start bool
	}
	var all []packet
	piece := make([]byte, 7*ts.PacketSize)
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		n, m, err := rd.ReadMarked(context.Background(), piece, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < n; i += ts.PacketSize {
			all = append(all, packet{append([]byte(nil), piece[i:i+ts.PacketSize]...), i == 0 && m.Start})
		}
	}
	root := t.TempDir()
	output := func(name string, w *Window, list []packet) (*Output, *buffer.Buffer) {
		b := buffer.New(time.Minute, 32<<20)
		t.Cleanup(b.Close)
		b.KeepFirst(time.Minute)
		for _, p := range list {
			b.Append(p.b, p.start)
		}
		b.Flush()
		opt := testOptions(filepath.Join(root, name))
		opt.SlateAfter, opt.Carry = time.Minute, w
		ctx, cancel := context.WithCancel(context.Background())
		o := Start(ctx, opt, func(context.Context) (*buffer.Reader, error) {
			r, _ := b.NewFirstReader()
			return r, nil
		})
		t.Cleanup(func() { cancel(); <-o.Done() })
		return o, b
	}
	cut := len(all) * 5 / 8 // 2.5 of 4 segments
	a, _ := output("a.hls", nil, all[:cut])
	a.KeepFiles()
	a.End()
	select {
	case <-a.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the output does not end")
	}
	kept, ok := a.Kept()
	if !ok || kept.Open == nil || kept.Open.Size == 0 {
		t.Fatalf("kept %+v %v", kept, ok)
	}
	js, _ := json.Marshal(kept)
	var w Window
	if err := json.Unmarshal(js, &w); err != nil {
		t.Fatal(err)
	}
	b, _ := output("b.hls", &w, all[cut:])
	next := kept.NextSeq
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, st := b.Lookup(next); st == Found {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no segment after the cut")
		}
	}
	if pl := string(b.Playlist("")); strings.Contains(pl, "#EXT-X-DISCONTINUITY\n") {
		t.Errorf("playlist:\n%s", pl)
	}
	last := int64(-1)
	for seq := w.Segments[0].Seq; ; seq++ {
		p, st := b.Lookup(seq)
		if st != Found {
			break
		}
		for _, d := range segmentCheck(t, p).DTS {
			if last >= 0 && d-last != 90000/testFPS {
				t.Fatalf("segment %d: a picture comes %d after the one before", seq, d-last)
			}
			last = d
		}
	}
}
