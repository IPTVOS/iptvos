package apiv1

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestKeyExpiry: a key past its expires_at is refused with key_expired;
// ping tells when a key ends; a new expiry (or none) makes it work again and
// may be noticed again (IPTVOS_TEST_DATABASE_URL).
func TestKeyExpiry(t *testing.T) {
	e := setup(t)
	r := e.account("shop", store.RoleReseller, nil, 0)
	k := e.key(r, adminauth.AllScopes)
	kk, err := e.st.APIKeyByHash(e.ctx, secure.HashToken(k))
	if err != nil {
		t.Fatal(err)
	}
	set := func(at *time.Time) {
		t.Helper()
		if _, err := e.st.UpdateAPIKey(e.ctx, r.ID, kk.ID, false, adminauth.AllScopes, nil, store.KeyExpiry{Set: true, At: at}); err != nil {
			t.Fatal(err)
		}
	}

	// never: ping says null
	if body := e.ok(call{method: "GET", path: "/api/v1/ping", key: k}, 200); body["key_expires_at"] != nil {
		t.Fatalf("ping without expiry %v", body)
	}
	// in three days: works, ping tells when
	soon := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	set(&soon)
	body := e.ok(call{method: "GET", path: "/api/v1/ping", key: k}, 200)
	if got, _ := time.Parse(time.RFC3339, body["key_expires_at"].(string)); !got.Equal(soon) {
		t.Fatalf("key_expires_at %v, want %v", body["key_expires_at"], soon)
	}
	// past: refused, also on the panel API
	past := time.Now().Add(-time.Minute)
	set(&past)
	e.fails(call{method: "GET", path: "/api/v1/ping", key: k}, 401, httpx.CodeKeyExpired)
	e.fails(call{method: "GET", path: "/api/v1/credits", key: k}, 401, httpx.CodeKeyExpired)
	if code, _, _ := e.do(call{method: "GET", path: "/api/admin/lines", key: k}); code != 401 {
		t.Fatalf("panel API with an expired key: %d", code)
	}
	// back to never: works again
	set(nil)
	e.ok(call{method: "GET", path: "/api/v1/ping", key: k}, 200)

	// the 7-day notice goes out once per expiry; a new expiry may be noticed again
	if ok, err := e.st.NoticeAPIKeyExpiry(e.ctx, kk.ID); err != nil || !ok {
		t.Fatalf("first notice %v %v", ok, err)
	}
	if ok, _ := e.st.NoticeAPIKeyExpiry(e.ctx, kk.ID); ok {
		t.Fatal("noticed twice")
	}
	if _, err := e.st.UpdateAPIKey(e.ctx, r.ID, kk.ID, false, adminauth.AllScopes, nil, store.KeyExpiry{}); err != nil { // scopes only: the notice stays
		t.Fatal(err)
	}
	if ok, _ := e.st.NoticeAPIKeyExpiry(e.ctx, kk.ID); ok {
		t.Fatal("an edit without a new expiry reset the notice")
	}
	set(&soon)
	if ok, err := e.st.NoticeAPIKeyExpiry(e.ctx, kk.ID); err != nil || !ok {
		t.Fatalf("notice after a new expiry %v %v", ok, err)
	}
}
