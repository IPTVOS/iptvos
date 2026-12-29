package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type config struct {
	PublicOrigin string // Public API host for checkout artwork
	HookURL      string // where Bitcart reaches this service, inside the Docker network
	CheckoutURL  string // https://pay.example.com: the buyer's page
	AdminKey     string // creates pairing codes, pauses stores
	Coins        map[string]bool
	PrivateHooks bool // webhooks may go to private addresses (own server only)
}

type server struct {
	collector      string
	planWriters    sync.Map
	console        *console
	cfg            config
	j              *journal
	b              *bitcart
	hook           string // secret part of the address Bitcart calls
	hc             *http.Client
	now            func() time.Time
	catalogWriters sync.Map
	tronPrices     sync.Map // currency: *tronRate
	pricesMu       sync.Mutex
	noPrices       map[string]time.Time // currency: last failure
	readyMu        sync.Mutex
	readyAt        time.Time
	readyNets      map[string]bool // networks that can take a payment now
	delivering     sync.Map        // stores with webhooks on the way
	sharedNets     map[string]bool // networks with an address of another one
	readyFor       time.Duration
	priceHosts     [3]string
	market         marketPrices
	codesMu        sync.Mutex
	codes          map[string]string // address: its QR code
	funding        [64]sync.RWMutex  // acquire before a journal stripe, never after
	locks          [256]sync.Mutex   // by name; never hold two
	wake           chan struct{}
}

// What the journal holds: store/<id>, code/<hash>, pay/<id>, order/<store>/<order>, out/<id>.

type wallet struct {
	ID      string `json:"id"` // Bitcart wallet
	Coin    string `json:"coin"`
	Network string `json:"network"`
	Key     string `json:"key"` // public
}

type webhook struct {
	Route  string `json:"route,omitempty"`
	ID     string `json:"id"`
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

type payStore struct {
	Move         *wallet      `json:"pending_wallet,omitempty"`
	MoveBy       string       `json:"pending_wallet_by,omitempty"` // who started it
	Assets       []storeAsset `json:"assets,omitempty"`
	Buyer        buyerPolicy
	Claims       map[string]claim `json:"claims,omitempty"`
	Integrations []integration    `json:"integrations,omitempty"`
	Discounts    []promotion      `json:"discounts,omitempty"`
	Parent       string           `json:"parent,omitempty"`
	Settings     merchantSettings `json:"settings,omitempty"`
	Products     []catalogItem    `json:"products,omitempty"`
	Refunds      []refundRecord   `json:"refunds,omitempty"`

	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	Currency  string                 `json:"currency"`
	Ref       string                 `json:"ref,omitempty"` // the subscription or panel it was made for
	KeyHash   string                 `json:"key_hash"`
	Owner     string                 `json:"wallet_key_hash"`      // hash of the key that may change wallets
	Bitcart   string                 `json:"bitcart_id,omitempty"` // made with the first wallet
	Wallets   []wallet               `json:"wallets"`
	Hooks     []webhook              `json:"webhooks"`
	Paused    bool                   `json:"paused,omitempty"`
	Created   time.Time              `json:"created"`
	CoinsOff  []string               `json:"coins_off,omitempty"` // "network/coin" that buyers cannot choose
	Receivers []receiverChange       `json:"receiver_history,omitempty"`
	Addresses map[string]addressInfo `json:"addresses,omitempty"` // network/address, see address_book.go
}

type pairing struct {
	Ref     string    `json:"ref"`
	Expires time.Time `json:"expires"`
}

type payRecord struct {
	Tron          *tronTerms    `json:"tron,omitempty"`
	Buyer         *buyerContact `json:"buyer,omitempty"`
	Coin          string        `json:"coin,omitempty"`
	Receipt       *receipt      `json:"receipt,omitempty"`
	Sale          *sale         `json:"sale,omitempty"`
	UpstreamOrder string        `json:"upstream_order,omitempty"`
	Exception     string        `json:"exception,omitempty"`
	Refunded      bool          `json:"refunded,omitempty"`
	Amount        string        `json:"amount,omitempty"`
	Currency      string        `json:"currency,omitempty"`
	Created       int64         `json:"created,omitempty"`
	Store         string        `json:"store"`
	Order         string        `json:"order"`
	Hash          string        `json:"hash,omitempty"` // of the request, to refuse another one under the same key
	Seen          string        `json:"seen"`           // last state reported
	Final         bool          `json:"final"`
}

type apiErr struct {
	status    int
	code, msg string
}

func (e *apiErr) Error() string { return e.msg }

func bad(code, msg string) error { return &apiErr{http.StatusUnprocessableEntity, code, msg} }

var (
	errAuth     = &apiErr{http.StatusUnauthorized, "bad_key", "This key does not work"}
	errNotFound = &apiErr{http.StatusNotFound, "not_found", "Not found"}
	errUpstream = &apiErr{http.StatusBadGateway, "payment_server", "The payment server did not answer. Try again"}
)

func (s *server) lock(name string) func() {
	m := &s.locks[sha256.Sum256([]byte(name))[0]]
	m.Lock()
	return m.Unlock
}

func token(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (s *server) handler() http.Handler {
	m := http.NewServeMux()
	mountBrand(m)
	if s.console != nil {
		s.console.mount(s, m)
	}
	open := func(p string, f func(*http.Request) (any, error)) { m.HandleFunc(p, answer(f)) }
	keyed := func(prefix, p string, f func(*http.Request, *payStore) (any, error)) {
		open(p, func(r *http.Request) (any, error) {
			st, err := s.auth(r, prefix)
			if err != nil {
				return nil, err
			}
			return f(r, st)
		})
	}
	store := func(p string, f func(*http.Request, *payStore) (any, error)) { keyed("ipk_", p, f) }
	owner := func(p string, f func(*http.Request, *payStore) (any, error)) { keyed("ipw_", p, f) }
	admin := func(p string, f func(*http.Request) (any, error)) {
		open(p, func(r *http.Request) (any, error) {
			if s.cfg.AdminKey == "" || !same(bearer(r), s.cfg.AdminKey) {
				return nil, errAuth
			}
			return f(r)
		})
	}
	open("GET /healthz", func(*http.Request) (any, error) { return map[string]bool{"ok": true}, nil })
	open("POST /v1/pair", s.pair)
	open("POST /v1/applications/exchange", s.exchangeApplication)
	// A panel needs identity and readiness, never the public wallet keys.
	store("POST /v1/panel/check-webhook", func(r *http.Request, st *payStore) (any, error) {
		var in struct{ ID, URL string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		matches := false
		for _, h := range st.Hooks {
			if h.ID == in.ID && h.URL == in.URL && (h.Route == "" || h.Route == "all") {
				matches = true
			}
		}
		return map[string]bool{"matches": matches}, nil
	})
	store("GET /v1/panel/store", func(_ *http.Request, st *payStore) (any, error) {
		return map[string]any{"id": st.ID, "name": st.Name, "ready": (len(st.Wallets) > 0 || s.tronPayments(*st)) && !st.Paused && st.Move == nil && s.canInvoice(st.ID)}, nil
	})
	store("GET /v1/store", func(_ *http.Request, st *payStore) (any, error) { return s.view(st), nil })
	owner("PUT /v1/wallets", s.putWallet)
	owner("DELETE /v1/wallets/{coin}/{network}", s.dropWallet)
	store("POST /v1/payments", s.createPayment)
	store("GET /v1/payments/{id}", s.getPayment)
	store("POST /v1/webhooks", s.addHook)
	store("DELETE /v1/webhooks/{id}", s.dropHook)
	admin("POST /admin/v1/ready", s.ready)
	admin("POST /admin/v1/pairing-codes", s.newCode)
	admin("GET /admin/v1/stores", s.listStores)
	admin("PUT /admin/v1/stores/{id}/paused", s.pause)
	admin("POST /admin/v1/stores/{id}/wallet-key", s.newWalletKey)
	admin("POST /admin/v1/users/{name}/reset-passkeys", s.resetPasskeys)
	open("POST /hooks/bitcart/{secret}", s.bitcartHook)
	return m
}

func answer(f func(*http.Request) (any, error)) http.HandlerFunc {
	return answerLimit(f, 64<<10)
}
func answerLimit(f func(*http.Request) (any, error), limit int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		out, err := f(r)
		if err != nil {
			var e *apiErr
			if !errors.As(err, &e) {
				slog.Error("request failed", "path", r.Pattern, "error", err.Error())
				e = &apiErr{http.StatusInternalServerError, "internal", "Something went wrong. Try again"}
			}
			w.WriteHeader(e.status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": e.code, "message": e.msg}})
			return
		}
		if out == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}
}

func decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	if err := d.Decode(v); err != nil {
		return &apiErr{http.StatusBadRequest, "bad_json", "The request is not valid JSON"}
	}
	if _, err := d.Token(); err != io.EOF {
		return &apiErr{http.StatusBadRequest, "bad_json", "The request is not valid JSON"}
	}
	return nil
}

func bearer(r *http.Request) string {
	t, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return t
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(hash(a)), []byte(hash(b))) == 1 }

// auth: a store has two keys, "ipk_<store id>.<secret>" for payments and
// "ipw_<store id>.<secret>" for its wallets. A panel keeps only the first, so
// who breaks into a panel cannot send the money elsewhere. Only hashes are kept.
func (s *server) auth(r *http.Request, prefix string) (*payStore, error) {
	k := bearer(r)
	id, _, ok := strings.Cut(strings.TrimPrefix(k, prefix), ".")
	var st payStore
	if !ok || !strings.HasPrefix(k, prefix) || !s.j.get("store/"+id, &st) {
		return nil, errAuth
	}
	want := st.KeyHash
	if prefix == "ipw_" {
		want = st.Owner
	}
	digest := hash(k)
	if subtle.ConstantTimeCompare([]byte(want), []byte(digest)) != 1 {
		if prefix == "ipk_" {
			for _, v := range st.Integrations {
				want := v.Digest
				if v.App != nil {
					want = v.App.Digest
				}
				if subtle.ConstantTimeCompare([]byte(want), []byte(digest)) == 1 && v.allows(r.Pattern, s.now()) && s.appAllowed(&st, v) {
					if v.App != nil && r.Pattern == "POST /v1/payments" {
						if idem := r.Header.Get("Idempotency-Key"); idem != "" && len(idem) <= 200 {
							r.Header.Set("Idempotency-Key", "app/"+v.App.Client+"/"+hash(idem))
						}
					}
					if r.Pattern == "GET /v1/store" {
						for i := range st.Wallets {
							st.Wallets[i].Key = ""
						}
					}
					return &st, nil
				}
			}
		}
		return nil, errAuth
	}
	return &st, nil
}

func (s *server) view(st *payStore) map[string]any {
	coins := []map[string]string{}
	for _, w := range st.Wallets {
		coins = append(coins, map[string]string{"coin": w.Coin, "network": w.Network, "key": w.Key})
	}
	offered := []string{}
	for k, a := range assets {
		if s.cfg.Coins[a.Currency] {
			offered = append(offered, k)
		}
	}
	sort.Strings(offered)
	return map[string]any{"id": st.ID, "name": st.Name, "currency": st.Currency, "paused": st.Paused, "wallets": coins, "offered": offered}
}

// The process can be alive while Bitcart is still starting. Require a
// successful authenticated read before setup announces a usable installation.
// Never return the store count or upstream error to the caller.
var errNotReady = &apiErr{http.StatusServiceUnavailable, "not_ready", "Bitcart is not ready"}

func (s *server) ready(r *http.Request) (any, error) {
	if s.b.token.Load().(string) == "" {
		return nil, errNotReady
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var count *int
	if err := s.b.do(ctx, http.MethodGet, "/stores/count", nil, &count); err != nil || count == nil || *count < 0 {
		return nil, errNotReady
	}
	return map[string]string{"status": "ready"}, nil
}

// ---- pairing: one code makes one store and its key

func (s *server) newCode(r *http.Request) (any, error) {
	if s.b.token.Load().(string) == "" {
		return nil, errNotReady
	}
	var in struct {
		Ref string `json:"ref"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if len(in.Ref) > 200 {
		return nil, bad("bad_ref", "ref is too long")
	}
	b := make([]byte, 10) // 80 bits
	_, _ = rand.Read(b)
	c := base32.StdEncoding.EncodeToString(b)
	p := pairing{Ref: in.Ref, Expires: s.now().Add(24 * time.Hour)}
	if err := s.j.put("code/"+hash(c), p); err != nil {
		return nil, err
	}
	return map[string]any{"code": c[:4] + "-" + c[4:8] + "-" + c[8:12] + "-" + c[12:], "expires": p.Expires}, nil
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

func (s *server) pair(r *http.Request) (any, error) {
	var in struct{ Code, Name, Currency string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return nil, bad("bad_name", "Enter a store name of up to 100 characters")
	}
	if !currencyRe.MatchString(in.Currency) {
		return nil, bad("bad_currency", "currency must be a code like EUR")
	}
	k := "code/" + hash(strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(in.Code), "-", "")))
	defer s.lock(k)()
	var p pairing
	if !s.j.get(k, &p) || s.now().After(p.Expires) {
		return nil, bad("bad_code", "This pairing code is wrong, used or too old")
	}
	st := payStore{ID: "st" + hex.EncodeToString([]byte(token(9)))[:16], Name: in.Name, Currency: in.Currency, Ref: p.Ref, Created: s.now(),
		Wallets: []wallet{}, Hooks: []webhook{}}
	key := "ipk_" + st.ID + "." + token(32)
	wkey := "ipw_" + st.ID + "." + token(32)
	st.KeyHash, st.Owner = hash(key), hash(wkey)
	if err := s.j.put(k, nil); err != nil { // the code first: it can never make two stores
		return nil, err
	}
	if err := s.j.put("store/"+st.ID, st); err != nil {
		return nil, err
	}
	return map[string]any{"store": s.view(&st), "key": key, "wallet_key": wkey}, nil
}

func (s *server) listStores(*http.Request) (any, error) {
	out := []map[string]any{}
	for _, k := range s.j.list("store/") {
		var st payStore
		if s.j.get(k, &st) {
			v := s.view(&st)
			delete(v, "offered")
			v["ref"], v["created"] = st.Ref, st.Created
			out = append(out, v)
		}
	}
	return map[string]any{"stores": out}, nil
}

// change edits a store under its lock.
func (s *server) change(id string, f func(*payStore) error) error {
	defer s.lock("store/" + id)()
	var st payStore
	if !s.j.get("store/"+id, &st) {
		return errNotFound
	}
	if err := f(&st); err != nil {
		return err
	}
	return s.j.put("store/"+id, st)
}

func (s *server) pause(r *http.Request) (any, error) {
	var in struct{ Paused bool }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return nil, s.change(r.PathValue("id"), func(st *payStore) error { st.Paused = in.Paused; return nil })
}

// newWalletKey replaces a lost wallet key; the old one stops working.
func (s *server) newWalletKey(r *http.Request) (any, error) {
	id := r.PathValue("id")
	k := "ipw_" + id + "." + token(32)
	if err := s.change(id, func(st *payStore) error { st.Owner = hash(k); return nil }); err != nil {
		return nil, err
	}
	return map[string]string{"wallet_key": k}, nil
}

// ---- wallets

func (s *server) putWallet(r *http.Request, st *payStore) (any, error) {
	return s.saveWallet(r, st, "", nil)
}

func (s *server) saveWallet(r *http.Request, st *payStore, by string, sessionActive func() bool) (any, error) {
	addOnly := sessionActive != nil
	owner := st.Owner
	var in struct{ Coin, Network, Key string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	a, ok := assets[in.Coin+"/"+in.Network]
	if !ok || !s.cfg.Coins[a.Currency] {
		return nil, bad("unknown_coin", errUnknown.Error())
	}
	key, err := checkWalletKey(a.Kind, in.Key)
	if errors.Is(err, errSecret) {
		return nil, bad("secret_refused", err.Error())
	}
	if err != nil {
		return nil, bad("bad_wallet", err.Error())
	}
	if s.console != nil && a.Kind == "xpub" && !matchesNetwork(in.Coin, key, s.console.Network == "mainnet") {
		return nil, bad("wrong_network", "Check the coin and wallet network.")
	}
	var out map[string]any
	gate := s.paymentGate(st.ID)
	gate.Lock()
	defer gate.Unlock()
	err = s.change(st.ID, func(st *payStore) error {
		active := func() bool {
			if addOnly {
				return sessionActive()
			}
			return st.Owner != "" && same(st.Owner, owner)
		}
		if !active() {
			return denied
		}
		if st.Move != nil {
			return errWalletPending
		}
		if addOnly && st.Paused {
			return bad("paused", "This store is paused")
		}
		for _, w := range st.Wallets {
			if (addOnly || (s.console != nil && s.console.WalletRotation)) && w.Coin == in.Coin && w.Network == in.Network && w.Key != key {
				return bad("connected", "This network already has a wallet")
			}
			if w.Coin == in.Coin && w.Network == in.Network && w.Key == key {
				out = s.view(st)
				return nil
			}
		}
		// A second network changes the upstream wallet set just like a rotation.
		if st.Bitcart != "" && s.console != nil && s.console.WalletRotation {
			if a.Kind != "xpub" || st.Paused {
				return bad("wallet", "Only active BTC and LTC stores can add a network here.")
			}
			ids, err := s.prepareMove(r.Context(), *st)
			if err != nil {
				return err
			}
			if err := s.stageMove(r.Context(), st, ids, in.Coin, in.Network, key, by, active); err != nil {
				return err
			}
			out = s.view(st)
			return nil
		}
		w, err := s.watchWallet(r.Context(), st, in.Coin, in.Network, key)
		if err != nil {
			return err
		}
		if !active() {
			return denied
		}
		// The old wallet leaves the store but stays in Bitcart: payments
		// opened with it are still watched.
		old := st.keyOf(in.Coin, in.Network)
		next := append(without(st.Wallets, in.Coin, in.Network), w)
		if err := s.setWallets(r.Context(), st, next); err != nil {
			return err
		}
		s.noteReceiver(st, by, in.Coin, old, key)
		out = s.view(st)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *server) watchWallet(ctx context.Context, st *payStore, coin, network, key string) (wallet, error) {
	a := assets[coin+"/"+network]
	var w struct {
		ID string `json:"id"`
	}
	if err := s.b.do(ctx, http.MethodPost, "/wallets", map[string]any{"name": st.ID + " " + coin + " " + network,
		"currency": a.Currency, "contract": a.Contract, "xpub": key}, &w); err != nil {
		if bitcartStatus(err) == http.StatusUnprocessableEntity {
			return wallet{}, bad("bad_wallet", errKey.Error())
		}
		slog.Warn("wallet not created", "store", st.ID, "status", bitcartStatus(err))
		return wallet{}, errUpstream
	}

	if !upstreamID.MatchString(w.ID) {
		return wallet{}, errUpstream
	}
	return wallet{w.ID, coin, network, key}, nil
}

func without(ws []wallet, coin, network string) []wallet {
	out := []wallet{}
	for _, w := range ws {
		if w.Coin != coin || w.Network != network {
			out = append(out, w)
		}
	}
	return out
}

func (s *server) setWallets(ctx context.Context, st *payStore, ws []wallet) error {
	ids := []string{}
	for _, w := range ws {
		ids = append(ids, w.ID)
	}
	var err error
	if st.Bitcart == "" {
		var b struct {
			ID string `json:"id"`
		}
		logo := s.logoURL(false)
		if logo != "" {
			st.Settings.Brand = brandPay
		}
		err = s.b.do(ctx, http.MethodPost, "/stores", map[string]any{"name": st.Name, "default_currency": st.Currency, "wallets": ids,
			"checkout_settings": map[string]any{
				"custom_logo_link":  logo,
				"transaction_speed": 1, // a payment counts after one confirmation, not when it is only seen
				"email_required":    false, "allow_anonymous_invoice_creation": false, "pos_screen_enabled": false,
			}}, &b)
		if err == nil && b.ID == "" {
			err = errors.New("no store id")
		}
		st.Bitcart = b.ID
	} else {
		err = s.b.do(ctx, http.MethodPatch, "/stores/"+url.PathEscape(st.Bitcart), map[string]any{"wallets": ids}, nil)
	}
	if err != nil {
		slog.Warn("store not updated", "store", st.ID, "status", bitcartStatus(err))
		return errUpstream
	}
	st.Wallets = ws
	return nil
}

func (s *server) dropWallet(r *http.Request, st *payStore) (any, error) {
	gate := s.paymentGate(st.ID)
	gate.Lock()
	defer gate.Unlock()
	return nil, s.change(st.ID, func(st *payStore) error {
		if st.Move != nil {
			return errWalletPending
		}
		if s.console != nil && s.console.WalletRotation {
			return bad("connected", "Use Wallets in the console to change a receiving account.")
		}
		next := without(st.Wallets, r.PathValue("coin"), r.PathValue("network"))
		if len(next) == len(st.Wallets) {
			return errNotFound
		}
		if st.ID == s.collector && len(next) == 0 {
			return bad("collector_wallet", "Keep at least one receiving wallet on the hosted billing store.")
		}
		coin, old := r.PathValue("coin"), st.keyOf(r.PathValue("coin"), r.PathValue("network"))
		if err := s.setWallets(r.Context(), st, next); err != nil {
			return err
		}
		s.noteReceiver(st, "", coin, old, "")
		return nil
	})
}

// ---- payments

type paymentView struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	CheckoutURL string `json:"checkout_url"`
	OrderID     string `json:"order_id"`
	Amount      string `json:"amount"`
	Paid        string `json:"paid_amount"`
	Currency    string `json:"currency"`
	// review: a transfer needs a person. paid_late: money after the deadline.
	Exception string `json:"exception,omitempty"`
}

// A refunded upstream invoice must never authorize a new fulfillment.
var states = map[string]string{"pending": "pending", "paid": "confirming", "unconfirmed": "confirming", "confirmed": "confirming",
	"complete": "paid", "refunded": "failed", "expired": "expired", "invalid": "failed"}

func (s *server) paymentView(v *bcInvoice, order string) (*paymentView, error) {
	state, ok := states[v.Status]
	if !ok {
		return nil, errors.New("Bitcart: unknown status " + v.Status)
	}
	link := v.Checkout
	if link == "" {
		link = s.cfg.CheckoutURL + "/i/" + url.PathEscape(v.ID)
	}
	view := &paymentView{ID: v.ID, Status: state, CheckoutURL: link, OrderID: order,
		Amount: v.Price, Paid: v.SentPrice, Currency: v.Currency}
	if v.Exception == "review" || v.Exception == "paid_late" {
		view.Exception = v.Exception
	}
	return view, nil
}

var amountRe = regexp.MustCompile(`^\d{1,9}(\.\d{1,2})?$`)

func sameAmount(a, b string) bool {
	x, ok1 := new(big.Rat).SetString(a)
	y, ok2 := new(big.Rat).SetString(b)
	return ok1 && ok2 && x.Cmp(y) == 0
}

func (s *server) createPayment(r *http.Request, st *payStore) (any, error) {
	return s.openPayment(r, st, nil, "")
}
func (s *server) openPayment(r *http.Request, st *payStore, line *sale, recipient string) (any, error) {
	var in struct {
		Amount      string `json:"amount"`
		Currency    string `json:"currency"`
		OrderID     string `json:"order_id"`
		Description string `json:"description"`
		RedirectURL string `json:"redirect_url"`
		Email       string `json:"customer_email"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	idem := r.Header.Get("Idempotency-Key")
	switch {
	case !validPrice(in.Amount):
		return nil, bad("bad_amount", "amount must be a string like \"12.50\"")
	case !currencyRe.MatchString(in.Currency):
		return nil, bad("bad_currency", "currency must be a code like EUR")
	case in.OrderID == "" || len(in.OrderID) > 100:
		return nil, bad("bad_order", "order_id is required, up to 100 characters")
	case idem == "" || len(idem) > 200:
		return nil, bad("no_idempotency_key", "Send an Idempotency-Key header")
	case in.RedirectURL != "" && !webURL(in.RedirectURL):
		return nil, bad("bad_redirect", "redirect_url must be a web address")
	}
	body, _ := json.Marshal(in)
	if line != nil {
		meta, _ := json.Marshal(line)
		body = append(body, meta...)
	}
	if recipient != "" {
		body = append(body, []byte("\x00buyer\x00"+recipient)...)
	}
	h := hash(string(body))
	gate := s.paymentGate(st.ID)
	gate.RLock()
	defer gate.RUnlock()
	k := "order/" + st.ID + "/" + hash(idem)
	defer s.lock(k)()
	var rec payRecord
	var id string
	if s.j.get(k, &id) && s.j.get("pay/"+id, &rec) {
		if rec.Hash != h {
			return nil, &apiErr{http.StatusConflict, "idempotency_key_reused", "This Idempotency-Key was used for another payment"}
		}
		return s.read(r.Context(), id, &rec)
	}
	if err := s.checkFunding(st); err != nil {
		return nil, err
	}
	if !s.canInvoice(st.ID) {
		return nil, errPlanInactive
	}
	// Checked after the replay: a paused store still gets its open payments.
	if st.Paused {
		return nil, &apiErr{http.StatusPaymentRequired, "store_paused", "This store cannot take new payments. Check the subscription"}
	}
	if s.tronOrder(*st, line, recipient, idem) {
		return s.newTronPayment(st, k, h, in.Amount, in.Currency, in.OrderID, in.RedirectURL)
	}
	if st.Bitcart == "" || len(st.Wallets) == 0 {
		return nil, bad("no_wallet", "Connect a wallet first")
	}
	if line != nil && line.File != "" {
		if s.console == nil || !s.console.DigitalFiles {
			return nil, bad("files", "Digital delivery is disabled.")
		}
		a, ok := st.asset(line.File)
		if !ok {
			return nil, errNotFound
		}
		if _, err := s.readAsset(filepath.Dir(s.j.f.Name()), st.ID, a); err != nil {
			return nil, bad("file", "Product file unavailable. No new invoice was opened.")
		}
	}
	var buyer *buyerContact
	var previous paymentIntent
	if recipient != "" && s.j.get(k, &previous) && previous.Buyer != nil && previous.Request == h {
		buyer = previous.Buyer
	} else if recipient != "" {
		var err error
		buyer, err = s.customerContact(st, recipient, in.OrderID)
		if err != nil {
			return nil, err
		}
	}
	// Asking by order id makes a repeat safe even if this process stopped
	// between Bitcart's answer and our record.
	req := map[string]any{"price": in.Amount, "currency": in.Currency, "store_id": st.Bitcart, "redirect_url": in.RedirectURL,
		"notification_url": s.cfg.HookURL + "/hooks/bitcart/" + s.hook, "notes": in.Description}
	// Bitcart invoice responses can be public. Do not forward customer_email.
	// Reserve the original console terms before the upstream call. On success
	// putIndexed atomically replaces this intent with the final invoice ID.
	created := s.now().Unix()
	freshIntent := false
	if strings.HasPrefix(idem, "console/") || (st.ID == s.collector && strings.HasPrefix(idem, "hosted/")) || (s.console != nil && s.console.WalletRotation) {
		var intent paymentIntent
		if s.j.get(k, &intent) {
			if intent.Request != h {
				return nil, &apiErr{409, "order_changed", "This order reference is already in use."}
			}
			created = intent.Created
			if buyer != nil {
				buyer.Generation = intent.Generation
			}
		} else {
			freshIntent = true
			intent.Created = created
			if line != nil && strings.HasPrefix(idem, "console/") {
				intent.Buyer = buyer
				intent.Basket = &heldBasket{Order: in.OrderID, Amount: in.Amount, Contact: recipient != "", Sale: line}
			}
			if buyer != nil {
				intent.Generation = buyer.Generation
			}
			intent.Request = h
		}
		intent.LastAttempt = s.now().Unix()
		if err := s.j.put(k, intent); err != nil {
			return nil, err
		}
	}
	var v bcInvoice
	upstreamOrder := st.ID + "-" + hash(idem)[:32]
	if err := s.b.do(r.Context(), http.MethodPost, "/invoices/order_id/"+upstreamOrder, req, &v); err != nil {
		slog.Warn("payment not created", "store", st.ID, "status", bitcartStatus(err))
		if bitcartStatus(err) == http.StatusUnprocessableEntity {
			// A definite rejection of a first request leaves no invoice.
			if freshIntent {
				if err := s.j.put(k, nil); err != nil {
					return nil, err
				}
			}
			return nil, bad("refused", "The payment server refused this payment. Check the currency and the email")
		}
		return nil, errUpstream
	}
	if !upstreamID.MatchString(v.ID) || v.OrderID != upstreamOrder || v.StoreID != st.Bitcart || !sameAmount(v.Price, in.Amount) || v.Currency != in.Currency {
		return nil, errors.New("Bitcart made another payment than asked for")
	}
	if len(v.Payments) == 0 { // no coin could be prepared: nothing to show a buyer
		return nil, &apiErr{http.StatusServiceUnavailable, "no_coin_ready", "No coin is ready right now. Try again in a few minutes"}
	}
	out, err := s.paymentView(&v, in.OrderID)
	if err != nil {
		return nil, err
	}
	if buyer != nil && out.Status == "paid" {
		buyer.PaidAt = s.now().Unix()
	}
	rec = payRecord{Buyer: buyer, Coin: detail(&v, nil, payRecord{}).Coin, Receipt: receiptFor(&v), Sale: line, UpstreamOrder: upstreamOrder, Exception: v.Exception, Refunded: v.Status == "refunded", Amount: out.Amount, Currency: out.Currency, Created: created, Store: st.ID, Order: in.OrderID, Hash: h, Seen: out.Status + " " + out.Paid}
	if err := s.j.putIndexed("pay/"+v.ID, rec, k, v.ID); err != nil {
		return nil, err
	}
	return out, nil
}

func webURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && len(raw) < 2000
}

func (s *server) getPayment(r *http.Request, st *payStore) (any, error) {
	id := r.PathValue("id")
	var rec payRecord
	if !s.j.get("pay/"+id, &rec) || rec.Store != st.ID {
		return nil, errNotFound
	}
	return s.read(r.Context(), id, &rec)
}

func (s *server) read(ctx context.Context, id string, rec *payRecord) (*paymentView, error) {
	v, err := s.checkInvoice(ctx, id, rec)
	if err != nil {
		return nil, err
	}
	return s.paymentView(v, rec.Order)
}

// bitcartHook is only a hint: the state is always read from Bitcart.
func (s *server) bitcartHook(r *http.Request) (any, error) {
	if !same(r.PathValue("secret"), s.hook) {
		return nil, errNotFound
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !upstreamID.MatchString(in.ID) {
		return nil, nil
	}
	id := in.ID
	_ = s.j.get("upstream/"+in.ID, &id) // the invoice of a BTC or LTC choice
	return nil, s.refresh(r.Context(), id)
}

// refresh reads a payment and queues a webhook when it changed.
func (s *server) refresh(ctx context.Context, id string) error {
	defer s.lock("pay/" + id)()
	var rec payRecord
	if !s.j.get("pay/"+id, &rec) {
		return nil
	}
	upstream, err := s.checkInvoice(ctx, id, &rec)
	if err != nil {
		return err
	}
	v, err := s.paymentView(upstream, rec.Order)
	if err != nil {
		return err
	}
	return s.recordUpdate(id, rec, upstream, v)
}

// Caller holds the invoice lock. A metadata-only change needs no webhook.
func (s *server) recordUpdate(id string, rec payRecord, source *bcInvoice, v *paymentView) error {
	seen := v.Status + " " + v.Paid
	refunded := source.Status == "refunded"
	changed := rec.Exception != source.Exception || rec.Refunded != refunded
	notifyChange := changed
	if coin := detail(source, nil, payRecord{}).Coin; coin != "" && rec.Coin != coin {
		rec.Coin = coin
		changed = true
	}
	next := receiptFor(source)
	if source.TxHashes != nil && ((next == nil) != (rec.Receipt == nil) || next != nil && rec.Receipt != nil && *next != *rec.Receipt) {
		rec.Receipt = next
		changed = true
	}
	rec.Exception = source.Exception
	rec.Refunded = refunded
	if seen == rec.Seen && !notifyChange {
		if changed {
			return s.j.put("pay/"+id, rec)
		}
		return nil
	}
	var st payStore
	if s.j.get("store/"+rec.Store, &st) {
		for _, h := range st.Hooks {
			if !matchesRoute(h.Route, v.Status, source.Exception, refunded) {
				continue
			}
			d := delivery{Store: st.ID, Hook: h.ID, Payment: id, Next: s.now()}
			if err := s.j.put("out/"+id+"/"+h.ID, d); err != nil {
				return err
			}
		}
	}
	// Last: if this fails, the change is found again and told twice, never lost.
	if rec.Buyer != nil && v.Status == "paid" && rec.Buyer.PaidAt == 0 {
		rec.Buyer.PaidAt = s.now().Unix()
	}
	rec.Seen = seen
	rec.Final = v.Status == "paid" || v.Status == "failed" || v.Status == "expired"
	if err := s.j.put("pay/"+id, rec); err != nil {
		return err
	}
	s.paymentAlerts(rec, id, v)
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}
