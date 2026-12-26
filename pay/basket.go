package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"sort"
	"strings"
)

// The client selects catalog revisions, never prices or descriptions.
type basketChoice struct {
	Product, Revision, Discount, DiscountRevision string
	Quantity                                      int
}

type basketLine struct {
	basketChoice
	Name, Category, File, Unit, Total string
	Percent                           int
}

// A lost upstream response reserves the same items until the original
// reference is retried. No buyer contact is stored in this summary.
type heldBasket struct {
	Order, Amount string
	Contact       bool
	Sale          *sale
}

const maxBasketLines = 20

var errCartChanged = &apiErr{409, "basket_changed", "Products or discounts changed. Refresh the register and review the basket."}
var errCartOrder = &apiErr{409, "order_changed", "This order reference already has different items or terms."}

func (s *server) heldBaskets(id string) []heldBasket {
	// Completed order indexes are strings. Copy only the immutable JSON
	// references for interrupted intents and decode outside the journal lock.
	prefix := "order/" + id + "/"
	var pending []json.RawMessage
	s.j.mu.RLock()
	for k, raw := range s.j.m {
		if len(raw) > 0 && raw[0] == '{' && strings.HasPrefix(k, prefix) {
			pending = append(pending, raw)
		}
	}
	s.j.mu.RUnlock()
	var out []heldBasket
	for _, raw := range pending {
		var intent paymentIntent
		if json.Unmarshal(raw, &intent) == nil && intent.Basket != nil && intent.Basket.Sale != nil {
			out = append(out, *intent.Basket)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

func (p *sale) matchesBasket(items []basketChoice) bool {
	if p == nil || len(items) == 0 || len(items) != len(p.Items) {
		return false
	}
	for i, line := range p.Items {
		if line.basketChoice != items[i] {
			return false
		}
	}
	return true
}

// Called under the same catalog writer as single-product invoices and offers.
// Reuse the exact quoted lines on retries, even if the catalog has changed.
func (s *server) basket(ctx context.Context, st payStore, order, amount string, items []basketChoice) (*sale, error) {
	if len(items) < 1 || len(items) > maxBasketLines || !validPrice(amount) {
		return nil, bad("basket", "Choose 1 to 20 different products and check the total.")
	}
	k := "order/" + st.ID + "/" + hash("console/"+order)
	var id string
	var prior payRecord
	var intent paymentIntent
	if s.j.get(k, &id) {
		if !s.j.get("pay/"+id, &prior) || prior.Store != st.ID || prior.Order != order || !prior.Sale.matchesBasket(items) || !sameAmount(prior.Amount, amount) {
			return nil, errCartOrder
		}
		return prior.Sale, nil
	}
	if s.j.get(k, &intent) {
		p := intent.Basket
		if p == nil || p.Order != order || p.Amount != amount || !p.Sale.matchesBasket(items) {
			return nil, errCartOrder
		}
		return p.Sale, nil
	}
	used, err := s.allocated(ctx, st.ID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	total := new(big.Rat)
	seen := map[string]bool{}
	p := &sale{Name: fmt.Sprintf("Basket · %d products", len(items))}
	for _, choice := range items {
		x, ok := st.item(choice.Product)
		if !ok || x.Archived || x.Revision != choice.Revision {
			return nil, errCartChanged
		}
		if seen[x.ID] {
			return nil, bad("duplicate", "Set the quantity on a single row per product.")
		}
		seen[x.ID] = true
		row, value, err := st.quote(x.ID, choice.Discount, now, choice.Quantity)
		if err != nil {
			return nil, err
		}
		if choice.Discount != "" {
			if !currentDiscount(st, choice.Discount, choice.DiscountRevision) {
				return nil, errCartChanged
			}
		} else if choice.DiscountRevision != "" {
			return nil, errCartChanged
		}
		if x.Capacity != nil && used[x.ID]+row.Quantity > *x.Capacity {
			return nil, &apiErr{409, "stock", "Stock changed. Refresh the register and review the quantities."}
		}
		if x.File != "" {
			if p.File != "" {
				return nil, bad("delivery", "Invoice products with separate downloads individually.")
			}
			p.File = x.File
		}
		p.Quantity += row.Quantity
		p.Items = append(p.Items, basketLine{choice, row.Name, row.Category, row.File, row.Original, value, row.Percent})
		n, _ := new(big.Rat).SetString(value)
		total.Add(total, n)
	}
	if len(items) == 1 {
		p.Name = p.Items[0].Name
	}
	if total.FloatString(2) != amount {
		return nil, errCartChanged
	}
	return p, nil
}

func currentDiscount(st payStore, code, revision string) bool {
	for _, d := range st.Discounts {
		if d.Code == code {
			return d.Revision == revision
		}
	}
	return false
}

// Verify snapshots without using today's catalog prices or promotions.
func validBasket(p *sale, amount string) bool {
	if p == nil || len(p.Items) < 1 || len(p.Items) > maxBasketLines || p.Product != "" || !decimalValue.MatchString(amount) {
		return false
	}
	seen := map[string]bool{}
	total := new(big.Rat)
	units, file := 0, ""
	for _, line := range p.Items {
		if line.Product == "" || seen[line.Product] || !validPrice(line.Unit) || line.Quantity < 1 || line.Quantity > 999 || !validPrice(line.Total) || line.Percent < 0 || line.Percent > 99 || (line.Percent == 0) != (line.Discount == "") {
			return false
		}
		if line.File != "" {
			if file != "" {
				return false
			}
			file = line.File
		}
		seen[line.Product] = true
		n, _ := new(big.Rat).SetString(line.Unit)
		if n.Mul(n, big.NewRat(int64((100-line.Percent)*line.Quantity), 100)).FloatString(2) != line.Total {
			return false
		}
		n, _ = new(big.Rat).SetString(line.Total)
		total.Add(total, n)
		units += line.Quantity
	}
	return file == p.File && units == p.Quantity && validPrice(total.FloatString(2)) && sameAmount(total.FloatString(2), amount)
}

// An operator can recover a reserved invoice without re-entering contact
// details or applying today's catalog and mail policy to an old request.
func (s *server) resumeSale(r *http.Request, st payStore, order string, owner bool) (any, error) {
	k := "order/" + st.ID + "/" + hash("console/"+order)
	var id string
	var rec payRecord
	if s.j.get(k, &id) {
		if !s.j.get("pay/"+id, &rec) || rec.Store != st.ID || rec.Order != order || rec.Sale == nil || rec.Buyer != nil && !owner {
			return nil, errNotFound
		}
		v, err := s.checkInvoice(r.Context(), id, &rec)
		if err != nil {
			return nil, err
		}
		result, err := s.paymentView(v, order)
		if err != nil {
			return nil, errUpstream
		}
		return detail(v, result, rec), nil
	}
	var intent paymentIntent
	if !s.j.get(k, &intent) || intent.Basket == nil || intent.Basket.Order != order || intent.Basket.Sale == nil {
		return nil, errNotFound
	}
	hold := intent.Basket
	email := ""
	if hold.Contact {
		if !owner || intent.Buyer == nil {
			return nil, errNotFound
		}
		box, err := s.box("buyer/" + st.ID + "/" + order)
		if err != nil {
			return nil, err
		}
		raw, err := box.Open(nil, nil, intent.Buyer.Cipher, nil)
		if err != nil {
			return nil, errNotFound
		}
		email = string(raw)
	}
	body, _ := json.Marshal(map[string]string{"amount": hold.Amount, "currency": st.Currency, "order_id": order, "description": hold.Sale.Name})
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/v1/payments", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Idempotency-Key", "console/"+order)
	result, err := s.openPayment(req, &st, hold.Sale, email)
	if err != nil {
		return nil, err
	}
	return invoiceDetail{paymentView: result.(*paymentView), Product: hold.Sale}, nil
}
