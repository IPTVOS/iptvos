package xtream

import (
	"context"
	"math"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Series, seasons and episodes live in id ranges of their own, apart from
// channels, legacy VOD streams, library movies and episodes.
func TestStalkerSeriesIDs(t *testing.T) {
	if stalkerSeriesOffset <= episodeOffset || stalkerSeasonBase <= stalkerSeriesOffset {
		t.Fatalf("id ranges overlap: episodes %d, series %d, seasons %d", episodeOffset, stalkerSeriesOffset, stalkerSeasonBase)
	}
	for _, c := range []struct {
		item   int64
		season int
	}{{1, 1}, {1, 0}, {12345, 7}, {9_999_999, 99}} {
		id := stalkerSeasonID(c.item, c.season, 5)
		item, season, ok := (&Handler{}).stalkerSeasonOf(context.Background(), id)
		if !ok || item != c.item || season != c.season {
			t.Errorf("season id %d: item %d season %d ok %v, want %d/%d", id, item, season, ok, c.item, c.season)
		}
		if isStalkerSeriesID(id) {
			t.Errorf("season id %d taken for a series", id)
		}
	}
	if _, _, ok := (&Handler{}).stalkerSeasonOf(context.Background(), stalkerSeriesOffset+5); ok {
		t.Error("a series id passes as a season")
	}
	// a year as season: by its first episode, and never above 32 bits
	const last = stalkerSeriesOffset - episodeOffset - 1
	if id := stalkerSeasonID(9_999_999, 2024, last); id != stalkerYearBase+last || id > math.MaxInt32 || isStalkerSeriesID(id) {
		t.Errorf("season 2024: id %d", id)
	}
	if !isStalkerSeriesID(stalkerSeriesOffset+5) || isStalkerSeriesID(episodeOffset+5) || isStalkerSeriesID(movieOffset+5) {
		t.Error("series id range")
	}
}

func TestStalkerCmdIDExt(t *testing.T) {
	for cmd, want := range map[string]struct {
		id  int64
		ext string
	}{
		"ffmpeg http://panel/series/u/stb.tok/200000042.mkv": {200000042, "mkv"},
		"auto /media/300000007.mpg":                          {300000007, "mpg"},
		"ffrt http://panel/live/u/p/5.ts?token=x":            {5, "ts"},
		"http://panel/stream/abc/index.m3u8":                 {0, ""},
	} {
		id, ext := stalkerCmdIDExt(cmd)
		if id != want.id || ext != want.ext {
			t.Errorf("stalkerCmdIDExt(%q) = %d %q, want %d %q", cmd, id, ext, want.id, want.ext)
		}
	}
}

// An episode link keeps the file's extension and carries the session token;
// a folder-style command ("…mpg") becomes an mp4 link.
func TestStalkerEpisodeLink(t *testing.T) {
	r := httptest.NewRequest("GET", "http://panel.example.com/portal.php", nil)
	s := &stalkerSession{tok: "stb.abc", u: &store.User{Username: "line1"}}
	link := stalkerEpisodeLink(r, s, episodeOffset+42, "mkv")
	if cmd, _ := link["cmd"].(string); cmd != "ffmpeg http://panel.example.com/series/line1/stb.abc/200000042.mkv" {
		t.Errorf("cmd %q", cmd)
	}
	if cmd, _ := stalkerEpisodeLink(r, s, episodeOffset+42, "mpg")["cmd"].(string); !strings.HasSuffix(cmd, "/200000042.mp4") {
		t.Errorf("folder command: %q", cmd)
	}
	if id := link["id"]; id != "200000042" {
		t.Errorf("id %v", id)
	}
}

// tv_archive's link is the MPEG-TS timeshift path with the Unix start.
func TestStbTimeshiftURL(t *testing.T) {
	r := httptest.NewRequest("GET", "http://panel.example.com/portal.php", nil)
	got := stbTimeshiftURL(r, &store.User{Username: "line1"}, "stb.abc", 57, 1700000000, 30)
	if got != "http://panel.example.com/timeshift/line1/stb.abc/30/1700000000/57.ts" {
		t.Errorf("url %q", got)
	}
	if id := stalkerCmdID("ffmpeg " + got); id != 57 {
		t.Errorf("the link's id is %d", id)
	}
}

// MPEG-TS unless the client names fragmented MP4.
func TestTimeshiftFormat(t *testing.T) {
	for ask, want := range map[string]string{
		".ts": "ts", "ts": "ts", "": "ts", ".m3u8": "ts", "mpegts": "ts",
		".mp4": "fmp4", "mp4": "fmp4", "fmp4": "fmp4", "FMP4": "fmp4", ".m4s": "fmp4",
	} {
		if got := timeshiftFormat(ask); got != want {
			t.Errorf("timeshiftFormat(%q) = %q, want %q", ask, got, want)
		}
	}
}

// #192, owner 19 Dec 2026: a box whose portal URL is https:// keeps
// working and its stream links stay HTTP; a line set to HTTPS and a
// browser's player keep HTTPS; a port of its own stays as it is.
func TestStbBase(t *testing.T) {
	mag := "Mozilla/5.0 (QtEmbedded; U; Linux; C) AppleWebKit/533.3 (KHTML, like Gecko) MAG200 stbapp ver: 2 rev: 250 Safari/533.3"
	for _, c := range []struct {
		name, target, line, fetch, want string
	}{
		{"http portal", "http://panel.example.com/portal.php", "", "", "http://panel.example.com"},
		{"https portal, a box", "https://panel.example.com/portal.php", "", "", "http://panel.example.com"},
		{"https portal on 443", "https://panel.example.com:443/portal.php", "", "", "http://panel.example.com"},
		{"https portal, IPv6", "https://[2001:db8::7]:443/portal.php", "", "", "http://[2001:db8::7]"},
		{"https portal, a line set to HTTPS", "https://panel.example.com/portal.php", "https", "", "https://panel.example.com"},
		{"https portal, a browser's player", "https://panel.example.com/portal.php", "", "empty", "https://panel.example.com"},
		{"https on a port of its own", "https://panel.example.com:8443/portal.php", "", "", "https://panel.example.com:8443"},
		{"http, a line set to HTTPS", "http://panel.example.com/portal.php", "https", "", "http://panel.example.com"},
	} {
		r := httptest.NewRequest("GET", c.target, nil)
		r.Header.Set("User-Agent", mag)
		if c.fetch != "" {
			r.Header.Set("Sec-Fetch-Dest", c.fetch)
		}
		if got := stbBase(r, &store.User{Username: "line1", PlayScheme: c.line}); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	r := httptest.NewRequest("GET", "https://panel.example.com/portal.php", nil)
	if got := stbStreamURL(r, "live", &store.User{Username: "line 1"}, "stb.abc", 5, "ts"); got != "http://panel.example.com/live/line%201/stb.abc/5.ts" {
		t.Errorf("stream link %q", got)
	}
}
