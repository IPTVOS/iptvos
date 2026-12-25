package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func buyerRig(t *testing.T) (*rig, *consoleBrowser, string) {
	t.Helper()
	r, b, pw := invitedOwner(t)
	c := r.s.console
	c.SMTPHosts = []string{"smtp.example.test"}
	secret := token(20)
	b.call("smtp", map[string]any{"host": c.SMTPHosts[0], "port": 587, "sender": "seller@example.test", "user": "demo", "password": secret}, 204)
	v := b.call("overview", nil, 200)["delivery"].(map[string]any)
	pref := map[string]any{"current": pw, "Generation": v["Generation"], "Invoice": true, "Receipt": true, "Refund": true}
	b.call("buyer-preferences", pref, 422)
	c.BuyerMail = true
	b.call("buyer-preferences", pref, 204)
	b.call("buyer-preferences", pref, 409)
	return r, b, secret
}

func TestBuyerMessages(t *testing.T) {
	r, b, secret := buyerRig(t)
	draft := messageDraft{Kind: "Receipt", Subject: "Order {order}", Text: "{amount} {currency}"}
	if b.call("preview-template", draft, 200)["Subject"] != "Order SAMPLE-001" {
		t.Fatal("preview")
	}
	b.call("save-template", draft, 204)
	draft.Subject = "x\r\ny"
	b.call("preview-template", draft, 422)
	order := map[string]string{"order": "BuyerA", "amount": "5.00", "email": "buyer@example.test"}
	id := b.call("create", order, 200)["id"].(string)
	if _, ok := r.f.invoices[id]["buyer_email"]; ok {
		t.Fatal("buyer contact sent upstream")
	}
	history := func() []mailAttempt { return r.s.buyerHistory(r.s.console.Users[0].Store) }
	var messages []letter
	run := func(n int) {
		t.Helper()
		r.s.processCustomers(t.Context(), func(ctx context.Context, m accountMailer, msg letter) error {
			if m.Password != secret || m.From != "seller@example.test" || m.Port != 587 || msg.To != order["email"] {
				t.Error("wrong sender or recipient")
			}
			messages = append(messages, msg)
			return nil
		})
		if len(messages) != n || len(history()) != n {
			t.Fatalf("wanted %d deliveries, got %d and %d attempts", n, len(messages), len(history()))
		}
	}
	run(1)
	if !strings.Contains(messages[0].Text, "/i/"+id) {
		t.Fatal("invoice link")
	}
	run(1)
	r.f.set(id, "complete", "5.00")
	if err := r.s.refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	run(2)
	if messages[1].Subject != "Order BuyerA" || messages[1].Text != "5.00 EUR" {
		t.Fatal("receipt")
	}
	b.call("refund", map[string]string{"invoice": id, "coin": "BTC", "amount": "1.00"}, 204)
	run(2)
	b.call("refund", map[string]string{"invoice": id, "transaction": strings.Repeat("a", 64)}, 204)
	run(3)
	run(3)
	if !strings.Contains(messages[2].Text, "1.00 EUR") {
		t.Fatal("refund amount")
	}
	for _, job := range history() {
		if job.State != "Accepted" || job.Attempts != 1 {
			t.Fatal("delivery state")
		}
	}
	overview, _ := json.Marshal(b.call("overview", nil, 200))
	for _, raw := range []string{string(overview), string(r.s.j.m["pay/"+id]), string(r.s.j.m["store/"+r.s.console.Users[0].Store])} {
		if strings.Contains(raw, order["email"]) || strings.Contains(raw, secret) {
			t.Fatal("secret in view or journal")
		}
	}
}

func TestBuyerReplay(t *testing.T) {
	r, b, _ := buyerRig(t)
	b.call("product", catalogItem{Name: "Sample", Amount: "5.00"}, 204)
	var st payStore
	r.s.j.get("store/"+r.s.console.Users[0].Store, &st)
	in := map[string]string{"product": st.Products[0].ID, "order": "A", "amount": "5.00", "email": "a@example.test"}
	id := b.call("create", in, 200)["id"]
	if b.call("create", in, 200)["id"] != id {
		t.Fatal("replay")
	}
	in["email"] = "b@example.test"
	b.call("create", in, 409)
	in["email"] = ""
	b.call("create", in, 409)
	delete(in, "product")
	in["order"] = "B"
	in["email"] = "a@example.test"
	r.f.noCoins = true
	b.call("create", in, 503)
	in["email"] = "b@example.test"
	b.call("create", in, 409)
	in["email"] = ""
	b.call("create", in, 409)
	// Recover an earlier upstream success after an SMTP change.
	before := st.Buyer.Generation
	st.Buyer.Generation = token(12)
	if err := r.s.j.put("store/"+st.ID, st); err != nil {
		t.Fatal(err)
	}
	r.f.invoices["inv2"]["payments"] = []any{map[string]any{}}
	in["email"] = "a@example.test"
	retryID := b.call("create", in, 200)["id"].(string)
	var rec payRecord
	if !r.s.j.get("pay/"+retryID, &rec) || rec.Buyer == nil || rec.Buyer.Generation != before {
		t.Fatal("policy changed during recovery")
	}
	r.s.processCustomers(t.Context(), func(context.Context, accountMailer, letter) error { t.Error("old policy delivered"); return nil })
}

func TestBuyerDeliveryFailures(t *testing.T) {
	r, b, _ := buyerRig(t)
	now := time.Now()
	r.s.now = func() time.Time { return now }
	scope := r.s.console.Users[0].Store
	post := func(order string) {
		b.call("create", map[string]string{"order": order, "amount": "5.00", "email": "buyer@example.test"}, 200)
	}
	calls := 0
	pump := func(err error, n int, state string) {
		t.Helper()
		r.s.processCustomers(t.Context(), func(context.Context, accountMailer, letter) error { calls++; return smtpAcknowledgment(err) })
		rows := r.s.buyerHistory(scope)
		if calls != n || len(rows) == 0 || rows[0].State != state {
			t.Fatalf("calls %d, wanted %d and %s", calls, n, state)
		}
		now = now.Add(2 * time.Minute)
	}
	post("a")
	pump(&textproto.Error{Code: 450}, 1, "Retry")
	pump(&textproto.Error{Code: 550}, 2, "Failed")
	post("b")
	pump(io.ErrUnexpectedEOF, 3, "Check delivery")
	pump(nil, 3, "Check delivery")
	post("c")
	pump(&textproto.Error{Code: 450}, 4, "Retry")
	b.call("smtp", map[string]bool{"remove": true}, 204)
	pump(nil, 4, "Stopped")
	if !errors.Is(smtpAcknowledgment(io.EOF), errAmbiguousDelivery) {
		t.Fatal("unknown acknowledgment")
	}
}

func TestNoBuyerMailFromAPI(t *testing.T) {
	r := newRig(t)
	key, wallet := r.store("A")
	r.call("PUT", "/v1/wallets", wallet, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub})
	in := order("demo")
	in["customer_email"] = "api@example.test"
	in["send_email"] = true
	status, v := r.call("POST", "/v1/payments", key, "api", in)
	if status != 200 {
		t.Fatalf("payment: %d", status)
	}
	id := v["id"].(string)
	var rec payRecord
	if !r.s.j.get("pay/"+id, &rec) || rec.Buyer != nil || r.f.invoices[id]["buyer_email"] != nil {
		t.Fatal("API queued or exposed buyer contact")
	}
}

func TestBuyerSweepBound(t *testing.T) {
	r, b, _ := buyerRig(t)
	for _, order := range []string{"A", "B", "C", "D"} {
		b.call("create", map[string]string{"order": order, "amount": "5.00", "email": "buyer@example.test"}, 200)
	}
	n := 0
	sender := func(context.Context, accountMailer, letter) error { n++; return nil }
	r.s.processCustomers(t.Context(), sender)
	if n != 3 {
		t.Fatalf("first sweep = %d", n)
	}
	r.s.processCustomers(t.Context(), sender)
	if n != 4 {
		t.Fatalf("second sweep = %d", n)
	}
}
