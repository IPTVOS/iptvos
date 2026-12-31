package xtream

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// A box signs in, its public address changes, the ping fails and the portal
// signs in again: with the token of its session it is the same box and not a
// clone; without it (or with somebody else's token) it is.
func TestStbSameBoxAfterAddressChange(t *testing.T) {
	tok, _ := newSTBToken()
	other, _ := newSTBToken()
	cur := stbHash(tok) + "|203.0.113.10"
	for _, c := range []struct {
		name, ip, tokHash string
		want              bool
	}{
		{"same address, no token", "203.0.113.10", "", true},
		{"same address, token", "203.0.113.10", stbHash(tok), true},
		{"new address, no token (clone)", "198.51.100.7", "", false},
		{"new address, own token (reconnect)", "198.51.100.7", stbHash(tok), true},
		{"new address, foreign token", "198.51.100.7", stbHash(other), false},
	} {
		if got := stbSameBox(cur, c.ip, c.tokHash); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if !strings.HasPrefix(tok, stbTokenPrefix) || tok == other {
		t.Fatalf("tokens: %q %q", tok, other)
	}
}

func TestStalkerTokenAndMAC(t *testing.T) {
	r := httptest.NewRequest("GET", "/portal.php?type=stb&action=get_profile&token=stb.param", nil)
	r.Header.Set("Authorization", "Bearer stb.header")
	r.Header.Set("Cookie", "mac="+url.QueryEscape("00:1a:79:12:34:56")+"; stb_lang=en; timezone="+url.QueryEscape("Europe/Kiev"))
	_ = r.ParseForm()
	if got := stalkerToken(r); got != "stb.header" {
		t.Errorf("token %q, want the Bearer header", got)
	}
	if got := stalkerMAC(r); got != "00:1A:79:12:34:56" {
		t.Errorf("mac %q", got)
	}
	r = httptest.NewRequest("GET", "/server/load.php?type=stb&action=handshake&token=stb.param&mac=001A79AABBCC", nil)
	_ = r.ParseForm()
	if got := stalkerToken(r); got != "stb.param" {
		t.Errorf("token %q, want the parameter", got)
	}
	if got := stalkerMAC(r); got != "00:1A:79:AA:BB:CC" {
		t.Errorf("mac %q", got)
	}
}

func TestStalkerCmdID(t *testing.T) {
	for cmd, want := range map[string]int64{
		"ffrt http://panel.example.com/live/user1/stb.abc/57.ts":       57,
		"ffmpeg http://panel.example.com:8080/movie/u/p/100000007.mp4": 100000007,
		"auto /media/12.mpg":                                  12,
		"http://panel/live/u/p/5.ts?token=x":                  5,
		"ffrt http://other.example.com/stream/abc/index.m3u8": 0,
		"": 0,
	} {
		if got := stalkerCmdID(cmd); got != want {
			t.Errorf("stalkerCmdID(%q) = %d, want %d", cmd, got, want)
		}
	}
}

func TestStalkerPage(t *testing.T) {
	items := make([]map[string]any, 30)
	for i := range items {
		items[i] = map[string]any{"n": i}
	}
	p := stalkerPage(items, 3, 14)
	if p["total_items"] != 30 || p["max_page_items"] != 14 || p["cur_page"] != 3 {
		t.Fatalf("page: %v", p)
	}
	if d := p["data"].([]map[string]any); len(d) != 2 || d[0]["n"] != 28 {
		t.Fatalf("page 3 data: %v", d)
	}
	if d := stalkerPage(items, 9, 14)["data"].([]map[string]any); len(d) != 0 {
		t.Fatalf("page past the end: %v", d)
	}
	all := stalkerPage(items, 0, 0)
	if all["max_page_items"] != 30 || len(all["data"].([]map[string]any)) != 30 {
		t.Fatalf("all at once: %v", all)
	}
	if e := stalkerPage(nil, 1, 14); e["total_items"] != 0 || e["max_page_items"] != 1 {
		t.Fatalf("empty: %v", e)
	}
	if b, _ := json.Marshal(stalkerPage(nil, 1, 14)); !strings.Contains(string(b), `"data":[]`) {
		t.Fatalf("empty, as the box reads it: %s", b)
	}
}
