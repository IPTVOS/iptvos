package adminauth

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestMoneyReceivedCurrency: the money a reseller notes for credits it gives
// is in its own currency, which the dialog shows; without a payment setup, and
// for the team, in the operator's. The margin adds up that currency only.
func TestMoneyReceivedCurrency(t *testing.T) {
	ctx, _, st, s, account := accountEnv(t)
	cfg, err := st.BillingConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	top := account("mtop", store.RoleReseller, nil)
	mid := account("mmid", store.RoleReseller, &top.ID)
	sub := account("msub", store.RoleReseller, &mid.ID)
	plain := account("mplain", store.RoleReseller, &top.ID)
	owner := account("mowner", "owner", nil)
	if _, err := st.AdjustCredits(ctx, top.ID, store.Grant{Amount: credit.Whole(200)}); err != nil {
		t.Fatal(err)
	}
	for id, cur := range map[int64]string{top.ID: "USD", mid.ID: "TRY"} {
		if err := st.SaveSellerBillingConfig(ctx, id, &store.BillingConfig{Currency: cur}); err != nil {
			t.Fatal(err)
		}
	}
	type entry struct {
		ValueCents *int64 `json:"value_cents"`
		Currency   string `json:"currency"`
	}
	give := func(by, to *store.Admin, cents int) (shown string, last entry) {
		t.Helper()
		call := func(method, body string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "/x", strings.NewReader(body))
			r.SetPathValue("id", strconv.FormatInt(to.ID, 10))
			r = r.WithContext(WithPrincipal(ctx, &Principal{Admin: by, Role: by.Role}))
			w := httptest.NewRecorder()
			if method == "POST" {
				s.changeAccountCredits(w, r)
			} else {
				s.accountCredits(w, r)
			}
			if w.Code != 200 {
				t.Fatalf("%s: %d %s", method, w.Code, w.Body)
			}
			return w
		}
		call("POST", `{"amount":10,"value_cents":`+strconv.Itoa(cents)+`}`)
		var out struct {
			Log      []entry `json:"log"`
			Currency string  `json:"currency"`
		}
		if err := json.Unmarshal(call("GET", "").Body.Bytes(), &out); err != nil || len(out.Log) == 0 {
			t.Fatalf("history: %v", err)
		}
		return out.Currency, out.Log[0]
	}
	for _, c := range []struct {
		name   string
		by, to *store.Admin
		want   string
	}{
		{"a seller above another", top, mid, "USD"},
		{"a sub-reseller with its own currency", mid, sub, "TRY"},
		{"the team", owner, plain, cfg.Currency},
	} {
		shown, last := give(c.by, c.to, 5000)
		if shown != c.want || last.Currency != c.want || last.ValueCents == nil || *last.ValueCents != 5000 {
			t.Errorf("%s: shown %s, booked %+v, want %s", c.name, shown, last, c.want)
		}
	}
	if cur, err := st.MoneyCurrency(ctx, &plain.ID); err != nil || cur != cfg.Currency {
		t.Errorf("a reseller without a payment setup: %q, %v", cur, err)
	}
	// bought in USD, sold in TRY: the cost is not known in TRY
	m, err := st.SellerMarginOf(ctx, mid.ID)
	if err != nil || m.Currency != "TRY" || m.CostPerCredit != nil || m.Revenue30 != 5000 || m.Sold30 != credit.Whole(10) {
		t.Errorf("margin: %+v, %v", m, err)
	}
}
