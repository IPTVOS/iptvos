//go:build paylab

package main

// Isolated experiment. No configuration, HTTP handlers or settlement path.
// Use a dedicated journal and an inventory of unused, public receiving
// addresses already registered in a single Bitcart instance.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	errReceiverConfig = errors.New("invalid receiver inventory or journal")
	errReceiverHold   = errors.New("receiver reserved, reconcile before continuing")
	errReceiverEmpty  = errors.New("no unused receiver")
)

type receiverOrder struct {
	Store, Reference, Coin, Currency, Amount string
}

type receiverBinding struct {
	Order, Terms, Destination, Wallet, Invoice, Method string
}

type receiverBook struct {
	replayLocked bool
	mu           sync.Mutex
	refreshing   map[string]*receiverRefresh
	inventory    receiverInventory
	verified     map[string]time.Time
	journal      *journal
	taken        map[string]bool
}

func receiverIdentity(w wallet) (string, error) {
	if !upstreamID.MatchString(w.ID) {
		return "", errReceiverConfig
	}
	switch w.Coin + "/" + w.Network {
	case "ETH/ethereum", "TRX/tron":
	default:
		return "", errReceiverConfig
	}
	a := assets[w.Coin+"/"+w.Network]
	address, err := checkWalletKey(a.Kind, w.Key)
	if err != nil || address != w.Key {
		return "", errReceiverConfig
	}
	if w.Coin == "ETH" {
		address = strings.ToLower(address)
		if address == "0x"+strings.Repeat("0", 40) {
			return "", errReceiverConfig
		}
	}
	if w.Coin == "TRX" {
		payload, _ := base58Check(address)
		if bytes.Equal(payload[1:], make([]byte, 20)) {
			return "", errReceiverConfig
		}
	}
	return hash(w.Coin + "/" + address), nil
}

// The journal owns the process lock. Rebuild the global inventory across
// stores, including allocations whose HTTP outcome was never recorded.
func openReceiverBook(path string, fresh bool) (*receiverBook, error) {
	j, err := lockJournal(path)
	if err != nil {
		return nil, err
	}
	flags := os.O_RDWR | os.O_APPEND
	if fresh {
		flags |= os.O_CREATE | os.O_EXCL
	}
	j.f, err = os.OpenFile(path, flags, 0600)
	if err != nil {
		j.lock.Close()
		return nil, err
	}
	if fresh {
		if err = j.put("version", 2); err == nil {
			err = syncDir(filepath.Dir(path))
		}
	} else {
		err = j.replay(j.f, true)
	}
	var version int
	if err != nil || !j.get("version", &version) || version != 2 {
		j.close()
		return nil, errReceiverConfig
	}
	b := &receiverBook{replayLocked: !fresh, journal: j, taken: map[string]bool{}, verified: map[string]time.Time{}, refreshing: map[string]*receiverRefresh{}}
	slots := map[string]string{}
	hasInventory := j.get("inventory", &b.inventory)
	if hasInventory {
		if !b.inventory.valid() {
			j.close()
			return nil, errReceiverConfig
		}
		for _, s := range b.inventory.Slots {
			slots[s.Wallet] = s.Destination
		}
	}
	for _, k := range j.list("") {
		if k == "version" {
			continue
		}
		if k == "inventory" {
			if !hasInventory {
				j.close()
				return nil, errReceiverConfig
			}
			continue
		}
		var v receiverBinding
		if !j.get(k, &v) || slots[v.Wallet] != v.Destination || k != "receiver/"+v.Order || !txID.MatchString(v.Order) || !txID.MatchString(v.Terms) || !txID.MatchString(v.Destination) ||
			!upstreamID.MatchString(v.Wallet) || b.taken[v.Destination] || b.taken["wallet/"+v.Wallet] ||
			(v.Invoice != "" || v.Method != "") && (!upstreamID.MatchString(v.Invoice) || !upstreamID.MatchString(v.Method) || b.taken["invoice/"+v.Invoice] || b.taken["method/"+v.Method]) {
			j.close()
			return nil, errReceiverConfig
		}
		if v.Invoice != "" {
			b.taken["bound/"+v.Wallet] = true
			b.taken["invoice/"+v.Invoice], b.taken["method/"+v.Method] = true, true
		}
		b.taken[v.Destination] = true
		b.taken["wallet/"+v.Wallet] = true
	}
	return b, nil
}

// A separate, current ledger must account for every slot (including
// retired wallets) and every reservation (including ambiguous submissions).
// This lab checks equality only. It has no trusted history provider and
// cannot establish freshness if the evidence itself was rolled back.
type receiverHistory struct {
	Instance string
	Slots    map[string]receiverSlot    // wallet ID
	Bindings map[string]receiverBinding // order digest
}

// A restored copy is indistinguishable from an ordinary restart. Keep
// both frozen until a complete comparison succeeds. No persisted lease
// is restored and a fresh inventory check is still required.
func (b *receiverBook) reconcileReplay(history receiverHistory) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.replayLocked || !txID.MatchString(history.Instance) ||
		(b.inventory.Instance != "" && history.Instance != b.inventory.Instance) ||
		history.Slots == nil || history.Bindings == nil || len(history.Slots) != len(b.inventory.Slots) {
		return errReceiverHold
	}
	for _, slot := range b.inventory.Slots {
		if history.Slots[slot.Wallet] != slot {
			return errReceiverHold
		}
	}
	keys := b.journal.list("receiver/")
	if len(keys) != len(history.Bindings) {
		return errReceiverHold
	}
	for _, k := range keys {
		var v receiverBinding
		if !b.journal.get(k, &v) || history.Bindings[v.Order] != v {
			return errReceiverHold
		}
	}
	// A stop before the first refresh leaves only the version record.
	// Require explicit empty evidence and persist its instance before use.
	if b.inventory.Instance == "" {
		initial := receiverInventory{Instance: history.Instance}
		if err := b.journal.put("inventory", initial); err != nil {
			return err
		}
		b.inventory = initial
	}
	b.replayLocked = false
	return nil
}

// Exactly one call may submit the first request. A timeout, expiry or a
// partial payment never releases an address. A retry may only read by ID.
func (b *receiverBook) reserve(o receiverOrder, client *bitcart) (receiverBinding, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.replayLocked {
		return receiverBinding{}, false, errReceiverHold
	}
	if hash(client.base) != b.inventory.Instance || !upstreamID.MatchString(o.Store) || !upstreamID.MatchString(o.Reference) ||
		!currencyRe.MatchString(o.Currency) || !validPrice(o.Amount) || (o.Coin != "ETH" && o.Coin != "TRX") {
		return receiverBinding{}, false, errReceiverConfig
	}
	order := hash(o.Store + "/" + o.Reference)
	terms := hash(o.Coin + "/" + o.Currency + "/" + o.Amount)
	var v receiverBinding
	if b.journal.get("receiver/"+order, &v) {
		if v.Terms != terms || v.Invoice == "" {
			return receiverBinding{}, false, errReceiverHold
		}
		return v, false, nil
	}
	if !time.Now().Before(b.verified[o.Store+"/"+o.Coin]) {
		return receiverBinding{}, false, errReceiverConfig
	}
	for _, s := range b.inventory.Slots {
		if s.Store == o.Store && s.Coin == o.Coin && !s.Retired && !b.taken[s.Destination] && !b.taken["wallet/"+s.Wallet] {
			v = receiverBinding{Order: order, Terms: terms, Destination: s.Destination, Wallet: s.Wallet}
			break
		}
	}
	if v.Wallet == "" {
		return receiverBinding{}, false, errReceiverEmpty
	}
	if err := b.journal.put("receiver/"+order, v); err != nil {
		return receiverBinding{}, false, err
	}
	b.taken[v.Destination], b.taken["wallet/"+v.Wallet] = true, true
	return v, true, nil
}

type receiverInvoice struct {
	bcInvoice
	Methods []string `json:"payment_methods"`
}

func (v receiverInvoice) match(o receiverOrder, b receiverBinding) (string, error) {
	if !upstreamID.MatchString(v.ID) || v.StoreID != o.Store || v.OrderID != b.Order || v.Currency != o.Currency ||
		!sameAmount(v.Price, o.Amount) || len(v.Methods) != 1 || v.Methods[0] != b.Wallet || len(v.Payments) != 1 ||
		b.Invoice != "" && v.ID != b.Invoice {
		return "", errReceiverHold
	}
	var m struct {
		ID, Currency string
		Address      string `json:"payment_address"`
		WalletID     string `json:"wallet_id"`
		Contract     string
		Lightning    bool
		Wallet       struct {
			Network        string
			RequiresSender bool `json:"sender_address_required"`
		}
	}
	network, chain := "ethereum", "eip155:1"
	if o.Coin == "TRX" {
		network, chain = "tron", "tron:728126428"
	}
	if json.Unmarshal(v.Payments[0], &m) != nil || !upstreamID.MatchString(m.ID) || m.WalletID != b.Wallet ||
		m.Contract != "" || m.Lightning || !strings.EqualFold(m.Currency, o.Coin) || m.Wallet.Network != chain || !m.Wallet.RequiresSender ||
		b.Method != "" && m.ID != b.Method || v.PaymentID != "" && v.PaymentID != m.ID {
		return "", errReceiverHold
	}
	dest, err := receiverIdentity(wallet{ID: m.WalletID, Coin: o.Coin, Network: network, Key: m.Address})
	if err != nil || dest != b.Destination {
		return "", errReceiverHold
	}
	return m.ID, nil
}

// Return an invoice identifier only after a durable binding. Never grant
// fulfillment here. The upstream order endpoint can replace expired invoices.
func (b *receiverBook) create(ctx context.Context, client *bitcart, o receiverOrder) (string, error) {
	binding, fresh, err := b.reserve(o, client)
	if err != nil {
		return "", err
	}
	// A redirected POST must never become a second invoice submission.
	upstream := receiverClient(client)
	var v receiverInvoice
	if fresh {
		req := map[string]any{"price": o.Amount, "currency": o.Currency, "store_id": o.Store, "payment_methods": []string{binding.Wallet}}
		err = upstream.do(ctx, http.MethodPost, "/invoices/order_id/"+binding.Order, req, &v)
	} else {
		err = upstream.do(ctx, http.MethodGet, "/invoices/"+binding.Invoice, nil, &v)
	}
	if err != nil || v.Status != "pending" || v.Exception != "" && v.Exception != "none" ||
		v.TimeLeft == nil || *v.TimeLeft <= 0 || !sameAmount(v.SentPrice, "0") || len(v.TxHashes) != 0 {
		return "", errReceiverHold
	}
	method, err := v.match(o, binding)
	if err != nil {
		return "", err
	}
	if fresh {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.taken["invoice/"+v.ID] || b.taken["method/"+method] {
			return "", errReceiverHold
		}
		b.taken["invoice/"+v.ID], b.taken["method/"+method] = true, true
		binding.Invoice, binding.Method = v.ID, method
		if err := b.journal.put("receiver/"+binding.Order, binding); err != nil {
			return "", err
		}
		b.taken["bound/"+binding.Wallet] = true
	}
	return v.ID, nil
}
