package adminauth

import (
	"context"
	"encoding/json"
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
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestHostRecovery (#186: iptvos admin password|unlock): with the host's
// ADMIN_TOKEN (or as the owner) a team account gets a new random password,
// shown once, that signs in; the account's and an address's failed sign-ins
// are forgotten; an admin who is not the owner may do none of it.
// Runs against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestHostRecovery(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	st := store.New(pool)
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{st: st, c: c, b: b, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))}
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	mk := func(name, role string) *store.Admin {
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	sam := mk("rc-sam", "admin")
	other := mk("rc-other", "admin")
	call := func(p *Principal, h http.HandlerFunc, path, id, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		if id != "" {
			r.SetPathValue("id", id)
		}
		r = r.WithContext(WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	key := &Principal{APIKey: true, Role: "owner"}
	id := strconv.FormatInt(sam.ID, 10)

	// not the owner: refused
	if w := call(&Principal{Admin: other, Role: "admin"}, s.newPassword, "/x", id, ""); w.Code != http.StatusForbidden {
		t.Fatalf("an admin sets another admin's password: %d", w.Code)
	}
	_, _ = c.Hit(ctx, "rl:login:acct:"+strings.ToLower(sam.Username), 15*time.Minute)
	w := call(key, s.newPassword, "/x", id, "")
	var out struct{ Username, Password string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Username != sam.Username || len(out.Password) < 20 ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("new password: %d %s", w.Code, w.Body)
	}
	got, err := st.AdminByID(ctx, sam.ID)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(got.PasswordHash), []byte(out.Password)) != nil {
		t.Fatalf("the new password does not sign in: %v", err)
	}
	if s.failedTooOften(ctx, "login:acct:"+strings.ToLower(sam.Username), 0) {
		t.Fatal("the account's failed sign-ins stay after a new password")
	}

	for i := 0; i < 12; i++ {
		_, _ = c.Hit(ctx, "rl:login:acct:"+strings.ToLower(sam.Email), 15*time.Minute)
		_, _ = c.Hit(ctx, "rl:login:ip:203.0.113.7", 15*time.Minute)
		_, _ = c.Hit(ctx, "rl:mfa:"+id, 15*time.Minute) // wrong codes after the right password
	}
	if w := call(key, s.unlockAccount, "/x", id, ""); w.Code != http.StatusNoContent || s.failedTooOften(ctx, "login:acct:"+strings.ToLower(sam.Email), 0) {
		t.Fatalf("unlock the account: %d", w.Code)
	}
	if s.failedTooOften(ctx, "mfa:"+id, 0) {
		t.Fatal("the account's wrong codes still count")
	}
	if w := call(key, s.unlockAddress, "/x", "", `{"ip":"203.0.113.7"}`); w.Code != http.StatusNoContent || s.failedTooOften(ctx, "login:ip:203.0.113.7", 0) {
		t.Fatalf("unlock the address: %d", w.Code)
	}
	if w := call(key, s.unlockAddress, "/x", "", `{"ip":"not-an-ip"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("a bad address: %d", w.Code)
	}
}

// TestResetLinks: a password or e-mail address that changed ends the links
// sent before it, and of two used at once one counts. An invitation from
// before the update works until a password is set.
func TestResetLinks(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	st := store.New(pool)
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{st: st, c: c, b: b, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))}
	name := "rl-ann" + strconv.FormatInt(time.Now().UnixNano(), 36)
	a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: "admin", Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	for tok, v := range map[string]string{"invite": resetValue(a, true), "reset": resetValue(a, false), "other": resetValue(a, false), "old": strconv.FormatInt(a.ID, 10), "old-invite": strconv.FormatInt(a.ID, 10) + ":invite", "old-2": strconv.FormatInt(a.ID, 10)} {
		if err := c.KVSet(ctx, resetKey(tok), v, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	use := func(tok string) int {
		w := httptest.NewRecorder()
		s.reset(w, httptest.NewRequest("POST", "/api/auth/reset", strings.NewReader(`{"token":"`+tok+`","password":"A-new-pass-11"}`)))
		return w.Code
	}
	check := func(tok string) (int, string) {
		w := httptest.NewRecorder()
		s.resetCheck(w, httptest.NewRequest("GET", "/api/auth/reset?token="+tok, nil))
		return w.Code, w.Body.String()
	}
	if code, body := check("invite"); code != 200 || !strings.Contains(body, `"invite":true`) {
		t.Fatalf("invitation: %d %s", code, body)
	}
	if code, body := check("old-invite"); code != 200 || !strings.Contains(body, `"invite":true`) {
		t.Fatalf("an invitation sent before the update: %d %s", code, body)
	}
	if code := use("old-invite"); code != http.StatusNoContent {
		t.Fatalf("an invitation sent before the update does not set the password: %d", code)
	}
	a, _ = st.AdminByID(ctx, a.ID)
	for _, tok := range []string{"reset", "other", "twin"} {
		if err := c.KVSet(ctx, resetKey(tok), resetValue(a, false), time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	codes := make(chan int, 2) // two links used at the same moment
	for _, tok := range []string{"reset", "twin"} {
		go func() { codes <- use(tok) }()
	}
	if one, two := <-codes, <-codes; one+two != http.StatusNoContent+http.StatusBadRequest {
		t.Fatalf("two links at once: %d and %d", one, two)
	}
	for _, tok := range []string{"invite", "other", "old", "old-2"} {
		if code, _ := check(tok); code != http.StatusBadRequest {
			t.Errorf("%s: shown as valid after the password was set: %d", tok, code)
		}
		if code := use(tok); code != http.StatusBadRequest {
			t.Errorf("%s: works after the password was set: %d", tok, code)
		}
	}
	a, _ = st.AdminByID(ctx, a.ID)
	moved := *a
	moved.Email = "elsewhere@example.com"
	if resetValue(&moved, false) == resetValue(a, false) {
		t.Error("a link sent to the former address stays valid")
	}
}

// TestPasswordCheckLimit: asking for the own password again counts the wrong
// ones only, and says that there were too many.
func TestPasswordCheckLimit(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	s := &Service{st: store.New(pool), c: c, b: b, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))}
	pw, _ := bcrypt.GenerateFromPassword([]byte("right-password"), bcrypt.MinCost)
	name := "pc" + strconv.FormatInt(time.Now().UnixNano(), 36)
	a, err := s.st.CreateAdmin(ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: string(pw), Role: "admin", Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(pw string) (int, string) {
		r := httptest.NewRequest("POST", "/api/auth/totp/disable", strings.NewReader(`{"password":"`+pw+`"}`))
		w := httptest.NewRecorder()
		s.totpDisable(w, r.WithContext(WithPrincipal(ctx, &Principal{Admin: a, Role: "admin"})))
		return w.Code, w.Body.String()
	}
	for i := range 15 {
		if code, body := ask("right-password"); code != http.StatusNoContent {
			t.Fatalf("the right password, time %d: %d %s", i+1, code, body)
		}
	}
	// many at the same moment: no more than ten are looked at
	codes := make(chan int, 60)
	for range cap(codes) {
		go func() { code, _ := ask("wrong"); codes <- code }()
	}
	looked := 0
	for range cap(codes) {
		if code := <-codes; code == http.StatusBadRequest {
			looked++
		} else if code != http.StatusTooManyRequests {
			t.Errorf("a wrong password: %d", code)
		}
	}
	if looked != 10 {
		t.Errorf("%d of 60 wrong passwords at once were looked at", looked)
	}
	s.resetLimit(ctx, "pwcheck:"+strconv.FormatInt(a.ID, 10))
	for range 10 {
		if code, _ := ask("wrong"); code != http.StatusBadRequest {
			t.Fatalf("a wrong password: %d", code)
		}
	}
	if code, body := ask("right-password"); code != http.StatusTooManyRequests || !strings.Contains(body, b.T("en", "error.too_many_attempts")) {
		t.Errorf("after too many wrong ones: %d %s", code, body)
	}

	// signing in: the same for an account, from however many addresses
	for i := range cap(codes) {
		go func() {
			r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"login":"`+name+`","password":"wrong"}`))
			r.RemoteAddr = "198.51.100." + strconv.Itoa(i+1) + ":1000"
			w := httptest.NewRecorder()
			s.login(w, r)
			codes <- w.Code
		}()
	}
	looked = 0
	for range cap(codes) {
		if code := <-codes; code == http.StatusUnauthorized {
			looked++
		} else if code != http.StatusTooManyRequests {
			t.Errorf("a wrong sign-in: %d", code)
		}
	}
	if looked != 10 {
		t.Errorf("%d of 60 wrong sign-ins at once were looked at", looked)
	}
}

// failedTooOften: more than max failures were counted for key (counted by the caller).
func (s *Service) failedTooOften(ctx context.Context, key string, max int64) bool {
	v, ok, err := s.c.KVGet(ctx, "rl:"+key)
	if err != nil || !ok {
		return false
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n > max
}
