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

// stbTestPortal sets up the panel on a throwaway database
// (IPTVOS_TEST_DATABASE_URL) with the serial lock on and a MAG line for mac;
// it returns the store, the cache, the handlers and the line's portal token.
func stbTestPortal(t *testing.T, mac string) (*store.Store, *cache.Cache, *http.ServeMux, string) {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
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
	old := set.Get()
	t.Cleanup(func() {
		_, _ = set.Update(context.Background(), map[string]any{"stb_lock_serial": old.StbLockSerial, "stb_boxes_only": old.StbBoxesOnly})
	})
	if _, err := set.Update(ctx, map[string]any{"stb_lock_serial": true, "stb_boxes_only": false}); err != nil {
		t.Fatal(err)
	}

	if old, err := st.DeviceByMAC(ctx, mac); err == nil {
		_, _ = st.DeleteUser(ctx, old.UserID) // left over from an aborted run
	}
	u, err := st.CreateUser(ctx, store.NewUser{Username: "bind" + strings.ReplaceAll(mac[9:], ":", ""), Status: "active", MaxConnections: 1, Kind: "mag", MACs: []string{mac}}, nil)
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
	return st, c, mux, tok
}

// TestSTBBrowserDoesNotBind runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): the HTML portal without a box API (model
// "Browser") signs in without binding the MAC – also an older page that
// still sends the ID it made up – so a second browser and then the box get
// in; the box binds the MAC and a browser is refused from then on.
func TestSTBBrowserDoesNotBind(t *testing.T) {
	const mac = "00:1A:79:00:47:90"
	st, _, mux, tok := stbTestPortal(t, mac)
	ctx := context.Background()
	login := func(name string, form url.Values, want int) {
		t.Helper()
		form.Set("mac", mac)
		r := httptest.NewRequest("POST", "/s/"+tok+"/stb/api/login", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s, want %d", name, w.Code, w.Body.String(), want)
		}
	}
	unbound := func(name string) {
		t.Helper()
		d, err := st.DeviceByMAC(ctx, mac)
		if err != nil {
			t.Fatal(err)
		}
		if d.BoundAt != nil || d.Serial != "" || d.DeviceID != "" {
			t.Fatalf("%s bound the MAC: serial %q device id %q", name, d.Serial, d.DeviceID)
		}
	}

	login("browser", url.Values{"model": {"Browser"}}, http.StatusOK)
	unbound("browser")
	login("older page with its made-up ID", url.Values{"model": {"Browser"}, "device_id": {"0123456789abcdef0123456789abcdef"}}, http.StatusOK)
	unbound("older page")
	login("box", url.Values{"model": {"MAG254"}, "sn": {"123456789"}, "device_id": {"ABCDEF"}}, http.StatusOK)
	d, err := st.DeviceByMAC(ctx, mac)
	if err != nil {
		t.Fatal(err)
	}
	if d.BoundAt == nil || d.Serial != "123456789" || d.DeviceID != "ABCDEF" {
		t.Fatalf("the box did not bind the MAC: serial %q device id %q", d.Serial, d.DeviceID)
	}
	login("box again", url.Values{"model": {"MAG254"}, "sn": {"123456789"}, "device_id": {"ABCDEF"}}, http.StatusOK)
	login("browser after the box", url.Values{"model": {"Browser"}}, http.StatusUnauthorized)
	login("another box", url.Values{"model": {"MAG254"}, "sn": {"987654321"}, "device_id": {"FEDCBA"}}, http.StatusUnauthorized)
}

// TestSTBSessionsSameAddress: a portal page that signs in again at the same
// address (the emulator loading the page twice, a tab left open) does not
// end the session of the other page – before, each ended the other's on
// every sign-in and both got 401 for ever. A sign-in from a new address
// with the token (a reconnect) still ends the sessions at the old one, and
// sessions the panel ended (device key deleted) stay ended when the box
// signs in again at their address.
func TestSTBSessionsSameAddress(t *testing.T) {
	const mac = "00:1A:79:00:47:91"
	st, c, mux, tok := stbTestPortal(t, mac)
	ctx := context.Background()
	login := func(ip, prev string) (string, string) {
		t.Helper()
		form := url.Values{"mac": {mac}, "model": {"MAG254"}, "sn": {"123456789"}, "device_id": {"ABCDEF"}, "token": {prev}}
		r := httptest.NewRequest("POST", "/s/"+tok+"/stb/api/login", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.RemoteAddr = ip + ":40000"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("login from %s: %d %s", ip, w.Code, w.Body.String())
		}
		var res struct{ Username, Token string }
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Token == "" {
			t.Fatalf("login from %s: %s", ip, w.Body.String())
		}
		return res.Username, res.Token
	}
	ping := func(ip, user, sess string) int {
		r := httptest.NewRequest("GET", "/stb/api/ping?"+url.Values{"username": {user}, "password": {sess}}.Encode(), nil)
		r.RemoteAddr = ip + ":40000"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}

	const home, mobile = "198.51.100.20", "203.0.113.30"
	user, first := login(home, "")
	_, second := login(home, "")
	if first == second {
		t.Fatal("same token twice")
	}
	for name, sess := range map[string]string{"first page": first, "second page": second} {
		if got := ping(home, user, sess); got != http.StatusNoContent {
			t.Errorf("%s after the second sign-in: %d, want 204", name, got)
		}
	}
	if got := ping(mobile, user, second); got != http.StatusUnauthorized {
		t.Errorf("session used from another address: %d, want 401", got)
	}
	_, moved := login(mobile, second) // reconnect: new address, token of the session
	if got := ping(mobile, user, moved); got != http.StatusNoContent {
		t.Errorf("session after the reconnect: %d, want 204", got)
	}
	for name, sess := range map[string]string{"first page": first, "second page": second} {
		if got := ping(home, user, sess); got != http.StatusUnauthorized {
			t.Errorf("%s at the old address after the reconnect: %d, want 401", name, got)
		}
	}

	_, back := login(home, moved) // back at the first address
	for name, sess := range map[string]string{"first page": first, "second page": second} {
		if got := ping(home, user, sess); got != http.StatusUnauthorized {
			t.Errorf("%s after the box came back to its address: %d, want 401", name, got)
		}
	}

	// The panel ends the sessions (new portal URL, MAC changed, unbind): the
	// next sign-in at the same address must not bring them back.
	_, other := login(home, "")
	d, err := st.DeviceByMAC(ctx, mac)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.KVDel(ctx, STBDeviceKey(d.ID)); err != nil {
		t.Fatal(err)
	}
	for name, sess := range map[string]string{"current page": back, "other page": other} {
		if got := ping(home, user, sess); got != http.StatusUnauthorized {
			t.Errorf("%s after the sessions were ended: %d, want 401", name, got)
		}
	}
	_, fresh := login(home, "")
	if got := ping(home, user, fresh); got != http.StatusNoContent {
		t.Errorf("new session after the sessions were ended: %d, want 204", got)
	}
	for name, sess := range map[string]string{"current page": back, "other page": other} {
		if got := ping(home, user, sess); got != http.StatusUnauthorized {
			t.Errorf("ended %s after a new sign-in at its address: %d, want 401", name, got)
		}
	}
}
