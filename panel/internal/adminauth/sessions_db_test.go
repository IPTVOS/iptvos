package adminauth

import (
	"context"
	"io"
	"log/slog"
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
