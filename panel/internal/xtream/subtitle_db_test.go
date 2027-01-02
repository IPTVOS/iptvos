package xtream

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
)

// A subtitle added to a title that plays from a link: the web player reads
// it beside the film, also from another origin. A player keeps no copy the
// panel does not know of: it asks each time, gets 304 while the text is the
// same and the new text at once when the subtitle was replaced. A line
// without the library gets nothing.
func TestAddedSubtitleForThePlayer(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	u, other := p.line("line", "pw"), p.line("line", "pw")
	film := store.RemoteTitle{Key: "s", Title: "Subtitled " + p.tag, URL: "https://files.example.com/s.mkv"}
	_, ids := p.library("movie", false, []store.RemoteTitle{film}, u)
	item := ids[film.Ref()]
	put := func(text string, forced bool) (id int64) {
		t.Helper()
		key := fmt.Sprintf("%016x", len(text))
		if err := p.pool.QueryRow(ctx, `INSERT INTO title_subtitles (item_id, lang, source, forced, key, vtt_gz, size) VALUES ($1, 'de', 'upload', $2, $3, $4, $5)
			ON CONFLICT (item_id, COALESCE(episode_id, 0), lang, forced) DO UPDATE SET key = EXCLUDED.key, vtt_gz = EXCLUDED.vtt_gz, size = EXCLUDED.size RETURNING id`,
			item, forced, key, subtitles.Pack([]byte(text)), len(text)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nEins\n"
	sub := put(first, false)
	put(first, true)
	stream := movieOffset + item
	var tracks struct {
		Ext []ExtSub `json:"ext"`
	}
	p.api(u, "pw", fmt.Sprintf("&action=get_play_tracks&stream_id=%d", stream), &tracks)
	if len(tracks.Ext) != 2 || tracks.Ext[0].ID != sub || tracks.Ext[0].Lang != "de" || tracks.Ext[0].Forced || !tracks.Ext[1].Forced {
		t.Fatalf("%+v", tracks.Ext)
	}
	get := func(u *store.User, match string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", fmt.Sprintf("/player_api.php?username=%s&password=pw&action=get_subtitle&stream_id=%d&sub=%d", u.Username, stream, sub), nil)
		if match != "" {
			r.Header.Set("If-None-Match", match)
		}
		w := httptest.NewRecorder()
		p.mux.ServeHTTP(w, r)
		return w
	}
	w := get(u, "")
	etag := w.Header().Get("ETag")
	if w.Code != http.StatusOK || w.Body.String() != first || etag == "" || w.Header().Get("Cache-Control") != "private, no-cache" ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/vtt") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("%d %q %v", w.Code, w.Body, w.Header())
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" { // the player on another origin fetches it
		t.Fatalf("%v", w.Header())
	}
	if w = get(u, etag); w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
		t.Fatalf("asked again: %d %q", w.Code, w.Body)
	}
	second := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nZwei, besser\n"
	if put(second, false) != sub {
		t.Fatal("a replaced subtitle got another address")
	}
	if w = get(u, etag); w.Code != http.StatusOK || w.Body.String() != second || w.Header().Get("ETag") == etag {
		t.Fatalf("after it was replaced: %d %q", w.Code, w.Body)
	}
	if w = get(other, ""); w.Code != http.StatusNotFound {
		t.Fatalf("a line without the library: %d %q", w.Code, w.Body)
	}
}
