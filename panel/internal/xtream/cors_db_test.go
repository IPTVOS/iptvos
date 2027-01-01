package xtream

import (
	"fmt"
	"net/http"
	"testing"
)

// A web player on another origin may read the players' routes, redirects and
// errors included; the panel's other routes say nothing of it.
func TestPlayerRoutesAnswerOtherOrigins(t *testing.T) {
	p := newPlayerPanel(t)
	id := p.channel("cors", 0, true)
	u := p.line("line", "pw", id)
	login := "username=" + u.Username + "&password=pw"
	for path, code := range map[string]int{
		"/player_api.php?" + login:                            http.StatusOK,
		"/player_api.php?username=nobody&password=x":          http.StatusOK,
		"/get.php?" + login + "&type=m3u_plus":                http.StatusOK,
		"/xmltv.php?" + login:                                 http.StatusOK,
		"/playlist/" + u.Username + "/pw/m3u_plus":            http.StatusOK,
		"/play/unknown/ts":                                    http.StatusNotFound,
		"/xmltv/unknown":                                      0,
		fmt.Sprintf("/live/%s/pw/%d.ts", u.Username, id):      http.StatusFound,
		fmt.Sprintf("/%s/pw/%d.ts", u.Username, id):           http.StatusFound,
		"/movie/" + u.Username + "/pw/1.mp4":                  http.StatusNotFound,
		"/timeshift/" + u.Username + "/pw/60/2026-01-01/1.ts": 0,
		"/streaming/timeshift.php":                            0,
	} {
		w := p.do("GET", path, nil)
		if code != 0 && w.Code != code {
			t.Errorf("GET %s: %d, want %d", path, w.Code, code)
		}
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("GET %s: allowed origin %q", path, got)
		}
		w = p.do("OPTIONS", path, nil)
		if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("OPTIONS %s: %d %v", path, w.Code, w.Header())
		}
	}
	for _, path := range []string{"/api/line/guide", "/api/line/5", "/stb/api/ping", "/some/page/name", "/portal.php"} {
		for _, m := range []string{"GET", "OPTIONS"} {
			if w := p.do(m, path, nil); w.Header().Get("Access-Control-Allow-Origin") != "" || w.Code == http.StatusNoContent {
				t.Errorf("%s %s: %d %v", m, path, w.Code, w.Header())
			}
		}
	}
}
