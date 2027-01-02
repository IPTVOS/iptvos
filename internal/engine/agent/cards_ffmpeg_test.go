package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// cardPNG is a card's picture for tests: a dark box with a light bar.
func cardPNG(t testing.TB) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 960, 160))
	for y := range 160 {
		for x := range 960 {
			c := color.NRGBA{16, 18, 24, 215}
			if y > 60 && y < 100 && x > 80 && x < 880 {
				c = color.NRGBA{255, 255, 255, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// timedChunk is what a viewer got and when.
type timedChunk struct {
	at time.Time
	b  []byte
}

// watchCard plays a channel as line until ctx ends and returns what came, with
// the time of every read; first is closed at the first byte.
func watchCard(ctx context.Context, t *testing.T, r *lbRig, line uint64, first chan<- time.Time) []timedChunk {
	return watchChannel(ctx, t, r, testNum, line, first, nil)
}

// watchChannel is watchCard for a channel; before every read wait may take its time.
func watchChannel(ctx context.Context, t *testing.T, r *lbRig, num, line uint64, first chan<- time.Time, wait func()) []timedChunk {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/live/%d.ts?t=%s", r.srv.URL, num, r.m.token(r.id, line, num, "127.0.0.1")), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Errorf("line %d: %v", line, err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("line %d: %d", line, resp.StatusCode)
		return nil
	}
	var out []timedChunk
	b := make([]byte, 256<<10)
	for {
		if wait != nil {
			wait()
		}
		n, err := resp.Body.Read(b)
		if n > 0 {
			if first != nil {
				first <- time.Now()
				first = nil
			}
			out = append(out, timedChunk{time.Now(), bytes.Clone(b[:n])})
		}
		if err != nil {
			return out
		}
	}
}

// watchHLS plays a channel's HLS output as line until ctx ends: every
// segment of its playlist once, in order.
func watchHLS(ctx context.Context, t *testing.T, r *lbRig, line uint64) (segs map[string][]byte, order []string) {
	segs, order, _ = watchHLSTimed(ctx, t, r, line)
	return segs, order
}

// watchHLSTimed also tells how long the slowest segment took.
func watchHLSTimed(ctx context.Context, t *testing.T, r *lbRig, line uint64) (segs map[string][]byte, order []string, slowest time.Duration) {
	get := func(u string) ([]byte, int) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, 0
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return b, resp.StatusCode
	}
	base := r.srv.URL + "/live/"
	master, code := get(base + "101.m3u8?t=" + r.m.token(r.id, line, testNum, "127.0.0.1"))
	if code != 200 {
		t.Errorf("line %d: master playlist %d", line, code)
		return nil, nil, 0
	}
	lines := strings.Fields(string(master))
	media := base + lines[len(lines)-1]
	segs = map[string][]byte{}
	for ctx.Err() == nil {
		pl, code := get(media)
		if code == 200 {
			for _, l := range strings.Split(string(pl), "\n") {
				name, _, _ := strings.Cut(l, "?")
				if l == "" || strings.HasPrefix(l, "#") || segs[name] != nil {
					continue
				}
				t0 := time.Now()
				if b, code := get(base + "101/" + l); code == 200 {
					segs[name] = b
					order = append(order, name)
					slowest = max(slowest, time.Since(t0))
				} else if ctx.Err() == nil {
					t.Errorf("line %d: segment %s: %d", line, name, code)
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
	return segs, order, slowest
}

// unit is one PES packet a viewer got: a picture or a frame of sound.
type unit struct {
	pts int64
	at  time.Time
	sum [32]byte
}

// unitsOf lists the PES packets of pid in the order they came, and counts the
// continuity errors of every PID.
func unitsOf(chunks []timedChunk, pid uint16) (units []unit, ccErrors int, all []byte) {
	cc := map[uint16]uint8{}
	var rest, cur []byte
	flush := func() {
		if len(units) > 0 && cur != nil {
			units[len(units)-1].sum = sha256.Sum256(cur)
		}
		cur = nil
	}
	for _, c := range chunks {
		rest = append(rest, c.b...)
		all = append(all, c.b...)
		for len(rest) >= ts.PacketSize {
			p := rest[:ts.PacketSize]
			rest = rest[ts.PacketSize:]
			id := ts.PID(p)
			if ts.HasPayload(p) && id != 0x1FFF {
				if last, ok := cc[id]; ok && ts.CC(p) != (last+1)&0x0F {
					ccErrors++
				}
				cc[id] = ts.CC(p)
			} else if last, ok := cc[id]; ok && ts.CC(p) != last {
				ccErrors++
			}
			if id != pid || !ts.HasPayload(p) {
				continue
			}
			if ts.PUSI(p) {
				flush()
				pts, _, _ := ts.PESTimes(p)
				units = append(units, unit{pts: pts, at: c.at})
				cur = []byte{}
			}
			if cur != nil {
				cur = append(cur, ts.Payload(p)...)
			}
		}
	}
	flush()
	return units, ccErrors, all
}

// TestCardOverTheChannel shows a card to one of two viewers of a real H.264
// channel and checks what the design promises: the other viewer gets the
// channel untouched, the one with the card gets every picture and every frame
// of sound once and in order, without a continuity error and without a
// decoding error, and is back on the channel's own bytes afterwards. It logs
// the pause of picture and sound at both joints, the variant's delay and
// processor time, and how fast a channel starts during a card.
func TestCardOverTheChannel(t *testing.T) {
	const closed, open = ":open-gop=0", ":open-gop=1"
	h264 := []string{"-b:v", "2500k", "-bf", "2", "-x264-params", "scenecut=0" + closed}
	hevc := func(gop string) []string {
		return []string{"-b:v", "2000k", "-x265-params", "log-level=error:bframes=2:repeat-headers=1:scenecut=0" + gop}
	}
	t.Run("h264", func(t *testing.T) { cardOverTheChannel(t, 0, 0, "libx264", 720, h264...) })
	longCards(t)
	// viewers three seconds behind the channel's newest packets (the start buffer)
	t.Run("h264-start-buffer", func(t *testing.T) { cardOverTheChannel(t, channel.StartAuto, 0, "libx264", 720, h264...) })
	// pictures after a keyframe that are shown before it: those at the first
	// joint are lost, at the second none comes twice
	t.Run("h264-open-gop", func(t *testing.T) {
		cardOverTheChannel(t, 0, 2, "libx264", 720, "-b:v", "2500k", "-bf", "2", "-x264-params", "scenecut=0"+open)
	})
	t.Run("hevc", func(t *testing.T) { cardOverTheChannel(t, 0, 0, "libx265", 720, hevc(closed)...) })
	t.Run("hevc-open-gop", func(t *testing.T) { cardOverTheChannel(t, 0, 2, "libx265", 720, hevc(open)...) })
	t.Run("h264-1080p", func(t *testing.T) { cardOverTheChannel(t, 0, 0, "libx264", 1080, "-b:v", "5000k", "-bf", "2") })
}

// cardRig is an agent with one channel that plays srcFile, linked to a test
// Main, on a server with that many cores.
func cardRig(t *testing.T, ff *ffx.Runner, srcFile string, startBuffer, cores int) *lbRig {
	t.Helper()
	src, err := os.ReadFile(srcFile)
	if err != nil {
		t.Fatal(err)
	}
	return cardRigOf(t, ff, pacedFile(src, 40*time.Second), channel.Config{Options: channel.Options{StartBuffer: startBuffer}}, cores, 1)
}

// cardRigOf is cardRig with any source, and that many channels of it (testNum
// and the numbers after it).
func cardRigOf(t *testing.T, ff *ffx.Runner, src http.Handler, c channel.Config, cores, channels int) *lbRig {
	t.Helper()
	srv := httptest.NewServer(src)
	t.Cleanup(srv.Close)

	ctx := context.Background()
	m := newTestMain(t)
	state := t.TempDir()
	id, err := uplink.Enroll(ctx, m.enrollS.URL, m.enroll.NewCode(7), state)
	if err != nil {
		t.Fatal(err)
	}
	var list []channel.Config
	for i := range channels {
		c := c
		c.ID, c.Num, c.Sources = "demo", testNum+uint64(i), []source.Spec{{URL: srv.URL}}
		if i > 0 {
			c.ID += fmt.Sprint(i)
		}
		list = append(list, c)
	}
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, Channels: list}, channel.Timing{}, nil)
	a.ff.FFmpeg, a.ff.Dir = ff.FFmpeg, t.TempDir()
	a.cards.minWatch, a.cards.filesLinger = 2*time.Second, 9*time.Second
	a.cards.cores, a.cards.busyCPU = cores, 1000 // whatever else the computer does
	lb, err := a.EnableLB(LBOptions{Identity: id, CertDir: state + "/play", PlayNames: []string{"play.test"},
		ReportEvery: 100 * time.Millisecond, Tick: 20 * time.Millisecond, Version: "cards"})
	if err != nil {
		t.Fatal(err)
	}
	lctx, cancel := context.WithCancel(ctx)
	hs := httptest.NewServer(a.Handler())
	t.Cleanup(func() { cancel(); hs.Close(); a.Close() })
	go lb.Run(lctx)
	r := &lbRig{m: m, a: a, lb: lb, srv: hs, id: 7}
	waitUntil(t, "connected", 5*time.Second, connected(r))
	waitUntil(t, "ffmpeg found", 5*time.Second, func() bool { return a.cards.report().Can })
	return r
}

// cardOverTheChannel: startBuffer is the channel's (channel.Options); lost is
// how many pictures may be missing where the card begins.
// On a busy computer a card ends early, or nobody is let in; that is as it
// should be, so it is tried again then, and its viewers must have noticed
// nothing.
func cardOverTheChannel(t *testing.T, startBuffer, lost int, codec string, height int, enc ...string) {
	for _, try := range []string{"first", "second"} {
		slow := false
		t.Run(try, func(t *testing.T) { slow = cardJoints(t, startBuffer, lost, codec, height, enc...) })
		if !slow {
			return
		}
	}
	t.Skip("this computer is too slow for a card now")
}

func cardJoints(t *testing.T, startBuffer, lost int, codec string, height int, enc ...string) (slow bool) {
	ff := ffxtest.Runner(t)
	work := t.TempDir()
	srcFile := filepath.Join(work, "source.ts")
	ffxtest.Source(t, ff, srcFile, 40, height*16/9, height, codec, "aac", enc...)
	r := cardRig(t, ff, srcFile, startBuffer, 16)
	a, m, ctx := r.a, r.m, context.Background()
	const carded, plain = 1001, 1002
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	var wg sync.WaitGroup
	got := map[uint64][]timedChunk{}
	var gotMu sync.Mutex
	for _, line := range []uint64{carded, plain} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := watchCard(wctx, t, r, line, nil)
			gotMu.Lock()
			got[line] = c
			gotMu.Unlock()
		}()
	}
	const hlsCarded, hlsPlain = 1003, 1004
	type hlsGot struct {
		segs  map[string][]byte
		order []string
	}
	hlsOf := map[uint64]hlsGot{}
	for _, line := range []uint64{hlsCarded, hlsPlain} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			segs, order := watchHLS(wctx, t, r, line)
			gotMu.Lock()
			hlsOf[line] = hlsGot{segs, order}
			gotMu.Unlock()
		}()
	}
	// a channel start before any card, for comparison
	startOf := func(line uint64) time.Duration {
		c, end := context.WithTimeout(ctx, 10*time.Second)
		defer end()
		first := make(chan time.Time, 1)
		t0 := time.Now()
		go watchCard(c, t, r, line, first)
		select {
		case at := <-first:
			return at.Sub(t0)
		case <-c.Done():
			t.Fatal("a viewer got nothing")
			return 0
		}
	}
	time.Sleep(3 * time.Second)
	var before []time.Duration
	for i := range 7 {
		before = append(before, startOf(uint64(2000+i)))
	}
	shown := time.Now()
	if !m.hub.Send(r.id, uplink.Message{Type: uplink.MsgCards, Cards: &uplink.Cards{Pictures: map[string][]byte{"p": cardPNG(t)},
		Shows: []uplink.CardShow{{ID: 1, Channel: testNum, Lines: []uint64{carded, 3000, hlsCarded}, Picture: "p", Position: "bottom", Seconds: 5}}}}) {
		t.Fatal("cards message not sent")
	}
	waitUntil(t, "the card shows", 10*time.Second, func() bool {
		if res := a.cards.report().Results; len(res) > 0 && res[0].Reason != card.Slow {
			t.Fatalf("the card does not show: %+v", res)
		}
		return a.cards.active.Load() == 1 || len(a.cards.report().Results) > 0
	})
	time.Sleep(time.Second)
	var during []time.Duration
	for _, line := range []uint64{2010, 3000, 2011, 2012, 2013} { // 3000 is named in the show and starts during it
		during = append(during, startOf(line))
	}
	var res uplink.CardResult
	waitUntil(t, "the show's result", 60*time.Second, func() bool {
		for _, x := range a.cards.report().Results {
			if x.ID == 1 {
				res = x
				return true
			}
		}
		return false
	})
	if slow = res.Reason == card.Slow || res.State == uplink.CardShown && !slices.Contains(res.Lines, carded); slow {
		time.Sleep(3 * time.Second)
		stop()
		wg.Wait()
		t.Logf("result %+v", res)
		to := lastPicture(got[plain])
		wayOf(got[carded], shown, to).check(t, wayOf(got[plain], shown, to))
		return slow
	}
	if res.State != uplink.CardShown || !slices.Equal(res.Lines, []uint64{carded, hlsCarded}) {
		t.Fatalf("result %+v", res)
	}
	time.Sleep(3 * time.Second)
	if n := a.ff.Procs(); n != 0 {
		t.Fatalf("%d FFmpeg still run after the card", n)
	}
	stop()
	wg.Wait()

	const video, audio = norm.OutFirstPID, norm.OutFirstPID + 1
	cv, cErr, cAll := unitsOf(got[carded], video)
	pv, pErr, _ := unitsOf(got[plain], video)
	ca, _, _ := unitsOf(got[carded], audio)
	pa, _, _ := unitsOf(got[plain], audio)
	if cErr != 0 || pErr != 0 {
		t.Errorf("continuity errors: %d with the card, %d without", cErr, pErr)
	}
	// the same pictures and the same sound, once each (a variant sends its
	// pictures in the order they are shown, the channel in the order they are
	// decoded: both are put in the order of their PTS)
	same := func(what string, got, want []unit, must bool, least int) (changed map[int64]bool) {
		t.Helper()
		changed = map[int64]bool{}
		byPTS := func(u []unit) []unit {
			u = append([]unit(nil), u[:len(u)-1]...) // the last one may be cut off
			slices.SortStableFunc(u, func(a, b unit) int { return int(ts.Diff(a.pts, b.pts)) })
			return u
		}
		a, b := byPTS(got), byPTS(want)
		// the part both have: without the first and last second of either
		lo, hi := a[0].pts, a[len(a)-1].pts
		if ts.Diff(b[0].pts, lo) > 0 {
			lo = b[0].pts
		}
		if ts.Diff(b[len(b)-1].pts, hi) < 0 {
			hi = b[len(b)-1].pts
		}
		lo, hi = ts.Add(lo, ts.ClockHz), ts.Add(hi, -ts.ClockHz)
		cut := func(u []unit) []unit {
			return slices.DeleteFunc(u, func(x unit) bool { return ts.Diff(x.pts, lo) < 0 || ts.Diff(x.pts, hi) > 0 })
		}
		a, b = cut(a), cut(b)
		if d := len(b) - len(a); !must && d > 0 && d <= lost { // left out where the card begins
			have := map[int64]bool{}
			for _, u := range a {
				have[u.pts] = true
			}
			b = slices.DeleteFunc(b, func(u unit) bool { return !have[u.pts] })
			t.Logf("%d pictures are missing where the card begins", d)
		}
		if len(a) != len(b) || len(a) < least {
			t.Fatalf("%s: %d with the card, %d in the channel over the same time", what, len(a), len(b))
		}
		for i := range a {
			if a[i].pts != b[i].pts {
				t.Fatalf("%s %d: PTS %d, the channel has %d there: something is missing or twice", what, i, a[i].pts, b[i].pts)
			}
			if a[i].sum != b[i].sum {
				if must {
					t.Fatalf("%s %d differs from the channel's", what, i)
				}
				changed[a[i].pts] = true
			}
		}
		return changed
	}
	same("sound", ca, pa, true, 15)
	ch := same("picture", cv, pv, false, 200)
	if len(ch) < 100 || len(ch) > 250 { // 5 s of 25 pictures, up to the next keyframe (2 s) more
		t.Fatalf("%d pictures carry the card, want about 125 to 175", len(ch))
	}
	// they are one run, and the pause at its ends: how long no picture came
	first, last := -1, -1
	for i, u := range cv {
		if ch[u.pts] {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if last-first+1 != len(ch) {
		t.Fatalf("the card's %d pictures are spread over %d", len(ch), last-first+1)
	}
	gap := func(i int) time.Duration { return cv[i].at.Sub(cv[i-1].at) }
	usual := time.Duration(0)
	for i := 1; i < first; i++ {
		usual = max(usual, gap(i))
	}
	in, out := gap(first), gap(last+1)
	// the sound beside them: the longest pause between two packets in the second around a joint
	soundGap := func(from, to time.Time) (d time.Duration) {
		for i := 1; i < len(ca); i++ {
			if ca[i].at.After(from) && ca[i-1].at.Before(to) {
				d = max(d, ca[i].at.Sub(ca[i-1].at))
			}
		}
		return d
	}
	around := func(i int) time.Duration {
		return soundGap(cv[i-1].at.Add(-100*time.Millisecond), cv[i].at.Add(100*time.Millisecond))
	}
	soundUsual, soundIn, soundOut := soundGap(cv[0].at, cv[first-5].at), around(first), around(last+1)
	// decoding: no error in what the carded viewer got
	for i := len(cAll) - ts.PacketSize; i >= 0; i -= ts.PacketSize { // without the picture the test's end cut off
		if p := cAll[i : i+ts.PacketSize]; ts.PID(p) == video && ts.PUSI(p) {
			cAll = cAll[:i]
			break
		}
	}
	rec := filepath.Join(work, "carded.ts")
	if err := os.WriteFile(rec, cAll, 0o600); err != nil {
		t.Fatal(err)
	}
	// decoding errors but for one: a keyframe of an open GOP lets go of pictures
	// before it (mmco) that the viewer, coming from the variant, never had
	decode := func(file string) string {
		out, _ := exec.Command(ff.FFmpeg, "-v", "error", "-i", file, "-f", "null", "-").CombinedOutput()
		return strings.Join(slices.DeleteFunc(strings.Split(strings.TrimSpace(string(out)), "\n"), func(l string) bool {
			return l == "" || lost > 0 && strings.Contains(l, "mmco: unref short failure")
		}), "\n")
	}
	if s := decode(rec); s != "" {
		t.Errorf("decoding what the carded viewer got:\n%s", s)
	}
	if dir := os.Getenv("IPTV_CARD_EVIDENCE"); dir != "" { // a picture of the card, to look at
		mid := float64(ts.Diff(cv[(first+last)/2].pts, cv[0].pts)) / ts.ClockHz
		_ = exec.Command(ff.FFmpeg, "-y", "-v", "error", "-i", rec, "-ss", fmt.Sprintf("%.2f", mid), "-frames:v", "1", filepath.Join(dir, fmt.Sprintf("card-%s-%d.png", codec, height))).Run()
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("carded-%s-%d.ts", codec, height)), cAll, 0o644)
	}
	// HLS: the same playlist for both; the segments inside the show carry the card
	hc, hp := hlsOf[hlsCarded], hlsOf[hlsPlain]
	var hlsAll []byte
	hlsCards := 0
	for _, name := range hc.order {
		b := hc.segs[name]
		hlsAll = append(hlsAll, b...)
		plain, ok := hp.segs[name]
		if !ok || bytes.Equal(b, plain) {
			continue
		}
		hlsCards++
		sv, sErr, _ := unitsOf([]timedChunk{{b: b}}, video)
		ov, _, _ := unitsOf([]timedChunk{{b: plain}}, video)
		sa, _, _ := unitsOf([]timedChunk{{b: b}}, audio)
		oa, _, _ := unitsOf([]timedChunk{{b: plain}}, audio)
		if sErr != 0 {
			t.Errorf("HLS segment %s with the card: %d continuity errors", name, sErr)
		}
		if len(sa) != len(oa) || lost == 0 && len(sv) != len(ov) {
			t.Fatalf("HLS segment %s: %d pictures and %d sound packets with the card, %d and %d without", name, len(sv), len(sa), len(ov), len(oa))
		}
		for i := range sa {
			if sa[i].pts != oa[i].pts || sa[i].sum != oa[i].sum {
				t.Fatalf("HLS segment %s: sound packet %d differs", name, i)
			}
		}
		pts := map[int64]int{}
		for _, u := range ov {
			pts[u.pts]++
		}
		for _, u := range sv {
			pts[u.pts]--
		}
		missing, more := 0, 0 // with an open GOP a segment ends with the pictures the channel sends after the next keyframe
		for _, n := range pts {
			missing, more = missing+max(n, 0), more+max(-n, 0)
		}
		if missing > lost || more > lost {
			t.Fatalf("HLS segment %s: %d pictures are missing, %d are not the channel's", name, missing, more)
		}
	}
	if hlsCards < 1 || hlsCards > 4 {
		t.Errorf("%d HLS segments of %d carry the card", hlsCards, len(hc.order))
	}
	hrec := filepath.Join(work, "hls.ts")
	_ = os.WriteFile(hrec, hlsAll, 0o600)
	if s := decode(hrec); s != "" {
		if lost == 0 {
			t.Errorf("decoding what the carded HLS viewer got:\n%s", s)
		}
		t.Logf("HLS with an open GOP, decoding: %s", s)
	}
	t.Logf("HLS: %d of %d segments carry the card", hlsCards, len(hc.order))
	med := func(d []time.Duration) time.Duration {
		s := append([]time.Duration(nil), d...)
		for i := range s {
			for j := i + 1; j < len(s); j++ {
				if s[j] < s[i] {
					s[i], s[j] = s[j], s[i]
				}
			}
		}
		return s[len(s)/2]
	}
	t.Logf("card on %d pictures (%.1f s); no picture for %v where it begins and %v where it ends (longest pause before it: %v); "+
		"no sound for %v and %v (before it: %v); the variant was at most %d ms behind the channel; processor time %d ms; "+
		"a channel start took %v before the card and %v during it (medians of 7 and 5)",
		len(ch), float64(len(ch))/25, in.Round(time.Millisecond), out.Round(time.Millisecond), usual.Round(time.Millisecond),
		soundIn.Round(time.Millisecond), soundOut.Round(time.Millisecond), soundUsual.Round(time.Millisecond),
		res.LateMs, res.CPUMs, med(before).Round(time.Millisecond), med(during).Round(time.Millisecond))
	if in > mostPicture || out > usual+mostSound {
		t.Errorf("a joint paused the picture for %v and %v", in, out)
	}
	if max(soundIn, soundOut) > soundUsual+mostSound {
		t.Errorf("a joint paused the sound for %v and %v", soundIn, soundOut)
	}
	if w := wayOf(got[carded], time.Now(), time.Now()); w.dtsBack > 0 || w.pcrBack > 0 || w.ptsTwice > 0 {
		t.Errorf("times out of order: %v", w)
	}
	if d := med(during) - med(before); d > 300*time.Millisecond {
		t.Errorf("a channel start during a card took %v longer", d)
	}
	return false
}

// TestCardBeforeTheChannel: a channel no variant can be made of is answered
// "unfit"; with a clip ready a viewer whose address names it gets the card
// first and the channel behind it as one stream: no continuity error, every
// clock and timestamp after the one before, no decoding error.
func TestCardBeforeTheChannel(t *testing.T) {
	for _, tc := range []struct {
		name, video, audio, reason string
		cores                      int
		enc                        []string
	}{
		{"mpeg2", "mpeg2video", "mp2", "codec", 16, []string{"-b:v", "4000k"}},
		{"hevc on a small server", "libx265", "aac", "weak", 4, []string{"-x265-params", "log-level=error:repeat-headers=1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.cores == 4 {
				longCards(t)
			}
			ff := ffxtest.Runner(t)
			srcFile := filepath.Join(t.TempDir(), "source.ts")
			ffxtest.Source(t, ff, srcFile, 30, 1280, 720, tc.video, tc.audio, tc.enc...)
			r := cardRig(t, ff, srcFile, 0, tc.cores)
			ctx, stop := context.WithTimeout(context.Background(), 25*time.Second)
			defer stop()
			first := make(chan time.Time, 1)
			go watchCard(ctx, t, r, 1001, first)
			<-first
			ask := func(shows ...uplink.CardShow) {
				r.m.hub.Send(r.id, uplink.Message{Type: uplink.MsgCards, Cards: &uplink.Cards{Pictures: map[string][]byte{"ab12": cardPNG(t)},
					Shows: shows, Clips: []uplink.CardClip{{Channel: testNum, Picture: "ab12"}, {Channel: testNum, Picture: "../x"}}}})
			}
			ask(uplink.CardShow{ID: 1, Channel: testNum, Lines: []uint64{1001}, Picture: "ab12", Position: "bottom", Seconds: 5})
			waitUntil(t, "unfit", 10*time.Second, func() bool {
				res := r.a.cards.report().Results
				return len(res) == 1 && res[0].State == uplink.CardUnfit && res[0].Reason == tc.reason
			})
			t0 := time.Now()
			waitUntil(t, "the clip", 20*time.Second, func() bool {
				ask()
				return slices.Equal(r.a.cards.report().Clips, []uplink.CardClip{{Channel: testNum, Picture: "ab12"}})
			})
			t.Logf("the clip was ready after %v, %d KB", time.Since(t0).Round(time.Millisecond), r.a.cards.clipFor("demo", "ab12").Size()>>10)
			get := func(line uint64, more string, d time.Duration) (wait time.Duration, got []timedChunk) {
				c, end := context.WithTimeout(ctx, d)
				defer end()
				t0 := time.Now()
				req, _ := http.NewRequestWithContext(c, http.MethodGet, r.srv.URL+"/live/101.ts?t="+r.m.token(r.id, line, testNum, "127.0.0.1")+more, nil)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				b := make([]byte, 256<<10)
				for {
					n, err := resp.Body.Read(b)
					if n > 0 {
						if got == nil {
							wait = time.Since(t0)
						}
						got = append(got, timedChunk{time.Now(), bytes.Clone(b[:n])})
					}
					if err != nil {
						return wait, got
					}
				}
			}
			plainWait, plain := get(1002, "&card=none", 2*time.Second)
			wait, got := get(1003, "&card=ab12", 3*time.Second)
			const video, audio = norm.OutFirstPID, norm.OutFirstPID + 1
			pv, _, _ := unitsOf(plain, video)
			cv, ccErr, all := unitsOf(got, video)
			ca, _, _ := unitsOf(got, audio)
			if ccErr != 0 {
				t.Errorf("%d continuity errors", ccErr)
			}
			if extra := len(cv) - len(pv); extra < 7*25-5 {
				t.Fatalf("%d pictures with the clip, %d without", len(cv), len(pv))
			}
			// from the clip into the channel: no step but that of a picture and of a frame of sound
			step := func(u []unit) (worst int64) {
				u = slices.Clone(u[:len(u)-1])
				slices.SortStableFunc(u, func(a, b unit) int { return int(ts.Diff(a.pts, b.pts)) })
				for i := 1; i < len(u); i++ {
					worst = max(worst, ts.Diff(u[i].pts, u[i-1].pts))
				}
				return worst
			}
			if v, a := step(cv), step(ca); v > 5*3600 || a > ts.ClockHz { // the clip ends at the DTS of the keyframe: as many pictures before it as the channel reorders
				t.Errorf("steps of %d ms in the picture and %d ms in the sound", v/90, a/90)
			} else {
				t.Logf("longest step between two pictures %d ms, between two packets of sound %d ms; first bytes after %v with the clip, %v without", v/90, a/90, wait.Round(time.Millisecond), plainWait.Round(time.Millisecond))
			}
			last := int64(-1)
			for p := all; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
				if c, ok := ts.PCR(p[:ts.PacketSize]); ok {
					if last >= 0 && (ts.Diff(c, last) < 0 || ts.Diff(c, last) > ts.ClockHz) {
						t.Fatalf("the clock steps by %d ms", ts.Diff(c, last)/90)
					}
					last = c
				}
			}
			rec := filepath.Join(t.TempDir(), "clip.ts")
			if err := os.WriteFile(rec, all, 0o600); err != nil {
				t.Fatal(err)
			}
			if dir := os.Getenv("IPTV_CARD_EVIDENCE"); dir != "" {
				_ = os.WriteFile(filepath.Join(dir, "clip-"+tc.video+".ts"), all, 0o644)
				_ = exec.Command(ff.FFmpeg, "-y", "-v", "error", "-i", rec, "-ss", "3", "-frames:v", "1", filepath.Join(dir, "clip-"+tc.video+".png")).Run()
			}
			out, _ := exec.Command(ff.FFmpeg, "-v", "error", "-t", "8.5", "-i", rec, "-f", "null", "-").CombinedOutput()
			if s := strings.TrimSpace(string(out)); s != "" {
				t.Errorf("decoding:\n%s", s)
			}
		})
	}
}
