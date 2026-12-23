package xtream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// formatEngine sends every viewer to a made-up server, in the format asked.
type formatEngine struct{}

func (formatEngine) PlayURL(_ context.Context, _ int64, _ int, _ string, ch int64, hls bool) (string, bool, error) {
	if hls {
		return "https://play.example/live/7.m3u8?t=x", false, nil
	}
	return "https://play.example/live/7.ts?t=x", false, nil
}

// An emulator that names itself a MAG but plays in the page (WinStbEmu
// without gSTB.Play) gets HLS for its .m3u8 request – hls.js cannot play
// plain MPEG-TS. The box's own player keeps getting MPEG-TS.
func TestLiveScriptPlayer(t *testing.T) {
	h := &Handler{set: settings.New(nil), engine2: formatEngine{}}
	mag := "Mozilla/5.0 (QtEmbedded; U; Linux; C) AppleWebKit/533.3 (KHTML, like Gecko) MAG200 stbapp ver: 2 rev: 250 Safari/533.3"
	edge := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36 Edg/158.0.0.0"
	for _, c := range []struct {
		name, path, ua, dest string
		stb, hls             bool
	}{
		{"box player, .ts", "/live/u/p/7.ts", mag, "", true, false},
		{"box player asking .m3u8", "/live/u/p/7.m3u8", mag, "", true, false},
		{"emulator page player (player=html)", "/live/u/p/7.m3u8?player=html", mag, "", true, true},
		{"emulator page player (Sec-Fetch-Dest)", "/live/u/p/7.m3u8", mag, "empty", true, true},
		{"browser portal", "/live/u/p/7.m3u8?player=html", edge, "empty", true, true},
		{"app, .m3u8", "/live/u/p/7.m3u8", edge, "", false, true},
	} {
		r := httptest.NewRequest("GET", "http://panel.example"+c.path, nil)
		r.Header.Set("User-Agent", c.ua)
		if c.dest != "" {
			r.Header.Set("Sec-Fetch-Dest", c.dest)
		}
		if c.stb {
			r = r.WithContext(context.WithValue(r.Context(), stbCtxKey{}, "box"))
		}
		w := httptest.NewRecorder()
		h.engine2Live(w, r, &store.User{ID: 1}, &store.Stream{ID: 7, Slug: "news", StreamType: "live"})
		want := "/live/7.ts?t=x"
		if c.hls {
			want = "/live/7.m3u8?t=x"
		}
		if loc := w.Header().Get("Location"); w.Code != http.StatusFound || !strings.HasSuffix(loc, want) {
			t.Errorf("%s: %d %q, want a redirect to …%s", c.name, w.Code, loc, want)
		}
	}
}
