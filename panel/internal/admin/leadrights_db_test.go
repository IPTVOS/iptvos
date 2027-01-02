package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestRightsFollowThePage: notification channels and the tickets' settings are
// the owner's and the admins', the tickets' numbers the owner's, e-mail
// protection asks for Payments and Settings, picking titles from a provider
// for Live and VOD (the playlists belong to the providers) – as on their pages.
func TestRightsFollowThePage(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	h.cfg.SessionTTL = time.Hour
	if h.guard, err = adminauth.New(h.cfg, h.st, c, h.b, h.log, nil); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	// what the handlers do is not the point: behind the right each answers
	// 200 or refuses the empty body (400)
	h.registerNotify(mux)
	h.registerTickets(mux)
	h.registerEmailGuard(mux)
	h.registerProviderPick(mux)
	h.registerLibraryCategories(mux)
	mux.HandleFunc("PATCH /api/admin/settings", h.guard.Protect("admin", h.patchSettings))

	sfx := words.Digits(8)
	session := func(name, role string, perms map[string]string) string {
		a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.SetAdminPermissions(ctx, a.ID, perms); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		tok := name + sfx
		if err := c.KVSet(ctx, "as:"+secure.HashToken(tok), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	all := map[string]string{}
	for _, a := range adminauth.Areas {
		all[a] = "write"
	}
	who := map[string]string{
		"owner": session("rowner", "owner", nil), "admin": session("radmin", "admin", nil), "viewer": session("rviewer", "viewer", nil),
		"staff":    session("rstaff", "staff", all),
		"settings": session("rset", "staff", map[string]string{"settings": "write"}),
		"support":  session("rsup", "staff", map[string]string{"support": "write"}),
		"titles":   session("rvod", "staff", map[string]string{"vod": "write"}),
		"reading":  session("rvodr", "staff", map[string]string{"vod": "read", "channels": "read"}),
		"both":     session("rvodch", "staff", map[string]string{"vod": "write", "channels": "write"}),
		"reseller": session("rres", "reseller", nil),
	}
	allowed := func(as, method, path, body string) bool {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: who[as]})
		r.Header.Set("X-Requested-With", "iptvos")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code == http.StatusUnauthorized || w.Code == http.StatusNotFound {
			t.Fatalf("%s %s as %s: %d", method, path, as, w.Code)
		}
		return w.Code != http.StatusForbidden
	}
	for _, c := range []struct {
		method, path, body, may string
	}{
		{"GET", "/api/admin/notify/channels", "", "owner admin"},
		{"POST", "/api/admin/notify/channels", "{", "owner admin"},
		{"PUT", "/api/admin/notify/stream-digest", "{", "owner admin"},
		{"POST", "/api/admin/tickets/categories", "{", "owner admin"},
		{"POST", "/api/admin/tickets/sla", "{", "owner admin"},
		{"PUT", "/api/admin/tickets/hours", "{", "owner admin"},
		{"POST", "/api/admin/tickets/kb", "{", "owner admin staff support"},
		{"GET", "/api/admin/email-guard", "", "owner admin staff"},
		{"PUT", "/api/admin/email-guard/config", "{", "owner admin staff"},
		{"PATCH", "/api/admin/settings", `{"tickets_per_day":7}`, "owner"},
		{"PATCH", "/api/admin/settings", `{"tickets_per_day":7,"timezone":"UTC"}`, "owner admin staff settings"}, // unchanged by then
		{"GET", "/api/admin/titles/pick", "", "owner admin staff viewer reading both"},
		{"POST", "/api/admin/titles/pick", "{", "owner admin staff both"},
		{"PUT", "/api/admin/vod/items/1/categories", "{", "owner admin staff titles both"},
	} {
		for _, as := range []string{"admin", "staff", "settings", "support", "viewer", "titles", "reading", "both", "reseller", "owner"} {
			want := strings.Contains(" "+c.may+" ", " "+as+" ")
			if got := allowed(as, c.method, c.path, c.body); got != want {
				t.Errorf("%s %s %s as %s: allowed %v, want %v", c.method, c.path, c.body, as, got, want)
			}
		}
	}
	_, _ = h.set.Update(ctx, map[string]any{"tickets_per_day": 5})
}
