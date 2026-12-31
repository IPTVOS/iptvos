package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestSelfPasswordRule: a customer's own line password follows the rule of the
// admin area: what the panel cannot keep, or a playlist address cannot carry,
// is refused with a reason.
func TestSelfPasswordRule(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	h := billedHandler(t)
	h.st, h.bill = store.New(pool), nil
	if h.c, err = cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if h.box, err = secure.NewBox("selfpassword-test-secret-key"); err != nil {
		t.Fatal(err)
	}
	_, _ = pool.Exec(ctx, `DELETE FROM users WHERE username = 'self-password'`)
	u, err := h.st.CreateUser(ctx, store.NewUser{Username: "self-password", PasswordHash: "x", Status: "active", MaxConnections: 1, LangPreference: "en", Kind: "line", AdultMode: "allow"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		pw   string
		want int
	}{
		{"", http.StatusOK}, // a random one
		{strings.Repeat("a", 64), http.StatusOK},
		{strings.Repeat("a", 65), http.StatusBadRequest},
		{"seven77", http.StatusBadRequest},
		{strings.Repeat("ş", 40), http.StatusBadRequest}, // 40 letters, 80 bytes
		{"with space", http.StatusBadRequest},
		{"with/slash", http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		h.selfPassword(w, httptest.NewRequest(http.MethodPost, "/api/account/lines/1/password", strings.NewReader(`{"password":"`+c.pw+`"}`)), &session{}, u)
		if w.Code != c.want || (c.want != http.StatusOK && errorCode(t, w) != "error.password_length") {
			t.Errorf("%q: %d %s", c.pw, w.Code, w.Body.String())
		}
	}
}
