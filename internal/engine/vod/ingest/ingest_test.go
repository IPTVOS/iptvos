package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// fakeMedia copies files instead of running FFmpeg.
type fakeMedia struct {
	probes, conforms, derives atomic.Int32
	block                     chan struct{} // when set, Conform waits for it (or ctx)
	failConform               atomic.Bool
	failSrc                   atomic.Value // string: Conform of this source fails
	codec                     string
}

func (m *fakeMedia) probe() ffx.Probe {
	c := m.codec
	if c == "" {
		c = "h264"
	}
	return ffx.Probe{Duration: 60, Streams: []ffx.Stream{
		{Index: 0, Type: "video", Codec: c, PixFmt: "yuv420p", Profile: "High", Width: 1920, Height: 1080},
		{Index: 1, Type: "audio", Codec: "aac", Channels: 2}}}
}

func (m *fakeMedia) Probe(context.Context, string) (ffx.Probe, error) {
	m.probes.Add(1)
	return m.probe(), nil
}

func (m *fakeMedia) Conform(ctx context.Context, src string, _ ffx.Plan, _ ffx.Profile, dst string) error {
	m.conforms.Add(1)
	if m.block != nil {
		select {
		case <-m.block:
		case <-ctx.Done():
			os.WriteFile(dst, []byte("half"), 0o640) // a cut-off run leaves a partial file
			return ctx.Err()
		}
	}
	if fs, _ := m.failSrc.Load().(string); m.failConform.Load() || fs == src {
		return errors.New("encoder broke")
	}
	return copyFile(src, dst)
}

func (m *fakeMedia) Derive(_ context.Context, _ Job, _, _ string, out *Output) error {
	m.derives.Add(1)
	p := m.probe()
	out.Probe = &p
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func open(t *testing.T, state, lib string, m Media) *Pipeline {
	t.Helper()
	p, err := Open(Config{StateDir: state, LibraryDir: lib}, m, ffx.NewSlots(2, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Start()
	return p
}

func waitStage(t *testing.T, p *Pipeline, id string, want Stage) Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		j, _ := p.Job(id)
		if j.Stage == want {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s at %s (%s), want %s", id, j.Stage, j.Error, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o640); err != nil {
		t.Fatal(err)
	}
}

func TestPipelineToReady(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in", "film.mkv")
	write(t, src, []byte("some movie bytes"))
	m := &fakeMedia{}
	var readied []string
	var mu sync.Mutex
	p, err := Open(Config{StateDir: filepath.Join(dir, "state"), LibraryDir: filepath.Join(dir, "lib"),
		OnReady: func(j Job) { mu.Lock(); readied = append(readied, j.ID); mu.Unlock() }}, m, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Start()
	defer p.Close()
	j, added, err := p.Add(src, KindMovie)
	if err != nil || !added {
		t.Fatal(err, added)
	}
	if _, again, _ := p.Add(src, KindMovie); again {
		t.Fatal("the same file queued twice")
	}
	if len(p.Ready()) != 0 {
		t.Fatal("listed before ready")
	}
	j = waitStage(t, p, j.ID, StageReady)
	if j.Plan.Action != ffx.Remux || j.Output.ETag == "" || j.Output.Size != int64(len("some movie bytes")) || j.Output.NeedsVariant {
		t.Fatalf("%+v %+v", j.Plan, j.Output)
	}
	var meta Meta
	b, err := os.ReadFile(filepath.Join(dir, "lib", j.ID, "meta.json"))
	if err != nil || json.Unmarshal(b, &meta) != nil || meta.Output.ETag != j.Output.ETag {
		t.Fatalf("meta %s %v", b, err)
	}
	if r := p.Ready(); len(r) != 1 || r[0].ID != j.ID {
		t.Fatalf("ready %+v", r)
	}
	if q := p.Queue(); q.Counts[StageReady] != 1 || q.Jobs[0].Name != "film.mkv" {
		t.Fatalf("%+v", q)
	}
	// OnReady runs after the file is listed, outside the lock, so seeing
	// the job ready does not mean the hook has run yet. Close waits for
	// the workers, and with them for the hook.
	p.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(readied) != 1 || readied[0] != j.ID {
		t.Fatalf("OnReady %v", readied)
	}
}

// TestPipelineResume: a job cut off in a stage resumes at that stage after
// a restart; the stages before it are not done again.
func TestPipelineResume(t *testing.T) {
	dir := t.TempDir()
	state, lib := filepath.Join(dir, "state"), filepath.Join(dir, "lib")
	src := filepath.Join(dir, "a.mkv")
	write(t, src, []byte("movie a"))
	m1 := &fakeMedia{block: make(chan struct{}), codec: "hevc"}
	p := open(t, state, lib, m1)
	j, _, err := p.Add(src, KindSeries)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for m1.conforms.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("conform not started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if q := p.Queue(); !q.Jobs[0].Running || q.Jobs[0].Stage != StageConform || q.Slots.Running["import"] != 1 {
		t.Fatalf("%+v", q)
	}
	p.Close() // the node stops mid-encode
	if j, _ := p.Job(j.ID); j.Stage != StageConform {
		t.Fatalf("stage after stop %s", j.Stage)
	}

	m2 := &fakeMedia{codec: "hevc"}
	p2 := open(t, state, lib, m2)
	defer p2.Close()
	got := waitStage(t, p2, j.ID, StageReady)
	if m2.probes.Load() != 0 || m2.conforms.Load() != 1 || m2.derives.Load() != 1 {
		t.Fatalf("after restart: probes %d conforms %d derives %d", m2.probes.Load(), m2.conforms.Load(), m2.derives.Load())
	}
	if got.Kind != KindSeries || got.QuickHash == "" || !got.Output.NeedsVariant {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(filepath.Join(lib, j.ID, ".vod.mp4.part")); !os.IsNotExist(err) {
		t.Fatal("partial output left behind")
	}
	b, _ := os.ReadFile(filepath.Join(lib, j.ID, "vod.mp4"))
	if string(b) != "movie a" {
		t.Fatalf("vod.mp4 %q", b)
	}
}

// big writes a file larger than two quick-hash parts whose middle byte
// can differ.
func big(t *testing.T, path string, middle byte) {
	b := make([]byte, 2*QuickPart+1024)
	for i := range b {
		b[i] = byte(i * 7)
	}
	b[len(b)/2] = middle
	write(t, path, b)
}

// TestDedupe: equal quick hashes are candidates; the full hash decides.
func TestDedupe(t *testing.T) {
	dir := t.TempDir()
	m := &fakeMedia{}
	p := open(t, filepath.Join(dir, "state"), filepath.Join(dir, "lib"), m)
	defer p.Close()
	a, c, d := filepath.Join(dir, "a.mkv"), filepath.Join(dir, "copy-of-a.mkv"), filepath.Join(dir, "middle-differs.mkv")
	big(t, a, 1)
	big(t, c, 1)
	big(t, d, 2)
	qa, _, _ := QuickHash(a)
	qd, _, _ := QuickHash(d)
	if qa != qd {
		t.Fatal("the test files must share their quick hash")
	}
	ja, _, _ := p.Add(a, KindMovie)
	ja = waitStage(t, p, ja.ID, StageReady)
	if ja.FullHash != "" {
		t.Fatal("full hash computed without a candidate")
	}
	jc, _, _ := p.Add(c, KindMovie)
	jc = waitStage(t, p, jc.ID, StageDuplicate)
	if jc.DuplicateOf != ja.ID || jc.FullHash == "" {
		t.Fatalf("%+v", jc)
	}
	jd, _, _ := p.Add(d, KindMovie)
	jd = waitStage(t, p, jd.ID, StageReady) // same quick hash, other content
	if jd.DuplicateOf != "" || jd.FullHash == jc.FullHash {
		t.Fatalf("%+v", jd)
	}
	if ja, _ = p.Job(ja.ID); ja.FullHash == "" {
		t.Fatal("candidate's full hash not kept")
	}
	if n := m.conforms.Load(); n != 2 {
		t.Fatalf("%d conforms, want 2 (the duplicate is not imported)", n)
	}
	if len(p.Ready()) != 2 {
		t.Fatal(p.Ready())
	}
}

// TestDedupeAtOnce: two equal files queued together: one is imported.
func TestDedupeAtOnce(t *testing.T) {
	dir := t.TempDir()
	m := &fakeMedia{}
	p := open(t, filepath.Join(dir, "state"), filepath.Join(dir, "lib"), m)
	defer p.Close()
	write(t, filepath.Join(dir, "x.mkv"), []byte("same"))
	write(t, filepath.Join(dir, "y.mkv"), []byte("same"))
	jx, _, _ := p.Add(filepath.Join(dir, "x.mkv"), KindMovie)
	jy, _, _ := p.Add(filepath.Join(dir, "y.mkv"), KindMovie)
	deadline := time.Now().Add(10 * time.Second)
	for {
		x, _ := p.Job(jx.ID)
		y, _ := p.Job(jy.ID)
		if x.Stage.Final() && y.Stage.Final() {
			if (x.Stage == StageReady) == (y.Stage == StageReady) {
				t.Fatalf("x %s y %s", x.Stage, y.Stage)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestDuplicateOfFailed: a duplicate of a job that then fails is imported
// on its own.
func TestDuplicateOfFailed(t *testing.T) {
	dir := t.TempDir()
	m := &fakeMedia{block: make(chan struct{})}
	p := open(t, filepath.Join(dir, "state"), filepath.Join(dir, "lib"), m)
	defer p.Close()
	write(t, filepath.Join(dir, "x.mkv"), []byte("same"))
	write(t, filepath.Join(dir, "y.mkv"), []byte("same"))
	write(t, filepath.Join(dir, "z.mkv"), []byte("same"))
	jx, _, _ := p.Add(filepath.Join(dir, "x.mkv"), KindMovie)
	waitStage(t, p, jx.ID, StageConform)
	jy, _, _ := p.Add(filepath.Join(dir, "y.mkv"), KindMovie)
	waitStage(t, p, jy.ID, StageDuplicate)
	jz, _, _ := p.Add(filepath.Join(dir, "z.mkv"), KindMovie)
	waitStage(t, p, jz.ID, StageDuplicate)
	m.failSrc.Store(jx.Source) // only x's import breaks
	close(m.block)
	if j := waitStage(t, p, jx.ID, StageFailed); !strings.Contains(j.Error, "encoder broke") {
		t.Fatal(j.Error)
	}
	waitStage(t, p, jy.ID, StageReady) // the oldest copy is imported
	if z, _ := p.Job(jz.ID); z.Stage != StageDuplicate || z.DuplicateOf != jy.ID {
		t.Fatalf("z %s of %s, want a duplicate of y", z.Stage, z.DuplicateOf)
	}
	m.failSrc.Store("")
	if err := p.Retry(jx.ID); err != nil {
		t.Fatal(err)
	}
	waitStage(t, p, jx.ID, StageDuplicate) // now it is the copy
}

func TestWatchFolder(t *testing.T) {
	dir := t.TempDir()
	movies, series := filepath.Join(dir, "movies"), filepath.Join(dir, "series")
	write(t, filepath.Join(movies, "Film (2020)", "film.mkv"), []byte("film"))
	write(t, filepath.Join(movies, "notes.txt"), []byte("not a video"))
	write(t, filepath.Join(movies, ".hidden.mkv"), []byte("hidden"))
	write(t, filepath.Join(movies, "download.mkv.part"), []byte("partial"))
	write(t, filepath.Join(movies, ".sync", "x.mkv"), []byte("in a hidden dir"))
	write(t, filepath.Join(series, "Show", "S01", "e01.mp4"), []byte("episode"))
	var mu sync.Mutex
	added := map[string]string{}
	known := map[string]bool{}
	w := &Watcher{Folders: []Folder{{Path: movies, Kind: KindMovie}, {Path: series, Kind: KindSeries}},
		Index: func() func(string, int64, time.Time) (Stage, bool) {
			return func(p string, _ int64, _ time.Time) (Stage, bool) {
				mu.Lock()
				defer mu.Unlock()
				return StageReady, known[p]
			}
		},
		Add: func(p, kind string, _ int64) error {
			mu.Lock()
			defer mu.Unlock()
			added[p], known[p] = kind, true
			return nil
		}}
	ctx := context.Background()
	if n := w.Scan(ctx); n != 0 {
		t.Fatalf("first scan queued %d: a file is queued only once it is stable", n)
	}
	growing := filepath.Join(series, "Show", "S01", "e02.mkv")
	write(t, growing, []byte("ep"))
	if n := w.Scan(ctx); n != 2 {
		t.Fatalf("second scan queued %d (%v)", n, added)
	}
	if added[filepath.Join(movies, "Film (2020)", "film.mkv")] != KindMovie || added[filepath.Join(series, "Show", "S01", "e01.mp4")] != KindSeries {
		t.Fatalf("%v", added)
	}
	write(t, growing, []byte("episode two")) // still being copied
	if n := w.Scan(ctx); n != 0 {
		t.Fatalf("a growing file was queued")
	}
	if n := w.Scan(ctx); n != 1 || added[growing] != KindSeries {
		t.Fatalf("stable file not queued: %v", added)
	}
	if n := w.Scan(ctx); n != 0 {
		t.Fatal("a known file was queued again")
	}
}

// TestWatchIntoPipeline: a Watch Folder feeds the pipeline; after a
// restart a known file is not queued again.
func TestWatchIntoPipeline(t *testing.T) {
	dir := t.TempDir()
	state, lib, movies := filepath.Join(dir, "state"), filepath.Join(dir, "lib"), filepath.Join(dir, "movies")
	write(t, filepath.Join(movies, "a.mkv"), []byte("a"))
	p := open(t, state, lib, &fakeMedia{})
	w := &Watcher{Folders: []Folder{{Path: movies, Kind: KindMovie}}, Index: p.Index,
		Add: func(path, kind string, _ int64) error { _, _, err := p.Add(path, kind); return err }}
	w.Scan(context.Background())
	if w.Scan(context.Background()) != 1 {
		t.Fatal("not queued")
	}
	p.Close()
	p2 := open(t, state, lib, &fakeMedia{})
	defer p2.Close()
	w2 := &Watcher{Folders: w.Folders, Index: p2.Index, Add: w.Add}
	w2.Scan(context.Background())
	if w2.Scan(context.Background()) != 0 {
		t.Fatal("queued again after a restart")
	}
}

// TestFFmpegImport imports real files made with FFmpeg: an H.264 file
// with a text subtitle is remuxed, an MPEG-2 file is encoded; both get
// HLS VOD, trickplay, a poster.
func TestFFmpegImport(t *testing.T) {
	r := ffxtest.Runner(t)
	dir := t.TempDir()
	srt := filepath.Join(dir, "sub.srt")
	write(t, srt, []byte("1\n00:00:00,500 --> 00:00:02,000\nHello\n"))
	h264 := filepath.Join(dir, "in", "a.mkv")
	os.MkdirAll(filepath.Dir(h264), 0o750)
	if err := r.FFmpegRun(context.Background(), "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=4",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=4", "-i", ffx.FileArg(srt),
		"-map", "0:v", "-map", "1:a", "-map", "2:s", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "50",
		"-c:a", "aac", "-c:s", "srt", "-metadata:s:s:0", "language=deu", ffx.FileArg(h264)); err != nil {
		t.Fatal(err)
	}
	mpeg2 := filepath.Join(dir, "in", "b.mpg")
	ffxtest.Source(t, r, mpeg2, 3, 320, 240, "mpeg2video", "mp2")
	// subtitle files next to the first one
	write(t, filepath.Join(dir, "in", "a.tr.srt"), []byte("1\n00:00:00,500 --> 00:00:02,000\nMerhaba \xfe\n"))
	write(t, filepath.Join(dir, "in", "a.tr.forced.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nTabela\n"))
	write(t, filepath.Join(dir, "in", "a.en.srt"), []byte("nothing"))
	m := &FFmedia{R: r, Make: Derivatives{HLS: true, Trickplay: true, Poster: true, Subtitles: true, TrickInterval: 1, TrickWidth: 64}}
	p, err := Open(Config{StateDir: filepath.Join(dir, "state"), LibraryDir: filepath.Join(dir, "lib")}, m, ffx.NewSlots(2, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Start()
	defer p.Close()
	ja, _, _ := p.Add(h264, KindMovie)
	jb, _, _ := p.Add(mpeg2, KindMovie)
	deadline := time.Now().Add(3 * time.Minute)
	for _, id := range []string{ja.ID, jb.ID} {
		for {
			j, _ := p.Job(id)
			if j.Stage == StageReady {
				break
			}
			if j.Stage == StageFailed || time.Now().After(deadline) {
				t.Fatalf("%s: %s %s", id, j.Stage, j.Error)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	ja, _ = p.Job(ja.ID)
	jb, _ = p.Job(jb.ID)
	if ja.Plan.Action != ffx.Remux || jb.Plan.Action != ffx.Encode {
		t.Fatalf("actions %s %s", ja.Plan.Action, jb.Plan.Action)
	}
	if v, _ := jb.Output.Probe.Video(); v.Codec != "h264" || v.Height != 240 {
		t.Fatalf("encoded %+v", v)
	}
	o := ja.Output
	if !o.HLS || !o.Trickplay || !o.Poster || len(o.Subtitles) != 3 || o.Subtitles[0].Language != "deu" || o.NeedsVariant {
		t.Fatalf("%+v", o)
	}
	if !o.Subtitles[1].Forced || o.Subtitles[2].Forced || o.Subtitles[2].Language != "tur" || o.Subtitles[2].Codec != "subrip" ||
		len(o.Skipped) != 1 || !strings.Contains(o.Skipped[0], "a.en.srt") {
		t.Fatalf("subtitle files: %+v, skipped %v", o.Subtitles, o.Skipped)
	}
	if b, _ := os.ReadFile(filepath.Join(o.Dir, o.Subtitles[2].File)); !strings.Contains(string(b), "Merhaba ş") {
		t.Fatalf("a.tr.srt became %s", b)
	}
	idx, _ := os.ReadFile(filepath.Join(o.Dir, "hls", "index.m3u8"))
	if !strings.Contains(string(idx), "#EXT-X-PLAYLIST-TYPE:VOD") || !strings.Contains(string(idx), "seg00000.ts") || !strings.Contains(string(idx), "#EXT-X-ENDLIST") {
		t.Fatalf("index.m3u8:\n%s", idx)
	}
	master, _ := os.ReadFile(filepath.Join(o.Dir, "hls", "master.m3u8"))
	if !strings.Contains(string(master), "RESOLUTION=320x180") || !strings.Contains(string(master), "EXT-X-IMAGE-STREAM-INF") {
		t.Fatalf("master:\n%s", master)
	}
	// the subtitle as an HLS rendition: in the master, its playlist, its
	// copy with the segments' clock (FFmpeg's MPEG-TS starts 1.4 s in)
	if !strings.Contains(string(master), `#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="deu",LANGUAGE="deu",DEFAULT=NO,AUTOSELECT=YES,URI="sub0.m3u8"`) ||
		!strings.Contains(string(master), `SUBTITLES="subs"`) {
		t.Fatalf("master without the subtitle:\n%s", master)
	}
	if !strings.Contains(string(master), `NAME="tur (forced)",LANGUAGE="tur",FORCED=YES,DEFAULT=NO,AUTOSELECT=YES,URI="sub1.m3u8"`) ||
		!strings.Contains(string(master), `NAME="tur",LANGUAGE="tur",DEFAULT=NO`) {
		t.Fatalf("master without the subtitle files:\n%s", master)
	}
	if bm, _ := os.ReadFile(filepath.Join(jb.Output.Dir, "hls", "master.m3u8")); strings.Contains(string(bm), "SUBTITLES") {
		t.Fatalf("a file without subtitles has a rendition:\n%s", bm)
	}
	spl, _ := os.ReadFile(filepath.Join(o.Dir, "hls", "sub0.m3u8"))
	if !strings.Contains(string(spl), "#EXT-X-PLAYLIST-TYPE:VOD") || !strings.Contains(string(spl), "\nsub0.vtt\n") || !strings.Contains(string(spl), "#EXT-X-ENDLIST") {
		t.Fatalf("sub0.m3u8:\n%s", spl)
	}
	svtt, _ := os.ReadFile(filepath.Join(o.Dir, "hls", "sub0.vtt"))
	var mpegts int64
	if _, err := fmt.Sscanf(strings.SplitN(string(svtt), "\n", 3)[1], "X-TIMESTAMP-MAP=MPEGTS:%d,LOCAL:00:00:00.000", &mpegts); err != nil ||
		mpegts < 90000 || mpegts > 2*90000 || !strings.HasPrefix(string(svtt), "WEBVTT") || !strings.Contains(string(svtt), "Hello") {
		t.Fatalf("sub0.vtt (%v):\n%s", err, svtt)
	}
	vtt, _ := os.ReadFile(filepath.Join(o.Dir, "trick.vtt"))
	if strings.Count(string(vtt), "#xywh=") != 4 || !strings.Contains(string(vtt), "sprite001.jpg#xywh=192,0,64,36") {
		t.Fatalf("trick.vtt:\n%s", vtt)
	}
	sub, _ := os.ReadFile(filepath.Join(o.Dir, o.Subtitles[0].File))
	if !strings.HasPrefix(string(sub), "WEBVTT") || !strings.Contains(string(sub), "Hello") {
		t.Fatalf("subtitle:\n%s", sub)
	}
	for _, f := range []string{"poster.jpg", "hls/trick/sprite001.jpg", "hls/trick/index.m3u8"} {
		if st, err := os.Stat(filepath.Join(o.Dir, f)); err != nil || st.Size() == 0 {
			t.Fatalf("%s: %v", f, err)
		}
	}
	// faststart: the index (moov) comes before the media data (mdat)
	b, _ := os.ReadFile(filepath.Join(o.Dir, "vod.mp4"))
	if mo, md := strings.Index(string(b[:4096]), "moov"), strings.Index(string(b), "mdat"); mo < 0 || mo > md {
		t.Fatalf("moov at %d, mdat at %d", mo, md)
	}
}

// TestFFmpegHEVCSubtitles (FFmpeg): an HEVC file goes into fMP4 segments;
// its text subtitle is an HLS rendition with the segments' clock, read
// from the init section and the first segment.
func TestFFmpegHEVCSubtitles(t *testing.T) {
	r := ffxtest.Runner(t)
	dir := t.TempDir()
	srt := filepath.Join(dir, "sub.srt")
	write(t, srt, []byte("1\n00:00:01,000 --> 00:00:02,000\nBonjour\n"))
	src := filepath.Join(dir, "in", "h.mkv")
	os.MkdirAll(filepath.Dir(src), 0o750)
	if err := r.FFmpegRun(context.Background(), "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3", "-i", ffx.FileArg(srt),
		"-map", "0:v", "-map", "1:a", "-map", "2:s", "-c:v", "libx265", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-x265-params", "log-level=error",
		"-c:a", "aac", "-c:s", "srt", "-metadata:s:s:0", "language=fra", ffx.FileArg(src)); err != nil {
		t.Skipf("no HEVC encoder: %v", err)
	}
	m := &FFmedia{R: r, Make: Derivatives{HLS: true, Subtitles: true}}
	p, err := Open(Config{StateDir: filepath.Join(dir, "state"), LibraryDir: filepath.Join(dir, "lib")}, m, ffx.NewSlots(1, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Start()
	defer p.Close()
	j, _, _ := p.Add(src, KindMovie)
	deadline := time.Now().Add(3 * time.Minute)
	for {
		j, _ = p.Job(j.ID)
		if j.Stage == StageReady {
			break
		}
		if j.Stage == StageFailed || time.Now().After(deadline) {
			t.Fatalf("%s %s", j.Stage, j.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
	o := j.Output
	if v, _ := o.Probe.Video(); v.Codec != "hevc" {
		t.Skipf("not kept as HEVC: %s", v.Codec)
	}
	master, _ := os.ReadFile(filepath.Join(o.Dir, "hls", "master.m3u8"))
	if !strings.Contains(string(master), `LANGUAGE="fra"`) || !strings.Contains(string(master), `SUBTITLES="subs"`) {
		t.Fatalf("master:\n%s", master)
	}
	if _, err := os.Stat(filepath.Join(o.Dir, "hls", "init.mp4")); err != nil {
		t.Fatalf("no fMP4: %v", err)
	}
	if _, err := os.Stat(filepath.Join(o.Dir, "hls", "first.mp4")); !os.IsNotExist(err) {
		t.Fatalf("the probe's file stays: %v", err)
	}
	svtt, _ := os.ReadFile(filepath.Join(o.Dir, "hls", "sub0.vtt"))
	var mpegts int64
	if _, err := fmt.Sscanf(strings.SplitN(string(svtt), "\n", 3)[1], "X-TIMESTAMP-MAP=MPEGTS:%d,LOCAL:00:00:00.000", &mpegts); err != nil ||
		mpegts < 0 || mpegts > 2*90000 || !strings.Contains(string(svtt), "Bonjour") {
		t.Fatalf("sub0.vtt (%v):\n%s", err, svtt)
	}
}

// TestFFmpegCopyWithSubs (FFmpeg): a file copied from another server
// (its vod.mp4, which carries no subtitles) comes with the subtitles the
// first import extracted (Job.Subs): the copy has them as its own, and as
// HLS renditions on its segments' clock (#94).
func TestFFmpegCopyWithSubs(t *testing.T) {
	r := ffxtest.Runner(t)
	dir := t.TempDir()
	srt := filepath.Join(dir, "sub.srt")
	write(t, srt, []byte("1\n00:00:00,500 --> 00:00:02,000\nHallo\n"))
	src := filepath.Join(dir, "in", "a.mkv")
	os.MkdirAll(filepath.Dir(src), 0o750)
	if err := r.FFmpegRun(context.Background(), "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3", "-i", ffx.FileArg(srt),
		"-map", "0:v", "-map", "1:a", "-map", "2:s", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "50",
		"-c:a", "aac", "-c:s", "srt", "-metadata:s:s:0", "language=deu", ffx.FileArg(src)); err != nil {
		t.Fatal(err)
	}
	m := &FFmedia{R: r, Make: Derivatives{HLS: true, Subtitles: true}}
	ready := func(p *Pipeline, id string) Job {
		t.Helper()
		deadline := time.Now().Add(3 * time.Minute)
		for {
			j, _ := p.Job(id)
			if j.Stage == StageReady {
				return j
			}
			if j.Stage == StageFailed || time.Now().After(deadline) {
				t.Fatalf("%s: %s %s", id, j.Stage, j.Error)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	first, err := Open(Config{StateDir: filepath.Join(dir, "state1"), LibraryDir: filepath.Join(dir, "lib1")}, m, ffx.NewSlots(1, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	first.Start()
	defer first.Close()
	j1, _, _ := first.Add(src, KindMovie)
	o1 := ready(first, j1.ID).Output
	if len(o1.Subtitles) != 1 {
		t.Fatalf("the first import's subtitles: %+v", o1.Subtitles)
	}

	// the other server: vod.mp4 and the subtitle, as downloaded
	in := filepath.Join(dir, "incoming")
	os.MkdirAll(filepath.Join(in, "copy.mp4.subs"), 0o750)
	copyFile := func(from, to string) {
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		write(t, to, b)
	}
	copyFile(filepath.Join(o1.Dir, "vod.mp4"), filepath.Join(in, "copy.mp4"))
	copyFile(filepath.Join(o1.Dir, o1.Subtitles[0].File), filepath.Join(in, "copy.mp4.subs", "0.vtt"))
	write(t, filepath.Join(in, "copy.mp4.subs", "1.vtt"), []byte("not a subtitle"))
	second, err := Open(Config{StateDir: filepath.Join(dir, "state2"), LibraryDir: filepath.Join(dir, "lib2")}, m, ffx.NewSlots(1, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	second.Start()
	defer second.Close()
	j2, _, err := second.AddWithSubs(filepath.Join(in, "copy.mp4"), KindMovie, []Subtitle{
		{File: filepath.Join(in, "copy.mp4.subs", "0.vtt"), Language: "deu", Codec: "webvtt"},
		{File: filepath.Join(in, "copy.mp4.subs", "1.vtt"), Language: "x;y"}})
	if err != nil {
		t.Fatal(err)
	}
	o2 := ready(second, j2.ID).Output
	if len(o2.Subtitles) != 1 || o2.Subtitles[0] != (Subtitle{File: "subs/0-deu.vtt", Language: "deu", Codec: "webvtt"}) ||
		len(o2.Skipped) != 1 || !strings.Contains(o2.Skipped[0], "not WebVTT") {
		t.Fatalf("the copy's subtitles: %+v, skipped %q", o2.Subtitles, o2.Skipped)
	}
	sub, _ := os.ReadFile(filepath.Join(o2.Dir, "subs", "0-deu.vtt"))
	if !strings.HasPrefix(string(sub), "WEBVTT") || !strings.Contains(string(sub), "Hallo") {
		t.Fatalf("the copy's subtitle:\n%s", sub)
	}
	master, _ := os.ReadFile(filepath.Join(o2.Dir, "hls", "master.m3u8"))
	if !strings.Contains(string(master), `LANGUAGE="deu"`) || !strings.Contains(string(master), `SUBTITLES="subs"`) {
		t.Fatalf("the copy's master:\n%s", master)
	}
	svtt, _ := os.ReadFile(filepath.Join(o2.Dir, "hls", "sub0.vtt"))
	if !strings.Contains(strings.SplitN(string(svtt), "\n", 3)[1], "X-TIMESTAMP-MAP=MPEGTS:") || !strings.Contains(string(svtt), "Hallo") {
		t.Fatalf("the copy's sub0.vtt:\n%s", svtt)
	}
}

// TestPausedWhileDiskFull: conform waits while the disk may not be
// written (the recording store's check) and goes on when it may.
func TestPausedWhileDiskFull(t *testing.T) {
	old := diskWait
	diskWait = 10 * time.Millisecond
	defer func() { diskWait = old }()
	dir := t.TempDir()
	var writable, catchup atomic.Bool
	m := &fakeMedia{}
	p, err := Open(Config{StateDir: filepath.Join(dir, "state"), LibraryDir: filepath.Join(dir, "lib"), Writable: writable.Load, CatchupFirst: catchup.Load}, m, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Start()
	defer p.Close()
	write(t, filepath.Join(dir, "a.mkv"), []byte("a"))
	j, _, _ := p.Add(filepath.Join(dir, "a.mkv"), KindMovie)
	deadline := time.Now().Add(5 * time.Second)
	for !p.Queue().Paused {
		if time.Now().After(deadline) {
			t.Fatal("not paused")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if m.conforms.Load() != 0 {
		t.Fatal("wrote while the disk was full")
	}
	writable.Store(true)
	waitStage(t, p, j.ID, StageReady)
	if p.Queue().Paused {
		t.Fatal("still paused")
	}
	// the same while the recordings on that disk are being deleted for space
	catchup.Store(true)
	n := m.conforms.Load()
	write(t, filepath.Join(dir, "b.mkv"), []byte("b"))
	j, _, _ = p.Add(filepath.Join(dir, "b.mkv"), KindMovie)
	for end := time.Now().Add(5 * time.Second); !p.Queue().Paused; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not paused for catch-up")
		}
	}
	if m.conforms.Load() != n {
		t.Fatal("wrote while catch-up was being deleted")
	}
	catchup.Store(false)
	waitStage(t, p, j.ID, StageReady)
}

// TestRemove: Main deletes a file: it and its duplicates become removed,
// its library directory goes, the Watch Folder does not take the same
// source again (Has) while an import asked for imports it anew (#71), and a
// new copy of the same content is imported anew (a removed job is no
// candidate for dedupe).
func TestRemove(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "in", "a.mkv"), filepath.Join(dir, "in", "b.mkv")
	write(t, a, []byte("the same movie bytes"))
	p := open(t, filepath.Join(dir, "state"), filepath.Join(dir, "lib"), &fakeMedia{})
	defer p.Close()
	ja, _, err := p.Add(a, KindMovie)
	if err != nil {
		t.Fatal(err)
	}
	waitStage(t, p, ja.ID, StageReady)
	write(t, b, []byte("the same movie bytes"))
	jb, _, _ := p.Add(b, KindMovie)
	waitStage(t, p, jb.ID, StageDuplicate)
	if err := p.Remove(ja.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{ja.ID, jb.ID} {
		if j, _ := p.Job(id); j.Stage != StageRemoved {
			t.Fatalf("job %s at %s", id, j.Stage)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "lib", ja.ID)); !os.IsNotExist(err) {
		t.Fatalf("library directory kept: %v", err)
	}
	st, _ := os.Stat(a)
	if stage, ok := p.Index()(a, st.Size(), st.ModTime()); !ok || stage != StageRemoved || len(p.Ready()) != 0 {
		t.Fatal("the Watch Folder would take a removed source again")
	}
	ja2, again, err := p.Add(a, KindMovie)
	if err != nil || !again || ja2.ID == ja.ID {
		t.Fatalf("a removed source asked for again: %+v %v %v", ja2, again, err)
	}
	waitStage(t, p, ja2.ID, StageReady)
	if j, _ := p.Job(ja.ID); j.Stage != StageRemoved {
		t.Fatalf("the removed job is %s", j.Stage)
	}
	if err := p.Remove(ja2.ID); err != nil {
		t.Fatal(err)
	}
	c := filepath.Join(dir, "in", "c.mkv")
	write(t, c, []byte("the same movie bytes"))
	jc, _, _ := p.Add(c, KindMovie)
	waitStage(t, p, jc.ID, StageReady)
	if err := p.Remove("nope"); err == nil {
		t.Fatal("removed an unknown job")
	}
}

// withTimestampMap puts the map right after WEBVTT, replaces one in the
// header, and takes CRLF files.
func TestWithTimestampMap(t *testing.T) {
	got := string(withTimestampMap([]byte("WEBVTT\r\nX-TIMESTAMP-MAP=MPEGTS:0,LOCAL:00:00:00.000\r\n\r\n00:00:01.000 --> 00:00:02.000\r\nX-TIMESTAMP-MAP=kept\r\n"), 126000))
	want := "WEBVTT\nX-TIMESTAMP-MAP=MPEGTS:126000,LOCAL:00:00:00.000\n\n00:00:01.000 --> 00:00:02.000\nX-TIMESTAMP-MAP=kept\n"
	if got != want {
		t.Fatalf("got %q", got)
	}
}
