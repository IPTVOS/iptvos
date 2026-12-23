package agent

import (
	"bufio"
	"bytes"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// TestCatchupHoleWithFFmpeg is the evidence scenario of #31: a live
// H.264/AAC channel made by FFmpeg, in real time, whose source is away for
// 40 s in the middle. It checks the delayed HLS window (Minute Delay of 20 s)
// before, inside (while the hole lasts and after it ended) and after the
// hole, then the catch-up over the whole span as HLS (gap entries) and as
// one TS stream, both decoded by FFmpeg. It needs ffmpeg and ffprobe on the
// PATH (Docker image iptvos-go-ffmpeg:68) and runs about three minutes:
//
//	IPTV_FFMPEG_LOCAL=1 IPTV_EVIDENCE_DIR=/out go test -run CatchupHoleWithFFmpeg -v ./internal/engine/agent/
//
// With IPTV_EVIDENCE_DIR set the playlists, FFmpeg's output and a summary
// (summary.txt) are written there.
func TestCatchupHoleWithFFmpeg(t *testing.T) {
	if os.Getenv("IPTV_FFMPEG_LOCAL") != "1" {
		t.Skip("set IPTV_FFMPEG_LOCAL=1 (needs ffmpeg on the PATH)")
	}
	out := os.Getenv("IPTV_EVIDENCE_DIR")
	if out == "" {
		out = t.TempDir()
	}
	var sum strings.Builder
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		t.Log(line)
		sum.WriteString(line + "\n")
	}
	save := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(out, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { save("summary.txt", []byte(sum.String())) }()

	// the source: 200 s of a test pattern at a constant mux rate, so that
	// sending it by bytes is real time
	const (
		total     = 200 // s of source
		holeFrom  = 60 * time.Second
		holeTo    = 100 * time.Second
		runFor    = 160 * time.Second
		muxRate   = 1_500_000 // bit/s
		minuteDur = 20 * time.Second
	)
	dir := t.TempDir()
	genArgs := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", strconv.Itoa(total), "-c:v", "libx264", "-preset", "veryfast", "-g", "25", "-bf", "2", "-b:v", "1M", "-minrate", "1M", "-maxrate", "1M",
		"-bufsize", "1M", "-x264-params", "nal-hrd=cbr", "-c:a", "aac", "-b:a", "96k", "-muxrate", strconv.Itoa(muxRate), "-f", "mpegts", filepath.Join(dir, "src.ts")}
	if b, err := exec.Command("ffmpeg", genArgs...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, b)
	}
	src, err := os.ReadFile(filepath.Join(dir, "src.ts"))
	if err != nil {
		t.Fatal(err)
	}
	note("source: ffmpeg %s", strings.Join(genArgs[:len(genArgs)-1], " "))
	note("source: %d bytes, %d s, %d bit/s mux rate", len(src), total, muxRate)
	rate := float64(len(src)) / total // bytes per second
	var t0 time.Time
	var connMu sync.Mutex
	conns := 0
	srv0 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		el := time.Since(t0)
		if el >= holeFrom && el < holeTo {
			http.Error(w, "away", http.StatusServiceUnavailable)
			return
		}
		connMu.Lock()
		conns++
		connMu.Unlock()
		rc := http.NewResponseController(w)
		pos := int(el.Seconds()*rate) / 188 * 188 // the live position
		const step = 188 * 70
		next := time.Now()
		for pos < len(src) {
			if el := time.Since(t0); el >= holeFrom && el < holeTo {
				return // the source goes away
			}
			if _, err := w.Write(src[pos:min(pos+step, len(src))]); err != nil {
				return
			}
			rc.Flush()
			pos += step
			next = next.Add(time.Duration(float64(step) / rate * float64(time.Second)))
			time.Sleep(time.Until(next))
		}
	}))
	defer srv0.Close()

	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, Channels: []channel.Config{{ID: "ch", Sources: []source.Spec{{URL: srv0.URL}},
		Settings: record.Settings{Record: true, TimeshiftDays: 1, MinuteDelay: 1}}}}, channel.Timing{}, nil)
	a.RecordTuning = RecordTuning{Minute: minuteDur, Options: record.Options{ChunkSpan: 30 * time.Second,
		Disk: record.DiskOptions{Usage: func(string) (record.Usage, error) { return record.Usage{Total: 1 << 40, Free: 1 << 39}, nil }}}}
	t0 = time.Now()
	if err := a.StartRecording(RecordConfig{Dir: filepath.Join(dir, "rec"), Node: "n"}); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	note("recording: chunks of 30 s, Minute Delay 1 \"minute\" = %v, the source away from %v to %v", minuteDur, holeFrom, holeTo)

	// the delayed HLS window during the run
	type shot struct {
		at   time.Duration
		code int
		pl   []byte
	}
	var shots []shot
	for _, at := range []time.Duration{50 * time.Second, 70 * time.Second, 85 * time.Second, 95 * time.Second, 105 * time.Second,
		112 * time.Second, 118 * time.Second, 125 * time.Second, 140 * time.Second, 155 * time.Second} {
		time.Sleep(time.Until(t0.Add(at)))
		resp, body := fetch(t, srv.URL+"/live/ch/delay.m3u8")
		shots = append(shots, shot{at: at, code: resp.StatusCode, pl: body})
		save(fmt.Sprintf("delay-%03ds.m3u8", int(at.Seconds())), body)
	}
	time.Sleep(time.Until(t0.Add(runFor)))
	arch := a.recr().archive("ch")
	st := arch.Status()
	a.recr().close()
	note("recorded: %d chunks, %.1f MB, holes %+v", st.Chunks, float64(st.Bytes)/(1<<20), st.Holes)
	connMu.Lock()
	note("source connections: %d", conns)
	connMu.Unlock()

	seen := map[uint64]plEntry{}
	targets := map[int]bool{}
	note("\ndelayed HLS (now − 20 s):")
	for _, s := range shots {
		if s.code != http.StatusOK {
			t.Errorf("delay playlist at %v: %d %s", s.at, s.code, s.pl)
			note("  at %3.0f s: %d", s.at.Seconds(), s.code)
			continue
		}
		target, ents := parsePlaylist(t, s.pl)
		targets[target] = true
		gaps := 0
		for i, e := range ents {
			if e.gap {
				gaps++
			}
			lastOfHole := e.gap && (i == len(ents)-1 || !ents[i+1].gap)
			if x, ok := seen[e.seq]; ok && (x.gap != e.gap || (math.Abs(x.dur-e.dur) > 0.0005 && !lastOfHole && !x.lastOfHole)) {
				t.Errorf("at %v: entry %d changed from %+v to %+v", s.at, e.seq, x, e)
			}
			e.lastOfHole = lastOfHole
			seen[e.seq] = e
		}
		note("  at %3.0f s (position %3.0f s): 200, target %d s, media sequence %d, %d entries, %d gap entries", s.at.Seconds(),
			(s.at - minuteDur).Seconds(), target, ents[0].seq, len(ents), gaps)
	}
	if len(targets) != 1 {
		t.Errorf("the delay playlist's target changed: %v", targets)
	}

	// catch-up over the whole span, three minutes from the start (Unix seconds)
	start := t0.Truncate(time.Second)
	time.Sleep(time.Until(start.Add(3*time.Minute + time.Second))) // the span has ended: VOD
	base := srv.URL + "/timeshift/u/p/3/" + strconv.FormatInt(start.Unix(), 10) + "/ch"
	resp, pl := fetch(t, base+".m3u8")
	save("catchup.m3u8", pl)
	if resp.StatusCode != 200 || !bytes.Contains(pl, []byte("#EXT-X-ENDLIST")) {
		t.Fatalf("catch-up playlist: %d\n%s", resp.StatusCode, pl)
	}
	target, ents := parsePlaylist(t, pl)
	var media, gapSec float64
	gaps := 0
	for _, e := range ents {
		if e.gap {
			gaps++
			gapSec += e.dur
		} else {
			media += e.dur
		}
	}
	span := float64(time.UnixMilli(st.Last).Sub(time.UnixMilli(st.First))) / float64(time.Second)
	note("\ncatch-up HLS: target %d s, %d entries, %d gap entries (%.2f s), media %.2f s, together %.2f s; the archive spans %.2f s",
		target, len(ents), gaps, gapSec, media, media+gapSec, span)
	if gaps == 0 || math.Abs(media+gapSec-span) > 2 {
		t.Errorf("catch-up timeline %.2f s, the archive %.2f s", media+gapSec, span)
	}
	for _, h := range st.Holes {
		if d := float64(h.To-h.From) / 1000; d > 30 && math.Abs(gapSec-d) > 1 {
			t.Errorf("gap entries %.2f s, the hole %.2f s", gapSec, d)
		}
	}

	// FFmpeg plays the HLS form (it does not know EXT-X-GAP: it asks for the
	// gap entries, gets 404 and goes on) and the TS form
	decodeRe := regexp.MustCompile(`(?i)(error while decoding|corrupt|non-existing PPS|concealing|missing picture)`)
	// each segment decoded on its own: where do decode errors come from?
	var lines []string
	for _, l := range strings.Split(string(pl), "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			lines = append(lines, l)
		}
	}
	badSegs := map[int]int{}
	for i, e := range ents {
		if e.gap {
			continue
		}
		cmd := exec.Command("ffmpeg", "-hide_banner", "-nostats", "-v", "warning", "-i", resolve(t, base+".m3u8", lines[i]), "-f", "null", "-")
		b, _ := cmd.CombinedOutput()
		if n := len(decodeRe.FindAll(b, -1)); n > 0 {
			badSegs[i] = n
			save(fmt.Sprintf("ffmpeg-segment-%d.log", e.seq), b)
		}
	}
	firstGap, lastGap := -1, -1
	for i, e := range ents {
		if e.gap {
			if firstGap < 0 {
				firstGap = i
			}
			lastGap = i
		}
	}
	note("segments decoded one by one: %d with decoder errors %v (entry index: errors); the gap entries are entries %d to %d of %d", len(badSegs), badSegs, firstGap, lastGap, len(ents))
	for i := range badSegs {
		// the source was cut off in the middle of a GOP (connection closed)
		// and the recording stopped in the middle of one: the GOP before the
		// hole and the last GOP are truncated, as they were live
		if i != firstGap-1 && i != len(ents)-1 {
			t.Errorf("decoder errors in entry %d, not next to the hole", i)
		}
	}
	allowed := 0
	for _, n := range badSegs {
		allowed += n
	}
	play := func(name, u string, wantSec float64) {
		cmd := exec.Command("ffmpeg", "-hide_banner", "-nostats", "-v", "warning", "-i", u, "-map", "0:v:0", "-map", "0:a:0", "-f", "null", "-progress", "pipe:1", "-")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.Output()
		save("ffmpeg-"+name+".log", append(append([]byte{}, stdout...), stderr.Bytes()...))
		if err != nil {
			t.Errorf("ffmpeg %s: %v\n%s", name, err, stderr.Bytes())
			return
		}
		frames := lastInt(stdout, "frame=")
		outUs := lastInt(stdout, "out_time_us=")
		lines := strings.Count(stderr.String(), "\n")
		decodeErr := len(decodeRe.FindAll(stderr.Bytes(), -1))
		gap404 := strings.Count(stderr.String(), "404")
		note("ffmpeg %s: %d video frames decoded (%.1f s at 25 fps), output %.1f s, %d warning lines, %d decode errors, %d responses 404 (gap entries)",
			name, frames, float64(frames)/25, float64(outUs)/1e6, lines, decodeErr, gap404)
		if decodeErr > allowed {
			t.Errorf("%s: %d decode errors, %d in the truncated GOP before the hole", name, decodeErr, allowed)
		}
		if got := float64(frames) / 25; math.Abs(got-wantSec) > 3 {
			t.Errorf("%s: %.1f s of video decoded, %.1f s recorded", name, got, wantSec)
		}
	}
	play("hls", base+".m3u8", media)
	play("ts", base+".ts", media)
	// ffprobe's view of the playlist's duration
	if b, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", base+".m3u8").Output(); err == nil {
		note("ffprobe: the HLS catch-up lasts %s s", strings.TrimSpace(string(b)))
	}
}

// plEntry is one entry of a media playlist.
type plEntry struct {
	seq        uint64
	dur        float64
	gap        bool
	lastOfHole bool
}

// parsePlaylist reads a media playlist; each URI's number must be the
// entry's media sequence number and no EXTINF may exceed the target.
func parsePlaylist(t *testing.T, pl []byte) (int, []plEntry) {
	t.Helper()
	var target int
	var msn uint64
	var cur plEntry
	var ents []plEntry
	sc := bufio.NewScanner(bytes.NewReader(pl))
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "#EXT-X-TARGETDURATION:"):
			target, _ = strconv.Atoi(strings.TrimPrefix(l, "#EXT-X-TARGETDURATION:"))
		case strings.HasPrefix(l, "#EXT-X-MEDIA-SEQUENCE:"):
			msn, _ = strconv.ParseUint(strings.TrimPrefix(l, "#EXT-X-MEDIA-SEQUENCE:"), 10, 64)
		case l == "#EXT-X-GAP":
			cur.gap = true
		case strings.HasPrefix(l, "#EXTINF:"):
			cur.dur, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimPrefix(l, "#EXTINF:"), ","), 64)
		case l != "" && !strings.HasPrefix(l, "#"):
			name := l[strings.LastIndex(l, "/")+1:]
			name = strings.TrimPrefix(strings.TrimSuffix(strings.SplitN(name, "?", 2)[0], ".ts"), "d")
			n, err := strconv.ParseUint(name, 10, 64)
			cur.seq = msn + uint64(len(ents))
			if err != nil || n != cur.seq {
				t.Fatalf("entry %d: URI %s, media sequence number %d", len(ents), l, cur.seq)
			}
			if math.Ceil(cur.dur-0.001) > float64(target) {
				t.Fatalf("EXTINF %.3f above the target %d", cur.dur, target)
			}
			ents = append(ents, cur)
			cur = plEntry{}
		}
	}
	return target, ents
}

// lastInt is the last value of key=<int> in FFmpeg's progress output.
func lastInt(b []byte, key string) int64 {
	var v int64
	for _, l := range strings.Split(string(b), "\n") {
		if s, ok := strings.CutPrefix(strings.TrimSpace(l), key); ok {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				v = n
			}
		}
	}
	return v
}
