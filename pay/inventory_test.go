package main

import "testing"

func TestInventoryReservation(t *testing.T) {
	r, b := commerceRig(t)
	count := 3
	b.call("product", catalogItem{Name: "Sample", Amount: "1.05", Capacity: &count, Category: "Example"}, 204)
	var st payStore
	r.s.j.get("store/"+r.s.console.Users[0].Store, &st)
	x := st.Products[0]
	b.call("product", x, 204)
	b.call("product", x, 409)
	b.call("discount", promotion{Product: x.ID, Code: "SAMPLE", Percent: 10}, 204)
	in := map[string]any{"product": x.ID, "amount": "1.89", "order": "order1", "quantity": 2, "discount": "SAMPLE"}
	if !r.s.enterCatalog(st.ID) {
		t.Fatal("busy")
	}
	b.call("create", in, 429)
	r.s.catalogWriters.Delete(st.ID)
	id := b.call("create", in, 200)["id"].(string)
	if b.call("create", in, 200)["id"] != id {
		t.Fatal("order replay")
	}
	in["quantity"] = 1
	b.call("create", in, 409)
	in["quantity"] = 2
	in["order"] = "order2"
	b.call("create", in, 409)
	var rec payRecord
	r.s.j.get("pay/"+id, &rec)
	if rec.Sale.Quantity != 2 || rec.Sale.Category != "Example" {
		t.Fatal("missing snapshot")
	}
	rec.Seen = "expired 0.01"
	if err := r.s.j.put("pay/"+id, rec); err != nil {
		t.Fatal(err)
	}
	b.call("create", in, 409)
	rec.Seen = "expired 0"
	rec.Exception = "paid_partial"
	if err := r.s.j.put("pay/"+id, rec); err != nil {
		t.Fatal(err)
	}
	b.call("create", in, 409)
	rec.Exception = ""
	rec.Receipt = &receipt{Hashes: "sample"}
	if err := r.s.j.put("pay/"+id, rec); err != nil {
		t.Fatal(err)
	}
	b.call("create", in, 409)
	rec.Receipt = nil
	if err := r.s.j.put("pay/"+id, rec); err != nil {
		t.Fatal(err)
	}
	b.call("create", in, 200)
	in["quantity"] = 0
	b.call("create", in, 422)
}
