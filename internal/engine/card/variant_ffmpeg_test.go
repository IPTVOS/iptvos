package card

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// testPNG is a card's picture: a dark box with a light bar.
func testPNG(t testing.TB, dir string) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 960, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 960; x++ {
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
	name := filepath.Join(dir, "card.png")
	if err := os.WriteFile(name, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

type keyAt struct {
	pts int64
	at  time.Time
}

// pictures reads the pictures of an MPEG-TS stream as they come: note is
// called with every picture's PTS and whether it is a keyframe.
type pictures struct {
	pat, pmt ts.Section
	pmtPID   uint16
	vpid     uint16
	vtype    uint8
	note     func(pts int64, key bool)
}

func (s *pictures) write(b []byte) {
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		pid := ts.PID(p)
		switch {
		case pid == 0:
			if sec, ok := s.pat.Write(p); ok {
				_, s.pmtPID, _ = ts.ParsePAT(sec)
			}
		case s.vpid == 0 && s.pmtPID != 0 && pid == s.pmtPID:
			if sec, ok := s.pmt.Write(p); ok {
				if m, ok := ts.ParsePMT(sec); ok {
					for _, st := range m.Streams {
						if ts.IsVideo(st.Type) {
							s.vpid, s.vtype = st.PID, st.Type
							break
						}
					}
				}
			}
		case s.vpid != 0 && pid == s.vpid && ts.PUSI(p):
			if pts, _, ok := ts.PESTimes(p); ok {
				_, key := ts.KeyStart(s.vtype, ts.PESData(p))
				s.note(pts, key || ts.RAI(p))
			}
		}
	}
}

// TestVariantFFmpeg runs a variant's FFmpeg over a test channel fed at the
// speed of the channel and checks what the merger relies on: every picture
// of the channel comes out with its PTS, a keyframe where the channel has
// one, and soon. It logs how late the variant is and what it costs.
func TestVariantFFmpeg(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	for _, tc := range []struct {
		name   string
		src    []string
		fields bool
	}{
		{"h264 720p25 with B-frames", []string{"-c:v", "libx264", "-preset", "veryfast", "-bf", "2", "-g", "50", "-b:v", "3M"}, false},
		{"h264 1080i25", []string{"-s", "1920x1080", "-c:v", "libx264", "-preset", "veryfast", "-flags", "+ilme+ildct", "-bf", "2", "-g", "25", "-b:v", "6M"}, true},
		{"hevc 720p25", []string{"-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error:keyint=50:min-keyint=50:bframes=2", "-b:v", "2M"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "src.ts")
			const seconds = 14
			args := append([]string{"-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=25", "-f", "lavfi", "-i", "sine=frequency=440",
				"-t", "14"}, tc.src...)
			args = append(args, "-c:a", "aac", "-b:a", "128k", "-f", "mpegts", src)
			if out, err := exec.Command(ff, args...).CombinedOutput(); err != nil {
				t.Skipf("the test channel cannot be made here: %v %s", err, out)
			}
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			pr := probe.Probe(data[:min(len(data), 2<<20)])
			if pr.Video == nil {
				t.Fatal("no picture in the test channel")
			}
			if reason := Unfit(pr.Video, 16); reason != "" {
				t.Fatalf("unfit: %s", reason)
			}
			v := *pr.Video
			if v.Fields != tc.fields {
				t.Fatalf("fields %v, want %v", v.Fields, tc.fields)
			}
			vargs, err := Args(v, testPNG(t, dir), 960, 160, "bottom", shapeIn(data, &v).Whole)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(ff, vargs...)
			in, _ := cmd.StdinPipe()
			out, _ := cmd.StdoutPipe()
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var fed, made []keyAt
			all := map[int64]bool{} // every picture of the channel
			seen := map[int64]int{} // every picture of the variant
			var madeBytes int
			srcPics := &pictures{note: func(pts int64, key bool) {
				mu.Lock()
				all[pts] = true
				if key {
					fed = append(fed, keyAt{pts, time.Now()})
				}
				mu.Unlock()
			}}
			done := make(chan struct{})
			go func() {
				defer close(done)
				varPics := &pictures{note: func(pts int64, key bool) {
					mu.Lock()
					seen[pts]++
					if key {
						made = append(made, keyAt{pts, time.Now()})
					}
					mu.Unlock()
				}}
				b := make([]byte, 64*ts.PacketSize)
				have := 0
				for {
					n, err := out.Read(b[have:])
					have += n
					whole := have / ts.PacketSize * ts.PacketSize
					varPics.write(b[:whole])
					mu.Lock()
					madeBytes += whole
					mu.Unlock()
					have = copy(b, b[whole:have])
					if err != nil {
						return
					}
				}
			}()
			// the channel at its own speed, in pieces of 20 ms
			piece := len(data) / (seconds * 50) / ts.PacketSize * ts.PacketSize
			tick := time.NewTicker(20 * time.Millisecond)
			for off := 0; off < len(data); off += piece {
				end := min(off+piece, len(data))
				srcPics.write(data[off:end])
				if _, err := in.Write(data[off:end]); err != nil {
					t.Fatalf("ffmpeg took no more: %v %s", err, stderr.String())
				}
				<-tick.C
			}
			tick.Stop()
			in.Close()
			<-done
			_ = cmd.Wait()
			if stderr.Len() > 0 {
				t.Logf("ffmpeg: %s", stderr.String())
			}
			mu.Lock()
			defer mu.Unlock()
			if len(made) < 3 {
				t.Fatalf("%d keyframes of the variant, %d of the channel; ffmpeg: %s", len(made), len(fed), stderr.String())
			}
			missing, twice := 0, 0
			for pts := range all {
				switch seen[pts] {
				case 0:
					missing++
				case 1:
				default:
					twice++
				}
			}
			extra := 0
			for pts := range seen {
				if !all[pts] {
					extra++
				}
			}
			if missing > 3 {
				var pts []int64
				for p := range all {
					pts = append(pts, p)
				}
				sort.Slice(pts, func(i, j int) bool { return pts[i] < pts[j] })
				var idx []int
				for i, p := range pts {
					if seen[p] == 0 {
						idx = append(idx, i)
					}
				}
				t.Logf("missing pictures (by order shown): %v", idx)
			}
			if missing > 3 || twice > 0 || extra > 0 { // the last pictures may be cut off with the input
				t.Fatalf("of %d pictures %d are missing in the variant, %d are there twice, %d are new", len(all), missing, twice, extra)
			}
			at := map[int64]time.Time{}
			for _, k := range fed {
				at[k.pts] = k.at
			}
			var late []time.Duration
			for i, k := range made {
				t0, ok := at[k.pts]
				if !ok {
					t.Fatalf("the variant has a keyframe at %d where the channel has none", k.pts)
				}
				if i > 0 { // the first waits for FFmpeg's start
					late = append(late, k.at.Sub(t0))
				}
			}
			if len(made) < len(fed)-1 {
				t.Fatalf("%d keyframes of the variant for %d of the channel", len(made), len(fed))
			}
			sort.Slice(late, func(i, j int) bool { return late[i] < late[j] })
			cpu := cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
			first := made[0].at.Sub(at[made[0].pts])
			t.Logf("%s %dx%d: the variant's keyframes come %v (median) and at most %v after the channel's, the first after %v; "+
				"processor time %v for %d s (%.0f %% of one core); %d kbit/s against the channel's %d",
				v.Codec, v.Width, v.Height, late[len(late)/2].Round(time.Millisecond), late[len(late)-1].Round(time.Millisecond), first.Round(time.Millisecond),
				cpu.Round(10*time.Millisecond), seconds, 100*cpu.Seconds()/seconds, madeBytes*8/seconds/1000, len(data)*8/seconds/1000)
			if worst := late[len(late)-1]; worst > 5*time.Second { // no measure of how busy the computer is: the number is in the log
				t.Fatalf("the variant is %v late", worst)
			}
		})
	}
}

var _ = io.EOF
