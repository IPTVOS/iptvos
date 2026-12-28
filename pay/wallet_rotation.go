package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

var errWalletPending = &apiErr{409, "wallet_pending", "Finish the pending wallet change in Wallets before accepting new payments."}
var errWalletChanged = &apiErr{409, "wallet_changed", "Wallet details changed. Refresh the store and check the public keys again."}

func (s *server) paymentGate(id string) *sync.RWMutex {
	return &s.funding[sha256.Sum256([]byte(id))[0]%64]
}

// Serialize store wallet changes with the entire upstream invoice creation,
// including the journal write. A stale caller must not invoice a new wallet.
func (s *server) checkFunding(st *payStore) error {
	var cur payStore
	if !s.j.get("store/"+st.ID, &cur) || cur.ID != st.ID {
		return errNotFound
	}
	if cur.Move != nil {
		return errWalletPending
	}
	if cur.Bitcart != st.Bitcart || cur.Paused != st.Paused || !slices.Equal(cur.Wallets, st.Wallets) {
		return errWalletChanged
	}
	return nil
}

var errOpenInvoices = &apiErr{409, "open_invoices", "Wait for all outstanding store invoices to settle or expire."}

func (s *server) checkUpstreamOrders(ctx context.Context, id string) error {
	// Use the filtered list. Bitcart's /count endpoint ignores search filters.
	if !upstreamID.MatchString(id) {
		return errUpstream
	}
	query := "store_id:" + id + " status:pending status:paid status:confirmed status:unconfirmed"
	var page struct {
		Count  *int
		Result []struct{ ID string }
	}
	if s.b.do(ctx, http.MethodGet, "/invoices?limit=1&query="+url.QueryEscape(query), nil, &page) != nil || page.Count == nil || *page.Count < 0 || page.Result == nil {
		return errUpstream
	}
	if *page.Count != 0 || len(page.Result) > 0 {
		return errOpenInvoices
	}
	return nil
}

type paymentIntent struct {
	Buyer                *buyerContact `json:",omitempty"`
	Basket               *heldBasket   `json:",omitempty"`
	Request, Generation  string
	Created, LastAttempt int64
}

func (s *server) checkOrders(store string) error {
	for _, k := range s.j.list("order/" + store + "/") {
		var id string
		var rec payRecord
		if !s.j.get(k, &id) {
			// An interrupted request may have no local invoice. After a grace
			// period the filtered Bitcart query must still confirm no open orders.
			var intent paymentIntent
			if s.j.get(k, &intent) && intent.Request != "" && intent.Created > 0 && s.now().Unix()-max(intent.Created, intent.LastAttempt) >= 300 {
				continue
			}
			return &apiErr{409, "unfinished", "Retry the original invoice or wait five minutes before checking Bitcart again."}
		}
		if !s.j.get("pay/"+id, &rec) || rec.Store != store {
			return &apiErr{409, "unfinished", "Retry unfinished invoice requests with their original references before changing wallets."}
		}
		state, _, _ := strings.Cut(rec.Seen, " ")
		switch state {
		case "expired", "failed", "paid":
		default:
			return errOpenInvoices
		}
	}
	return nil
}

func sameWallets(ids []string, ws []wallet) bool {
	if len(ids) != len(ws) {
		return false
	}
	want := make([]string, len(ws))
	for i, w := range ws {
		want[i] = w.ID
	}
	slices.Sort(ids)
	slices.Sort(want)
	return slices.Equal(ids, want)
}

func (s *server) remoteWallets(ctx context.Context, st payStore) ([]string, error) {
	var out struct {
		ID      string
		Wallets []string
	}
	if !upstreamID.MatchString(st.Bitcart) || s.b.do(ctx, http.MethodGet, "/stores/"+st.Bitcart, nil, &out) != nil || out.ID != st.Bitcart || len(out.Wallets) == 0 {
		return nil, errUpstream
	}
	return out.Wallets, nil
}

func (c *console) rotateWallet(s *server, owner operator, store string, r *http.Request) (any, error) {
	if (!c.WalletRotation && r.PathValue("action") != "recover-wallet") || owner.Role != "merchant" {
		return nil, errNotFound
	}
	var in struct {
		proofFields
		Store, Coin, Public, Revision, Confirm string
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if in.Store != store {
		return nil, errWalletChanged
	}
	action := r.PathValue("action")
	preview := action == "wallet-preview"
	recovering := action == "recover-wallet"
	if !preview {
		m, ok := c.member(s, owner.Name)
		if !ok || m.User != owner {
			return nil, denied
		}
		if err := c.strongProof(s, m, in.proofFields); err != nil {
			return nil, err
		}
		if !c.authMu.TryLock() {
			return nil, busy
		}
		err := c.permission(s, owner, r, in.proofFields)
		c.authMu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	gate := s.paymentGate(store)
	if !gate.TryLock() {
		return nil, busy
	}
	defer gate.Unlock()
	defer s.lock("store/" + store)()
	var st payStore
	if !s.j.get("store/"+store, &st) || st.ID != store || st.Paused || st.Bitcart == "" {
		return nil, errNotFound
	}
	if (st.Move != nil) != recovering {
		return nil, errWalletChanged
	}
	network := map[string]string{"BTC": "bitcoin", "LTC": "litecoin"}[in.Coin]
	if network == "" || !s.cfg.Coins[assets[in.Coin+"/"+network].Currency] {
		return nil, errNotFound
	}
	var old wallet
	for _, w := range st.Wallets {
		if w.Coin == in.Coin && w.Network == network {
			old = w
		}
	}
	if old.ID == "" && !recovering {
		return nil, errNotFound
	}
	if recovering {
		if st.Move.Coin != in.Coin || st.Move.Network != network {
			return nil, errWalletChanged
		}
		in.Public = st.Move.Key
	}
	key, err := checkWalletKey("xpub", in.Public)
	if err != nil || !matchesNetwork(in.Coin, key, c.Network == "mainnet") || key == old.Key {
		return nil, bad("public_only", "Use a different extended public key for this network.")
	}
	revision := hash(strings.Join([]string{store, old.ID, old.Key, in.Coin, key}, "\x00"))
	ctx := r.Context()
	ids, err := s.prepareMove(ctx, st)
	if err != nil {
		return nil, err
	}
	if preview {
		return map[string]string{"old": old.Key, "next": key, "revision": revision}, nil
	}
	if (!recovering && in.Revision != revision) || in.Confirm != key[len(key)-6:] {
		return nil, errWalletChanged
	}
	active := func() bool { return c.sessionActive(s, owner, r) && (st.ID == owner.Store || st.Parent == owner.Store) }
	if !active() {
		return nil, denied
	}
	if recovering {
		err = s.finishMove(ctx, &st, ids, owner.Name, active)
	} else {
		err = s.stageMove(ctx, &st, ids, in.Coin, network, key, owner.Name, active)
	}
	if err != nil {
		return nil, err
	}
	return nil, s.j.put("store/"+store, st)
}

func (s *server) prepareMove(ctx context.Context, st payStore) ([]string, error) {
	if err := s.checkOrders(st.ID); err != nil {
		return nil, err
	}
	if err := s.checkUpstreamOrders(ctx, st.Bitcart); err != nil {
		return nil, err
	}
	return s.remoteWallets(ctx, st)
}

func (s *server) stageMove(ctx context.Context, st *payStore, ids []string, coin, network, key, by string, active func() bool) error {
	if !sameWallets(ids, st.Wallets) {
		return errWalletChanged
	}
	w, err := s.watchWallet(ctx, st, coin, network, key)
	if err != nil {
		return err
	}
	if slices.Contains(ids, w.ID) {
		return errWalletChanged
	}
	if !active() {
		return denied
	}
	st.Move, st.MoveBy = &w, by
	// Keep the recovery marker durable until the caller commits the verified set.
	if err := s.j.put("store/"+st.ID, st); err != nil {
		return err
	}
	return s.finishMove(ctx, st, ids, by, active)
}

// Roll forward only. A timed-out PATCH may still be in flight. Never clear
// the marker just because the old wallet set was read back.
func (s *server) finishMove(ctx context.Context, st *payStore, ids []string, by string, active func() bool) error {
	w := *st.Move
	var check struct {
		ID, Xpub, Currency string
		Error              *bool
	}
	if !upstreamID.MatchString(w.ID) || s.b.do(ctx, http.MethodGet, "/wallets/"+w.ID, nil, &check) != nil || check.Error == nil || *check.Error || check.ID != w.ID || check.Xpub != w.Key || check.Currency != assets[w.Coin+"/"+w.Network].Currency {
		return errWalletPending
	}
	old := st.keyOf(w.Coin, w.Network)
	ws := append(without(st.Wallets, w.Coin, w.Network), w)
	if !active() {
		return denied
	}
	if !sameWallets(ids, ws) {
		if !sameWallets(ids, st.Wallets) || s.setWallets(ctx, st, ws) != nil {
			return errWalletPending
		}
		got, err := s.remoteWallets(ctx, *st)
		if err != nil || !sameWallets(got, ws) {
			return errWalletPending
		}
	}
	if st.MoveBy != "" {
		by = st.MoveBy
	}
	s.noteReceiver(st, by, w.Coin, old, w.Key)
	st.Wallets, st.Move, st.MoveBy = ws, nil, ""
	return nil
}
