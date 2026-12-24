package main

import "testing"

func TestDeliveryFilters(t *testing.T) {
	r, b := commerceRig(t)
	id := b.call("create", map[string]string{"order": "sample", "amount": "4.00"}, 200)["id"].(string)
	var rec payRecord
	r.s.j.get("pay/"+id, &rec)
	if err := r.s.change(rec.Store, func(st *payStore) error {
		for _, route := range []string{"paid", "review", "final", "all"} {
			st.Hooks = append(st.Hooks, webhook{ID: route, Route: route})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		state, exception string
		expected         []string
	}{
		{"pending", "paid_partial", []string{"all", "review"}},
		{"paid", "", []string{"paid", "all", "final"}},
		{"failed", "", []string{"review", "final", "all"}},
	} {
		if err := r.s.recordUpdate(id, rec, &bcInvoice{Exception: x.exception}, &paymentView{Status: x.state, Paid: "0"}); err != nil {
			t.Fatal(err)
		}
		keys := r.s.j.list("out/" + id + "/")
		if len(keys) != len(x.expected) {
			t.Fatal("wrong number of deliveries", x.state)
		}
		for _, route := range x.expected {
			k := "out/" + id + "/" + route
			var d delivery
			if !r.s.j.get(k, &d) || d.Store != rec.Store {
				t.Fatal("route", route)
			}
			if err := r.s.j.put(k, nil); err != nil {
				t.Fatal(err)
			}
		}
		r.s.j.get("pay/"+id, &rec)
	}
	if validRoute("other") || matchesRoute("paid", "paid", "", true) {
		t.Fatal("route misclassification")
	}
}
