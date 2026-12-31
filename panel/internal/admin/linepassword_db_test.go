package admin

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestLinePasswordTooLong: a password longer than the panel can keep is
// refused with a reason, on create and on edit (API v1 uses the same two).
func TestLinePasswordTooLong(t *testing.T) {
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
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	cfg := &config.Config{SecretKey: "linepassword-test-secret-key", SessionTTL: time.Hour}
	guard, err := adminauth.New(cfg, st, c, b, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	guard.SetSettings(set)
	h := New(cfg, b, log, auth.NewService(st, c), st, c, nil, guard, nil, set, nil, nil, nil, nil, nil, nil, nil)
	owner := &adminauth.Principal{Admin: &store.Admin{ID: 1, Role: "owner"}, Role: "owner"}
	call := func(fn http.HandlerFunc, method, id, body string) (int, string) {
		r := httptest.NewRequest(method, "/api/admin/lines/"+id, strings.NewReader(body))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		fn(w, r.WithContext(adminauth.WithPrincipal(r.Context(), owner)))
		return w.Code, w.Body.String()
	}
	u, err := st.CreateUser(ctx, store.NewUser{Username: "lpw" + words.Digits(8), PasswordHash: "x", Status: "active", MaxConnections: 1, LangPreference: "en", Kind: "line", AdultMode: "allow"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE username LIKE 'lpw%'`) })
	id := strconv.FormatInt(u.ID, 10)
	for _, c := range []struct {
		pw   string
		edit int
	}{
		{strings.Repeat("a", 72), http.StatusOK},
		{strings.Repeat("a", 73), http.StatusBadRequest},
		{strings.Repeat("ü", 36), http.StatusOK},
		{strings.Repeat("ü", 37), http.StatusBadRequest}, // 37 letters, 74 bytes
	} {
		code, body := call(h.updateLine, "PATCH", id, `{"password":"`+c.pw+`"}`)
		if code != c.edit || (code != http.StatusOK && !strings.Contains(body, "count as two")) {
			t.Errorf("edit, %d bytes: %d %s", len(c.pw), code, body)
		}
		want := c.edit
		if want == http.StatusOK {
			want = http.StatusCreated
		}
		code, body = call(h.createLine, "POST", "", `{"username":"lpw`+words.Digits(9)+`","password":"`+c.pw+`"}`)
		if code != want || (code != http.StatusCreated && !strings.Contains(body, "count as two")) {
			t.Errorf("create, %d bytes: %d %s", len(c.pw), code, body)
		}
	}
}
