package adminauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
