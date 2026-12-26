package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// A private offer represents one buyer and one order. The link secret is
// shown once. The server chooses both the order reference and return host.
type buyerOffer struct {
	Store, Product, Name, Revision, Currency, Order string
	Quantity                                        int
	Expires                                         time.Time
}
type pendingOffer struct {
	Invalid     bool
	ID, Product string
	Units       int
	Expires     time.Time
}

func offerOrder(o buyerOffer) string { return "order/" + o.Store + "/" + hash("offer/"+o.Order) }
func (s *server) offers(st payStore) []pendingOffer {
	store := st.ID
	out := []pendingOffer{}
	for _, key := range s.j.list("offer/" + store + "/") {
		var o buyerOffer
		var id string
		if !s.j.get(key, &o) || !s.now().Before(o.Expires) || s.j.get(offerOrder(o), &id) {
			continue
		}
		x, ok := st.item(o.Product)
		out = append(out, pendingOffer{!ok || x.Archived || x.Revision != o.Revision || o.Currency != st.Currency, strings.TrimPrefix(key, "offer/"+store+"/"), o.Name, o.Quantity, o.Expires})
	}
	return out
}
func (c *console) offer(s *server, st payStore, r *http.Request) (any, error) {
	var in struct {
		ID, Product, Revision string
		Quantity              int
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	prefix := "offer/" + st.ID + "/"
	if r.PathValue("action") == "cancel-offer" {
		var o buyerOffer
		if !s.j.get(prefix+in.ID, &o) || o.Store != st.ID {
			return nil, errNotFound
		}
		return nil, s.j.put(prefix+in.ID, nil)
	}
	x, ok := st.item(in.Product)
	if !ok || x.Archived || st.Paused || !s.canInvoice(st.ID) || st.Bitcart == "" || len(st.Wallets) == 0 || x.Revision != in.Revision {
		return nil, errNotFound
	}
	if _, _, err := st.quote(x.ID, "", s.now(), in.Quantity); err != nil {
		return nil, err
	}
	n := 0
	for _, k := range s.j.list(prefix) {
		var old buyerOffer
		if s.j.get(k, &old) && s.now().Before(old.Expires) {
			n++
		} else if err := s.j.put(k, nil); err != nil {
			return nil, err
		}
	}
	if n >= 200 {
		return nil, bad("limit", "Daily offer capacity reached.")
	}
	raw := token(32)
	o := buyerOffer{Store: st.ID, Product: x.ID, Name: x.Name, Revision: x.Revision, Currency: st.Currency, Order: "OFFER-" + token(12), Quantity: in.Quantity, Expires: s.now().Add(24 * time.Hour)}
	if err := s.j.put(prefix+hash(raw), o); err != nil {
		return nil, err
	}
	return map[string]string{"link": c.Origin + "/console/buyer.html#" + st.ID + "." + raw}, nil
}
func (s *server) checkSupply(ctx *http.Request, st payStore, item catalogItem, qty int) error {
	if item.Capacity == nil {
		return nil
	}
	used, err := s.allocated(ctx.Context(), st.ID)
	if err != nil {
		return err
	}
	if used[item.ID]+qty > *item.Capacity {
		return &apiErr{409, "stock", "Insufficient stock for this quantity."}
	}
	return nil
}

type buyerView struct {
	Merchant, Product, Amount, Currency, Discount, Checkout string
	Quantity                                                int
}

func (s *server) buyer(r *http.Request) (any, error) {
	var in struct{ Link, Discount, Amount string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	store, secret, ok := strings.Cut(in.Link, ".")
	if !ok || len(store) != 18 || len(secret) != 43 {
		return nil, errNotFound
	}
	k := "offer/" + store + "/" + hash(secret)
	var o buyerOffer
	if !s.j.get(k, &o) || o.Store != store {
		return nil, errNotFound
	}
	confirm := r.PathValue("action") == "buyer-confirm"
	if confirm {
		if !s.enterCatalog(store) {
			return nil, busy
		}
		defer s.catalogWriters.Delete(store)
		if !s.j.get(k, &o) {
			return nil, errNotFound
		}
	}
	var st payStore
	if !s.now().Before(o.Expires) || !s.j.get("store/"+store, &st) {
		return nil, errNotFound
	}
	out := buyerView{Merchant: st.Name, Product: o.Name, Quantity: o.Quantity, Currency: o.Currency}
	var id string
	if s.j.get(offerOrder(o), &id) {
		var rec payRecord
		if !s.j.get("pay/"+id, &rec) || rec.Store != o.Store || rec.Order != o.Order || rec.Sale == nil || rec.Sale.Product != o.Product || !upstreamID.MatchString(id) {
			return nil, errNotFound
		}
		out.Amount, out.Discount, out.Checkout = rec.Amount, rec.Sale.Code, s.cfg.CheckoutURL+"/i/"+id
		return out, nil
	}
	x, ok := st.item(o.Product)
	if !ok || st.Paused || !s.canInvoice(st.ID) || x.Archived || x.Revision != o.Revision || o.Currency != st.Currency {
		return nil, errNotFound
	}
	code := strings.ToUpper(strings.TrimSpace(in.Discount))
	if code != "" && !codePattern.MatchString(code) {
		return nil, bad("discount", "Check the discount code.")
	}
	line, amount, err := st.quote(o.Product, code, s.now(), o.Quantity)
	if err != nil {
		return nil, err
	}
	out.Amount, out.Discount = amount, code
	if !confirm {
		return out, nil
	}
	if in.Amount != amount {
		return nil, bad("price", "Review the current price first.")
	}
	if err := s.checkSupply(r, st, x, o.Quantity); err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{"amount": amount, "currency": st.Currency, "order_id": o.Order, "description": o.Name})
	req := r.Clone(r.Context())
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.Header.Set("Idempotency-Key", "offer/"+o.Order)
	result, err := s.openPayment(req, &st, &line, "")
	if err != nil {
		return nil, err
	}
	out.Checkout = result.(*paymentView).CheckoutURL
	return out, nil
}
