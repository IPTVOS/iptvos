package streamlink

import (
	"reflect"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
)

func TestMediaOf(t *testing.T) {
	got := mediaOf(&ffx.Probe{Format: "mov,mp4,m4a,3gp,3g2,mj2", Duration: 5400.5, Streams: []ffx.Stream{
		{Type: "video", Codec: "mjpeg", Picture: true, Width: 600, Height: 900},
		{Type: "video", Codec: "hevc", Profile: "Main 10", PixFmt: "yuv420p10le", Width: 3840, Height: 1600},
		{Type: "audio", Codec: "eac3", Channels: 6, Language: "ger", Default: true},
		{Type: "audio", Codec: "pcm_s16le", Channels: 2, Language: "und"},
		{Type: "subtitle", Codec: "subrip", Language: "eng"},
		{Type: "subtitle", Codec: "hdmv_pgs_subtitle", Language: "<b>"},
		{Type: "data", Codec: "bin_data"},
	}})
	want := &mediainfo.Info{DurationMS: 5400500, Container: "mp4",
		Video: &mediainfo.Video{Codec: "hevc", Profile: "Main 10", BitDepth: 10, Chroma: "4:2:0", Width: 3840, Height: 1600},
		Audio: []mediainfo.Audio{{Codec: "eac3", Lang: "ger", Channels: 6, Default: true}, {Codec: "pcm", Channels: 2}},
		Subs:  []mediainfo.Sub{{Codec: "srt", Lang: "eng"}, {Codec: "pgs"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if mediaOf(nil) != nil || mediaOf(&ffx.Probe{Streams: []ffx.Stream{{Type: "data"}}}) != nil {
		t.Fatal("media of nothing")
	}
	for _, c := range [][3]int{{1920, 1080, 1080}, {1920, 800, 1080}, {3840, 1600, 2160}, {1280, 720, 720}, {1440, 1080, 1080}, {720, 576, 576}, {640, 360, 360}, {0, 0, 0}} {
		if r := resolutionOf(&mediainfo.Video{Width: c[0], Height: c[1]}); r != c[2] {
			t.Errorf("%dx%d is %d, want %d", c[0], c[1], r, c[2])
		}
	}
}
