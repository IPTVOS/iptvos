package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func hostedRig(t *testing.T) (*rig, *consoleBrowser, string, string) {
	t.Helper()
	r, b, code := consoleRig(t)
	key, owner := r.store("Platform")
	collector, _, _ := strings.Cut(key[4:], ".")
	wallet := func(k string) {
		if status, _ := r.call("PUT", "/v1/wallets", k, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub}); status != 200 {
			t.Fatal("wallet")
		}
	}
	wallet(owner)
	if err := r.s.configureHosted(collector); err != nil {
		t.Fatal(err)
	}
	key, owner = r.store("Seller")
	wallet(owner)
	id, _, _ := strings.Cut(key[4:], ".")
	r.s.console.Users[0].Store = id
	b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	return r, b, key, id
}

func TestHostedTerm(t *testing.T) {
	r, b, key, id := hostedRig(t)
	s := r.s
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	pay := func(k string, want int) {
		t.Helper()
		if status, _ := r.call("POST", "/v1/payments", key, k, order(k)); status != want {
			t.Fatalf("create %d want %d", status, want)
		}
	}
	// Use the original cookie only before advancing the clock beyond expiry.
	pay("first", 402)
	b.call("plan-invoice", map[string]int{"revision": -1}, 409)
	b.call("plan-invoice", map[string]any{"revision": 0, "amount": "0"}, 422)
	b.store = s.collector
	b.call("plan-invoice", map[string]int{"revision": 0}, 404)
	b.store = ""
	open := b.call("plan-invoice", map[string]int{"revision": 0}, 200)
	if open["state"] != "inactive" || open["pending"] != true || open["checkout"] != "https://pay/i/inv1" {
		t.Fatal("checkout")
	}
	b.call("plan-invoice", map[string]int{"revision": 0}, 409)
	b.call("plan-invoice", map[string]int{"revision": 1}, 200)
	if len(r.f.invoices) != 1 {
		t.Fatal("duplicate invoice")
	}
	r.f.set("inv1", "paid", "9.00")
	r.s.sweep(context.Background())
	s.reconcileHosted(context.Background())
	pay("first", 402)
	now = time.Date(2027, 1, 31, 12, 0, 0, 0, time.UTC)
	r.f.set("inv1", "complete", "9.00")
	r.s.sweep(context.Background())
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() { s.reconcileHosted(context.Background()) })
	}
	wg.Wait()
	p := s.plan(id)
	if p.Revision != 2 || p.Pending != "" || !p.Until.Equal(time.Date(2027, 2, 28, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("invalid first term")
	}
	pay("first", 200)
	if _, err := s.reconcilePlan(context.Background(), id, true, p.Revision); err != nil {
		t.Fatal(err)
	}
	r.f.set("inv3", "complete", "9.00")
	r.s.sweep(context.Background())
	if err := s.change(id, func(st *payStore) error { st.Paused = true; return nil }); err != nil {
		t.Fatal(err)
	}
	s.reconcileHosted(context.Background())
	if !s.plan(id).Until.Equal(time.Date(2027, 3, 31, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("lost billing day")
	}
	pay("second", 402)
	if err := s.change(id, func(st *payStore) error { st.Paused = false; return nil }); err != nil {
		t.Fatal(err)
	}
	now = s.plan(id).Until
	pay("second", 402)
	pay("first", 200)
	if status, _ := r.call("GET", "/v1/payments/inv2", key, "", nil); status != 200 {
		t.Fatal("lost original")
	}
	now = now.Add(7 * 24 * time.Hour)
	if _, err := s.reconcilePlan(context.Background(), id, true, 4); err != nil {
		t.Fatal(err)
	}
	r.f.set("inv4", "complete", "9.00")
	r.s.sweep(context.Background())
	s.reconcileHosted(context.Background())
	if !s.plan(id).Until.Equal(now.AddDate(0, 1, 0)) {
		t.Fatal("lapse")
	}
	if s.configureHosted("") == nil || s.configureHosted(id) == nil || s.configureHosted(s.collector) != nil {
		t.Fatal("mode changed")
	}
}
func TestHostedExceptions(t *testing.T) {
	for _, tc := range []struct {
		status, paid string
		review       bool
	}{{"expired", "0", false}, {"expired", "1", true}, {"complete", "8.99", true}, {"complete", "10", true}, {"refunded", "9", true}} {
		t.Run(tc.status+tc.paid, func(t *testing.T) {
			r, b, _, id := hostedRig(t)
			b.call("plan-invoice", map[string]int{"revision": 0}, 200)
			r.f.set("inv1", tc.status, tc.paid)
			r.s.sweep(context.Background())
			r.s.reconcileHosted(context.Background())
			p := r.s.plan(id)
			if r.s.canInvoice(id) || p.Review != tc.review || p.Revision != 2 {
				t.Fatal("term granted or review missing")
			}
		})
	}
}
func TestHostedDisabled(t *testing.T) {
	r, b, code := consoleRig(t)
	b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	b.call("plan-invoice", map[string]int{"revision": 0}, 404)
	if r.s.configureHosted("bad") == nil || !r.s.canInvoice("self-hosted") {
		t.Fatal("unexpected access policy")
	}
	if r.s.j.put("plan/orphan", subscription{Store: "orphan"}) != nil || r.s.configureHosted("") == nil {
		t.Fatal("accepted orphan plan")
	}
}

func TestHostedReview(t *testing.T) {
	r, b, _, id := hostedRig(t)
	b.call("plan-invoice", map[string]int{"revision": 0}, 200)
	r.f.set("inv1", "expired", "2")
	b.call("plan-check", map[string]int{"revision": 1}, 200)
	b.call("plan-close", nil, 404)
	code := token(32)
	r.s.console.Users = append(r.s.console.Users, operator{"ops", hash(code), "admin", ""})
	ops := consoleBrowser{t: t, h: r.s.handler()}
	ops.call("login", map[string]string{"name": "ops", "code": code}, 200)
	pwd := token(21)
	ops.call("password", map[string]string{"current": code, "new": pwd}, 204)
	in := map[string]any{"store": id, "revision": 2, "invoice": "inv1", "current": pwd, "resolved": false}
	ops.call("plan-close", in, 409)
	in["resolved"] = true
	in["revision"] = 1
	ops.call("plan-close", in, 409)
	in["revision"] = 2
	ops.call("plan-close", in, 204)
	ops.call("plan-close", in, 409)
	p := r.s.plan(id)
	if p.Review || p.Pending != "" || p.ClosedReview != "inv1" || r.s.canInvoice(id) {
		t.Fatal("incorrect resolution")
	}
	b.call("plan-invoice", map[string]int{"revision": 3}, 200)
	r.f.set("inv2", "complete", "7")
	b.call("plan-check", map[string]int{"revision": 4}, 200)
	r.f.set("inv2", "paid", "9")
	next := b.call("plan-check", map[string]int{"revision": 5}, 200)
	if next["review"] != false || r.s.plan(id).Review || r.s.plan(id).Revision != 6 || r.s.canInvoice(id) {
		t.Fatal("review remained open or activated early")
	}
	r.f.set("inv2", "complete", "9")
	r.s.sweep(context.Background())
	r.s.reconcileHosted(context.Background())
	if !r.s.canInvoice(id) || r.s.plan(id).Review {
		t.Fatal("corrected payment not recognized")
	}
}

func TestHostedBackup(t *testing.T) {
	r, b, _, id := hostedRig(t)
	b.call("plan-invoice", map[string]int{"revision": 0}, 200)
	dir := t.TempDir()
	raw, _ := json.Marshal(secrets{AdminKey: token(32), Hook: token(32), Password: token(24)})
	if os.WriteFile(filepath.Join(dir, "secrets.json"), raw, 0600) != nil {
		t.Fatal("setup")
	}
	verify := func(want bool) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(r.dir, "journal"))
		if err != nil || os.WriteFile(filepath.Join(dir, "journal"), raw, 0600) != nil {
			t.Fatal("journal copy")
		}
		if err := verifyBackup(dir, io.Discard); (err == nil) != want {
			t.Fatalf("wanted valid=%t: %v", want, err)
		}
	}
	verify(true)
	r.f.set("inv1", "complete", "9")
	b.call("plan-check", map[string]int{"revision": 1}, 200)
	verify(true)
	p := r.s.plan(id)
	settled := p.LastInvoice
	p.LastInvoice = "missing"
	if err := r.s.j.put("plan/"+id, p); err != nil {
		t.Fatal(err)
	}
	verify(false)
	p.LastInvoice = settled
	p.Pending = "sub-" + token(24)
	if err := r.s.j.put("plan/"+id, p); err != nil {
		t.Fatal(err)
	}
	key, _ := r.store("Other")
	other, _, _ := strings.Cut(key[4:], ".")
	verify(true)
	if err := r.s.j.put("plan/"+other, subscription{Store: other, Revision: 1, Pending: p.Pending}); err != nil {
		t.Fatal(err)
	}
	verify(false)
}

func TestHostedWalletGuard(t *testing.T) {
	r := newRig(t)
	key, owner := r.store("Collection")
	id, _, _ := strings.Cut(key[4:], ".")
	if code, _ := r.call("PUT", "/v1/wallets", owner, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub}); code != 200 {
		t.Fatal("wallet")
	}
	if err := r.s.configureHosted(id); err != nil {
		t.Fatal(err)
	}
	if code, _ := r.call("DELETE", "/v1/wallets/BTC/bitcoin", owner, "", nil); code != 422 {
		t.Fatal("dropped final wallet")
	}
	if err := r.s.configureHosted(id); err != nil {
		t.Fatal(err)
	}
}
