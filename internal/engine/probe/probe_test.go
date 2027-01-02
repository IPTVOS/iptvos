package probe

import (
	"os"
	"reflect"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestProbeFiles reads real encoder output (made with FFmpeg's test
// pattern; ffprobe's answers are the expected values).
func TestProbeFiles(t *testing.T) {
	cases := []struct {
		file  string
		video Video
		audio []Audio
	}{
		{"../tstest/testdata/h264_aac.ts", Video{Codec: "h264", Width: 160, Height: 96, FPS: 25, Profile: "High", Tag: "avc1.64000B"},
			[]Audio{{Codec: "aac", Channels: 1, SampleRate: 48000}}},
		{"../tstest/testdata/h265_mp2.ts", Video{Codec: "hevc", Width: 160, Height: 96, FPS: 25, Profile: "Main", Tag: "hvc1.1.6.L30.90"},
			[]Audio{{Codec: "mp2", Channels: 1, SampleRate: 48000}}},
		// a size that is not a multiple of 16 (cropping), 29.97 frames, a language
		{"testdata/h264_crop_aac.ts", Video{Codec: "h264", Width: 200, Height: 90, FPS: 29.97, Profile: "Main", Tag: "avc1.4D400B"},
			[]Audio{{Codec: "aac", Language: "deu", Channels: 2, SampleRate: 44100}}},
		// 10-bit HEVC with a conformance window, AC-3 5.1
		{"testdata/h265_10bit_ac3.ts", Video{Codec: "hevc", Width: 330, Height: 170, FPS: 50, Profile: "Main 10", Tag: "hvc1.2.4.L60.90"},
			[]Audio{{Codec: "ac3", Channels: 6, SampleRate: 48000}}},
		{"testdata/mpeg2_mp2.ts", Video{Codec: "mpeg2video", Width: 352, Height: 288, FPS: 25, Profile: "Main"},
			[]Audio{{Codec: "mp2", Channels: 2, SampleRate: 48000}}},
	}
	for _, c := range cases {
		b, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		r := Probe(b)
		if r.Video == nil || *r.Video != c.video {
			t.Errorf("%s: video %+v, want %+v", c.file, r.Video, c.video)
		}
		if !reflect.DeepEqual(r.Audio, c.audio) {
			t.Errorf("%s: audio %+v, want %+v", c.file, r.Audio, c.audio)
		}
		if !r.Complete {
			t.Errorf("%s: not complete", c.file)
		}
		// from the middle of the file (a probe starts at a keyframe of the
		// buffer, not at the file's first byte)
		if mid := Probe(b[len(b)/2/188*188:]); mid.Video == nil || mid.Video.Codec != c.video.Codec {
			t.Errorf("%s: from the middle: %+v", c.file, mid.Video)
		}
	}
}

// TestProbeSynthetic: the engine's test pattern has no real parameter sets;
// the codec and the frame rate are still read, the size stays unknown and
// the result is not complete.
func TestProbeSynthetic(t *testing.T) {
	g := &tstest.Gen{FPS: 50, ADTS: true}
	r := Probe(g.Frames(60))
	if r.Video == nil || r.Video.Codec != "h264" || r.Video.FPS != 50 || r.Video.Width != 0 {
		t.Fatalf("video %+v", r.Video)
	}
	if len(r.Audio) != 1 || r.Audio[0] != (Audio{Codec: "aac", Language: "eng", Channels: 2, SampleRate: 48000}) {
		t.Fatalf("audio %+v", r.Audio)
	}
	if r.Complete {
		t.Fatal("complete without a size")
	}
	if r := Probe(nil); r.Video != nil || r.Complete {
		t.Fatalf("nothing: %+v", r)
	}
}
