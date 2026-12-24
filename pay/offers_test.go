package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuyerOffer(t *testing.T) {
	r, b := commerceRig(t)
	guest := &consoleBrowser{t: t, h: b.h}
	one := 1
	b.call("product", catalogItem{Name: "Example", Amount: "10.00", Capacity: &one}, 204)
	var st payStore
	r.s.j.get("store/"+r.s.console.Users[0].Store, &st)
	x := st.Products[0]
	b.call("discount", promotion{Code: "SAMPLE", Product: x.ID, Percent: 15}, 204)
	link := func() string {
		v := b.call("offer", map[string]any{"product": x.ID, "quantity": 1, "revision": x.Revision}, 200)
		_, raw, _ := strings.Cut(v["link"].(string), "#")
		return raw
	}
	first, second := link(), link()
	in := map[string]string{"link": first, "discount": "sample"}
	if guest.call("buyer-quote", in, 200)["Amount"] != "8.50" {
		t.Fatal("price")
	}
	in["amount"] = "1.00"
	guest.call("buyer-confirm", in, 422)
	in["amount"] = "8.50"
	v := guest.call("buyer-confirm", in, 200)
	if len(v) != 7 || v["Checkout"] != "https://pay/i/inv1" {
		t.Fatal("unexpected buyer disclosure or checkout")
	}
	in["discount"] = ""
	if guest.call("buyer-confirm", in, 200)["Amount"] != "8.50" {
		t.Fatal("different invoice on retry")
	}
	in["link"] = second
	in["amount"] = "10.00"
	guest.call("buyer-confirm", in, 409)
	b.call("product", x, 204)
	r.s.j.get("store/"+st.ID, &st)
	if offers := r.s.offers(st); len(offers) != 1 || !offers[0].Invalid {
		t.Fatal("invalid offer still active")
	}
	if err := r.s.change(st.ID, func(x *payStore) error { x.Paused = true; return nil }); err != nil {
		t.Fatal(err)
	}
	b.call("cancel-offer", map[string]string{"id": hash(strings.Split(second, ".")[1])}, 204)
	guest.call("buyer-quote", in, 404)
	in["link"] = first
	now := r.s.now().Add(25 * time.Hour)
	r.s.now = func() time.Time { return now }
	guest.call("buyer-quote", in, 404)
}

func TestDurableOrderIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture")
	j, err := openJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.putIndexed("pay/one", payRecord{Store: "sample"}, "order/first", "one"); err != nil {
		t.Fatal(err)
	}
	if err := j.close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		j, err = openJournal(path)
		if err != nil {
			t.Fatal(err)
		}
		var id string
		var rec payRecord
		if !j.get("order/first", &id) || id != "one" || !j.get("pay/"+id, &rec) || rec.Store != "sample" {
			t.Fatal("order not recovered")
		}
		if err := j.close(); err != nil {
			t.Fatal(err)
		}
	}
}
