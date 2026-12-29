package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed console/*
var web embed.FS

// A credential is an independently generated 256-bit access code, not a
// password or a store key. Only its digest is provisioned on the server.
type operator struct {
	Name   string
	Digest string
	Role   string
	Store  string
}
type consoleSession struct {
	Started, Until time.Time
	Pending        string
	User           operator
	Expires        time.Time
}
type console struct {
	pool           tronPool
	billReaders    chan struct{}
	TronWatchStore string
	TronPayments   bool     // API payments of that store use the receiver pools
	WatchNetworks  []string // further networks with a monitor, by name
	pools          map[string]tronPool
	buyersMu       sync.Mutex
	buyers         map[string]int // open requests per payment link
	WalletRotation bool
	Applications   bool
	DigitalFiles   bool
	mail           *accountMailer
	mailCount      int
	openWindow     accountWindow
	shareWindow    accountWindow
	probeWindow    accountWindow
	mailWindow     time.Time
	ceremonies     map[string]ceremony
	proofs         map[string]ceremony // one per session, for actions
	MaxStores      int
	MerchantAPI    bool
	BuyerMail      bool
	SMTPHosts      []string

	authMu     sync.Mutex
	Network    string
	AllowSetup bool
	Origin     string
	Users      []operator
	Setup      string // digest of the code that creates the first administrator
	mu         sync.Mutex
	sessions   map[string]consoleSession
	window     time.Time
	attempts   int
}

const sessionName = "__Host-11pay"

// Live operation requires a separate opt-in file. A copied test configuration
// cannot enable production accounts or change the wallet key policy.
func (c *console) validNetwork(live bool) bool {
	if live {
		return c.Network == "mainnet"
	}
	return !c.AllowSetup && (c.Network == "" || c.Network == "testnet")
}

func configuredConsole(dir string, live bool, cfg config) (*console, error) {
	name := "console.json"
	if live {
		name = "console-mainnet.json"
	}
	c, err := loadConsole(dir + "/" + name)
	if c == nil || err != nil {
		return c, err
	}
	if !c.validNetwork(live) {
		return nil, errors.New("invalid console network")
	}
	if live {
		if !cfg.Coins["btc"] || !cfg.Coins["ltc"] || len(cfg.Coins) != 2 || cfg.PrivateHooks || !strings.HasPrefix(cfg.CheckoutURL, "https://") {
			return nil, errors.New("invalid mainnet console settings")
		}
	}
	if !live {
		c.Network = "testnet"
	}
	if err := c.attachWatch(dir); err != nil {
		return nil, err
	}
	c.mail, err = loadMailer(dir)
	if err != nil {
		return nil, err
	}
	return c, nil
}

var digestRe = regexp.MustCompile("^[0-9a-f]{64}$")

func loadConsole(file string) (*console, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c console
	invalid := errors.New("invalid console configuration")
	if json.Unmarshal(b, &c) != nil || (len(c.Users) == 0) != digestRe.MatchString(c.Setup) || len(c.Users) > 0 && c.Setup != "" {
		return nil, invalid
	}
	u, err := url.Parse(c.Origin)
	if err != nil || u.Host == "" || c.Origin != "https://"+u.Host {
		return nil, invalid
	}
	names := map[string]bool{}
	for _, a := range c.Users {
		if a.Name == "" || names[strings.ToLower(a.Name)] || !digestRe.MatchString(a.Digest) || names[a.Digest] {
			return nil, invalid
		}
		names[strings.ToLower(a.Name)] = true
		names[a.Digest] = true
		if !(a.Role == "admin" && a.Store == "") && !(a.Role == "merchant" && regexp.MustCompile("^st[0-9a-f]{16}$").MatchString(a.Store)) {
			return nil, invalid
		}
	}
	c.sessions = make(map[string]consoleSession)
	return &c, nil
}
func (c *console) mount(s *server, m *http.ServeMux) {
	routes := http.NewServeMux()
	if c.pool != nil && c.TronWatchStore != "" {
		if c.billReaders == nil {
			c.billReaders = make(chan struct{}, 4)
		}
		for file, kind := range map[string]string{"shasta.html": "text/html; charset=utf-8", "shasta.js": "text/javascript"} {
			body, err := web.ReadFile("console/" + file)
			if err != nil {
				panic(err)
			}
			if c.live() {
				file = strings.Replace(file, "shasta", "pay", 1)
				body = livePage(body)
			}
			routes.HandleFunc("GET /console/"+file, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", kind)
				_, _ = w.Write(body)
			})
		}
	}
	routes.HandleFunc("GET /console/authorize", s.authorize)
	m.HandleFunc("POST /v1/oauth/token", s.oauthEndpoint)
	m.HandleFunc("POST /v1/oauth/revoke", s.oauthEndpoint)
	for file, kind := range map[string]string{"index.html": "text/html; charset=utf-8", "ui.css": "text/css", "ui.js": "text/javascript", "app.css": "text/css", "app.js": "text/javascript", "home.js": "text/javascript", "theme.js": "text/javascript", "fonts/geist.woff2": "font/woff2", "fonts/geist-mono.woff2": "font/woff2", "fonts/OFL.txt": "text/plain; charset=utf-8", "access.js": "text/javascript", "recovery.js": "text/javascript", "reports.js": "text/javascript", "applications.js": "text/javascript", "wallets.js": "text/javascript", "networks.js": "text/javascript", "files.js": "text/javascript", "download.html": "text/html; charset=utf-8", "download.js": "text/javascript", "customer.js": "text/javascript", "register.js": "text/javascript", "buyer.js": "text/javascript", "buyer.html": "text/html; charset=utf-8", "refund.html": "text/html; charset=utf-8", "refund.js": "text/javascript", "workspace.js": "text/javascript", "commerce.js": "text/javascript", "logo.svg": "image/svg+xml", "favicon.svg": "image/svg+xml"} {
		body, err := web.ReadFile("console/" + file)
		if err != nil {
			panic(err)
		}
		if file == "index.html" || file == "buyer.html" {
			if c.Network == "mainnet" {
				body = bytes.ReplaceAll(body, []byte("Testnet"), []byte("Mainnet"))
				body = bytes.Replace(body, []byte("<html "), []byte(`<html data-mainnet="true" `), 1)
			}
			if file == "index.html" {
				file = "{$}"
			}
		}
		routes.HandleFunc("GET /console/"+file, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", kind)
			if kind == "font/woff2" {
				w.Header().Set("Cache-Control", "public, max-age=2592000")
			}
			_, _ = w.Write(body)
		})
	}
	routes.HandleFunc("POST /console/api/{action}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != c.Origin || r.Header.Get("X-11Pay") != "console" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "Forbidden", 403)
			return
		}
		limit := int64(64 << 10)
		if c.DigitalFiles && r.PathValue("action") == "upload" {
			limit = 3 << 20
		}
		answerLimit(func(r *http.Request) (any, error) { return c.request(s, w, r) }, limit)(w, r)
	})
	m.Handle("/console/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if "https://"+r.Host != c.Origin {
			http.NotFound(w, r)
			return
		}
		routes.ServeHTTP(w, r)
	}))
}
func decodeConsole(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return bad("invalid", "Check the form fields.")
	}
	if _, err := d.Token(); err != io.EOF {
		return bad("invalid", "Check the form fields.")
	}
	return nil
}
func (c *console) request(s *server, w http.ResponseWriter, r *http.Request) (out any, result error) {
	switch r.PathValue("action") {
	case "test-invoice":
		return c.testInvoice(s, r)
	case "test-choose":
		return c.tronChoose(s, r)
	case "download":
		return c.fileLink(s, r, "")
	case "claim-status", "claim-submit":
		return c.claim(s, r, "")
	case "buyer-quote", "buyer-confirm":
		return s.buyer(r)
	case "access-options":
		return map[string]bool{"signup": c.registration(), "recovery": c.mail != nil, "setup": c.setupOpen(s), "codes": len(c.Users) > 0, "open": c.openSignup(s)}, nil
	case "link-details":
		var in struct{ Token string }
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		var link emailChallenge
		if !s.j.get("challenge/"+hash(in.Token), &link) || link.Kind != "verify-email" || !s.now().Before(link.Expires) {
			return nil, errNotFound
		}
		m, valid := c.challengeUser(s, link)
		if !valid {
			return nil, errNotFound
		}
		return map[string]string{"email": link.Email, "name": m.User.Name}, nil
	case "signup", "recover":
		return c.mailRequest(s, r, operator{})
	case "finish-signup", "finish-recover", "finish-verify-email":
		return c.mailFinish(s, r)
	case "first-admin":
		return c.firstAdmin(s, r)
	case "open-account":
		return c.signupOpen(s, r)
	case "accept":
		return c.accept(s, r)
	case "passkey-options", "passkey-login":
		return c.passkeys(s, w, r, operator{})
	}
	user, err := c.authenticate(s, w, r, s.now())
	if err != nil {
		return nil, err
	}
	action := r.PathValue("action")
	if action == "logout" {
		return nil, nil
	}
	m, ok := c.member(s, user.Name)
	if !ok || m.blocked() || m.User != user {
		return nil, denied
	}
	if !allowMember(m.Access, action) || teamAccess(m.Access) && r.Header.Get("X-11Pay-Store") != "" && r.Header.Get("X-11Pay-Store") != user.Store {
		return nil, errNotFound
	}
	principal := user
	if r.Header.Get("X-11Pay-View") == "admin" && action != "login" {
		if !m.Platform {
			return nil, errNotFound
		}
		// Only the scope changes. Proofs and sessions stay with the principal.
		user = operator{Name: user.Name, Role: "admin"}
	} else {
		user, err = c.selectStore(s, user, r)
	}
	if err != nil {
		return nil, err
	}
	switch action {
	case "pool-change", "address", "coin", "plan-close", "plan-invoice", "replace-wallet", "recover-wallet", "register-app", "delete-app", "approve-app", "deny-app", "remove-file", "upload", "file-link", "revoke-download", "rate-sources", "buyer-preferences", "claim-link", "claim-revoke", "claim-view", "integration", "remove-integration", "offer", "cancel-offer", "verify-email", "payment-alerts", "invite", "resume-user", "suspend-user", "cancel-invite", "change-role", "remove-user", "own-store", "registration", "passkey-save", "passkey-remove", "login", "password", "disable-factor", "confirm-factor", "renew-recovery", "revoke-sessions", "setup", "pause", "create", "wallet", "add-store", "product", "refund", "settings", "smtp", "webhook", "remove-hook", "api-key", "revoke-key", "retry-hook", "save-template", "discount", "smtp-check":
		defer func() {
			status := "Success"
			if result != nil {
				status = "Rejected"
			}
			s.logAction(user.Name, user.Store, action, status)
		}()
	}
	switch action {
	case "plan-close":
		return c.closeReview(s, user, principal, r)
	case "plan-invoice", "plan-check":
		if m.Access != "owner" || user.Role != "merchant" {
			return nil, errNotFound
		}
		return s.hostedAction(r, user.Store)
	case "register-app", "delete-app", "approve-app", "deny-app":
		return c.manageApplication(s, user, principal, r)
	case "claim-view", "claim-link", "claim-revoke":
		if user.Role != "merchant" {
			return nil, errNotFound
		}
		return c.claim(s, r, user.Store)
	case "registration":
		return c.setSignup(s, user, principal, r)
	case "detail":
		return c.detail(s, user, r)
	case "own-store":
		return c.ownStore(s, principal, r)
	case "invite", "resume-user", "suspend-user", "cancel-invite", "change-role", "remove-user":
		return c.managePeople(s, user, principal, r)
	case "verify-email", "payment-alerts":
		return c.mailRequest(s, r, principal)
	case "passkey-proof":
		return c.beginProof(s, principal, r)
	case "passkey-add", "passkey-save", "passkey-remove":
		return c.passkeys(s, w, r, principal)
	case "report":
		return s.report(user, r)
	case "system":
		if user.Role != "admin" {
			return nil, errNotFound
		}
		return s.operations(r.Context()), nil
	case "add-store":
		if user.Role != "merchant" {
			return nil, errNotFound
		}
		return c.anotherStore(s, principal, r)
	case "display":
		return c.saveDisplay(s, principal, r)
	case "account":
		return c.accountView(s, principal, r), nil
	case "password", "begin-factor", "confirm-factor", "disable-factor", "renew-recovery", "revoke-sessions":
		return c.manageSecurity(s, principal, r)

	case "login", "overview":
		return c.workspace(s, user, principal), nil
	case "setup":
		if user.Role != "merchant" || !c.AllowSetup || c.Network != "mainnet" {
			return nil, errNotFound
		}
		var in struct{ Name, Currency string }
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || len(in.Name) > 100 || strings.ContainsAny(in.Name, "\r\n\t") || (in.Currency != "EUR" && in.Currency != "USD") {
			return nil, bad("invalid_store", "Enter a store name of up to 100 bytes and select EUR or USD.")
		}
		// A provisioned identity can initialize only its assigned, unused ID.
		// No API keys are issued to the browser.
		k := "store/" + user.Store
		defer s.lock(k)()
		if !c.sessionActive(s, principal, r) {
			return nil, denied
		}
		var st payStore
		if s.j.get(k, &st) {
			return nil, &apiErr{409, "exists", "This store already exists. Refresh the page."}
		}
		st = payStore{ID: user.Store, Name: in.Name, Currency: in.Currency, Created: s.now(), Wallets: []wallet{}, Hooks: []webhook{}}
		if err := s.j.put(k, st); err != nil {
			return nil, err
		}
		return c.workspace(s, user, principal), nil
	case "invoice", "register":
		if action == "register" && user.Role != "merchant" {
			return nil, errNotFound
		}
		var in struct{ ID string }
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		var rec payRecord
		defer s.lock("pay/" + in.ID)()
		if !s.j.get("pay/"+in.ID, &rec) || user.Role != "admin" && rec.Store != user.Store {
			return nil, errNotFound
		}
		source, err := s.checkInvoice(r.Context(), in.ID, &rec)
		if err != nil {
			return nil, err
		}
		view, err := s.paymentView(source, rec.Order)
		if err != nil {
			return nil, errUpstream
		}
		if err := s.recordUpdate(in.ID, rec, source, view); err != nil {
			return nil, err
		}
		if action == "register" {
			return registerInvoice(view, source)
		}
		return detail(source, view, rec), nil
	case "pause":
		var in struct {
			Store  string
			Paused *bool
		}
		if user.Role != "admin" {
			return nil, errNotFound
		}
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		if in.Paused == nil {
			return nil, bad("missing", "Select a store action")
		}
		return nil, s.change(in.Store, func(st *payStore) error { st.Paused = *in.Paused; return nil })
	}
	if action == "offer" || action == "cancel-offer" || action == "create" || action == "product" || action == "discount" {
		if !s.enterCatalog(user.Store) {
			return nil, busy
		}
		defer s.catalogWriters.Delete(user.Store)
	}
	var st payStore
	if user.Role != "merchant" || !s.j.get("store/"+user.Store, &st) {
		return nil, errNotFound
	}
	// Forward only allowlisted fields. Never accept a store, redirect, callback
	// or customer email for the upstream invoice.
	forward := func(body any) *http.Request {
		buf, _ := json.Marshal(body)
		req := r.Clone(r.Context())
		req.Body = io.NopCloser(bytes.NewReader(buf))
		return req
	}
	switch action {
	case "pool-view", "pool-change":
		if st.ID != user.Store {
			return nil, errNotFound
		}
		return c.poolAction(s, r, principal, st, m.Access)
	case "revoke-download", "file-link":
		return c.fileLink(s, r, st.ID)
	case "upload", "remove-file":
		if !c.DigitalFiles || st.Paused {
			return nil, errNotFound
		}
		if !s.enterCatalog(st.ID) {
			return nil, busy
		}
		defer s.catalogWriters.Delete(st.ID)
		if action == "remove-file" {
			return nil, s.removeAsset(st.ID, r)
		}
		return nil, s.uploadAsset(st.ID, r)
	case "address":
		if user.Role != "merchant" {
			return nil, errNotFound
		}
		return c.addressAction(s, r, principal, st, m.Access)
	case "coin":
		if st.ID != user.Store {
			return nil, errNotFound
		}
		return c.switchCoin(s, st.ID, r)
	case "buyer-preferences":
		return c.buyerPreferences(s, principal, st.ID, r)
	case "preview-template":
		return s.previewBuyer(r, st)
	case "balances":
		return s.balances(r.Context(), st), nil
	case "rates":
		return s.rates(r.Context(), st)
	}
	if st.Paused && action != "create" && action != "remove-hook" && action != "revoke-key" && action != "cancel-offer" && action != "remove-integration" {
		return nil, bad("paused", "This store is paused")
	}
	switch action {
	case "offer", "cancel-offer":
		return c.offer(s, st, r)
	case "discount":
		return s.discount(st, r)
	case "rate-sources":
		return c.changeRates(s, principal, st.ID, r)
	case "wallet-preview", "replace-wallet", "recover-wallet":
		return c.rotateWallet(s, principal, st.ID, r)
	case "smtp-check":
		return s.pingSMTP(r.Context(), st)
	case "product":
		return s.catalog(st, r)
	case "settings", "smtp":
		return s.settings(st, r)
	case "refund":
		return s.refund(st, r)
	case "save-template":
		return s.saveTemplate(st, r)
	case "integration", "remove-integration":
		return c.integration(s, principal, st.ID, r)
	case "api-key", "revoke-key":
		if !c.MerchantAPI {
			return nil, errNotFound
		}
		if err := c.reauthenticate(s, principal, r); err != nil {
			return nil, err
		}
		plain, digest := "", ""
		if action == "api-key" {
			plain = "ipk_" + st.ID + "." + token(32)
			digest = hash(plain)
		}
		if err := s.change(st.ID, func(cur *payStore) error { cur.KeyHash = digest; return nil }); err != nil {
			return nil, err
		}
		return map[string]string{"key": plain}, nil
	case "webhook":
		var in struct{ URL, Route string }
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(in.URL, "https://") || s.cfg.PrivateHooks {
			return nil, bad("url", "Use a public HTTPS endpoint.")
		}
		secret := token(32)
		if _, err := s.addHook(forward(map[string]string{"url": in.URL, "secret": secret, "route": in.Route}), &st); err != nil {
			return nil, err
		}
		return map[string]string{"secret": secret}, nil
	case "remove-hook":
		var in struct{ ID string }
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		r.SetPathValue("id", in.ID)
		return s.dropHook(r, &st)
	case "retry-hook":
		var in struct{ Invoice, Hook string }
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		return nil, s.retryHook(st, in.Invoice, in.Hook)
	case "create":
		var in struct {
			Amount, Order, Description, Product, Discount, Email string
			Resume                                               bool
			Items                                                []basketChoice
			Quantity                                             *int
		}
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		if !regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$").MatchString(in.Order) || len(in.Description) > 160 {
			return nil, bad("invalid", "Check the reference and description")
		}
		if in.Email != "" && teamAccess(m.Access) {
			return nil, errNotFound
		}
		if in.Resume {
			if in.Product != "" || in.Email != "" || in.Discount != "" || in.Description != "" || in.Items != nil || in.Amount != "" || in.Quantity != nil {
				return nil, errCartOrder
			}
			return s.resumeSale(r, st, in.Order, m.Access == "owner")
		}
		qty := 1
		if in.Quantity != nil {
			qty = *in.Quantity
			if qty < 1 || qty > 999 || in.Product == "" {
				return nil, bad("quantity", "Select between 1 and 999 units.")
			}
		}
		var line *sale
		if in.Items != nil {
			if in.Product != "" || in.Discount != "" || in.Quantity != nil || in.Description != "" {
				return nil, bad("basket", "Submit a basket without a separate item or price override.")
			}
			quoted, err := s.basket(r.Context(), st, in.Order, in.Amount, in.Items)
			if err != nil {
				return nil, err
			}
			line = quoted
			in.Description = quoted.Name
		} else if in.Product != "" || in.Discount != "" {
			// Retry a committed order against its original terms even after a promotion ends.
			var existing string
			var prior payRecord
			if s.j.get("order/"+st.ID+"/"+hash("console/"+in.Order), &existing) && s.j.get("pay/"+existing, &prior) {
				if prior.Store != st.ID || !s.sameBuyer(prior, in.Email) || prior.Sale == nil || len(prior.Sale.Items) > 0 || prior.Sale.Product != in.Product || prior.Sale.Code != in.Discount || saleUnits(prior.Sale) != qty || !validPrice(in.Amount) || !sameAmount(prior.Amount, in.Amount) {
					return nil, &apiErr{409, "order_changed", "This order reference is already in use."}
				}
				source, err := s.checkInvoice(r.Context(), existing, &prior)
				if err != nil {
					return nil, err
				}
				view, err := s.paymentView(source, prior.Order)
				if err != nil {
					return nil, errUpstream
				}
				return detail(source, view, prior), nil
			}
			var pending paymentIntent
			if s.j.get("order/"+st.ID+"/"+hash("console/"+in.Order), &pending) && pending.Basket != nil {
				hold := pending.Basket
				if hold.Sale == nil || len(hold.Sale.Items) > 0 || hold.Sale.Product != in.Product || hold.Sale.Code != in.Discount || saleUnits(hold.Sale) != qty || !validPrice(in.Amount) || !sameAmount(hold.Amount, in.Amount) || !s.sameBuyer(payRecord{Order: in.Order, Store: st.ID, Buyer: pending.Buyer}, in.Email) {
					return nil, errCartOrder
				}
				return s.resumeSale(r, st, in.Order, m.Access == "owner")
			}
			quoted, amount, err := st.quote(in.Product, in.Discount, s.now(), qty)
			if err != nil {
				return nil, err
			}
			if !validPrice(in.Amount) || !sameAmount(amount, in.Amount) {
				return nil, bad("price", "The price changed. Refresh the product and confirm the new price.")
			}
			item, _ := st.item(in.Product)
			if err := s.checkSupply(r, st, item, qty); err != nil {
				return nil, err
			}
			line = &quoted
			in.Amount = amount
			in.Description = quoted.Name
		}
		req := forward(map[string]any{"amount": in.Amount, "currency": st.Currency, "order_id": in.Order, "description": in.Description})
		req.Header.Set("Idempotency-Key", "console/"+in.Order)
		result, err := s.openPayment(req, &st, line, in.Email)
		if err != nil {
			return nil, err
		}
		return invoiceDetail{paymentView: result.(*paymentView), Product: line}, nil
	case "wallet":
		var in struct {
			proofFields
			Coin, Public string
		}
		if err := decodeConsole(r, &in); err != nil {
			return nil, err
		}
		network := map[string]string{"BTC": "bitcoin", "LTC": "litecoin"}[in.Coin]
		if network == "" || !matchesNetwork(in.Coin, in.Public, c.Network == "mainnet") {
			return nil, bad("public_only", "Use an extended public key for the selected coin and network.")
		}
		if st.Paused {
			return nil, bad("paused", "This store is paused")
		}
		if err := c.walletProof(s, m, r, in.proofFields); err != nil {
			return nil, err
		}
		req := forward(map[string]string{"Coin": in.Coin, "Network": network, "Key": in.Public})

		_, err := s.saveWallet(req, &st, principal.Name, func() bool { return c.sessionActive(s, principal, r) })
		return nil, err
	}
	return nil, errNotFound
}

type consoleRow struct {
	Receipt                                          *receipt
	Exception                                        string
	Refunded                                         bool
	Sale                                             *sale
	ID, Store, Order, Amount, Currency, Status, Paid string
	Created                                          int64
	Coin                                             string // what the buyer paid with, once known
}

func (s *server) overview(user operator) any {
	stores := []map[string]any{}
	permitted := map[string]bool{}
	for _, k := range s.j.list("store/") {
		var st payStore
		if !s.j.get(k, &st) || user.Role != "admin" && st.ID != user.Store {
			continue
		}
		permitted[st.ID] = true
		wallets := []map[string]string{}
		for _, w := range st.Wallets {
			wallets = append(wallets, map[string]string{"coin": w.Coin, "network": w.Network, "fingerprint": hash(w.Key)[:12]})
		}
		stores = append(stores, map[string]any{"id": st.ID, "name": st.Name, "currency": st.Currency, "paused": st.Paused, "created": st.Created, "wallets": wallets, "smtp": st.Settings.MailHost != "", "hooks": len(st.Hooks)})
		if s.metered(st.ID) {
			p := s.plan(st.ID)
			stores[len(stores)-1]["subscription"] = p.view(s, false)
			if user.Role == "admin" && p.Review {
				if id, _, ok := p.invoice(s); ok {
					stores[len(stores)-1]["reviewInvoice"] = id
				}
			}
		}
	}
	rows := []consoleRow{}
	for _, k := range s.j.list("pay/") {
		var rec payRecord
		if !s.j.get(k, &rec) || !permitted[rec.Store] {
			continue
		}
		rows = append(rows, invoiceRow(k, rec))
	}
	sort.Slice(rows, func(i, j int) bool { return newest(rows[i], rows[j]) })
	now := s.now()
	currency := "" // sums need one currency, so only one store has them
	if user.Role != "admin" && len(stores) == 1 {
		currency, _ = stores[0]["currency"].(string)
	}
	activity := summarizeInvoices(rows, now, currency)
	count := len(rows)
	if count > 500 {
		rows = rows[:500]
	}
	return map[string]any{"setup": s.console != nil && s.console.AllowSetup && user.Role == "merchant" && len(stores) == 0, "name": user.Name, "role": user.Role, "stores": stores, "invoices": rows, "count": count, "now": now, "activitySummary": activity}
}

// Older records have no display metadata. Read Bitcart at most once per
// missing row at startup, without changing payment state or emitting events.
func (s *server) backfillConsole(ctx context.Context) {
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	left := 500
	for _, k := range s.j.list("pay/") {
		var rec payRecord
		if !s.j.get(k, &rec) || rec.Created != 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.addDisplayFields(ctx, k, rec.Store)
		left--
		if left == 0 {
			return
		}
	}
}
func (s *server) addDisplayFields(ctx context.Context, k, store string) {
	var st payStore
	if !s.j.get("store/"+store, &st) || st.Bitcart == "" {
		return
	}
	v, err := s.b.invoice(ctx, strings.TrimPrefix(k, "pay/"))
	if err != nil || v.StoreID != st.Bitcart || !currencyRe.MatchString(v.Currency) || !amountRe.MatchString(v.Price) {
		return
	}
	created, err := time.Parse(time.RFC3339Nano, v.Created)
	if err != nil || created.Unix() <= 0 {
		return
	}
	defer s.lock(k)()
	var current payRecord
	if !s.j.get(k, &current) || current.Store != store || current.Created != 0 {
		return
	}
	current.Amount, current.Currency, current.Created = v.Price, v.Currency, created.Unix()
	if err := s.j.put(k, current); err != nil {
		return
	}
}
