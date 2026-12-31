package adminauth

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// sessionService is a Service with a database, sessions of a day and one admin.
func sessionService(t *testing.T) (*Service, *miniredis.Miniredis, func(name, role string) *store.Admin) {
	t.Helper()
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
	b, _ := i18n.Load("en")
	st, mr := store.New(pool), miniredis.RunT(t)
	c, err := cache.New(ctx, cache.Options{Addr: mr.Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{st: st, c: c, b: b, cfg: &config.Config{SessionTTL: 24 * time.Hour}, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))}
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	return s, mr, func(name, role string) *store.Admin {
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		return a
	}
}

// TestLongSessionEnds: a session in use for longer than a month ends with the
// account's others.
func TestLongSessionEnds(t *testing.T) {
	s, mr, mk := sessionService(t)
	ctx := context.Background()
	a := mk("long", "admin")
	w := httptest.NewRecorder()
	if _, err := s.newSession(ctx, w, httptest.NewRequest("POST", "/api/auth/login", nil), a); err != nil {
		t.Fatal(err)
	}
	use := func() error {
		r := httptest.NewRequest("POST", "/api/auth/touch", nil)
		r.AddCookie(w.Result().Cookies()[0])
		_, err := s.fromSession(ctx, r)
		return err
	}
	for range 40 {
		mr.FastForward(20 * time.Hour)
		if err := use(); err != nil {
			t.Fatal(err)
		}
	}
	s.RevokeSessions(ctx, a.ID, "")
	if err := use(); err != errUnauthenticated {
		t.Errorf("after signing out everywhere: %v", err)
	}
}

// TestOwnAccountUnderMyAccount: the account list sets a new password or
// removes the second factor of others; the own ones ask for the password.
func TestOwnAccountUnderMyAccount(t *testing.T) {
	s, _, mk := sessionService(t)
	ctx := context.Background()
	own, other := mk("own", "owner"), mk("oth", "owner")
	call := func(h http.HandlerFunc, p *Principal, a *store.Admin) int {
		r := httptest.NewRequest("POST", "/api/admin/accounts/x/y", nil)
		r.SetPathValue("id", strconv.FormatInt(a.ID, 10))
		w := httptest.NewRecorder()
		h(w, r.WithContext(WithPrincipal(ctx, p)))
		return w.Code
	}
	me, host := &Principal{Role: "owner", Admin: own}, &Principal{Role: "owner", APIKey: true}
	for _, c := range []struct {
		name string
		h    http.HandlerFunc
		p    *Principal
		a    *store.Admin
		want int
	}{
		{"own password", s.newPassword, me, own, http.StatusConflict},
		{"own second factor", s.resetAccount2FA, me, own, http.StatusConflict},
		{"another's password", s.newPassword, me, other, http.StatusOK},
		{"another's second factor", s.resetAccount2FA, me, other, http.StatusNoContent},
		{"password on the host", s.newPassword, host, own, http.StatusOK},
		{"second factor on the host", s.resetAccount2FA, host, own, http.StatusNoContent},
	} {
		if code := call(c.h, c.p, c.a); code != c.want {
			t.Errorf("%s: %d, want %d", c.name, code, c.want)
		}
	}
}

// TestPanelAddressFromTheOwner: the address in e-mail links while no
// PUBLIC_URL is set is the one the owner opens the panel under.
func TestPanelAddressFromTheOwner(t *testing.T) {
	s, _, mk := sessionService(t)
	ctx := context.Background()
	s.set = settings.New(s.st)
	before := s.set.Get().PanelURL
	t.Cleanup(func() { _, _ = s.set.Update(ctx, map[string]any{"panel_url": before}) })
	signIn := func(a *store.Admin, host string) string {
		r := httptest.NewRequest("POST", "http://"+host+"/api/auth/login", nil)
		if _, err := s.newSession(ctx, httptest.NewRecorder(), r, a); err != nil {
			t.Fatal(err)
		}
		return s.set.Get().PanelURL
	}
	if got := signIn(mk("own", "owner"), "panel.example.com:8080"); got != "http://panel.example.com:8080" {
		t.Errorf("the owner's sign-in: %q", got)
	}
	for _, role := range []string{"admin", "staff", "viewer"} {
		if got := signIn(mk("tm-"+role, role), role+".example.com"); got != "http://panel.example.com:8080" {
			t.Errorf("a sign-in as %s: %q", role, got)
		}
	}
}

// TestHalfSignInEnds: a sign-in that waits for its second factor ends with the
// account's sessions (a new password, the account disabled).
func TestHalfSignInEnds(t *testing.T) {
	s, _, mk := sessionService(t)
	ctx := context.Background()
	a, other := mk("half", "admin"), mk("halfother", "admin")
	for _, x := range []*store.Admin{a, other} {
		key := "mfa:" + x.Username
		if err := s.c.KVSet(ctx, key, strconv.FormatInt(x.ID, 10), mfaTTL); err != nil {
			t.Fatal(err)
		}
		if err := s.c.SetAdd(ctx, mfaIndex(x.ID), key, mfaTTL); err != nil {
			t.Fatal(err)
		}
	}
	s.RevokeSessions(ctx, a.ID, "")
	if _, ok, _ := s.c.KVGet(ctx, "mfa:"+a.Username); ok {
		t.Error("the half sign-in is still open")
	}
	if _, ok, _ := s.c.KVGet(ctx, "mfa:"+other.Username); !ok {
		t.Error("another account's sign-in ended too")
	}
}

// Without an answer from the database nobody knows whether a second factor
// is needed: the sign-in fails instead of going on without it.
func TestSecondFactorUnknown(t *testing.T) {
	s, _, mk := sessionService(t)
	a := mk("factor", "admin")
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("POST", "/api/auth/login", nil).WithContext(ctx)
	if need, err := s.secondFactor(r, a); err != nil || need {
		t.Fatalf("no passkey: %v %v", need, err)
	}
	cancel()
	if _, err := s.secondFactor(r, a); err == nil {
		t.Error("the error is lost")
	}
}
