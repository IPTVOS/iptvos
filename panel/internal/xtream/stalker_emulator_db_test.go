package xtream

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestStalkerEmulatorURLForms runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): a MAG line bound to a MAC signs in over every
// URL form emulators use (Stb Emulator for Windows, StbEmu, Smart STB …) –
// handshake with the MAC in the "mac" cookie, then get_profile with the
// token – on the line's own portal URL and, while the per-line portal is
// off, on the shared one. The HTML portal page carries the cookie's MAC.
func TestStalkerEmulatorURLForms(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	perLine := set.Get().StbPortalPerLine
	t.Cleanup(func() { _, _ = set.Update(context.Background(), map[string]any{"stb_portal_per_line": perLine}) })

	const mac = "00:1A:79:51:B0:83"
	if old, err := st.DeviceByMAC(ctx, mac); err == nil {
		_, _ = st.DeleteUser(ctx, old.UserID) // left over from an aborted run
	}
	u, err := st.CreateUser(ctx, store.NewUser{Username: "emu" + strings.ReplaceAll(mac[9:], ":", ""), Status: "active", MaxConnections: 1, Kind: "mag", MACs: []string{mac}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), u.ID) })
	tok, err := st.EnsurePortalToken(ctx, u)
	if err != nil {
		t.Fatal(err)
	}

	h := New(&config.Config{}, b, log, auth.NewService(st, c), st, c, set, nil, nil)
	mux := http.NewServeMux()
	h.Register(mux)
	do := func(path, bearer string) (int, map[string]any) {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Cookie", "mac="+url.QueryEscape(mac)+"; stb_lang=en; timezone=Europe%2FBerlin")
		r.Header.Set("User-Agent", "Mozilla/5.0 (QtEmbedded; U; Linux; C) AppleWebKit/533.3 (KHTML, like Gecko) MAG200 stbapp ver: 2 rev: 250 Safari/533.3")
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out struct {
			JS map[string]any `json:"js"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out.JS
	}
	signIn := func(path string) {
		t.Helper()
		code, js := do(path+"?type=stb&action=handshake&JsHttpRequest=1-xml", "")
		token, _ := js["token"].(string)
		if code != http.StatusOK || token == "" {
			t.Fatalf("%s handshake: %d %v", path, code, js)
		}
		code, js = do(path+"?type=stb&action=get_profile&sn=EMU0001&stb_type=MAG250&device_id=emu-dev-1&JsHttpRequest=1-xml", token)
		if code != http.StatusOK || js["status"] != float64(0) || js["mac"] != mac || js["login"] != u.Username {
			t.Fatalf("%s get_profile: %d status %v mac %v login %v msg %v", path, code, js["status"], js["mac"], js["login"], js["block_msg"])
		}
	}
	page := func(path string) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Cookie", "mac="+url.QueryEscape(strings.ToLower(mac)))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w.Body.String()
	}

	forms := []string{"/portal.php", "/c/portal.php", "/stalker_portal/portal.php", "/stalker_portal/c/portal.php",
		"/server/load.php", "/c/server/load.php", "/stalker_portal/server/load.php", "/stalker_portal/c/server/load.php"}

	// the line's own portal URL (per-line portal on, the default)
	if _, err := set.Update(ctx, map[string]any{"stb_portal_per_line": true}); err != nil {
		t.Fatal(err)
	}
	for _, f := range forms {
		signIn("/s/" + tok + f)
	}
	if code, js := do("/c/portal.php?type=stb&action=handshake", ""); code == http.StatusOK {
		token, _ := js["token"].(string)
		if _, js = do("/c/portal.php?type=stb&action=get_profile&sn=EMU0001", token); js["status"] == float64(0) {
			t.Error("the shared portal signed the box in while the per-line portal is on")
		}
	}
	for _, p := range []string{"/s/" + tok + "/c/", "/s/" + tok + "/stalker_portal/c/"} {
		if s := page(p); !strings.Contains(s, `"mac":"`+mac+`"`) {
			t.Errorf("%s: the page does not carry the cookie's MAC", p)
		}
	}

	// the guide of a channel that is no longer in the line's bouquets
	_, js := do("/s/"+tok+"/portal.php?type=stb&action=handshake", "")
	bearer, _ := js["token"].(string)
	_, _ = do("/s/"+tok+"/portal.php?type=stb&action=get_profile&sn=EMU0001&stb_type=MAG250&device_id=emu-dev-1", bearer)
	for q, want := range map[string]string{"type=itv&action=get_short_epg&ch_id=999999999": `"js":[]`, "type=epg&action=get_simple_data_table&ch_id=999999999": `"data":[]`} {
		r := httptest.NewRequest("GET", "/s/"+tok+"/portal.php?"+q, nil)
		r.Header.Set("Cookie", "mac="+url.QueryEscape(mac))
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %s, want %s", q, w.Body.String(), want)
		}
	}

	// the shared portal URL (per-line portal off)
	if _, err := set.Update(ctx, map[string]any{"stb_portal_per_line": false}); err != nil {
		t.Fatal(err)
	}
	for _, f := range forms {
		signIn(f)
	}
	if s := page("/c/"); !strings.Contains(s, `"mac":"`+mac+`"`) || !strings.Contains(s, `"shared_closed":false`) {
		t.Errorf("/c/: %s", s)
	}
}
