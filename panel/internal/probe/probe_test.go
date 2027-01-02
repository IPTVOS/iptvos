package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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

// A radio station: named by its codec; behind a .pls list; and sound that
// cannot be passed on says so.
func TestRadioStation(t *testing.T) {
	frame := append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 413)...) // MPEG-1 Layer III, 128 kbit/s, 44.1 kHz
	mux := http.NewServeMux()
	mux.HandleFunc("/live", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		for range 40 {
			_, _ = w.Write(frame)
		}
	})
	mux.HandleFunc("/station.pls", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/x-scpls")
		_, _ = w.Write([]byte("[playlist]\nFile1=http://" + r.Host + "/live\n"))
	})
	mux.HandleFunc("/ogg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/ogg")
		_, _ = w.Write(append([]byte("OggS"), make([]byte, 4000)...))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, p := range []string{"/live", "/station.pls"} {
		res := Probe(context.Background(), srv.URL+p, Options{})
		if !res.OK || res.Format != "radio" || len(res.Audio) != 1 || res.Audio[0] != "mp3" || res.Video != "" {
			t.Fatalf("%s: %+v", p, res)
		}
	}
	if res := Probe(context.Background(), srv.URL+"/ogg", Options{}); res.OK || !strings.Contains(res.Error, "only MP3 and AAC") {
		t.Fatalf("ogg: %+v", res)
	}
}
