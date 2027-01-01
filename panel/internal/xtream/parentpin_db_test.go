package xtream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestStalkerParentPin: the box gets the line's own parental PIN (0000 until
// one is set) and can change it; a PIN that is none is not stored.
func TestStalkerParentPin(t *testing.T) {
	const mac = "00:1A:79:00:47:94"
	st, _, mux, tok := stbTestPortal(t, mac)
	ctx := context.Background()
	bearer := ""
	ask := func(q url.Values) any {
		t.Helper()
		q.Set("type", "stb")
		r := httptest.NewRequest("GET", "/s/"+tok+"/portal.php?"+q.Encode(), nil)
		r.AddCookie(&http.Cookie{Name: "mac", Value: url.QueryEscape(mac)})
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out struct {
			JS any `json:"js"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", q.Get("action"), w.Code, w.Body)
		}
		return out.JS
	}
	bearer = ask(url.Values{"action": {"handshake"}}).(map[string]any)["token"].(string)
	set := url.Values{"action": {"set_parent_password"}}
	if got := ask(url.Values{"action": {"set_parent_password"}, "parent_password": {"1111"}}); got != false {
		t.Errorf("before the sign-in: %v", got)
	}
	profile := func(want string) {
		t.Helper()
		p := ask(url.Values{"action": {"get_profile"}, "stb_type": {"MAG254"}, "sn": {"123456789"}, "device_id": {"ABCDEF"}}).(map[string]any)
		if p["status"] != float64(0) || p["parent_password"] != want {
			t.Errorf("status %v, parent_password %v, want %s", p["status"], p["parent_password"], want)
		}
	}
	profile("0000")

	d, err := st.DeviceByMAC(ctx, mac)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		q    url.Values
		ok   bool
		want string
	}{
		{url.Values{"parent_password": {"2468"}}, true, "2468"},
		{url.Values{"parent_password": {"2468"}, "pass": {"1357"}, "repeat_pass": {"1357"}}, true, "1357"},
		{url.Values{"pass": {"1111"}, "repeat_pass": {"1112"}}, false, "1357"},
		{url.Values{"parent_password": {"12345"}}, false, "1357"},
		{url.Values{"parent_password": {"abcd"}}, false, "1357"},
		{url.Values{}, false, "1357"},
	} {
		c.q.Set("action", set.Get("action"))
		if got := ask(c.q); got != c.ok {
			t.Errorf("%v: %v", c.q, got)
		}
		profile(c.want)
	}

	// the panel takes it back to the default
	none := ""
	if u, err := st.UpdateUser(ctx, d.UserID, store.UserPatch{ParentPin: &none}); err != nil || parentPin(u) != "0000" {
		t.Errorf("default again: %v %v", u, err)
	}
}
