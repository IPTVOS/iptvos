package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func invitedOwner(t *testing.T) (*rig, *consoleBrowser, string) {
	t.Helper()
	r, b, code := consoleRig(t)
	b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	pw := token(19)
	b.call("password", map[string]string{"current": code, "new": pw}, 204)
	b.call("setup", map[string]string{"name": "Example", "currency": "EUR"}, 200)
	b.call("wallet", map[string]string{"coin": "BTC", "public": zpub}, 204)
	return r, b, pw
}
func TestTeamBoundaries(t *testing.T) {
	r, b, pw := invitedOwner(t)
	member := &consoleBrowser{t: t, h: b.h}
	invite := map[string]string{"access": "viewer", "current": pw}
	link := b.call("invite", invite, 200)["link"].(string)
	_, raw, ok := strings.Cut(link, "#join=")
	if !ok || len(raw) != 12 {
		t.Fatal("bad invitation")
	}
	shared, _ := json.Marshal(b.call("overview", nil, 200))
	if bytes.Contains(shared, []byte(raw)) {
		t.Fatal("invitation leaked")
	}
	join := map[string]string{"token": raw, "name": "reader", "password": token(18)}
	member.call("accept", join, 204)
	member.call("accept", join, 422)
	login := map[string]string{"name": "reader", "password": join["password"]}
	view := member.call("login", login, 200)
	if view["access"] != "viewer" || view["people"] != nil || view["settings"] != nil || view["templates"] != nil {
		t.Fatal("viewer scope")
	}
	// Only the owner reads public keys and their history.
	if raw, _ := json.Marshal(view); bytes.Contains(raw, []byte(zpub)) || view["receiverHistory"] != nil {
		t.Fatal("viewer reads the public key")
	}
	if !bytes.Contains(shared, []byte(zpub)) {
		t.Fatal("owner cannot read the public key")
	}
	for _, op := range []string{"wallet", "setup", "suspend-user", "invite", "create", "add-store", "balances", "approve-app", "register-app", "delete-app", "upload", "remove-file", "file-link", "revoke-download", "register", "rate-sources", "smtp", "buyer-preferences", "preview-template", "api-key", "refund", "webhook", "password-reset"} {
		member.call(op, nil, 404)
	}
	child := payStore{ID: "st2222222222222222", Parent: r.s.console.Users[0].Store}
	if err := r.s.j.put("store/"+child.ID, child); err != nil {
		t.Fatal(err)
	}
	member.store = child.ID
	member.call("overview", nil, 404)
	member.store = ""
	b.call("change-role", map[string]string{"access": "cashier", "name": "reader", "current": pw}, 204)
	member.call("overview", nil, 401)
	member.call("login", login, 200)
	v := member.call("create", map[string]string{"order": "order-01", "amount": "10.00"}, 200)
	member.call("register", map[string]any{"id": v["id"]}, 200)
	member.call("create", map[string]string{"order": "order-02", "amount": "5.00", "email": "demo@example.test"}, 404)
	member.call("settings", nil, 404)
	b.call("suspend-user", map[string]string{"name": "reader", "current": pw}, 204)
	member.call("overview", nil, 401)
	admin := &consoleBrowser{t: t, h: b.h}
	code, adminPassword := token(32), token(21)
	r.s.console.Users = append(r.s.console.Users, operator{"ops", hash(code), "admin", ""})
	admin.call("login", map[string]string{"name": "ops", "code": code}, 200)
	admin.call("password", map[string]string{"current": code, "new": adminPassword}, 204)
	if raw, _ := json.Marshal(admin.call("overview", nil, 200)); bytes.Contains(raw, []byte(zpub)) {
		t.Fatal("administrator reads the key of a store")
	}
	stop := map[string]string{"current": adminPassword, "name": "reader"}
	admin.call("suspend-user", stop, 204)
	b.call("resume-user", map[string]string{"name": "reader", "current": pw}, 204)
	member.call("login", login, 401)
	b.call("suspend-user", map[string]string{"name": "reader", "current": pw}, 204)
	admin.call("resume-user", stop, 204)
	_, newOwner, _ := strings.Cut(admin.call("invite", map[string]string{"current": adminPassword, "access": "owner"}, 200)["link"].(string), "#join=")
	invited := &consoleBrowser{t: t, h: b.h}
	owner := map[string]string{"name": "new-owner", "password": token(19), "token": newOwner}
	invited.call("accept", owner, 204)
	delete(owner, "token")
	if invited.call("login", owner, 200)["setup"] != true {
		t.Fatal("owner setup")
	}
	member.call("login", login, 401)
	b.call("resume-user", map[string]string{"name": "reader", "current": pw}, 204)
	member.call("login", login, 200)
	_, raw, _ = strings.Cut(b.call("invite", invite, 200)["link"].(string), "#join=")
	join["token"], join["name"] = raw, "other"
	now := time.Now().Add(25 * time.Hour)
	r.s.now = func() time.Time { return now }
	member.call("accept", join, 422)
}
func TestEmailFlows(t *testing.T) {
	r, b, pw := invitedOwner(t)
	c := r.s.console
	guest := &consoleBrowser{t: t, h: b.h}
	var received []letter
	const address = "merchant@example.test"
	guest.call("signup", map[string]string{"email": address}, 404)
	c.mail = &accountMailer{Registration: true, send: func(ctx context.Context, x letter) error { received = append(received, x); return nil }}
	take := func(kind string) string {
		t.Helper()
		n := len(received)
		r.s.sendPending(t.Context())
		if len(received) != n+1 {
			t.Fatal("expected one delivery")
		}
		_, v, ok := strings.Cut(received[n].Text, "#"+kind+"=")
		if !ok || len(v) != 43 {
			t.Fatal("incorrect link")
		}
		return v
	}
	b.call("verify-email", map[string]string{"email": "typo@example.test", "current": pw}, 204)
	old := take("verify-email")
	received = nil
	b.call("verify-email", map[string]string{"email": address, "current": pw}, 204)
	guest.call("finish-verify-email", map[string]string{"token": old}, 422)
	action := map[string]string{"token": take("verify-email")}
	if guest.call("link-details", action, 200)["email"] != address {
		t.Fatal("check recipient")
	}
	guest.call("finish-verify-email", action, 204)
	guest.call("finish-verify-email", action, 422)
	b.call("overview", nil, 401)
	b.call("login", map[string]string{"name": "owner", "password": pw}, 200)
	b.call("payment-alerts", map[string]any{"current": pw, "enabled": true}, 204)
	id := b.call("create", map[string]string{"order": "order1", "amount": "3.00"}, 200)["id"].(string)
	r.f.set(id, "complete", "3.00")
	if err := r.s.refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	r.s.sendPending(t.Context())
	if len(received) != 2 || received[1].To != address {
		t.Fatal("payment alert not delivered")
	}
	rec := payRecord{Store: c.Users[0].Store}
	r.s.paymentAlerts(rec, id, &paymentView{Status: "failed"})
	b.call("payment-alerts", map[string]any{"current": pw, "enabled": false}, 204)
	r.s.sendPending(t.Context())
	if len(received) != 2 || len(r.s.j.list("mail/")) != 0 {
		t.Fatal("alert sent after opt out")
	}
	guest.call("recover", map[string]string{"email": "unknown@example.test"}, 204)
	guest.call("recover", map[string]string{"email": address}, 204)
	reset := map[string]string{"token": take("recover"), "password": token(17)}
	c.Users[0].Name = "different"
	guest.call("finish-recover", reset, 422)
	guest.call("recover", map[string]string{"email": address}, 204)
	if len(r.s.j.list("mail/")) != 0 {
		t.Fatal("identity mismatch")
	}
	c.Users[0].Name = "owner"
	guest.call("finish-recover", reset, 204)
	guest.call("finish-recover", reset, 422)
	b.call("overview", nil, 401)
	b.call("login", map[string]string{"name": "owner", "password": pw}, 401)
	b.call("login", map[string]string{"name": "owner", "password": reset["password"]}, 200)
	guest.call("signup", map[string]string{"email": "signup@example.test"}, 204)
	newAccount := map[string]string{"token": take("signup"), "password": token(17), "name": "signup"}
	guest.call("finish-signup", newAccount, 204)
	guest.call("finish-signup", newAccount, 422)
	delete(newAccount, "token")
	if guest.call("login", newAccount, 200)["setup"] != true {
		t.Fatal("registration did not restrict merchant to own setup")
	}
}
