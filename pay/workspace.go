package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type catalogItem struct {
	File                          string `json:",omitempty"`
	Category                      string
	Capacity                      *int
	Allocated                     int
	Revision                      string
	ID, Name, Amount, Description string
	Archived                      bool
}
type refundRecord struct {
	Invoice, Amount, Currency, Coin, Reason, Transaction string
	Requested, Recorded                                  time.Time
}
type merchantSettings struct {
	Brand                                  string
	Confirmations                          int
	HideFee, StayOnCheckout                bool
	Logo, Support, Email, MailHost, Sender string
	Expiration, MailPort                   int
	Dark                                   bool
}
type attempt struct {
	Invoice, Hook string
	Number, HTTP  int
}
type logItem struct {
	Attempt                     *attempt `json:",omitempty"`
	At                          time.Time
	User, Store, Action, Result string
}

func (s *server) logAction(user, store, action, result string) {
	s.recordEvent(logItem{User: user, Store: store, Action: action, Result: result})
}
func (s *server) recordEvent(e logItem) {
	now := s.now().UTC()
	e.At = now
	key := "activity/" + now.Format("20060102150405.000000000") + "/" + token(8)
	if s.j.put(key, e) != nil {
		return
	}
	// Keep a bounded history. Never persist request payloads, credentials or URLs.
	keys := s.j.list("activity/")
	if len(keys) > 2000 {
		_ = s.j.put(s.oldest(keys, e.Store), nil)
	}
}

// oldest picks the record to drop. A store with more than its share loses its
// own, and no store pushes out those of the administrator.
func (s *server) oldest(keys []string, store string) string {
	mine, admin, first, other := 0, 0, "", ""
	for _, k := range keys {
		var e logItem
		s.j.get(k, &e)
		if e.Store == store {
			mine++
			if first == "" {
				first = k
			}
		}
		if e.Store == "" {
			admin++
		} else if other == "" {
			other = k
		}
	}
	if store != "" && mine > 200 {
		return first
	}
	if other != "" && admin <= 1000 {
		return other
	}
	return keys[0]
}
func (s *server) activity(a operator) any {
	rows := []logItem{}
	keys := s.j.list("activity/")
	for i := len(keys) - 1; i >= 0 && len(rows) < 150; i-- {
		var e logItem
		if s.j.get(keys[i], &e) && (a.Role == "admin" || (e.Store == a.Store && (e.User == a.Name || e.User == ""))) {
			rows = append(rows, e)
		}
	}
	return rows
}
func (c *console) selectStore(s *server, a operator, r *http.Request) (operator, error) {
	id := r.Header.Get("X-11Pay-Store")
	if id == "" || a.Role != "merchant" || a.Store == id || r.PathValue("action") == "login" {
		return a, nil
	}
	var st payStore
	if !s.j.get("store/"+id, &st) || st.Parent != a.Store || st.ID != id {
		return a, errNotFound
	}
	a.Store = id
	return a, nil
}
func (c *console) workspace(s *server, a, principal operator) map[string]any {
	view := s.overview(a).(map[string]any)
	sec := s.security(principal)
	view["display"] = sec.Display.display()
	view["security"] = map[string]bool{"password": len(sec.Verifier) > 0, "otp": len(sec.Factor) > 0, "passkey": len(sec.Keys) > 0}
	m, _ := c.member(s, principal.Name)
	view["access"] = m.Access
	view["platform"] = m.Platform
	if m.Platform && a.Role == "admin" {
		view["access"] = "admin"
	}
	view["canOwn"] = c.canOwn(s, m)
	if a.Role == "merchant" && (m.Access == "owner" || m.Access == "cashier") {
		var held []heldBasket
		for _, pending := range s.heldBaskets(a.Store) {
			if pending.Contact && m.Access != "owner" {
				continue
			}
			held = append(held, pending)
		}
		if len(held) > 0 {
			view["heldBaskets"] = held
		}
	}
	if m.Access == "owner" && a.Role == "merchant" && s.metered(a.Store) && len(view["stores"].([]map[string]any)) == 1 {
		view["plan"] = s.plan(a.Store).view(s, true)
	}
	if teamAccess(m.Access) {
		for _, store := range view["stores"].([]map[string]any) {
			delete(store, "hooks")
			delete(store, "smtp")
			for _, w := range store["wallets"].([]map[string]string) {
				delete(w, "fingerprint")
			}
		}
		view["activity"] = []logItem{}
		view["canAdd"] = false
		if m.Access == "cashier" {
			var st payStore
			if s.j.get("store/"+a.Store, &st) {
				view["products"] = s.products(st)
				view["discounts"] = st.Discounts
			}
		}
		return view
	}
	view["activity"] = s.activity(a)
	c.applicationView(s, view, a)
	view["people"] = c.peopleView(s, a)
	view["pending"] = c.pendingView(s, a)
	view["canInvite"] = a.Role != "admin" || c.AllowSetup && c.Network == "mainnet"
	if a.Role == "admin" {
		view["openSignup"] = c.openSignup(s)
		backupView(view, dataDir(), s.now())
		backupJobView(view, env("PAY_BACKUP_STATUS_DIR", "/run/11pay-backup"), s.now())
		view["privateHooks"] = s.cfg.PrivateHooks
		view["checkout"] = s.cfg.CheckoutURL
		view["limit"] = max(1, c.MaxStores)
		return view
	}
	var st payStore
	if !s.j.get("store/"+a.Store, &st) {
		return view
	}
	if m.Access == "owner" && c.poolAvailable(s, st) {
		view["tronPool"] = true
		view["poolNetworks"] = c.networks()
		view["coinsOff"] = st.CoinsOff
	}
	view["rotationEnabled"] = c.WalletRotation || st.Move != nil
	if st.Move != nil {
		view["walletPending"] = map[string]string{"coin": st.Move.Coin, "next": st.Move.Key}
	}
	receiverView(view, st)
	owner := principal.Store
	managed := []map[string]string{}
	for _, k := range s.j.list("store/") {
		var next payStore
		if s.j.get(k, &next) && (next.ID == owner || next.Parent == owner) {
			managed = append(managed, map[string]string{"id": next.ID, "name": next.Name, "currency": next.Currency})
		}
	}
	view["managed"] = managed
	view["canAdd"] = c.AllowSetup && c.MaxStores > len(managed) && !(st.ID == owner && st.Parent != "")
	view["settings"] = st.Settings
	view["smtpHosts"] = c.SMTPHosts
	view["templates"] = s.templates(st.ID)
	view["delivery"] = st.Buyer
	view["canDeliver"] = c.buyerAllowed(st)
	view["mailHistory"] = s.buyerHistory(st.ID)
	queue := []delivery{}
	for _, k := range s.j.list("out/") {
		var d delivery
		if s.j.get(k, &d) && d.Store == st.ID {
			queue = append(queue, d)
		}
	}
	view["queue"] = queue
	view["products"] = s.products(st)
	view["discounts"] = st.Discounts
	if c.DigitalFiles {
		view["files"] = st.Assets
		view["digital"] = true
	}
	view["offers"] = s.offers(st)
	view["refunds"] = st.Refunds
	view["integrations"] = integrationView(st)
	view["apiActive"] = st.KeyHash != ""
	view["apiEnabled"] = c.MerchantAPI
	hooks := []map[string]string{}
	for _, h := range st.Hooks {
		u, err := url.Parse(h.URL)
		if err == nil {
			hooks = append(hooks, map[string]string{"id": h.ID, "host": u.Host, "route": h.Route})
		}
	}
	view["endpoints"] = hooks
	return view
}

func (c *console) anotherStore(s *server, user operator, r *http.Request) (any, error) {
	if !c.AllowSetup || c.MaxStores < 2 || user.Role != "merchant" {
		return nil, errNotFound
	}
	var in struct{ Name, Currency string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 || strings.ContainsAny(in.Name, "\r\n\t") || (in.Currency != "EUR" && in.Currency != "USD") {
		return nil, bad("store", "Check the name and currency.")
	}
	var primary payStore
	if !s.j.get("store/"+user.Store, &primary) {
		return nil, errNotFound
	}
	id := primary.ID
	if primary.Parent != "" {
		return nil, errNotFound
	}
	defer s.lock("store/" + id)()
	if !s.j.get("store/"+id, &primary) || primary.Paused {
		return nil, errNotFound
	}
	count := 1
	for _, k := range s.j.list("store/") {
		var st payStore
		if s.j.get(k, &st) && st.Parent == id {
			count++
		}
	}
	if count >= c.MaxStores {
		return nil, bad("limit", "Store limit reached.")
	}
	st := payStore{ID: "st" + hash(token(16))[:16], Parent: id, Name: in.Name, Currency: in.Currency, Created: s.now(), Wallets: []wallet{}, Hooks: []webhook{}}
	var existing payStore
	if s.j.get("store/"+st.ID, &existing) {
		return nil, errNotFound
	}
	if err := s.j.put("store/"+st.ID, st); err != nil {
		return nil, err
	}
	return map[string]string{"id": st.ID}, nil
}

func (s *server) operations(ctx context.Context) any {
	_, err := s.ready((&http.Request{}).WithContext(ctx))
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	var ready struct{ Status string }
	healthy := s.b.do(ctx, http.MethodGet, "/health/ready", nil, &ready) == nil && ready.Status == "ok"
	pending, delayed := 0, 0
	for _, k := range s.j.list("out/") {
		var d delivery
		if s.j.get(k, &d) {
			pending++
			if d.Tries > 0 {
				delayed++
			}
		}
	}
	return map[string]any{"chains": s.chainHealth(dataDir()), "ready": healthy, "backend": err == nil, "pending": pending, "delayed": delayed, "checked": s.now()}
}

func validPrice(amount string) bool {
	if !amountRe.MatchString(amount) {
		return false
	}
	n, ok := new(big.Rat).SetString(amount)
	return ok && n.Sign() > 0
}
func (s *server) catalog(st payStore, r *http.Request) (any, error) {
	var in catalogItem
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Category = strings.TrimSpace(in.Category)
	if len(in.Category) > 60 || strings.ContainsAny(in.Category, "\r\n\t") || in.Capacity != nil && (*in.Capacity < 0 || *in.Capacity > 100000000) {
		return nil, bad("inventory", "Check the category and inventory limit.")
	}
	in.Allocated = 0
	if in.Name == "" || len(in.Name) > 100 || !validPrice(in.Amount) || len(in.Description) > 160 {
		return nil, bad("product", "Check the product name, price and description.")
	}
	return nil, s.change(st.ID, func(current *payStore) error {
		if !s.console.DigitalFiles {
			previous, _ := current.item(in.ID)
			if in.File != previous.File {
				return bad("file", "File changes are disabled.")
			}
		}
		if in.File != "" {
			if _, ok := current.asset(in.File); !ok {
				return bad("file", "Select an available file in this store.")
			}
		}
		if in.ID == "" {
			if len(current.Products) >= 200 {
				return bad("limit", "Product limit reached.")
			}
			in.ID = token(12)
			in.Revision = token(12)
			current.Products = append(current.Products, in)
			return nil
		}
		for i, item := range current.Products {
			if in.ID == item.ID {
				if item.Revision != in.Revision {
					return &apiErr{409, "stale", "The product changed. Refresh and try again."}
				}
				in.Revision = token(12)
				current.Products[i] = in
				return nil
			}
		}
		return errNotFound
	})
}

func (s *server) refund(st payStore, r *http.Request) (any, error) {
	var in struct{ Invoice, Amount, Reason, Coin, Transaction string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	var rec payRecord
	if !s.j.get("pay/"+in.Invoice, &rec) || rec.Store != st.ID || !strings.HasPrefix(rec.Seen, "paid ") {
		return nil, errNotFound
	}
	return nil, s.change(st.ID, func(cur *payStore) error {
		for i, v := range cur.Refunds {
			if v.Invoice != in.Invoice {
				continue
			}
			_, err := hex.DecodeString(in.Transaction)
			if v.Transaction != "" || len(in.Transaction) != 64 || err != nil {
				return bad("transaction", "Enter the 64-character transaction ID for an open refund.")
			}
			if v, ok := cur.Claims[in.Invoice]; ok {
				v.Cipher = nil
				cur.Claims[in.Invoice] = v
			}
			cur.Refunds[i].Transaction = in.Transaction
			cur.Refunds[i].Recorded = s.now()
			return nil
		}
		if receiptCoin(rec) != "" && !strings.EqualFold(receiptCoin(rec), in.Coin) || !validPrice(in.Amount) || !validPrice(rec.Amount) || len(in.Reason) > 240 || in.Transaction != "" || (in.Coin != "BTC" && in.Coin != "LTC") {
			return bad("refund", "Check the refund amount, original payment network and reason.")
		}
		value, _ := new(big.Rat).SetString(in.Amount)
		total, _ := new(big.Rat).SetString(rec.Amount)
		if value.Cmp(total) > 0 {
			return bad("amount", "Refund exceeds the invoice total.")
		}
		cur.Refunds = append(cur.Refunds, refundRecord{Currency: rec.Currency, Invoice: in.Invoice, Amount: in.Amount, Coin: in.Coin, Requested: s.now(), Reason: in.Reason})
		return nil
	})
}

func validContact(v string) bool {
	a, err := mail.ParseAddress(v)
	return err == nil && a.Address == v && len(v) <= 254
}
func (s *server) settings(st payStore, r *http.Request) (any, error) {
	if st.Bitcart == "" {
		return nil, bad("wallet", "Connect your first wallet before configuring Bitcart.")
	}
	var in struct {
		Name, Brand, Logo, Support, Email, Host, Sender, User, Password string
		Confirmations                                                   *int
		HideFee, StayOnCheckout                                         bool
		Expiration, Port                                                int
		Dark, Remove                                                    bool
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	return nil, s.change(st.ID, func(cur *payStore) error {
		changes := map[string]any{}
		cfg := &cur.Settings
		if r.PathValue("action") == "smtp" {
			// Bitcart owns the SMTP credentials. Never return or journal a password.
			settings := map[string]any{}
			if !in.Remove {
				permitted := false
				for _, host := range s.console.SMTPHosts {
					if strings.EqualFold(in.Host, host) {
						permitted = true
						break
					}
				}
				if !permitted {
					return bad("host", "Choose an approved SMTP server.")
				}
				if !validContact(in.Sender) || !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{1,250}\.[a-zA-Z]{2,63}$`).MatchString(in.Host) || in.User == "" || in.Password == "" || (in.Port != 465 && in.Port != 587) {
					return bad("smtp", "Enter a DNS host, sender, user, password and port 465 or 587.")
				}
				mode := "starttls"
				if in.Port == 465 {
					mode = "ssl/tls"
				}
				settings = map[string]any{"host": in.Host, "address": in.Sender, "port": in.Port, "user": in.User, "password": in.Password, "auth_mode": mode}
				cfg.Sender, cfg.MailHost, cfg.MailPort = in.Sender, in.Host, in.Port
			} else {
				settings = map[string]any{"host": "", "address": "", "port": 587, "user": "", "password": "", "auth_mode": "starttls"}
				cfg.Sender, cfg.MailHost, cfg.MailPort = "", "", 0
			}
			cur.Buyer = buyerPolicy{Generation: token(12)}
			changes["email_settings"] = settings
		} else {
			in.Name = strings.TrimSpace(in.Name)
			if len(in.Name) > 100 || in.Name == "" || in.Expiration < 5 || in.Expiration > 1440 || in.Email != "" && !validContact(in.Email) {
				return bad("settings", "Check store name, expiration and contact email.")
			}
			if in.Support != "" && (!webURL(in.Support) || !strings.HasPrefix(in.Support, "https://")) {
				return bad("link", "Use HTTPS links.")
			}
			brand, logo, err := s.resolveLogo(in.Brand, in.Logo, in.Dark, *cfg)
			if err != nil {
				return err
			}
			cfg.Brand = brand
			if in.Confirmations != nil {
				if *in.Confirmations < 1 || *in.Confirmations > 10 {
					return bad("confirmations", "Choose between 1 and 10 confirmations.")
				}
				cfg.Confirmations = *in.Confirmations
				cfg.HideFee, cfg.StayOnCheckout = in.HideFee, in.StayOnCheckout
			}
			cur.Name = in.Name
			cfg.Email, cfg.Logo, cfg.Support, cfg.Dark, cfg.Expiration = in.Email, in.Logo, in.Support, in.Dark, in.Expiration
			changes["name"] = in.Name
			checkout, err := s.checkoutSettings(r.Context(), cur.Bitcart)
			if err != nil {
				return err
			}
			// Bitcart replaces this nested object. Preserve fields outside this form.
			for name, value := range map[string]any{"custom_logo_link": logo, "support_url": in.Support, "support_email": in.Email, "use_dark_mode": in.Dark, "expiration": in.Expiration, "transaction_speed": max(1, cfg.Confirmations), "show_recommended_fee": !cfg.HideFee, "auto_redirect": !cfg.StayOnCheckout, "email_required": false, "allow_anonymous_invoice_creation": false, "pos_screen_enabled": false} {
				raw, err := json.Marshal(value)
				if err != nil {
					return err
				}
				checkout[name] = raw
			}
			changes["checkout_settings"] = checkout
		}
		if err := s.b.do(r.Context(), http.MethodPatch, "/stores/"+url.PathEscape(cur.Bitcart), changes, nil); err != nil {
			return errUpstream
		}
		return nil
	})
}

func (s *server) retryHook(st payStore, invoice, hook string) error {
	defer s.lock("pay/" + invoice)()
	var d delivery
	k := "out/" + invoice + "/" + hook
	if !s.j.get(k, &d) || d.Payment != invoice || d.Store != st.ID || d.Hook != hook || d.Tries < 1 {
		return errNotFound
	}
	d.Next = s.now()
	if err := s.j.put(k, d); err != nil {
		return err
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

type messageDraft struct{ Kind, Subject, Text string }

func (s *server) templates(id string) []messageDraft {
	var drafts []messageDraft
	for _, kind := range []string{"Invoice", "Receipt", "Refund"} {
		v := messageDraft{Kind: kind, Subject: kind + " · {order}", Text: "{store}\n{order} · {amount} {currency}\n{link}"}
		s.j.get("draft/"+id+"/"+kind, &v)
		drafts = append(drafts, v)
	}
	return drafts
}
func validDraft(in messageDraft) bool {
	return (in.Kind == "Invoice" || in.Kind == "Receipt" || in.Kind == "Refund") && strings.TrimSpace(in.Subject) != "" && len(in.Subject) <= 150 && !strings.ContainsAny(in.Subject, "\r\n\x00") && len(in.Text) <= 3000 && strings.TrimSpace(in.Text) != "" && !strings.ContainsRune(in.Text, 0)
}
func (s *server) saveTemplate(st payStore, r *http.Request) (any, error) {
	var in messageDraft
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !validDraft(in) {
		return nil, bad("invalid", "Check subject and message.")
	}
	return nil, s.j.put("draft/"+st.ID+"/"+in.Kind, in)
}
