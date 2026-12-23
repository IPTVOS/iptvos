package hls

import (
	"bufio"
	"bytes"
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// The test pattern runs in real time: 100 frames/s, a GOP of 25 frames
// (0.25 s), so segments are two GOPs of 0.5 s.
const (
	testFPS   = 100
	testFrame = time.Second / testFPS
)

func testOptions(dir string) Options {
	return Options{Dir: dir, MinSegment: 500 * time.Millisecond, SlateAfter: 600 * time.Millisecond, SlatePicture: 100 * time.Millisecond}
}

// gapSource serves the test pattern in real time; while paused it keeps
// the connection open and sends nothing.
type gapSource struct {
	mu     sync.Mutex
	g      *tstest.Gen
	paused atomic.Bool
}

func (s *gapSource) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "video/mp2t")
	rc := http.NewResponseController(w)
	tick := time.NewTicker(testFrame)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
		if s.paused.Load() {
			continue
		}
		s.mu.Lock()
		b := s.g.Next()
		s.mu.Unlock()
		if _, err := w.Write(b); err != nil {
			return
		}
		_ = rc.Flush()
	}
}

func startChannel(t *testing.T, h http.Handler) *channel.Channel {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tm := channel.Timing{IdleStop: time.Minute, StallWarm: 400 * time.Millisecond, StallNormal: 400 * time.Millisecond,
		MinPlay: 200 * time.Millisecond, Backoff: 10 * time.Millisecond, PrimaryRetry: time.Hour}
	c := channel.Start(context.Background(), channel.Config{ID: "test", Sources: []source.Spec{{URL: srv.URL}}}, tm, source.NewReader(), nil)
	t.Cleanup(c.Stop)
	return c
}

func startOutput(t *testing.T, c *channel.Channel, opt Options) *Output {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	o := Start(ctx, opt, func(ctx context.Context) (*buffer.Reader, error) { return c.Tap(ctx, 5*time.Second) })
	t.Cleanup(func() { cancel(); <-o.Done() })
	select {
	case <-o.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("no first segment")
	}
	return o
}

type entry struct {
	seq  uint64
	dur  float64
	disc bool
	uri  string
}

type playlist struct {
	target, seq, disc int
	independent       bool
	entries           []entry
}

func parsePlaylist(t *testing.T, b []byte) playlist {
	t.Helper()
	var p playlist
	sc := bufio.NewScanner(bytes.NewReader(b))
	if !sc.Scan() || sc.Text() != "#EXTM3U" {
		t.Fatalf("no #EXTM3U:\n%s", b)
	}
	tags := map[string]bool{}
	var disc bool
	var dur float64
	for sc.Scan() {
		l := sc.Text()
		k, v, _ := strings.Cut(l, ":")
		tags[k] = true
		switch k {
		case "#EXT-X-TARGETDURATION":
			p.target, _ = strconv.Atoi(v)
		case "#EXT-X-MEDIA-SEQUENCE":
			p.seq, _ = strconv.Atoi(v)
		case "#EXT-X-DISCONTINUITY-SEQUENCE":
			p.disc, _ = strconv.Atoi(v)
		case "#EXT-X-INDEPENDENT-SEGMENTS":
			p.independent = true
		case "#EXT-X-DISCONTINUITY":
			disc = true
		case "#EXTINF":
			dur, _ = strconv.ParseFloat(strings.TrimSuffix(v, ","), 64)
		default:
			if !strings.HasPrefix(l, "#") && l != "" {
				p.entries = append(p.entries, entry{seq: uint64(p.seq + len(p.entries)), dur: dur, disc: disc, uri: l})
				disc = false
			}
		}
	}
	for _, k := range []string{"#EXT-X-TARGETDURATION", "#EXT-X-MEDIA-SEQUENCE", "#EXT-X-DISCONTINUITY-SEQUENCE", "#EXT-X-VERSION"} {
		if !tags[k] {
			t.Fatalf("playlist lacks %s:\n%s", k, b)
		}
	}
	return p
}

// checkPlaylist applies the rules every playlist must keep.
func checkPlaylist(t *testing.T, p playlist, window int) {
	t.Helper()
	if !p.independent {
		t.Error("no EXT-X-INDEPENDENT-SEGMENTS")
	}
	if len(p.entries) > window {
		t.Errorf("%d segments, window %d", len(p.entries), window)
	}
	var longest float64
	for _, e := range p.entries {
		longest = math.Max(longest, e.dur)
		if want := strconv.FormatUint(e.seq, 10) + ".ts"; !strings.HasPrefix(e.uri, want) {
			t.Errorf("segment uri %q, want %s (relative)", e.uri, want)
		}
	}
	if float64(p.target) < longest || p.target > int(math.Ceil(longest))+1 {
		t.Errorf("target duration %d, longest segment %.3f", p.target, longest)
	}
}

// segmentCheck reads a segment file and checks that it starts with PAT, PMT
// and a keyframe and is a sound stream.
func segmentCheck(t *testing.T, path string) tstest.Report {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 3*ts.PacketSize || len(b)%ts.PacketSize != 0 {
		t.Fatalf("%s: %d bytes", path, len(b))
	}
	if ts.PID(b) != ts.PIDPAT || ts.PID(b[ts.PacketSize:]) != norm.OutPMTPID {
		t.Fatalf("%s does not start with PAT and PMT", path)
	}
	rep, err := tstest.Check(b, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	for i := 0; i < len(b); i += ts.PacketSize { // the first video access unit is a keyframe
		p := b[i : i+ts.PacketSize]
		if ts.PID(p) == norm.OutFirstPID && ts.PUSI(p) {
			if _, key := ts.KeyStart(0x1B, ts.PESData(p)); !key {
				t.Fatalf("%s: the first picture is no keyframe", path)
			}
			break
		}
	}
	if rep.Keyframes == 0 {
		t.Fatalf("%s: no keyframe", path)
	}
	return rep
}

func TestSegmentsPlaylistAndWindow(t *testing.T) {
	src := &gapSource{g: &tstest.Gen{FPS: testFPS, ADTS: true}}
	c := startChannel(t, src)
	dir := filepath.Join(t.TempDir(), "out")
	o := startOutput(t, c, testOptions(dir))
	deadline := time.Now().Add(10 * time.Second)
	for o.Status().MediaSequence < 8 { // more than the window and the linger
		if time.Now().After(deadline) {
			t.Fatalf("too few segments: %+v", o.Status())
		}
		time.Sleep(50 * time.Millisecond)
	}
	p := parsePlaylist(t, o.Playlist("?s=abc"))
	checkPlaylist(t, p, 6)
	if len(p.entries) != 6 || p.target != 1 {
		t.Fatalf("playlist %+v", p)
	}
	for _, e := range p.entries {
		if !strings.HasSuffix(e.uri, "?s=abc") {
			t.Fatalf("uri %q lacks the session", e.uri)
		}
		if e.dur < 0.49 || e.dur > 0.51 {
			t.Fatalf("segment %d lasts %.3f s, want two GOPs (0.5 s)", e.seq, e.dur)
		}
		path, state := o.Lookup(e.seq)
		if state != Found {
			t.Fatalf("segment %d: state %d", e.seq, state)
		}
		segmentCheck(t, path)
	}
	st := o.Status()
	if st.SegmentSeconds < 0.49 || st.SegmentSeconds > 0.51 || st.TargetDuration != 1 || st.Bandwidth <= 0 {
		t.Fatalf("status %+v", st)
	}
	// files: the window plus the linger, the oldest are deleted
	files, _ := filepath.Glob(filepath.Join(dir, "*.ts"))
	if len(files) > 12 {
		t.Fatalf("%d segment files, want at most 12", len(files))
	}
	if _, state := o.Lookup(0); state != Gone {
		t.Fatalf("segment 0: state %d, want gone", state)
	}
	if _, err := os.Stat(filepath.Join(dir, "0.ts")); !os.IsNotExist(err) {
		t.Fatalf("segment 0 still on disk: %v", err)
	}
	if _, state := o.Lookup(1 << 40); state != NotYet {
		t.Fatal("a future segment is not NotYet")
	}
	c.Stop()
	select {
	case <-o.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the output did not end with its channel")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("segment directory left behind: %v", err)
	}
}

// player polls the playlist like an HLS client and downloads every new
// segment, checking what a player depends on.
type player struct {
	t        *testing.T
	o        *Output
	next     uint64 // next segment to fetch
	started  bool
	lastNew  time.Time
	maxStall time.Duration
	target   int
	lastSeq  int
	lastDisc int
	domain   int // discontinuity sequence number of the last segment fetched
	lastDTS  int64
	haveDTS  bool
	slates   int
	discs    int
	fetched  int
}

func (pl *player) poll() {
	t := pl.t
	p := parsePlaylist(t, pl.o.Playlist(""))
	checkPlaylist(t, p, 6)
	if p.seq < pl.lastSeq || p.disc < pl.lastDisc {
		t.Fatalf("media sequence %d after %d, discontinuity sequence %d after %d", p.seq, pl.lastSeq, p.disc, pl.lastDisc)
	}
	pl.lastSeq, pl.lastDisc = p.seq, p.disc
	pl.target = max(pl.target, p.target)
	now := time.Now()
	domain := p.disc
	for _, e := range p.entries {
		if e.disc {
			domain++
		}
		if pl.started && e.seq < pl.next {
			continue
		}
		if pl.started && e.seq != pl.next {
			t.Fatalf("segment %d missed, got to %d", pl.next, e.seq)
		}
		if !pl.started {
			pl.started, pl.domain = true, domain
		}
		pl.next = e.seq + 1
		if !pl.lastNew.IsZero() {
			pl.maxStall = max(pl.maxStall, now.Sub(pl.lastNew))
		}
		pl.lastNew = now
		path, state := pl.o.Lookup(e.seq)
		if state != Found {
			t.Fatalf("segment %d in the playlist: state %d", e.seq, state)
		}
		rep := segmentCheck(t, path)
		pl.fetched++
		if e.disc {
			pl.discs++
		}
		if domain != pl.domain {
			pl.domain, pl.haveDTS = domain, false
		} else if e.disc {
			t.Fatalf("segment %d: discontinuity without a new domain", e.seq)
		}
		if pl.haveDTS {
			if d := ts.Diff(rep.FirstDTS, pl.lastDTS); d <= 0 || d > 9000+3600 {
				t.Fatalf("segment %d: DTS step %d inside one discontinuity domain", e.seq, d)
			}
		}
		pl.lastDTS, pl.haveDTS = rep.LastDTS, true
		if rep.PIDs[norm.OutFirstPID+1] == 0 {
			t.Fatalf("segment %d has no audio", e.seq)
		}
	}
}

func TestSlateKeepsThePlaylistMovingThroughAGap(t *testing.T) {
	src := &gapSource{g: &tstest.Gen{FPS: testFPS, ADTS: true}}
	c := startChannel(t, src)
	o := startOutput(t, c, testOptions(filepath.Join(t.TempDir(), "out")))
	pl := &player{t: t, o: o, lastSeq: -1, lastDisc: -1}
	run := func(d time.Duration) {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			pl.poll()
			time.Sleep(100 * time.Millisecond)
		}
	}
	run(2 * time.Second)
	src.paused.Store(true)
	run(3 * time.Second)
	st := o.Status()
	if !st.Slate || st.SlateSegments < 3 {
		t.Fatalf("no slate during the gap: %+v", st)
	}
	src.paused.Store(false)
	run(2500 * time.Millisecond)
	st = o.Status()
	if st.Slate {
		t.Fatalf("still on the slate after the source came back: %+v", st)
	}
	// into the slate and out of it, and out of the source (a new session)
	if pl.discs < 2 {
		t.Fatalf("%d discontinuities, want at least 2", pl.discs)
	}
	if limit := 3 * time.Duration(pl.target) * time.Second; pl.maxStall > limit {
		t.Fatalf("no new segment for %v (limit %v)", pl.maxStall, limit)
	}
	if pl.fetched < 12 {
		t.Fatalf("only %d segments in 7.5 s", pl.fetched)
	}
	t.Logf("%d segments, %d discontinuities, longest wait %v, target %d s", pl.fetched, pl.discs, pl.maxStall, pl.target)
}

func TestNumberingContinuesAcrossOutputs(t *testing.T) {
	src := &gapSource{g: &tstest.Gen{FPS: testFPS}}
	c := startChannel(t, src)
	opt := testOptions(filepath.Join(t.TempDir(), "a"))
	opt.FirstSeq, opt.FirstDisc = 40, 3
	o := startOutput(t, c, opt)
	p := parsePlaylist(t, o.Playlist(""))
	if p.seq != 40 || p.disc != 3 || !p.entries[0].disc {
		t.Fatalf("a continued output starts at %d/%d disc %v:\n%s", p.seq, p.disc, p.entries[0].disc, o.Playlist(""))
	}
	seq, disc := o.Resume()
	if seq < 41 || disc != 4 {
		t.Fatalf("resume %d %d", seq, disc)
	}
	c.Stop()
	<-o.Done()
	if seq2, disc2 := o.Resume(); seq2 < seq || disc2 != 4 {
		t.Fatalf("resume after the end %d %d, want %d+ and 4", seq2, disc2, seq)
	}
}
