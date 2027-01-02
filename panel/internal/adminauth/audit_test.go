package adminauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestActionOf(t *testing.T) {
	cases := []struct{ method, pattern, path, res, verb, id string }{
		{"PATCH", "/api/admin/lines/{id}", "/api/admin/lines/42", "lines", "update", "42"},
		{"POST", "/api/admin/lines", "/api/admin/lines", "lines", "create", ""},
		{"DELETE", "/api/admin/streams/{id}", "/api/admin/streams/7", "streams", "delete", "7"},
		{"POST", "/api/admin/lines/{id}/extend", "/api/admin/lines/3/extend", "lines", "extend", "3"},
		{"POST", "/api/admin/nodes/{id}/agent/update", "/api/admin/nodes/6/agent/update", "nodes", "agent_update", "6"},
		{"POST", "/api/admin/reseller-groups", "/api/admin/reseller-groups", "reseller_groups", "create", ""},
		{"POST", "/api/auth/2fa/enable", "/api/auth/2fa/enable", "auth", "2fa_enable", ""},
		{"POST", "/api/auth/password", "/api/auth/password", "auth", "password", ""},
		// made, changed and removed on one path below another resource: the action says which
		{"POST", "/api/admin/vod/watch-folders", "/api/admin/vod/watch-folders", "vod", "watch_folders_create", ""},
		{"PUT", "/api/admin/vod/watch-folders/{id}", "/api/admin/vod/watch-folders/5", "vod", "watch_folders_update", "5"},
		{"DELETE", "/api/admin/vod/watch-folders/{id}", "/api/admin/vod/watch-folders/5", "vod", "watch_folders_delete", "5"},
		{"POST", "/api/admin/vod/watch-folders/scan", "/api/admin/vod/watch-folders/scan", "vod", "watch_folders_scan", ""},
		{"POST", "/api/admin/providers/proxies", "/api/admin/providers/proxies", "providers", "proxies_create", ""},
		{"PATCH", "/api/admin/providers/proxies/{id}", "/api/admin/providers/proxies/4", "providers", "proxies_update", "4"},
		{"DELETE", "/api/admin/providers/proxy-groups/{id}", "/api/admin/providers/proxy-groups/2", "providers", "proxy_groups_delete", "2"},
		{"POST", "/api/admin/providers/proxies/import", "/api/admin/providers/proxies/import", "providers", "proxies_import", ""},
	}
	for _, c := range cases {
		mux := http.NewServeMux()
		var res, verb, id string
		mux.HandleFunc(c.method+" "+c.pattern, func(w http.ResponseWriter, r *http.Request) { res, verb, id = actionOf(r) })
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(c.method, c.path, nil))
		if res != c.res || verb != c.verb || id != c.id {
			t.Errorf("%s %s: got %s.%s #%s, want %s.%s #%s", c.method, c.path, res, verb, id, c.res, c.verb, c.id)
		}
	}
}

func TestSanitize(t *testing.T) {
	var in any
	_ = json.Unmarshal([]byte(`{"username":"anna","password":"hunter2","api_key":"abc","nested":{"secret_key":"x","note":"ok"},
		"ids":[1,2,3],"big":[`+repeat("0,", 60)+`0],"empty_password":""}`), &in)
	out, _ := json.Marshal(sanitize(in))
	var m map[string]any
	_ = json.Unmarshal(out, &m)
	if m["password"] != "***" || m["api_key"] != "***" || m["username"] != "anna" {
		t.Fatalf("secrets not masked: %s", out)
	}
	if n := m["nested"].(map[string]any); n["secret_key"] != "***" || n["note"] != "ok" {
		t.Fatalf("nested: %s", out)
	}
	if b := m["big"].(map[string]any); b["items"] != float64(61) {
		t.Fatalf("big list not summarised: %s", out)
	}
	if _, ok := m["empty_password"]; ok {
		t.Fatalf("empty secret should be dropped: %s", out)
	}
}

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}

// TestSanitizeAddresses: "Passwords and keys are never stored" – also those
// that are part of an address or a header.
func TestSanitizeAddresses(t *testing.T) {
	var in any
	_ = json.Unmarshal([]byte(`{"name":"Main","url":"http://src.example.com:8080/get.php?username=u1&password=HIDE",
		"source_url":"http://src.example.com/live/u1/HIDE/1.ts","proxy":"socks5://u1:HIDE@px.example.com:1080",
		"source_headers":{"X-Pass":"HIDE","Referer":"HIDE"},"none_headers":{},"adult_pin":"HIDE","key":"HIDE","find":"/u1/HIDE/","replace":"/u2/HIDE/",
		"sources":["http://src.example.com/live/u1/HIDE/2.ts"],"text":"see http://src.example.com/a/HIDE now","panel_url":"https://panel.example.com"}`), &in)
	out, _ := json.Marshal(sanitize(in))
	if s := string(out); strings.Contains(s, "HIDE") {
		t.Fatalf("kept: %s", s)
	}
	var m map[string]any
	_ = json.Unmarshal(out, &m)
	if m["url"] != "http://src.example.com:8080/…" || m["panel_url"] != "https://panel.example.com" || m["name"] != "Main" {
		t.Fatalf("the host stays readable: %s", out)
	}
	if h := m["source_headers"].(map[string]any); len(h) != 2 || h["Referer"] != "***" {
		t.Fatalf("the headers' names stay: %s", out)
	}
	// what older versions stored reads the same
	if s := string(ReadableDetails(json.RawMessage(`{"key":"HIDE","url":"http://src.example.com/HIDE"}`))); strings.Contains(s, "HIDE") {
		t.Fatalf("stored entry: %s", s)
	}
}
