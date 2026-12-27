package main

import (
	"context"
	"strings"
	"testing"
)

type singleBill struct {
	snapshot poolSnapshot
}

func (p *singleBill) Apply(_ context.Context, store, actor string, in poolCommand) (*poolSnapshot, error) {
	if store != p.snapshot.Store || actor != "checkout" || in.Action != "checkout" || in.Case != strings.Repeat("a", 48) {
		return nil, errNotFound
	}
	return &p.snapshot, nil
}

func TestShastaCheckoutIsolation(t *testing.T) {
	r, b, _ := consoleRig(t)
	c := r.s.console
	id := c.Users[0].Store
	st := payStore{ID: id, Name: "Lab", Currency: "EUR"}
	save := func() {
		t.Helper()
		if err := r.s.j.put("store/"+id, st); err != nil {
			t.Fatal(err)
		}
	}
	save()
	p := &singleBill{poolSnapshot{Store: id, Mode: "Shasta", Now: 50, Current: true, Bills: []testBill{
		{Opened: 10, Expires: 100, Asset: "TRX", Order: "TEST", Expected: "1", Address: "receiver", Link: "private", State: "Waiting"},
	}}}
	c.TronWatchStore, c.pool = id, p
	request := map[string]string{"Link": strings.Repeat("a", 48)}
	b.call("test-invoice", request, 404)
	c.Network = "testnet"
	b.h = r.s.handler()
	b.call("test-invoice", map[string]string{"Order": "TEST"}, 404)
	b.call("test-invoice", map[string]string{"Link": request["Link"], "State": "Paid"}, 404)
	b.call("test-invoice", map[string]string{"Link": strings.Repeat("b", 48)}, 404)
	b.call("pool-change", map[string]string{"Action": "invoice"}, 401)
	read := func() map[string]any {
		t.Helper()
		result := b.call("test-invoice", request, 200)
		if result["Slots"] != nil || result["Store"] != nil || result["Tracking"] != nil {
			t.Fatal("private data")
		}
		return result["Bill"].(map[string]any)
	}
	if v := read(); v["Link"] != "" || v["Address"] != "receiver" {
		t.Fatal("checkout scope")
	}
	p.snapshot.Current = false
	if read()["Address"] != "" {
		t.Fatal("stale scanner")
	}
	p.snapshot.Current = true
	p.snapshot.Now = 100
	if read()["Address"] != "" {
		t.Fatal("expired")
	}
	bill := &p.snapshot.Bills[0]
	p.snapshot.Now = 60
	bill.State, bill.Exception, bill.Due, bill.Received = "Pending", "Underpayment", "0.000001", "0.999999"
	if v := read(); v["Address"] != "receiver" || v["Due"] != "0.000001" {
		t.Fatal("valid top-up hidden")
	}
	for _, due := range []string{"", "0", "1", "0.0000001", "0.000002", "1e-6"} {
		bill.Due = due
		if v := read(); v["Address"] != "" || v["Due"] != "" {
			t.Fatal("inconsistent top-up")
		}
	}
	bill.Due = "0.000001"
	p.snapshot.Current = false
	if v := read(); v["Address"] != "" || v["Due"] != "" {
		t.Fatal("stale top-up")
	}
	p.snapshot.Current = true
	bill.State, bill.Received, bill.Reason = "Review", "400", "late"
	if v := read(); v["Received"] != "" || v["Reason"] != "" || v["Due"] != "" || v["Exception"] != "" {
		t.Fatal("review disclosure")
	}
	bill.Asset = "USDT"
	b.call("test-invoice", request, 404)
	bill.Asset = "TRX"
	st.Paused = true
	save()
	b.call("test-invoice", request, 404)
}
