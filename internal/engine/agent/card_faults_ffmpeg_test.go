package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// The rule behind these tests: whoever watches never notices more of a card
// than the card. Whatever happens to its FFmpeg, the picture pauses for half a
// second at most and the sound not at all.
const (
	mostPicture = 500 * time.Millisecond
	mostSound   = 150 * time.Millisecond // on top of what somebody without the card has
)

// switchSource is a source that plays another file, or nothing, from one
// moment to the next.
type switchSource struct {
	mu   sync.Mutex
	b    []byte
	stop chan struct{}
}

func (s *switchSource) set(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.b = b; s.stop != nil {
		close(s.stop)
	}
	s.stop = make(chan struct{})
}

func (s *switchSource) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	b, stop := s.b, s.stop
	s.mu.Unlock()
	if b == nil {
		http.Error(w, "off", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	pacedFile(b, 40*time.Second)(w, r.WithContext(ctx))
}

// cardSource makes 40 s of a test channel, once per test run.
func cardSource(t *testing.T, name string) []byte {
	t.Helper()
	cardSources.mu.Lock()
	defer cardSources.mu.Unlock()
	if b := cardSources.b[name]; b != nil {
		return b
	}
	ff := ffxtest.Runner(t)
	f := filepath.Join(t.TempDir(), "s.ts")
	h264 := []string{"-b:v", "2500k", "-bf", "2", "-x264-params", "scenecut=0:open-gop=0"}
	lavfi := func(args ...string) {
		args = append([]string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=25", "-f", "lavfi", "-i", "sine", "-t", "40"}, args...)
		if o, err := exec.Command(ff.FFmpeg, append(args, "-f", "mpegts", f)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, o)
		}
	}
	switch name {
	case "h264 720p":
		ffxtest.Source(t, ff, f, 40, 1280, 720, "libx264", "aac", h264...)
	case "h264 576p":
		ffxtest.Source(t, ff, f, 40, 1024, 576, "libx264", "aac", h264...)
	case "hevc 720p":
		ffxtest.Source(t, ff, f, 40, 1280, 720, "libx265", "aac", "-b:v", "2000k", "-x265-params", "log-level=error:bframes=2:repeat-headers=1:scenecut=0")
	case "h264 1080i25, mp2 and ac3":
		lavfi("-vf", "setfield=tff", "-c:v", "libx264", "-preset", "ultrafast", "-flags", "+ilme+ildct", "-x264-params", "tff=1:scenecut=0", "-bf", "2", "-g", "50", "-b:v", "6M",
			"-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:a:0", "mp2", "-c:a:1", "ac3")
	case "hevc 720p50, ac3 and aac":
		lavfi("-r", "50", "-s", "1280x720", "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error:bframes=3:repeat-headers=1:scenecut=0:open-gop=0", "-g", "100", "-b:v", "3M",
			"-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:a:0", "ac3", "-c:a:1", "aac")
	default:
		t.Fatal(name)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	cardSources.b[name] = b
	return b
}

var cardSources = struct {
	mu sync.Mutex
	b  map[string][]byte
}{b: map[string][]byte{}}

// variantPids finds the variants' FFmpeg among this test's children.
func variantPids() (out []int) {
	d, _ := os.ReadDir("/proc")
	for _, e := range d {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			if b, _ := os.ReadFile("/proc/" + e.Name() + "/cmdline"); strings.Contains(string(b), "-force_key_frames") {
				if st, _ := os.ReadFile("/proc/" + e.Name() + "/stat"); strings.Contains(string(st), fmt.Sprintf(" %d ", os.Getpid())) {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

func signalVariants(s syscall.Signal) int {
	p := variantPids()
	for _, p := range p {
		_ = syscall.Kill(p, s)
	}
	return len(p)
}

// viewers plays the channel as several lines; the returned func ends them and
// returns what each got.
func viewers(t *testing.T, r *lbRig, lines ...uint64) func() map[uint64][]timedChunk {
	ctx, stop := context.WithCancel(context.Background())
	got := map[uint64][]timedChunk{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, l := range lines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := watchCard(ctx, t, r, l, nil)
			mu.Lock()
			got[l] = c
			mu.Unlock()
		}()
	}
	t.Cleanup(stop)
	return func() map[uint64][]timedChunk {
		stop()
		wg.Wait()
		return got
	}
}

func showCard(t *testing.T, r *lbRig, seconds int, lines ...uint64) {
	t.Helper()
	if !r.m.hub.Send(r.id, uplink.Message{Type: uplink.MsgCards, Cards: &uplink.Cards{Pictures: map[string][]byte{"p": cardPNG(t)},
		Shows: []uplink.CardShow{{ID: 1, Channel: testNum, Lines: lines, Picture: "p", Position: "bottom", Seconds: seconds}}}}) {
		t.Fatal("cards message not sent")
	}
}

// insideCard waits until a viewer reads the variant.
func insideCard(t *testing.T, r *lbRig) (job *cardJob) {
	t.Helper()
	waitUntil(t, "a viewer sees the card", 30*time.Second, func() bool {
		if res := cardResults(r); len(res) > 0 && res[0].Reason == card.Slow {
			t.Skipf("this computer is too slow for a card now: %+v", res)
		} else if len(res) > 0 {
			t.Fatalf("nobody saw the card: %+v", res)
		}
		r.a.cards.mu.Lock()
		defer r.a.cards.mu.Unlock()
		job = r.a.cards.jobs["demo"]
		return job != nil && job.inside.Load() > 0
	})
	return job
}

func cardResults(r *lbRig) []uplink.CardResult { return r.a.cards.report().Results }

// way is what a viewer's stream was like.
type way struct {
	pictures, ccErrors, dtsBack, ptsTwice, pcrBack int
	picture, sound                                 time.Duration // the longest pause since from
	pictureAt                                      time.Duration // after from
	end                                            time.Time     // the last packet
	all                                            []byte
}

func wayOf(c []timedChunk, from, to time.Time) way {
	var w way
	longest := func(u []unit) (d time.Duration, at time.Duration) {
		for i := 1; i < len(u); i++ {
			if g := min(u[i].at.Sub(u[i-1].at), to.Sub(u[i-1].at)); g > d && u[i].at.After(from) {
				d, at = g, u[i-1].at.Sub(from)
			}
		}
		return d, at
	}
	v, cc, all := unitsOf(c, norm.OutFirstPID)
	a, _, _ := unitsOf(c, norm.OutFirstPID+1)
	w.pictures, w.ccErrors, w.all = len(v), cc, all
	w.picture, w.pictureAt = longest(v)
	w.sound, _ = longest(a)
	if len(c) > 0 {
		w.end = c[len(c)-1].at
	}
	dts, pcr, seen := int64(-1), int64(-1), map[int64]bool{}
	for p := all; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
		q := p[:ts.PacketSize]
		if c, ok := ts.PCR(q); ok {
			if pcr >= 0 && ts.Diff(c, pcr) < 0 {
				w.pcrBack++
			}
			pcr = c
		}
		if ts.PID(q) == norm.OutFirstPID && ts.PUSI(q) {
			if pts, d, ok := ts.PESTimes(q); ok {
				if dts >= 0 && ts.Diff(d, dts) <= 0 {
					w.dtsBack++
				}
				if seen[pts] {
					w.ptsTwice++
				}
				seen[pts], dts = true, d
			}
		}
	}
	return w
}

// lastPicture is when the newest picture came.
func lastPicture(c []timedChunk) time.Time {
	u, _, _ := unitsOf(c, norm.OutFirstPID)
	return u[len(u)-1].at
}

func (w way) String() string {
	return fmt.Sprintf("%d pictures, longest pause of the picture %v (%v in), of the sound %v; %d continuity errors, DTS back %d times, PCR %d times, %d PTS twice",
		w.pictures, w.picture.Round(time.Millisecond), w.pictureAt.Round(time.Millisecond), w.sound.Round(time.Millisecond), w.ccErrors, w.dtsBack, w.pcrBack, w.ptsTwice)
}

// check says what the viewer with the card noticed that the one without did not.
func (w way) check(t *testing.T, plain way) {
	t.Helper()
	t.Logf("with the card: %v", w)
	t.Logf("without:       %v", plain)
	if w.picture > max(mostPicture, plain.picture+mostSound) {
		t.Errorf("the picture paused for %v", w.picture)
	}
	if w.sound > plain.sound+mostSound {
		t.Errorf("the sound paused for %v, %v without the card", w.sound, plain.sound)
	}
	if w.ccErrors > plain.ccErrors || w.dtsBack > plain.dtsBack || w.pcrBack > plain.pcrBack || w.ptsTwice > plain.ptsTwice {
		t.Error("the stream is out of order")
	}
}

// decodes checks that FFmpeg reads and decodes the stream without a word.
func (w way) decodes(t *testing.T, more ...string) {
	t.Helper()
	all := w.all
	for i := len(all)/ts.PacketSize*ts.PacketSize - ts.PacketSize; i >= 0; i -= ts.PacketSize { // without the picture the test's end cut off
		if p := all[i : i+ts.PacketSize]; ts.PID(p) == norm.OutFirstPID && ts.PUSI(p) {
			all = all[:i]
			break
		}
	}
	f := filepath.Join(t.TempDir(), "got.ts")
	if err := os.WriteFile(f, all, 0o600); err != nil {
		t.Fatal(err)
	}
	// every picture as it is: none doubled or dropped, whatever lies between two
	args := append([]string{"-v", "error", "-i", f, "-map", "0:v:0", "-fps_mode", "passthrough", "-enc_time_base", "demux"}, more...)
	if o, _ := exec.Command(ffxtest.Runner(t).FFmpeg, append(args, "-f", "null", "-")...).CombinedOutput(); strings.TrimSpace(string(o)) != "" {
		t.Errorf("decoding: %.600s", o)
	}
}

// longCards skips what takes minutes or a quiet computer in all: the full
// set runs with IPTV_CARD_LONG=1 (docs/ci.md) after a change to the cards.
func longCards(t *testing.T) {
	t.Helper()
	if os.Getenv("IPTV_CARD_LONG") == "" {
		t.Skip("set IPTV_CARD_LONG=1")
	}
}

// TestCardFaults: something happens to a card's FFmpeg, or to the channel,
// while viewers see the card.
func TestCardFaults(t *testing.T) {
	h264 := cardSource(t, "h264 720p")
	pause := func(run, stand time.Duration) func() { // has FFmpeg run only that share of the time
		return func() {
			for range 400 {
				if signalVariants(syscall.SIGSTOP) == 0 {
					return
				}
				time.Sleep(stand)
				signalVariants(syscall.SIGCONT)
				time.Sleep(run)
			}
		}
	}
	for _, tc := range []struct {
		name   string
		do     func(t *testing.T, r *lbRig, s *switchSource)
		reason string        // of the card's end ("": it may come to its own)
		within time.Duration // the show is over
	}{
		{"nothing", func(*testing.T, *lbRig, *switchSource) {}, "", 30 * time.Second},
		{"FFmpeg dies", func(*testing.T, *lbRig, *switchSource) { signalVariants(syscall.SIGKILL) }, "ffmpeg", 3 * time.Second},
		{"FFmpeg stands still", func(*testing.T, *lbRig, *switchSource) { signalVariants(syscall.SIGSTOP) }, "slow", 3 * time.Second},
		{"FFmpeg becomes too slow", func(*testing.T, *lbRig, *switchSource) { go pause(3*time.Millisecond, 97*time.Millisecond)() }, "slow", 12 * time.Second},
		{"the picture's size changes", func(t *testing.T, _ *lbRig, s *switchSource) { s.set(cardSource(t, "h264 576p")) }, "", 12 * time.Second},
		{"the codec changes", func(t *testing.T, _ *lbRig, s *switchSource) { s.set(cardSource(t, "hevc 720p")) }, "", 12 * time.Second},
		{"the source goes", func(_ *testing.T, _ *lbRig, s *switchSource) { s.set(nil) }, "", 8 * time.Second},
		{"the source begins again", func(_ *testing.T, _ *lbRig, s *switchSource) { s.set(h264) }, "", 12 * time.Second},
		{"the channel stops", func(_ *testing.T, r *lbRig, _ *switchSource) { r.a.runningChannel("demo").Stop() }, "", 3 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			switch tc.name {
			case "FFmpeg dies", "FFmpeg stands still", "the codec changes", "the source goes":
			default:
				longCards(t)
			}
			cardSource(t, "h264 576p")
			cardSource(t, "hevc 720p")
			s := &switchSource{}
			s.set(h264)
			r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, 1)
			end := viewers(t, r, 1001, 1002)
			time.Sleep(3 * time.Second)
			t0 := time.Now()
			showCard(t, r, 10, 1001)
			job := insideCard(t, r)
			time.Sleep(1500 * time.Millisecond)
			at := time.Now()
			tc.do(t, r, s)
			select {
			case <-job.done:
			case <-time.After(tc.within):
				t.Errorf("the show still runs %v later", tc.within)
			}
			t.Logf("the show ended %v later: %+v", time.Since(at).Round(time.Millisecond), cardResults(r))
			if res := cardResults(r); tc.reason != "" && (len(res) != 1 || !strings.Contains(res[0].Reason, tc.reason)) {
				t.Errorf("results %+v, want the reason %q", res, tc.reason)
			}
			time.Sleep(4 * time.Second)
			signalVariants(syscall.SIGCONT)
			got := end()
			to := lastPicture(got[1002]) // what comes after it is no pause of the card's
			carded, plain := wayOf(got[1001], t0, to), wayOf(got[1002], t0, to)
			carded.check(t, plain)
			if tc.name == "nothing" || strings.HasPrefix(tc.name, "FFmpeg") {
				carded.decodes(t)
			}
		})
	}
}

// TestCardSlowFromTheStart: a server too slow for the card from its first
// picture on shows none, says so, and its viewers notice nothing.
func TestCardSlowFromTheStart(t *testing.T) {
	longCards(t)
	s := &switchSource{}
	s.set(cardSource(t, "h264 720p"))
	r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, 1)
	end := viewers(t, r, 1001, 1002)
	time.Sleep(3 * time.Second)
	t0 := time.Now()
	showCard(t, r, 10, 1001)
	go func() {
		time.Sleep(700 * time.Millisecond)
		for len(cardResults(r)) == 0 {
			signalVariants(syscall.SIGSTOP)
			time.Sleep(90 * time.Millisecond)
			signalVariants(syscall.SIGCONT)
			time.Sleep(4 * time.Millisecond)
		}
	}()
	waitUntil(t, "the result", 42*time.Second, func() bool { return len(cardResults(r)) > 0 })
	t.Logf("after %v: %+v", time.Since(t0).Round(time.Millisecond), cardResults(r))
	if res := cardResults(r)[0]; res.State != uplink.CardFailed || len(res.Lines) > 0 {
		t.Errorf("result %+v, want none seen and a failure", res)
	}
	got := end()
	to := lastPicture(got[1002])
	w, plain := wayOf(got[1001], t0, to), wayOf(got[1002], t0, to)
	w.check(t, plain)
	if w.picture > plain.picture+mostSound {
		t.Errorf("a card nobody saw paused the picture for %v", w.picture)
	}
}

// TestCardAndUpgrade: the agent is replaced in the middle of a card. Its
// viewers are handed over with all of the channel up to the cut, as without one.
func TestCardAndUpgrade(t *testing.T) {
	s := &switchSource{}
	s.set(cardSource(t, "h264 720p"))
	r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, 1)
	end := viewers(t, r, 1001, 1002)
	time.Sleep(3 * time.Second)
	t0 := time.Now()
	showCard(t, r, 20, 1001)
	insideCard(t, r)
	time.Sleep(2500 * time.Millisecond)
	f0 := time.Now()
	res, err := r.a.Freeze(Freezing{})
	took := time.Since(f0)
	if err != nil || len(res.Conns) != 2 {
		t.Fatalf("%d connections handed over, %v", len(res.Conns), err)
	}
	got := end()
	to := lastPicture(got[1002])
	w, plain := wayOf(got[1001], t0, to), wayOf(got[1002], t0, to)
	t.Logf("the hand-over took %v", took.Round(time.Millisecond))
	w.check(t, plain)
	w.decodes(t)
	// both stop at the same picture of the channel
	last := func(b []byte) (pts int64) {
		for p := b; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
			if ts.PID(p) == norm.OutFirstPID && ts.PUSI(p) {
				pts, _, _ = ts.PESTimes(p[:ts.PacketSize])
			}
		}
		return pts
	}
	if a, b := last(w.all), last(plain.all); a != b {
		t.Errorf("with the card the last picture has PTS %d, without %d", a, b)
	}
	waitUntil(t, "FFmpeg ends", 5*time.Second, func() bool { return len(variantPids()) == 0 })
}

// TestCardAndUpdateOverTLS: viewers over TLS stay with the process of before
// an update. One of them sees a card then: both go on with every picture of
// the channel, and the card ends.
func TestCardAndUpdateOverTLS(t *testing.T) {
	s := &switchSource{}
	s.set(cardSource(t, "h264 720p"))
	r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, 1)
	srv := httptest.NewTLSServer(r.a.Handler())
	t.Cleanup(srv.Close)
	watch := func(line uint64) *tsViewer {
		return watchWith(t, srv.Client(), fmt.Sprintf("%s/live/%d.ts?t=%s", srv.URL, testNum, r.m.token(r.id, line, testNum, "127.0.0.1")))
	}
	carded, plain := watch(1001), watch(1002)
	time.Sleep(3 * time.Second)
	showCard(t, r, 8, 1001)
	insideCard(t, r)
	time.Sleep(1500 * time.Millisecond)
	res, err := r.a.Freeze(everything)
	if err != nil || res.Kept != 2 {
		t.Fatalf("%d viewers kept, %v", res.Kept, err)
	}
	n := newLBRig(t, r.m, 77, uplink.Policy{})
	waitUntil(t, "the next one connected", 5*time.Second, connected(n))
	if err := n.a.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	r.a.HandedOver()
	stayed := make(chan bool, 1)
	go func() { stayed <- r.a.Stay(nil) }()
	waitUntil(t, "FFmpeg ends with the card", 10*time.Second, func() bool { return len(variantPids()) == 0 })
	time.Sleep(5 * time.Second)
	// the next process reads a source of its own here (newLBRig), so the
	// stream has a joint; it is the same one for both
	look := func(name string, v *tsViewer) (rep tstest.Report, longest int64) {
		if e := v.ended(); e != nil {
			t.Errorf("%s: the connection ended: %v", name, e)
		}
		rep, err := tstest.Check(v.bytes(), norm.OutFirstPID, 0x1B)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for i := 1; i < len(rep.DTS); i++ {
			longest = max(longest, rep.DTS[i]-rep.DTS[i-1])
		}
		t.Logf("%s: %d pictures over %d ms, longest step %d ms", name, len(rep.DTS), (rep.LastDTS-rep.FirstDTS)/90, longest/90)
		return rep, longest
	}
	a, stepA := look("with the card", carded)
	b, stepB := look("without", plain)
	if stepA != stepB {
		t.Errorf("with the card pictures are missing: a step of %d ms, %d ms without", stepA/90, stepB/90)
	}
	if d := a.LastDTS - b.LastDTS; d > 90*1000 || d < -90*1000 {
		t.Errorf("the viewers are %d ms apart", d/90)
	}
	if most := 8 * int64(90_000); b.LastDTS-b.FirstDTS < most {
		t.Errorf("only %d ms of the channel", (b.LastDTS-b.FirstDTS)/90)
	}
	srv.CloseClientConnections()
	select {
	case <-stayed:
	case <-time.After(10 * time.Second):
		t.Error("the old process does not end")
	}
}
