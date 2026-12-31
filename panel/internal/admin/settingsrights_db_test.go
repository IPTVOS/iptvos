package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestOwnerSettings: the access codes, the release channel and the address in
// e-mail links are the owner's; the other settings also the team's.
func TestOwnerSettings(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	t.Cleanup(func() { _, _ = h.set.Update(ctx, map[string]any{"panel_url": ""}) })
	for _, c := range []struct {
		role, body string
		want       int
	}{
		{"admin", `{"panel_url":"https://a.example.com"}`, http.StatusForbidden},
		{"staff", `{"panel_url":"https://a.example.com"}`, http.StatusForbidden},
		{"admin", `{"admin_path":"other"}`, http.StatusForbidden},
		{"admin", `{"timezone":"UTC"}`, http.StatusOK},
		{"owner", `{"panel_url":"https://a.example.com"}`, http.StatusOK},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PATCH", "/api/admin/settings", strings.NewReader(c.body))
		a := &store.Admin{Username: "ann", Role: c.role, Permissions: map[string]string{"settings": "write"}}
		h.patchSettings(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: c.role, Admin: a})))
		if w.Code != c.want {
			t.Errorf("%s %s: %d %s", c.role, c.body, w.Code, w.Body)
		}
	}
}
