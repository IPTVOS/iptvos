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

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestResellerTakesCreditsBack: a reseller gives credits to an account
// directly below it and takes some back (at most its balance), booked in both
// histories with note and actor; it cannot take from an account that is not
// directly below it, nor more than the balance. Staff keep the correction.
// Runs against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestResellerTakesCreditsBack(t *testing.T) {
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
	s := &Service{st: st, b: b, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))}

	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	account := func(name, role string, parent *int64, credits int) *store.Admin {
		t.Helper()
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en", ParentID: parent})
		if err != nil {
			t.Fatal(err)
		}
		if credits > 0 {
			if _, err := st.AdjustCredits(ctx, a.ID, store.Grant{Amount: credit.Whole(int64(credits))}); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	balance := func(id int64) float64 { // in credits
		t.Helper()
		a, err := st.AdminByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.Credits.Float()
	}
	call := func(p *Principal, target int64, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/admin/accounts/"+strconv.FormatInt(target, 10)+"/credits", strings.NewReader(body))
		r.SetPathValue("id", strconv.FormatInt(target, 10))
		r = r.WithContext(WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		s.changeAccountCredits(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	as := func(a *store.Admin) *Principal { return &Principal{Admin: a, Role: a.Role} }

	owner := account("owner", "owner", nil, 0)
	super := account("super", store.RoleReseller, nil, 100)
	res := account("res", store.RoleReseller, &super.ID, 0)
	sub := account("sub", store.RoleReseller, &res.ID, 0)
	other := account("other", store.RoleReseller, nil, 50)
	otherRes := account("otherres", store.RoleReseller, &other.ID, 20)

	// give 30, take back 10 with a note
	if code, out := call(as(super), res.ID, `{"amount":30}`); code != 200 || out["credits"] != float64(30) {
		t.Fatalf("give: %d %v", code, out)
	}
	if code, out := call(as(super), res.ID, `{"amount":-10,"note":"not paid"}`); code != 200 || out["credits"] != float64(20) {
		t.Fatalf("take back: %d %v", code, out)
	}
	if balance(super.ID) != 80 || balance(res.ID) != 20 {
		t.Fatalf("balances after the take-back: super %v res %v", balance(super.ID), balance(res.ID))
	}
	subLog, err := st.CreditLog(ctx, res.ID, 10)
	if err != nil || len(subLog) == 0 {
		t.Fatalf("sub-account history: %v %v", subLog, err)
	}
	if e := subLog[0]; e.Reason != "transfer_out" || e.Delta != credit.Whole(-10) || e.Note != "not paid" || e.ActorID == nil || *e.ActorID != super.ID ||
		e.CounterpartyID == nil || *e.CounterpartyID != super.ID {
		t.Fatalf("sub-account row: %+v", e)
	}
	topLog, err := st.CreditLog(ctx, super.ID, 10)
	if err != nil || len(topLog) == 0 {
		t.Fatalf("reseller history: %v %v", topLog, err)
	}
	if e := topLog[0]; e.Reason != "transfer_in" || e.Delta != credit.Whole(10) || e.Note != "not paid" || e.ActorID == nil || *e.ActorID != super.ID ||
		e.CounterpartyID == nil || *e.CounterpartyID != res.ID || e.Balance != credit.Whole(80) {
		t.Fatalf("reseller row: %+v", e)
	}

	// refusals: nothing changes
	for _, c := range []struct {
		name   string
		p      *Principal
		target int64
		body   string
		status int
	}{
		{"more than the balance", as(super), res.ID, `{"amount":-21}`, http.StatusConflict},
		{"someone else's account", as(super), otherRes.ID, `{"amount":-5}`, http.StatusNotFound},
		{"an account two levels down", as(super), sub.ID, `{"amount":-1}`, http.StatusNotFound},
		{"from the account above", as(res), super.ID, `{"amount":-1}`, http.StatusNotFound},
		{"from itself", as(super), super.ID, `{"amount":-1}`, http.StatusNotFound},
		{"with money received", as(super), res.ID, `{"amount":-1,"value_cents":100}`, http.StatusBadRequest},
	} {
		if code, out := call(c.p, c.target, c.body); code != c.status {
			t.Errorf("%s: %d %v, want %d", c.name, code, out, c.status)
		}
	}
	if balance(super.ID) != 80 || balance(res.ID) != 20 || balance(otherRes.ID) != 20 || balance(other.ID) != 50 {
		t.Fatalf("a refusal changed a balance: super %v res %v otherres %v other %v",
			balance(super.ID), balance(res.ID), balance(otherRes.ID), balance(other.ID))
	}
	// the whole balance, down to 0
	if code, out := call(as(super), res.ID, `{"amount":-20}`); code != 200 || out["credits"] != float64(0) || balance(super.ID) != 100 {
		t.Fatalf("take back all: %d %v super %v", code, out, balance(super.ID))
	}
	// the store refuses an account that is not directly below
	if _, err := st.TakeBackCredits(ctx, super.ID, otherRes.ID, store.Grant{Amount: 1}); err != store.ErrNotFound {
		t.Fatalf("store, not below: %v", err)
	}
	// staff keep the correction (against the system, not the reseller above)
	if code, out := call(as(owner), otherRes.ID, `{"amount":-5}`); code != 200 || out["credits"] != float64(15) || balance(other.ID) != 50 {
		t.Fatalf("staff correction: %d %v other %v", code, out, balance(other.ID))
	}
}
