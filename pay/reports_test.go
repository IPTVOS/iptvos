package main

import (
	"fmt"
	"testing"
	"time"
)

func TestReportScopeAndSnapshot(t *testing.T) {
	r, b, _ := invitedOwner(t)
	store := r.s.console.Users[0].Store
	var st payStore
	r.s.j.get("store/"+store, &st)
	st.Refunds = []refundRecord{{Invoice: "item503", Amount: "1.00", Transaction: "refund01"}}
	other := payStore{ID: "st9999999999999999"}
	for _, s := range []payStore{st, other} {
		if err := r.s.j.put("store/"+s.ID, s); err != nil {
			t.Fatal(err)
		}
	}
	when := time.Date(2026, 1, 1, 23, 59, 59, 0, time.UTC).Unix()
	rec := payRecord{Store: store, Created: when, Amount: "1.01", Seen: "paid 1.01", Currency: "EUR", Receipt: &receipt{Coin: "BTC", Hashes: "test-transfer"}}
	put := func(k string, x payRecord) {
		t.Helper()
		if err := r.s.j.put("pay/"+k, x); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 504 {
		put(fmt.Sprintf("item%03d", i), rec)
	}
	rec.Refunded = true
	put("item000", rec)
	rec.Created++
	put("tomorrow", rec)
	rec.Created = when
	rec.Store = other.ID
	put("private", rec)
	q := map[string]any{"from": "2026-01-01", "to": "2026-01-01"}
	first := b.call("report", q, 200)
	if first["total"] != float64(504) || first["totals"].([]any)[0].(map[string]any)["Value"] != "508.03" {
		t.Fatal("scope, refund or rounding")
	}
	if first["rows"].([]any)[0].(map[string]any)["ManualRefund"] != "recorded" {
		t.Fatal("missing manual refund")
	}
	seen := map[string]bool{}
	q["snapshot"] = first["snapshot"]
	q["export"] = true
	if len(b.call("report", q, 200)["rows"].([]any)) != 504 {
		t.Fatal("incomplete export")
	}
	delete(q, "export")
	for i := 0; i < 504; i += reportPage {
		q["offset"] = i
		page := b.call("report", q, 200)
		for _, raw := range page["rows"].([]any) {
			id := raw.(map[string]any)["ID"].(string)
			if id == "private" || id == "tomorrow" || seen[id] {
				t.Fatal("scope or duplicate")
			}
			seen[id] = true
		}
	}
	if len(seen) != 504 {
		t.Fatal("missing rows")
	}
	rec.Store = store
	put("item001", rec)
	b.call("report", q, 422)
	q["offset"] = 0
	q["export"] = true
	b.call("report", q, 422)
	b.call("report", map[string]any{"store": other.ID}, 404)
	b.call("report", map[string]any{"from": "2026-02-30"}, 422)
	b.call("report", map[string]any{"offset": 100}, 422)
	if b.call("report", map[string]any{"status": "manual", "search": "REFUND01"}, 200)["total"] != float64(1) {
		t.Fatal("manual search")
	}
}
