package adminauth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestPauseAllLines: the account above (or the team) pauses every line of a
// reseller; the pause covers the accounts below it (also one created later),
// leaves the parent and the siblings alone, is reported in the account's
// view, and resuming lifts it. Lines are refused through the plans service's
// in-memory set exactly as in the running panel (auth.CheckAccount →
// ErrSuspended). Nobody pauses their own lines or a team account's, and a
// pause the team set is lifted by the team only.
// Runs against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestPauseAllLines(t *testing.T) {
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
	logger := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	s := &Service{st: st, b: b, log: logger}
	planSvc := plans.New(st, nil, logger)
	hooked := 0
	s.SetLinesPausedHook(func(ctx context.Context) { hooked++; planSvc.Refresh(ctx) })
	prev := auth.SuspendedOwner
	auth.SuspendedOwner = planSvc.Suspended
	defer func() { auth.SuspendedOwner = prev }()
	plays := func(owner int64) bool {
		t.Helper()
		err := auth.CheckAccount(&store.User{Status: "active", OwnerID: &owner})
		if err != nil && !errors.Is(err, auth.ErrSuspended) {
			t.Fatalf("unexpected refusal: %v", err)
		}
		return err == nil
	}

	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	account := func(name, role string, parent *int64) *store.Admin {
		t.Helper()
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en", ParentID: parent})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	owner := account("pl-owner", "owner", nil)
	top := account("pl-top", "reseller", nil)
	res := account("pl-res", "reseller", &top.ID)
	sub := account("pl-sub", "reseller", &res.ID)
	sibling := account("pl-sib", "reseller", &top.ID)

	as := func(a *store.Admin) *Principal { return &Principal{Admin: a, Role: a.Role} }
	patch := func(p *Principal, target int64, body string) (int, string) {
		t.Helper()
		r := httptest.NewRequest("PATCH", "/api/admin/accounts/"+strconv.FormatInt(target, 10), strings.NewReader(body))
		r.SetPathValue("id", strconv.FormatInt(target, 10))
		r = r.WithContext(WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		s.patchAccount(w, r)
		return w.Code, w.Body.String()
	}
	paused := func() map[int64]bool {
		t.Helper()
		m, err := st.SuspendedAccounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	if m := paused(); m[res.ID] || m[sub.ID] {
		t.Fatal("nothing is paused yet")
	}
	code, body := patch(as(top), res.ID, `{"lines_paused":true}`)
	if code != http.StatusOK || !strings.Contains(body, `"lines_paused":true`) {
		t.Fatalf("top pauses its reseller: %d %s", code, body)
	}
	if hooked != 1 {
		t.Fatalf("hook ran %d times, want 1", hooked)
	}
	m := paused()
	if !m[res.ID] || !m[sub.ID] {
		t.Fatalf("the reseller and its sub-reseller are paused: %v", m)
	}
	if m[top.ID] || m[sibling.ID] {
		t.Fatalf("the parent and the sibling play on: %v", m)
	}
	if plays(res.ID) || plays(sub.ID) || !plays(top.ID) || !plays(sibling.ID) {
		t.Fatal("lines of the paused tree are refused, the others play")
	}
	// A sub-reseller created below the paused reseller is paused at once.
	r := httptest.NewRequest("POST", "/api/admin/accounts", nil)
	r = r.WithContext(WithPrincipal(r.Context(), as(res)))
	late, ok := s.createAdmin(httptest.NewRecorder(), r, accountInput{Username: "pl-late" + sfx, Email: "pl-late" + sfx + "@example.com", Password: "Correct-Horse-9-Battery", Role: "reseller", ParentID: &res.ID, Verified: true})
	if !ok {
		t.Fatal("creating a sub-reseller below the paused reseller")
	}
	if plays(late.ID) {
		t.Fatal("a sub-reseller created below a paused reseller plays")
	}

	// Nobody lifts a pause from below (the account is not below it: 404), nor
	// pauses or resumes their own lines through the API token's rules either.
	if code, _ := patch(as(res), res.ID, `{"lines_paused":false}`); code != http.StatusNotFound {
		t.Fatalf("a reseller resumes its own lines: %d, want 404", code)
	}
	if code, _ := patch(as(res), sibling.ID, `{"lines_paused":true}`); code != http.StatusNotFound {
		t.Fatalf("a reseller pauses an account that is not below it: %d, want 404", code)
	}
	if code, _ := patch(as(res), sub.ID, `{"lines_paused":false}`); code != http.StatusOK || !paused()[sub.ID] {
		t.Fatalf("the reseller's own switch on its sub-reseller does not lift the pause above: %d", code)
	}
	// A pause the team sets is lifted by the team only.
	if code, _ := patch(as(owner), top.ID, `{"lines_paused":true}`); code != http.StatusOK {
		t.Fatalf("owner pauses a top-level reseller: %d", code)
	}
	if code, body := patch(as(owner), sibling.ID, `{"lines_paused":true}`); code != http.StatusOK || !strings.Contains(body, `"lines_paused_by_team":true`) {
		t.Fatalf("owner pauses a reseller: %d %s", code, body)
	}
	if code, _ := patch(as(top), sibling.ID, `{"lines_paused":false}`); code != http.StatusForbidden {
		t.Fatalf("the top-level reseller lifts the team's pause: %d, want 403", code)
	}
	if code, _ := patch(as(owner), sibling.ID, `{"lines_paused":false}`); code != http.StatusOK {
		t.Fatalf("owner resumes: %d", code)
	}
	// A team account has no lines to pause.
	admin := account("pl-admin", "admin", nil)
	if code, _ := patch(as(owner), admin.ID, `{"lines_paused":true}`); code != http.StatusBadRequest {
		t.Fatalf("pausing a team account: %d, want 400", code)
	}

	// Resume: the top-level reseller's tree plays again once both pauses are lifted.
	if code, _ := patch(as(owner), top.ID, `{"lines_paused":false}`); code != http.StatusOK {
		t.Fatal("owner resumes")
	}
	if code, _ := patch(as(top), res.ID, `{"lines_paused":false}`); code != http.StatusOK {
		t.Fatal("top resumes")
	}
	if m := paused(); m[res.ID] || m[sub.ID] || m[top.ID] || m[late.ID] {
		t.Fatalf("everything plays again: %v", m)
	}
	if !plays(res.ID) || !plays(sub.ID) || !plays(late.ID) {
		t.Fatal("the lines play again after resuming")
	}
}
