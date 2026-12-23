package probe

import (
	"context"
	"os"
	"testing"
)

func TestParsePlaylist(t *testing.T) {
	v, _ := parsePlaylist("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.4d401e,mp4a.40.2\"\nlow.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1920x1080\nhigh.m3u8\n")
	if len(v) != 2 || v[1].w != 1920 || v[1].h != 1080 || v[1].uri != "high.m3u8" {
		t.Fatalf("variants: %+v", v)
	}
	_, s := parsePlaylist("#EXTM3U\n#EXTINF:6.006,\nseg1.ts\n#EXTINF:5.5,\nseg2.ts\n")
	if len(s) != 2 || s[1].dur != 5.5 {
		t.Fatalf("segments: %+v", s)
	}
}

// PROBE_URL=https://... go test ./internal/probe -run Live -v
func TestLive(t *testing.T) {
	u := os.Getenv("PROBE_URL")
	if u == "" {
		t.Skip("PROBE_URL not set")
	}
	r := Probe(context.Background(), u, Options{})
	t.Logf("%+v  %s", r, r.Summary())
	if !r.OK {
		t.Fatal(r.Error)
	}
}
