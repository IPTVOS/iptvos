package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// TestLockedLineSignIn: while a line is locked after wrong passwords from
// elsewhere, its customer gets the usual refusal but is not counted towards
// the address ban; wrong passwords of an unlocked line still are.
func TestLockedLineSignIn(t *testing.T) {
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
	h.st, h.set = store.New(pool), settings.New(nil)
	if h.c, err = cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	h.auth = auth.NewService(h.st, h.c)
	h.xc = xtream.New(&config.Config{}, h.b, h.log, h.auth, h.st, h.c, h.set, nil, nil)
	limit := 2
	h.set.Get().BruteforceMax = limit
	signIn := func(line, ip string) {
		t.Helper()
		r := billedRequest(nil, http.MethodPost, "/api/account/login", `{"username":"`+line+`","password":"x"}`)
		r.RemoteAddr = ip + ":1000"
		w := httptest.NewRecorder()
		h.accountLogin(w, r)
		if w.Code != http.StatusUnauthorized || errorCode(t, w) != "error.account_login" {
			t.Errorf("%s: %d %s", line, w.Code, w.Body)
		}
	}
	line := "locked" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := h.c.KVSet(ctx, "bf:lock:"+line, "1", time.Minute); err != nil {
		t.Fatal(err)
	}
	for range limit + 1 {
		signIn(line, "192.0.2.10")
	}
	if h.c.IPBanned(ctx, "192.0.2.10") {
		t.Error("the customer of a locked line was banned")
	}
	for range limit {
		signIn(line+"b", "192.0.2.11")
	}
	if !h.c.IPBanned(ctx, "192.0.2.11") {
		t.Error("wrong passwords no longer ban the address")
	}

	// Wrong passwords lock the name they were for, from any address and
	// however it was typed: in the sign-in, when a customer adds a line, and
	// for a customer's e-mail address.
	name := "guessed" + strconv.FormatInt(time.Now().UnixNano(), 36)
	customer := &session{Customer: &store.Customer{ID: 1, Email: "x@example.com"}}
	try := func(ip, body string, next func(http.ResponseWriter, *http.Request)) {
		t.Helper()
		r := billedRequest(nil, http.MethodPost, "/api/account/login", body)
		r.RemoteAddr = ip + ":1000"
		w := httptest.NewRecorder()
		next(w, r)
		if w.Code != http.StatusUnauthorized || errorCode(t, w) != "error.account_login" {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	add := func(w http.ResponseWriter, r *http.Request) { h.accountAddLine(w, r, customer) }
	try("192.0.2.21", `{"username":" `+name+`","password":"x"}`, h.accountLogin)
	try("192.0.2.22", `{"username":"`+name+`  ","password":"x"}`, h.accountLogin)
	try("192.0.2.23", `{"username":"`+name+`b","password":"x"}`, add)
	try("192.0.2.24", `{"username":"`+name+`b ","password":"x"}`, add)
	try("192.0.2.25", `{"email":"`+name+`@example.com","password":"x"}`, h.accountLogin)
	try("192.0.2.26", `{"email":" `+strings.ToUpper(name)+`@example.com","password":"x"}`, h.accountLogin)
	for _, n := range []string{name, name + "b", customerName(name + "@example.com")} {
		if !h.xc.LineLocked(httptest.NewRequest("GET", "/", nil), n) {
			t.Errorf("%s is not locked", n)
		}
	}
	hash, err := auth.HashPassword("right-password")
	if err != nil {
		t.Fatal(err)
	}
	c, err := h.st.CreateCustomer(ctx, name+"@example.com", "", hash, "en", true, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id = $1`, c.ID) })
	for range limit + 1 {
		try("192.0.2.27", `{"email":"`+name+`@example.com","password":"right-password"}`, h.accountLogin)
	}
	if h.c.IPBanned(ctx, "192.0.2.27") {
		t.Error("the customer of a locked account was banned")
	}
}
