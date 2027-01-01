package vod

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

func wantFault(t *testing.T, n *Node, id, reason string) {
	t.Helper()
	list, _, gone := n.check.faults(10)
	if gone {
		t.Fatal("the library counts as gone")
	}
	for _, f := range list {
		if f.ID == id {
			if f.Reason != reason || f.Since.IsZero() {
				t.Fatalf("fault %+v, want %q", f, reason)
			}
			return
		}
	}
	if reason != "" {
		t.Fatalf("faults %+v, want %s %q", list, id, reason)
	}
}

// add imports another file into the node's library.
func add(t *testing.T, n *Node, name string, body []byte) ingest.Job {
	t.Helper()
	src := filepath.Join(t.TempDir(), name)
	os.WriteFile(src, body, 0o640)
	j, _, err := n.Pipeline().Add(src, ingest.KindMovie)
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if j, _ = n.Pipeline().Job(j.ID); j.Stage == ingest.StageReady {
			return j
		}
		if time.Now().After(end) {
			t.Fatalf("%s %s", j.Stage, j.Error)
		}
	}
}

func reread(n *Node) *checker {
	c := newChecker(n)
	c.load()
	return c
}

func TestCheckFile(t *testing.T) {
	body := film()
	n, j := home(t, "film.mkv", body, nil)
	other := add(t, n, "other.mkv", append([]byte("another film"), body...))
	c, ctx, p := n.check, context.Background(), n.check.path(j.ID)
	said, decoded := "", 0
	c.decode = func() bool { return true }
	c.damage = func(context.Context, string, float64) (string, error) { decoded++; return said, nil }

	c.one(ctx, j.ID, false)
	wantFault(t, n, j.ID, "")
	c.one(ctx, j.ID, false)
	if decoded != 1 {
		t.Fatalf("decoded %d times, want once", decoded)
	}

	// broken data inside: found by decoding, cleared only by decoding
	said = "Invalid NAL unit size"
	c.one(ctx, j.ID, true)
	wantFault(t, n, j.ID, uplink.VODFaultDamaged)
	c.one(ctx, j.ID, false)
	wantFault(t, n, j.ID, uplink.VODFaultDamaged)
	said = ""
	c.one(ctx, j.ID, true)
	wantFault(t, n, j.ID, "")

	// other content of the same size, then a cut file, then none
	os.WriteFile(p, append([]byte{^body[0]}, body[1:]...), 0o640)
	c.one(ctx, j.ID, false)
	wantFault(t, n, j.ID, uplink.VODFaultChanged)
	os.WriteFile(p, body[:len(body)/2], 0o640)
	c.look()
	wantFault(t, n, j.ID, uplink.VODFaultChanged)
	os.Remove(p)
	c.look()
	wantFault(t, n, j.ID, uplink.VODFaultMissing)
	wantFault(t, n, other.ID, "")

	// the same source again is a new file now, not a duplicate of the broken one
	if again := add(t, n, "again.mkv", body); again.ID == j.ID {
		t.Fatal("the broken file is taken for the new one")
	} else if err := n.Pipeline().Remove(again.ID); err != nil {
		t.Fatal(err)
	}

	// known again after a restart
	if again := reread(n); again.m[j.ID].Reason != uplink.VODFaultMissing {
		t.Fatalf("after a restart: %+v", again.m)
	}

	// the library gone: the disk, not the files
	lib := n.cfg.Library
	os.Rename(lib, lib+".away")
	c.look()
	if _, _, gone := c.faults(10); !gone {
		t.Fatal("an empty library is not noticed")
	}
	if _, _, ok := c.next(); ok {
		t.Fatal("files are checked without their disk")
	}
	os.Rename(lib+".away", lib)
	os.WriteFile(p, body, 0o640)
	c.look()
	wantFault(t, n, j.ID, "")
	if id, _, ok := c.next(); !ok || id == "" {
		t.Fatal("a file that came back is not checked")
	}

	// deleted from the library: forgotten
	os.Remove(p)
	c.look()
	wantFault(t, n, j.ID, uplink.VODFaultMissing)
	if err := n.Pipeline().Remove(j.ID); err != nil {
		t.Fatal(err)
	}
	c.look()
	wantFault(t, n, j.ID, "")
}

func TestCheckRound(t *testing.T) {
	n, j := home(t, "film.mkv", film(), nil)
	c := n.check
	now := time.Now()
	c.now = func() time.Time { return now }
	if id, _, ok := c.next(); !ok || id != j.ID {
		t.Fatalf("a new file is not due: %q %v", id, ok)
	}
	c.one(context.Background(), j.ID, false)
	if _, _, ok := c.next(); ok {
		t.Fatal("due again at once")
	}
	c.decode = func() bool { return true } // FFmpeg came later: its parts are still to be decoded
	if _, _, ok := c.next(); !ok {
		t.Fatal("a file never decoded is not due")
	}
	c.decode = func() bool { return false }
	now = now.Add(checkEvery)
	if _, _, ok := c.next(); !ok {
		t.Fatal("not due after a week")
	}
}

func TestShort(t *testing.T) {
	for _, x := range []struct {
		format    string
		want, got float64
		short     bool
	}{
		{"matroska,webm", 7000, 6990, false},
		{"matroska,webm", 7000, 2400, true},
		{"mov,mp4,m4a,3gp,3g2,mj2", 7000, 2400, true},
		{"mpegts", 90000, 7000, false}, // its length is a guess
		{"matroska,webm", 100, 50, false},
		{"matroska,webm", 7000, 0, false},
	} {
		j := ingest.Job{Probe: &ffx.Probe{Format: x.format, Duration: x.want}, Output: &ingest.Output{Probe: &ffx.Probe{Duration: x.got}}}
		if _, _, ok := short(j); ok != x.short {
			t.Errorf("%+v: %v", x, ok)
		}
	}
}

// The last subtitle of a film may come long after its end.
func TestShortSubtitles(t *testing.T) {
	src := func(film float64) *ffx.Probe {
		return &ffx.Probe{Format: "matroska,webm", Duration: max(film, 455), Streams: []ffx.Stream{{Type: "video", Duration: film},
			{Type: "audio", Duration: film}, {Type: "subtitle", Duration: 455}}}
	}
	out := &ingest.Output{Probe: &ffx.Probe{Format: "mov,mp4,m4a,3gp,3g2,mj2", Duration: 300}}
	if got, want, ok := short(ingest.Job{Probe: src(300), Output: out}); ok {
		t.Errorf("whole film: %v/%v", got, want)
	}
	if _, _, ok := short(ingest.Job{Probe: src(0), Output: out}); ok {
		t.Error("the film's length is not stated")
	}
	if got, want, ok := short(ingest.Job{Probe: src(1000), Output: out}); !ok || got != 300 || want != 1000 {
		t.Errorf("cut film: %v/%v %v", got, want, ok)
	}
}

// A file with a fault has its turn once, then the others; one that could not
// be read is looked at again within the hour.
func TestCheckTurns(t *testing.T) {
	body := film()
	n, j := home(t, "film.mkv", body, nil)
	other := add(t, n, "other.mkv", append([]byte("another film"), body...))
	c, ctx := n.check, context.Background()
	now := time.Now()
	c.now = func() time.Time { return now }
	c.decode = func() bool { return true }
	c.damage = func(context.Context, string, float64) (string, error) { return "", nil }
	os.WriteFile(c.path(j.ID), append([]byte{^body[0]}, body[1:]...), 0o640)
	seen := map[string]int{}
	for range 20 {
		if id, s, ok := c.next(); ok {
			seen[id]++
			c.one(ctx, id, s)
			now = now.Add(time.Second)
		}
	}
	if seen[j.ID] != 1 || seen[other.ID] != 1 {
		t.Fatalf("checked %v, want each once", seen)
	}
	wantFault(t, n, j.ID, uplink.VODFaultChanged)

	c.set(other, c.m[other.ID], uplink.VODFaultUnreadable, "input/output error")
	c.again()
	if id, s, ok := c.next(); !ok || id != other.ID {
		t.Fatal("a file that could not be read is not looked at again")
	} else {
		c.one(ctx, id, s)
	}
	wantFault(t, n, other.ID, "")
}

// TestCheckTold: what Main asked about is named once it was checked, the
// newest last; a round's own checks are not.
func TestCheckTold(t *testing.T) {
	n, j := home(t, "film.mkv", film(), nil)
	c := n.check
	c.one(context.Background(), j.ID, false)
	if got := n.Status(10).Checked; got == nil || len(got) != 0 {
		t.Fatalf("before Main asked: %v", got)
	}
	for i := range maxChecked + 5 {
		c.told(string(rune('a' + i%26)))
	}
	c.told(j.ID)
	c.told(j.ID)
	if got := n.Status(10).Checked; len(got) != 27 || got[26] != j.ID {
		t.Fatalf("checked %v", got)
	}
	c.gone = true
	c.told("away")
	if got := n.Status(10).Checked; len(got) != 27 {
		t.Fatalf("checked without its disk: %v", got)
	}
}
