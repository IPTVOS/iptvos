package xtream

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/settings"
)

// The links the panel hands out (settings.PlaylistURL) reach getPlaylist
// with the same query in both styles, escaped logins and output included.
func TestPlaylistURLStylesSameQuery(t *testing.T) {
	var got []url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("GET /playlist/{username}/{password}/{type}", func(w http.ResponseWriter, r *http.Request) {
		xuiPlaylistQuery(r)
		got = append(got, r.URL.Query())
	})
	mux.HandleFunc("GET /get.php", func(w http.ResponseWriter, r *http.Request) { got = append(got, r.URL.Query()) })
	for _, typ := range []string{"m3u_plus", "m3u", "enigma22_script"} {
		got = nil
		for _, style := range []string{"xui", "legacy"} {
			v := &settings.Values{PlaylistURLStyle: style}
			link := v.PlaylistURL("http://tv.example", "a/b c", "p&w?#%", typ, "hls")
			mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", link, nil))
		}
		if len(got) != 2 || got[0].Encode() != got[1].Encode() {
			t.Fatalf("%s: %v", typ, got)
		}
		if q := got[0]; q.Get("username") != "a/b c" || q.Get("password") != "p&w?#%" || q.Get("type") != typ || q.Get("output") != "hls" {
			t.Fatalf("%s: query %v", typ, q)
		}
		r := httptest.NewRequest("GET", "/get.php?"+got[0].Encode(), nil)
		if playlistExt(r) != "m3u8" {
			t.Fatalf("%s: output lost", typ)
		}
	}
}
