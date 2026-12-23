package hls

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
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
