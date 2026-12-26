package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func cartRig(t *testing.T) (*rig, *consoleBrowser, payStore, []basketChoice) {
	t.Helper()
	r, b := commerceRig(t)
	capacity := 2
	b.call("product", catalogItem{Name: "Small", Amount: "2.01", Capacity: &capacity}, 204)
	b.call("product", catalogItem{Name: "Large", Amount: "5.05", Capacity: &capacity}, 204)
	var st payStore
	k := "store/" + r.s.console.Users[0].Store
	if !r.s.j.get(k, &st) {
		t.Fatal("store")
	}
	b.call("discount", promotion{Code: "HALF", Product: st.Products[1].ID, Percent: 50}, 204)
	if !r.s.j.get(k, &st) {
		t.Fatal("discount")
	}
	a, z := st.Products[0], st.Products[1]
	return r, b, st, []basketChoice{{Product: a.ID, Revision: a.Revision, Quantity: 2}, {Product: z.ID, Revision: z.Revision, Quantity: 1, Discount: "HALF", DiscountRevision: st.Discounts[0].Revision}}
}
func cartInput(ref string, items []basketChoice) map[string]any {
	return map[string]any{"order": ref, "amount": "6.55", "items": items}
}

func TestBasketSnapshot(t *testing.T) {
	r, b, st, items := cartRig(t)
	req := cartInput("sale1", items)
	id := b.call("create", req, 200)["id"].(string)
	for _, term := range []string{"half", "small"} {
		if b.call("report", map[string]string{"search": term}, 200)["total"] != float64(1) {
			t.Fatal("missing invoice in reports")
		}
	}
	var rec payRecord
	if !r.s.j.get("pay/"+id, &rec) || !validBasket(rec.Sale, rec.Amount) || rec.Sale.Quantity != 3 || rec.Sale.Items[1].Total != "2.53" || rec.Sale.Items[0].Name != "Small" {
		t.Fatal("lines")
	}
	b.call("create", cartInput("sale2", items), 409)
	b.call("create", map[string]string{"order": "sale1", "amount": "6.55"}, 409)
	items[0].Quantity = 1
	b.call("create", req, 409)
	items[0].Quantity = 2
	item := st.Products[0]
	item.Name = "Updated"
	item.Amount = "9.00"
	b.call("product", item, 204)
	result := b.call("create", req, 200)
	if result["id"] != id || len(r.f.invoices) != 1 {
		t.Fatal("changed replay")
	}
	r.f.set(id, "expired", "0.00")
	r.s.sweep(context.Background())
	if r.s.products(st)[0].Allocated != 0 {
		t.Fatal("unpaid expiry held stock")
	}
	b.call("create", cartInput("sale2", items), 409)
	rec.Sale.Items[1].Total = "2.52"
	if validBasket(rec.Sale, rec.Amount) {
		t.Fatal("changed snapshot")
	}
}

func TestBasketLimits(t *testing.T) {
	r, b, st, items := cartRig(t)
	b.call("create", cartInput("one", []basketChoice{}), 422)
	b.call("create", cartInput("one", make([]basketChoice, 21)), 422)
	b.call("create", cartInput("one", []basketChoice{items[1], items[1]}), 422)
	req := cartInput("one", items)
	req["amount"] = "0.01"
	b.call("create", req, 409)
	req["amount"] = "6.55"
	req["product"] = items[1].Product
	b.call("create", req, 422)
	delete(req, "product")
	items[0].Quantity = -1
	b.call("create", req, 422)
	items[0].Quantity = 2
	items[1].DiscountRevision = "stale"
	b.call("create", req, 409)
	items[1].DiscountRevision = st.Discounts[0].Revision
	items[0].Discount = "HALF"
	items[0].DiscountRevision = st.Discounts[0].Revision
	b.call("create", req, 422)
	items[0].Product = "other-store"
	b.call("create", req, 409)
	if len(r.f.invoices) != 0 {
		t.Fatal("unexpected invoice")
	}
}

func TestBasketInterrupted(t *testing.T) {
	r, b, st, items := cartRig(t)
	var failed atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == "POST" && strings.HasPrefix(req.URL.Path, "/invoices/order_id/") && !failed.Swap(true) {
			r.f.ServeHTTP(httptest.NewRecorder(), req)
			close(started)
			select {
			case <-release:
			case <-time.After(5 * time.Second):
			}
			w.WriteHeader(502)
			return
		}
		r.f.ServeHTTP(w, req)
	}))
	defer fake.Close()
	r.s.b.base = fake.URL
	copyBrowser := *b
	done := make(chan struct{})
	go func() { defer close(done); copyBrowser.call("create", cartInput("first", items), 502) }()
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("no request")
	}
	b.call("create", cartInput("racing", items), 429)
	close(release)
	<-done
	if len(r.s.heldBaskets(st.ID)) != 1 || r.s.products(st)[0].Allocated != 2 {
		t.Fatal("missing reserved stock")
	}
	b.call("create", cartInput("other", items), 409)
	item := st.Products[0]
	item.Archived = true
	b.call("product", item, 204)
	result := b.call("create", cartInput("first", items), 200)
	if result["id"] != "inv1" || len(r.f.invoices) != 1 || len(r.s.heldBaskets(st.ID)) != 0 || r.s.products(st)[0].Allocated != 2 {
		t.Fatal("recovery")
	}
	r.f.set("inv1", "expired", "1.00")
	r.s.sweep(context.Background())
	if r.s.products(st)[1].Allocated != 1 {
		t.Fatal("partial payment released units")
	}
}

func TestQuickSaleRecoveryAndPrivacy(t *testing.T) {
	r, b, _ := buyerRig(t)
	qty := 1
	b.call("product", catalogItem{Name: "Reserved", Amount: "6.55", Capacity: &qty}, 204)
	var st payStore
	if !r.s.j.get("store/"+r.s.console.Users[0].Store, &st) {
		t.Fatal("no store")
	}
	item := st.Products[0]
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == "POST" && strings.HasPrefix(req.URL.Path, "/invoices/order_id/") {
			r.f.ServeHTTP(httptest.NewRecorder(), req)
			w.WriteHeader(502)
			return
		}
		r.f.ServeHTTP(w, req)
	}))
	defer fake.Close()
	old := r.s.b.base
	r.s.b.base = fake.URL
	req := map[string]string{"order": "lost", "product": item.ID, "amount": "6.55", "email": "buyer@example.test"}
	b.call("create", req, 502)
	r.s.b.base = old
	if r.s.products(st)[0].Allocated != 1 {
		t.Fatal("quick sale not held")
	}
	b.call("create", cartInput("basket", []basketChoice{{Product: item.ID, Revision: item.Revision, Quantity: 1}}), 409)
	raw, _ := json.Marshal(b.call("overview", nil, 200)["heldBaskets"])
	if !strings.Contains(string(raw), "lost") || strings.Contains(string(raw), "buyer@") || strings.Contains(string(raw), "Cipher") {
		t.Fatal("private data in recovery")
	}
	resume := map[string]any{"order": "lost", "resume": true}
	for _, role := range []string{"cashier", "viewer"} {
		code := token(32)
		if r.s.j.put(userKey(role), membership{User: operator{role, hash(code), "merchant", st.ID}, Access: role}) != nil {
			t.Fatal("team member")
		}
		clerk := &consoleBrowser{t: t, h: b.h}
		view := clerk.call("login", map[string]string{"name": role, "code": code}, 200)
		if view["heldBaskets"] != nil {
			t.Fatal("unexpected recovery")
		}
		clerk.call("create", resume, 404)
	}
	r.s.console.BuyerMail = false
	if got := b.call("create", resume, 200); got["id"] != "inv1" {
		t.Fatal("new invoice")
	}
	b.call("create", resume, 200)
	var rec payRecord
	if len(r.f.invoices) != 1 || !r.s.j.get("pay/inv1", &rec) || !r.s.sameBuyer(rec, req["email"]) || len(r.s.heldBaskets(st.ID)) > 0 {
		t.Fatal("contact recovery")
	}
}
