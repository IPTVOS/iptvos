package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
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

// A DASH manifest is read as the stream servers read it: what would play,
// one segment asked for, and a reason with a text of its own when not.
func TestDASH(t *testing.T) {
	d := &tstest.DASH{SegDur: time.Second}
	mux := http.NewServeMux()
	d.Register(mux)
	var segments atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".m4s") {
			segments.Add(1)
		}
		mux.ServeHTTP(w, r)
	}))
	defer srv.Close()
	for _, mode := range []string{"number", "time", "periods", "token", "static"} {
		segments.Store(0)
		r := Probe(context.Background(), srv.URL+"/dash/"+mode+"/1/manifest.mpd", Options{})
		if !r.OK || r.Format != "dash" || r.Video != "H.264" || len(r.Audio) != 1 || r.Audio[0] != "AAC" || r.Width != 1280 || r.Height != 720 ||
			r.Variants != 2 || r.BitrateKbps == 0 || segments.Load() != 1 {
			t.Errorf("%s: %+v after %d segments", mode, r, segments.Load())
		}
	}
	// the row's highest bandwidth: what the channel would play
	if r := Probe(context.Background(), srv.URL+"/dash/number/1/manifest.mpd", Options{MaxBandwidth: 1_000_000}); !r.OK || r.Width != 640 || r.Height != 360 {
		t.Errorf("with a highest bandwidth: %+v", r)
	}
	if r := Probe(context.Background(), srv.URL+"/dash/drm/1/manifest.mpd", Options{}); r.OK || r.ErrorKey != "admin.chk_err_dash_encrypted" || r.Error == "" {
		t.Errorf("encrypted: %+v", r)
	}
	long := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/comment.mpd": // the root element after more than the first kilobyte
			_, _ = w.Write([]byte(`<?xml version="1.0"?><!--` + strings.Repeat("x", 3000) + `--><MPD type="static"><Period/></MPD>`))
		case "/file.mpd": // a live stream that names one file: the reason, without the engine's word for its kind
			_, _ = w.Write([]byte(`<MPD type="dynamic" availabilityStartTime="2027-01-01T00:00:00Z"><Period start="PT0S"><AdaptationSet mimeType="video/mp4"><Representation id="v" bandwidth="1"><SegmentBase/></Representation></AdaptationSet></Period></MPD>`))
		case "/name.mpd":
			_, _ = w.Write([]byte(`<MPD type="static"><Period><AdaptationSet mimeType="video/mp4"><Representation id="v" bandwidth="1" codecs="` + strings.Repeat("B", 1<<20) + `"><SegmentTemplate media="$Number$.m4s" duration="2"/></Representation></AdaptationSet></Period></MPD>`))
		}
	}))
	defer long.Close()
	if r := Probe(context.Background(), long.URL+"/comment.mpd", Options{}); r.Format != "dash" || r.ErrorKey != "admin.chk_err_dash_empty" {
		t.Errorf("a manifest after a long comment: %+v", r)
	}
	for _, path := range []string{"/file.mpd", "/name.mpd"} {
		r := Probe(context.Background(), long.URL+path, Options{})
		if r.OK || r.ErrorKey != "admin.chk_err_dash_unsupported" || r.Error == "" || len(r.Error) > 300 ||
			strings.HasPrefix(r.Error, "dead") || strings.HasPrefix(r.Error, "transient") {
			t.Errorf("%s: %q (%d bytes), key %q", path, r.Error[:min(len(r.Error), 120)], len(r.Error), r.ErrorKey)
		}
	}
	for body, key := range map[string]string{
		`<MPD type="static"><Period><AdaptationSet contentType="video" mimeType="video/webm" codecs="vp09.00.40.08"><Representation id="v" bandwidth="1"/></AdaptationSet></Period></MPD>`: "admin.chk_err_dash_unsupported",
		`<!DOCTYPE MPD [<!ENTITY a SYSTEM "file:///etc/hostname">]><MPD><Period/></MPD>`:                                                                                                   "admin.chk_err_dash_unsupported",
		`<MPD type="static"><Period/></MPD>`: "admin.chk_err_dash_empty",
		`<MPD type="static" mediaPresentationDuration="PT4S"><Period><AdaptationSet mimeType="video/mp4" codecs="avc1.64001f"><Representation id="v" bandwidth="1"><SegmentTemplate media="gone-$Number$.m4s" duration="2"/></Representation></AdaptationSet></Period></MPD>`: "admin.chk_err_dash_segment",
	} {
		one := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/a.mpd" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(body))
		}))
		if r := Probe(context.Background(), one.URL+"/a.mpd", Options{}); r.OK || r.ErrorKey != key || r.Error == "" {
			t.Errorf("%s: %+v", key, r)
		}
		one.Close()
	}
}
