package picture

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// videoPackets counts a frame's video packets (without its tables).
func videoPackets(b []byte, pid uint16) (n int) {
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		if ts.PID(b) == pid {
			n++
		}
	}
	return n
}

func TestCutterTakesOneKeyframe(t *testing.T) {
	for name, g := range map[string]*tstest.Gen{
		"H.264":                 {KeySize: 20000},
		"HEVC":                  {KeySize: 20000, VideoType: 0x24},
		"keyframe told late":    {KeySize: 20000, PreKey: 3000},
		"PCR on a PID alone":    {KeySize: 20000, PCRPID: 0x0110},
		"smaller than one page": {KeySize: 50},
	} {
		t.Run(name, func(t *testing.T) {
			key := g.Next()
			want := videoPackets(key, g.VideoPID)
			var c Cutter
			if done, err := c.Write(key); done || err != nil {
				t.Fatalf("a keyframe still coming in: %v %v", done, err)
			}
			if done, err := c.Write(g.Frames(3)); !done || err != nil {
				t.Fatalf("the next frame ends it: %v %v", done, err)
			}
			f := c.Frame()
			if got := videoPackets(f, g.VideoPID); got != want || len(f) != (want+2)*ts.PacketSize {
				t.Fatalf("%d video packets of %d in %d bytes", got, want, len(f))
			}
			// the tables name the video alone
			var pat, pmt ts.Section
			sec, _ := pat.Write(f[:ts.PacketSize])
			_, pid, ok := ts.ParsePAT(sec)
			sec, _ = pmt.Write(f[ts.PacketSize:])
			m, ok2 := ts.ParsePMT(sec)
			if !ok || !ok2 || pid != g.PMTPID || len(m.Streams) != 1 || m.Streams[0].PID != g.VideoPID {
				t.Fatalf("tables: %v %v %+v", ok, ok2, m)
			}
		})
	}
}

// Frames before the keyframe (a Direct Source starts at the last PAT) and
// the rest of a cut-off one are passed over.
func TestCutterSkipsOtherFrames(t *testing.T) {
	g := &tstest.Gen{GOP: 5, KeySize: 9000}
	head := g.Next() // the keyframe; its tables are its first two packets
	first := append(bytes.Clone(head[:2*ts.PacketSize]), head[6*ts.PacketSize:]...)
	var c Cutter
	if done, err := c.Write(append(first, g.Frames(4)...)); done || err != nil {
		t.Fatalf("no keyframe there: %v %v", done, err)
	}
	key := g.Next()
	if done, err := c.Write(append(bytes.Clone(key), g.Next()...)); !done || err != nil {
		t.Fatalf("%v %v", done, err)
	}
	if got, want := videoPackets(c.Frame(), g.VideoPID), videoPackets(key, g.VideoPID); got != want {
		t.Fatalf("%d video packets, want %d", got, want)
	}
}

func TestCutterGivesUp(t *testing.T) {
	g := &tstest.Gen{}
	scrambled := g.Frames(2)
	for b := scrambled; len(b) > 0; b = b[ts.PacketSize:] {
		if ts.PID(b) == g.VideoPID {
			b[3] |= 0x80
		}
	}
	for name, c := range map[string]struct {
		in   []byte
		want error
	}{
		"scrambled":  {scrambled, ErrScrambled},
		"audio only": {(&tstest.Gen{NoVideo: true}).Frames(2), ErrNoVideo},
		"too large":  {(&tstest.Gen{KeySize: MaxFrame + 1000}).Frames(2), ErrTooLarge},
		"no keyframe": {func() []byte {
			g := &tstest.Gen{GOP: 1 << 30, FrameSize: 1 << 20}
			return append(g.Next()[:2*ts.PacketSize], g.Frames(14)...)
		}(), ErrTooLarge},
	} {
		if done, err := new(Cutter).Write(c.in); done || !errors.Is(err, c.want) {
			t.Errorf("%s: %v %v", name, done, err)
		}
	}
}

// Damaged input must never do more than give no picture.
func TestCutterDamagedInput(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		b := (&tstest.Gen{GOP: 3, KeySize: 2000}).Frames(8)
		for range 1 + r.IntN(60) {
			b[r.IntN(len(b))] = byte(r.Uint32())
		}
		var c Cutter
		if done, _ := c.Write(b[:r.IntN(len(b))]); done {
			c.Frame()
		}
	}
}

func jpg(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCheck(t *testing.T) {
	good := jpg(t, Width, Height)
	if err := Check(good); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		"empty": nil, "text": []byte("<html></html>"), "cut off": good[:len(good)-10], "wide": jpg(t, Width+2, 10),
		"only the marks": {0xFF, 0xD8, 0xFF, 0xFF, 0xD9}, "large": append(bytes.Clone(good), make([]byte, MaxBytes)...),
	} {
		if Check(b) == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// TestDecodeWithFFmpeg decodes one keyframe of real H.264 and HEVC.
func TestDecodeWithFFmpeg(t *testing.T) {
	ff := ffxtest.Runner(t)
	for _, name := range []string{"h264_aac.ts", "h265_mp2.ts"} {
		b, err := os.ReadFile("../tstest/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var c Cutter
		if done, err := c.Write(b); !done || err != nil {
			t.Fatalf("%s: %v %v", name, done, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		run := ffsrc.New(ffsrc.Config{FFmpeg: ff.FFmpeg, RuntimeDir: t.TempDir()}, nil)
		out, err := run.Convert(ctx, Args(), c.Frame(), MaxBytes)
		cancel()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := Check(out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		img, err := jpeg.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		// a test pattern, not one flat colour
		seen := map[uint32]bool{}
		for y := 0; y < img.Bounds().Dy(); y += 10 {
			for x := 0; x < img.Bounds().Dx(); x += 10 {
				r, g, b, _ := img.At(x, y).RGBA()
				seen[r>>12<<8|g>>12<<4|b>>12] = true
			}
		}
		if len(seen) < 5 {
			t.Errorf("%s: %d colours", name, len(seen))
		}
		t.Logf("%s: keyframe %d bytes, picture %v, %d bytes", name, len(c.Frame()), img.Bounds(), len(out))
	}
}

// TestShapesWithFFmpeg: the display shape of an anamorphic picture, a tall
// one, an open GOP (no IDR frames) and 10 bits.
func TestShapesWithFFmpeg(t *testing.T) {
	ff := ffxtest.Runner(t)
	run := ffsrc.New(ffsrc.Config{FFmpeg: ff.FFmpeg, RuntimeDir: t.TempDir()}, nil)
	for _, c := range []struct {
		name  string
		w, h  int
		codec string
		extra []string
		ww    int
		hh    int
		skip  int // packets left out at the start: the first GOP is an IDR frame's
	}{
		{"anamorphic interlaced MPEG-2", 720, 576, "mpeg2video", []string{"-vf", "setsar=64/45", "-flags", "+ildct+ilme", "-b:v", "4M"}, 320, 180, 0},
		{"1080p H.264", 1920, 1080, "libx264", nil, 320, 180, 0},
		{"tall", 360, 640, "libx264", nil, 100, 180, 0},
		{"flat", 1280, 300, "libx264", nil, 320, 74, 0},
		{"open GOP", 1280, 720, "libx264", []string{"-preset", "veryfast", "-x264-params", "open-gop=1:keyint=25:bframes=3:scenecut=0"}, 320, 180, 1},
		{"10 bit HEVC", 1280, 720, "libx265", []string{"-pix_fmt", "yuv420p10le", "-x265-params", "log-level=error"}, 320, 180, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := t.TempDir() + "/in.ts"
			ffxtest.Source(t, ff, path, 3, c.w, c.h, c.codec, "", c.extra...)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if c.skip > 0 { // as the buffer gives it: from a later start point's tables on
				tables := bytes.Clone(b[ts.PacketSize : 3*ts.PacketSize]) // FFmpeg's SDT, then PAT and PMT
				b = append(tables, b[len(b)/3/ts.PacketSize*ts.PacketSize:]...)
			}
			var cut Cutter
			if done, err := cut.Write(b); !done || err != nil {
				t.Fatalf("%v %v", done, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			begin := time.Now()
			out, err := run.Convert(ctx, Args(), cut.Frame(), MaxBytes)
			if err != nil {
				t.Fatal(err)
			}
			if err := Check(out); err != nil {
				t.Fatal(err)
			}
			cfg, _ := jpeg.DecodeConfig(bytes.NewReader(out))
			if cfg.Width != c.ww || cfg.Height != c.hh {
				t.Errorf("%d×%d, want %d×%d", cfg.Width, cfg.Height, c.ww, c.hh)
			}
			t.Logf("keyframe %d bytes → %d bytes in %v", len(cut.Frame()), len(out), time.Since(begin).Round(time.Millisecond))
		})
	}
}

// With Fields the access unit after the keyframe's start is part of it.
func TestCutterTakesBothFields(t *testing.T) {
	g := &tstest.Gen{KeySize: 9000}
	key, second := g.Next(), g.Next()
	c := Cutter{Fields: true}
	if done, err := c.Write(append(bytes.Clone(key), second...)); done || err != nil {
		t.Fatalf("the second field may still come in: %v %v", done, err)
	}
	if done, err := c.Write(g.Next()); !done || err != nil {
		t.Fatalf("%v %v", done, err)
	}
	if got, want := videoPackets(c.Frame(), g.VideoPID), videoPackets(key, g.VideoPID)+videoPackets(second, g.VideoPID); got != want {
		t.Fatalf("%d video packets, want %d", got, want)
	}
}
