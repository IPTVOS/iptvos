package main

import (
	"context"
	"strings"
)

// A store has one catalog writer. Keep it distinct from the striped journal
// locks, since creating an invoice takes an order lock and may contact Bitcart.
func (s *server) enterCatalog(id string) bool {
	_, occupied := s.catalogWriters.LoadOrStore(id, struct{}{})
	return !occupied
}

func saleUnits(line *sale) int {
	if line == nil {
		return 0
	}
	return max(1, line.Quantity)
}

// Inventory comes from immutable sale snapshots. Never free stock for partial
// payments or refunds automatically. An expired unpaid invoice releases units.
func (s *server) allocated(ctx context.Context, id string) (map[string]int, error) {
	used := map[string]int{}
	for _, k := range s.j.list("pay/") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var rec payRecord
		if !s.j.get(k, &rec) || rec.Store != id || rec.Sale == nil {
			continue
		}
		state, paid, _ := strings.Cut(rec.Seen, " ")
		if state == "expired" && !rec.Refunded && rec.Receipt == nil && (rec.Exception == "" || rec.Exception == "none") && sameAmount(paid, "0") {
			continue
		}
		if len(rec.Sale.Items) == 0 {
			used[rec.Sale.Product] += saleUnits(rec.Sale)
		} else {
			for _, item := range rec.Sale.Items {
				used[item.Product] += item.Quantity
			}
		}
	}
	for _, pending := range s.heldBaskets(id) {
		if len(pending.Sale.Items) == 0 {
			used[pending.Sale.Product] += saleUnits(pending.Sale)
		}
		for _, item := range pending.Sale.Items {
			used[item.Product] += item.Quantity
		}
	}
	return used, nil
}
func (s *server) products(st payStore) []catalogItem {
	used, _ := s.allocated(context.Background(), st.ID)
	for i := range st.Products {
		x := &st.Products[i]
		x.Allocated = used[x.ID]
	}
	return st.Products
}
