package variant

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

type fakeEnc struct {
	mu      sync.Mutex
	made    []string
	running atomic.Int32
	peak    atomic.Int32
	gate    chan struct{}
	fail    atomic.Bool
}

func (e *fakeEnc) Make(ctx context.Context, src, dst string, _ ffx.Probe) error {
	n := e.running.Add(1)
	defer e.running.Add(-1)
	for {
		p := e.peak.Load()
		if n <= p || e.peak.CompareAndSwap(p, n) {
			break
		}
	}
	if e.gate != nil {
		select {
		case <-e.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if e.fail.Load() {
		return errors.New("encoder broke")
	}
	e.mu.Lock()
	e.made = append(e.made, filepath.Base(filepath.Dir(src)))
	e.mu.Unlock()
	return os.WriteFile(dst, []byte("variant of "+src), 0o640)
}

func library(t *testing.T, ids ...string) string {
	dir := t.TempDir()
	for _, id := range ids {
		os.MkdirAll(filepath.Join(dir, id), 0o750)
		os.WriteFile(filepath.Join(dir, id, "vod.mp4"), []byte("hevc "+id), 0o640)
	}
	return dir
}

func waitState(t *testing.T, m *Manager, id string, want State) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s, _ := m.Status(id); s == want {
			return
		}
		if time.Now().After(deadline) {
			s, e := m.Status(id)
			t.Fatalf("%s: %s %s, want %s", id, s, e, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestUseVariant(t *testing.T) {
	for _, c := range []struct {
		m     Mode
		needs bool
		want  bool
	}{{Direct, false, false}, {Direct, true, false}, {Variant, false, false}, {Variant, true, true}} {
		if UseVariant(c.m, c.needs) != c.want {
			t.Fatalf("%+v", c)
		}
	}
}

// TestMadeOnce: a variant is queued once, "preparing" until it is ready,
// then served without being made again.
func TestMadeOnce(t *testing.T) {
	enc := &fakeEnc{gate: make(chan struct{})}
	m := &Manager{Library: library(t, "f1"), Enc: enc}
	defer m.Close()
	for range 5 {
		if _, ok := m.Request("f1", ffx.Probe{}); ok {
			t.Fatal("ready before it was made")
		}
	}
	waitState(t, m, "f1", Building)
	close(enc.gate)
	waitState(t, m, "f1", Ready)
	meta, ok := m.Request("f1", ffx.Probe{})
	if !ok || meta.ETag == "" || meta.Size == 0 {
		t.Fatalf("%+v %v", meta, ok)
	}
	if len(enc.made) != 1 {
		t.Fatalf("made %d times", len(enc.made))
	}
	if _, err := os.Stat(filepath.Join(m.Library, "f1", ".compat.mp4.part")); !os.IsNotExist(err) {
		t.Fatal("partial file left")
	}
}

// TestAheadOfImports: with every slot taken by imports and more imports
// waiting, the next free slot goes to a variant; variants stay under
// their per-node cap.
func TestAheadOfImports(t *testing.T) {
	slots := ffx.NewSlots(2, 1)
	ctx := context.Background()
	imp1, _ := slots.Acquire(ctx, ffx.Import)
	imp2, _ := slots.Acquire(ctx, ffx.Import)
	waiting := make(chan func(), 1)
	go func() { r, _ := slots.Acquire(ctx, ffx.Import); waiting <- r }()
	for slots.Usage().Waiting["import"] != 1 {
		time.Sleep(time.Millisecond)
	}
	enc := &fakeEnc{gate: make(chan struct{})}
	m := &Manager{Library: library(t, "a", "b"), Enc: enc, Slots: slots}
	defer m.Close()
	m.Request("a", ffx.Probe{})
	for slots.Usage().Waiting["variant"] != 1 { // a waits first
		time.Sleep(time.Millisecond)
	}
	m.Request("b", ffx.Probe{})
	for slots.Usage().Waiting["variant"] != 2 {
		time.Sleep(time.Millisecond)
	}
	imp1() // the variant goes before the import that waited longer
	waitState(t, m, "a", Building)
	if s, _ := m.Status("b"); s != Queued {
		t.Fatalf("b %s", s)
	}
	imp2() // the variant cap (1) is reached: the import takes this slot
	select {
	case r := <-waiting:
		r()
	case <-time.After(5 * time.Second):
		t.Fatal("import not run")
	}
	close(enc.gate)
	waitState(t, m, "a", Ready)
	waitState(t, m, "b", Ready)
	if enc.peak.Load() != 1 {
		t.Fatalf("%d variants at once over the cap of 1", enc.peak.Load())
	}
}

// TestPrebuild: the first N popular titles that need a variant get one.
func TestPrebuild(t *testing.T) {
	enc := &fakeEnc{}
	m := &Manager{Library: library(t, "p1", "p2", "p3", "p4"), Enc: enc, Slots: ffx.NewSlots(2, 2)}
	defer m.Close()
	n := m.Prebuild([]File{{ID: "p1", NeedsVariant: true}, {ID: "p2"}, {ID: "p3", NeedsVariant: true}, {ID: "p4", NeedsVariant: true}}, 2)
	if n != 2 {
		t.Fatalf("queued %d", n)
	}
	waitState(t, m, "p1", Ready)
	waitState(t, m, "p3", Ready)
	if s, _ := m.Status("p4"); s != None {
		t.Fatalf("p4 %s: beyond the first N", s)
	}
	if s, _ := m.Status("p2"); s != None {
		t.Fatal("p2 needs no variant")
	}
}

// TestFailedRetry: a failed variant is not tried again at once.
func TestFailedRetry(t *testing.T) {
	enc := &fakeEnc{}
	enc.fail.Store(true)
	// a clock the test moves, so a slow runner cannot pass RetryAfter
	// between the failure and the second request
	var clock atomic.Int64
	clock.Store(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	m := &Manager{Library: library(t, "f"), Enc: enc, RetryAfter: time.Minute,
		now: func() time.Time { return time.Unix(0, clock.Load()) }}
	defer m.Close()
	m.Request("f", ffx.Probe{})
	waitState(t, m, "f", Failed)
	enc.fail.Store(false)
	clock.Add(int64(time.Minute - time.Second))
	m.Request("f", ffx.Probe{})
	if s, _ := m.Status("f"); s != Failed {
		t.Fatalf("retried before RetryAfter: %s", s)
	}
	clock.Add(int64(time.Second))
	m.Request("f", ffx.Probe{})
	waitState(t, m, "f", Ready)
}

// TestFFmpegVariant makes a real variant of an HEVC file.
func TestFFmpegVariant(t *testing.T) {
	r := ffxtest.Runner(t)
	lib := t.TempDir()
	os.MkdirAll(filepath.Join(lib, "h"), 0o750)
	src := filepath.Join(lib, "h", "vod.mp4")
	ffxtest.Source(t, r, src, 2, 320, 240, "libx265", "aac", "-tag:v", "hvc1", "-x265-params", "log-level=error")
	p, err := r.ProbeFile(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if pl, _ := ffx.Decide(p, ffx.CompatProfile); pl.Action != ffx.Encode {
		t.Fatal("HEVC must need a variant")
	}
	m := &Manager{Library: lib, Enc: FFencoder{R: r}}
	defer m.Close()
	m.Request("h", p)
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if s, e := m.Status("h"); s == Ready {
			break
		} else if s == Failed || time.Now().After(deadline) {
			t.Fatalf("%s %s", s, e)
		}
		time.Sleep(50 * time.Millisecond)
	}
	out, err := r.ProbeFile(context.Background(), m.Path("h"))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := out.Video(); v.Codec != "h264" || v.Height != 240 {
		t.Fatalf("%+v", v)
	}
}
