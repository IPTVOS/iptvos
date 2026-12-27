package main

import (
	"context"
	"github.com/pquerna/otp/totp"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type poolStub struct {
	calls int
	wrong bool
}

func (p *poolStub) Apply(ctx context.Context, store, actor string, in poolCommand) (*poolSnapshot, error) {
	p.calls++
	if p.wrong {
		store = "other"
	}
	if actor != "owner" {
		return nil, errNotFound
	}
	view := &poolSnapshot{Store: store, Revision: in.Revision + 1, Current: true}
	if in.Action == "link" && in.Order == "INV-104" {
		view.Links = []poolLink{{Case: in.Case, Order: in.Order, Actor: actor}}
	}
	return view, nil
}

func TestPoolOwnerBoundary(t *testing.T) {
	r, b, code := consoleRig(t)
	c := r.s.console
	id := c.Users[0].Store
	st := payStore{ID: id, Name: "Sample", Currency: "EUR"}
	save := func() {
		if err := r.s.j.put("store/"+id, st); err != nil {
			t.Fatal(err)
		}
	}
	save()
	view := poolCommand{Action: "view"}
	pause := poolCommand{Action: "pause", Slot: 1, Revision: 1}
	b.store = id
	b.call("pool-view", view, 401)
	b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	b.call("pool-view", view, 404)
	p := &poolStub{}
	c.pool = p
	b.call("pool-view", view, 404)
	c.Network = "testnet"
	c.AllowSetup = false
	if b.call("overview", nil, 200)["tronPool"] != true {
		t.Fatal("pool not advertised")
	}
	b.call("pool-view", view, 200)
	b.call("pool-change", pause, 200)
	b.call("pool-change", poolCommand{Action: "flag", Case: "case1", Revision: 2}, 200)
	b.call("pool-change", map[string]any{"action": "pause", "slot": 1, "revision": 2, "store": "other"}, 422)
	b.call("pool-view", pause, 422)
	b.call("pool-change", view, 422)
	b.call("pool-change", poolCommand{Action: "approve", Case: "case1", Revision: 2}, 422)
	b.call("pool-change", poolCommand{Action: "pause", Slot: 1}, 422)
	b.store = "other"
	b.call("pool-view", view, 404)
	b.store = ""
	b.call("pool-change", pause, 404)
	b.store = id
	st.Paused = true
	save()
	b.call("pool-change", pause, 404)
	if p.calls != 3 {
		t.Fatalf("unexpected calls %d", p.calls)
	}
	st.Paused = false
	save()
	p.wrong = true
	b.call("pool-view", view, 422)
}

func TestPoolNonOwners(t *testing.T) {
	for _, access := range []string{"viewer", "cashier", "admin"} {
		t.Run(access, func(t *testing.T) {
			r, b, _ := consoleRig(t)
			c := r.s.console
			c.Network = "testnet"
			c.AllowSetup = false
			p := &poolStub{}
			c.pool = p
			id := c.Users[0].Store
			if err := r.s.j.put("store/"+id, payStore{ID: id, Name: "Sample", Currency: "EUR"}); err != nil {
				t.Fatal(err)
			}
			code := token(32)
			actor := operator{"member", hash(code), "merchant", id}
			if access == "admin" {
				actor.Role, actor.Store = "admin", ""
				c.Users = append(c.Users, actor)
			} else if err := r.s.j.put(userKey(actor.Name), membership{User: actor, Access: access}); err != nil {
				t.Fatal(err)
			}
			b.call("login", map[string]string{"name": actor.Name, "code": code}, 200)
			b.store = id
			b.call("pool-view", poolCommand{Action: "view"}, 404)
			b.call("pool-change", poolCommand{Action: "flag", Revision: 1, Case: "case1"}, 404)
			if p.calls != 0 {
				t.Fatal("provider accessed")
			}
		})
	}
}

func TestPoolRejectsStaleStore(t *testing.T) {
	r, b, code := consoleRig(t)
	c := r.s.console
	p := &poolStub{}
	c.Network, c.AllowSetup, c.pool = "testnet", false, p
	st := payStore{ID: c.Users[0].Store, Name: "Sample", Currency: "EUR"}
	if err := r.s.j.put("store/"+st.ID, st); err != nil {
		t.Fatal(err)
	}
	b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	if err := r.s.change(st.ID, func(latest *payStore) error { latest.Paused = true; return nil }); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"Action":"pause","Slot":1,"Revision":1}`))
	req.SetPathValue("action", "pool-change")
	req.Header.Set("X-11Pay-Store", st.ID)
	req.AddCookie(b.cookie)
	if _, err := c.poolAction(r.s, req, c.Users[0], st, "owner"); err != errNotFound || p.calls != 0 {
		t.Fatal("stale store authorized")
	}
}

func TestPoolLinkRequiresFreshProof(t *testing.T) {
	r, b, code := consoleRig(t)
	c := r.s.console
	p := &poolStub{}
	c.Network, c.AllowSetup, c.pool = "testnet", false, p
	now := time.Now().UTC().Truncate(30 * time.Second)
	r.s.now = func() time.Time { return now }
	id := c.Users[0].Store
	if err := r.s.j.put("store/"+id, payStore{ID: id, Name: "Studio", Currency: "EUR"}); err != nil {
		t.Fatal(err)
	}
	b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	b.store = id
	body := map[string]any{"Action": "link", "Revision": 1, "Case": "transfer-1_0", "Order": "INV-104", "Reason": "verified-late"}
	b.call("pool-change", body, 422)
	body["Current"] = code
	b.call("pool-view", body, 422)
	body["Evidence"] = true
	b.call("pool-change", body, 422)
	delete(body, "Evidence")
	body["Reason"] = "force"
	b.call("pool-change", body, 422)
	body["Reason"] = "verified-late"
	pw := token(19)
	b.call("password", map[string]string{"current": code, "new": pw}, 204)
	body["Current"] = pw
	secret := b.call("begin-factor", map[string]string{"current": pw}, 200)["secret"].(string)
	otp := func() string {
		v, err := totp.GenerateCode(secret, now)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	b.call("confirm-factor", map[string]string{"otp": otp()}, 200)
	now = now.Add(30 * time.Second)
	b.call("pool-change", body, 422)
	if p.calls != 0 {
		t.Fatal("unauthorized link")
	}
	body["OTP"] = otp()
	b.call("pool-change", body, 200)
	b.call("pool-change", body, 422)
	if p.calls != 1 {
		t.Fatal("replayed factor reached provider")
	}
	now = now.Add(30 * time.Second)
	body["OTP"] = otp()
	body["Order"] = "INV-208"
	b.call("pool-change", body, 422)
	if p.calls != 2 {
		t.Fatal("missing provider acknowledgement was not tested")
	}
}
