//go:build paylab

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type inventoryTransport func(*http.Request) (*http.Response, error)

func (f inventoryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func labInventory(client *bitcart, store string, pool []wallet) *bitcart {
	c := newBitcart(client.base)
	c.hc.Transport = inventoryTransport(func(r *http.Request) (*http.Response, error) {
		out := httptest.NewRecorder()
		var ids []string
		for _, w := range pool {
			ids = append(ids, w.ID)
			if r.Method == "GET" && r.URL.Path == "/wallets/"+w.ID {
				_ = json.NewEncoder(out).Encode(map[string]any{"id": w.ID, "currency": strings.ToLower(w.Coin), "xpub": w.Key, "error": false})
				return out.Result(), nil
			}
		}
		if r.Method == "GET" && r.URL.Path == "/stores/"+store {
			_ = json.NewEncoder(out).Encode(map[string]any{"id": store, "wallets": ids})
		} else {
			out.WriteHeader(404)
		}
		return out.Result(), nil
	})
	return c
}

func seedReceivers(t *testing.T, b *receiverBook, c *bitcart, store string, pool []wallet) {
	t.Helper()
	if err := b.syncInventory(t.Context(), labInventory(c, store, pool), store, pool[0].Coin, pool); err != nil {
		t.Fatal(err)
	}
}

func TestReceiverInventory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book")
	b, err := openReceiverBook(path, true)
	if err != nil {
		t.Fatal(err)
	}
	c := newBitcart("https://fixture.invalid")
	pool := []wallet{labReceiver("ETH", 1), labReceiver("ETH", 2), labReceiver("ETH", 3)}
	order := receiverOrder{"shop", "ref", "ETH", "EUR", "1"}
	syncPool := func(store string, list []wallet) error {
		return b.syncInventory(t.Context(), labInventory(c, store, list), store, "ETH", list)
	}
	check := func(want receiverCounts) {
		t.Helper()
		if got := b.counts("shop", "ETH"); got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	if _, _, err := b.reserve(order, c); err != errReceiverConfig {
		t.Fatal("unverified")
	}
	seedReceivers(t, b, c, "shop", pool[:2])
	check(receiverCounts{Available: 2})
	if err := b.syncInventory(t.Context(), newBitcart(""), "shop", "ETH", pool[:2]); err != errReceiverConfig {
		t.Fatal("empty instance")
	}
	check(receiverCounts{Frozen: 2})
	if _, _, err := b.reserve(order, c); err != errReceiverConfig {
		t.Fatal("used previous instance")
	}
	seedReceivers(t, b, c, "shop", pool[:2])
	alias := pool[0]
	alias.ID = "alias"
	for _, list := range [][]wallet{pool[:1], {alias}, {pool[2], pool[2]}} {
		if err := syncPool("other", list); err != errReceiverConfig {
			t.Fatal("duplicate accepted")
		}
	}
	if _, _, err := b.reserve(order, newBitcart("https://another.invalid")); err != errReceiverConfig {
		t.Fatal("wrong instance")
	}
	if v, _, err := b.reserve(order, c); err != nil || v.Wallet != pool[0].ID {
		t.Fatal("allocation")
	}
	check(receiverCounts{Available: 1, Held: 1})
	seedReceivers(t, b, c, "shop", pool[2:])
	check(receiverCounts{Retired: 1, Held: 1, Available: 1})
	history := labHistory(t, b)
	if err := b.journal.close(); err != nil {
		t.Fatal(err)
	}
	b, err = openReceiverBook(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.journal.close()
	if err := b.reconcileReplay(history); err != nil {
		t.Fatal(err)
	}
	check(receiverCounts{Held: 1, Retired: 1, Frozen: 1})
	order.Reference = "second"
	if _, _, err := b.reserve(order, c); err != errReceiverConfig {
		t.Fatal("lease persisted")
	}
	if err := syncPool("shop", pool); err != errReceiverConfig {
		t.Fatal("retired slot revived")
	}
	seedReceivers(t, b, c, "shop", pool[2:])
	b.verified["shop/ETH"] = time.Now().Add(-time.Second)
	if _, _, err := b.reserve(order, c); err != errReceiverConfig {
		t.Fatal("lease expired")
	}
	seedReceivers(t, b, c, "shop", pool[2:])
	if _, _, err := b.reserve(order, c); err != nil {
		t.Fatal(err)
	}
	order.Reference = "third"
	if _, _, err := b.reserve(order, c); err != errReceiverEmpty {
		t.Fatal("reused slot")
	}
	check(receiverCounts{Held: 2, Retired: 1})
}

func TestReceiverInventoryFailures(t *testing.T) {
	b, err := openReceiverBook(filepath.Join(t.TempDir(), "book"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.journal.close()
	pool := []wallet{labReceiver("TRX", 1), labReceiver("TRX", 2)}
	var fault string
	var redirects int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected write")
		}
		if r.URL.Path == "/stores/shop" {
			ids := []string{pool[0].ID, pool[1].ID}
			if fault == "missing" {
				ids = ids[:1]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "shop", "wallets": ids})
			return
		}
		slot := pool[0]
		if r.URL.Path == "/wallets/"+pool[1].ID {
			slot = pool[1]
		} else if r.URL.Path != "/wallets/"+slot.ID {
			redirects++
			w.WriteHeader(404)
			return
		}
		details := map[string]any{"id": slot.ID, "xpub": slot.Key, "currency": "trx", "error": false}
		if slot == pool[1] {
			switch fault {
			case "redirect":
				http.Redirect(w, r, "/other", 302)
				return
			case "key":
				details["xpub"] = pool[0].Key
			case "contract":
				details["contract"] = "other"
			case "currency":
				details["currency"] = "eth"
			case "wrongID":
				details["id"] = pool[0].ID
			case "error":
				details["error"] = true
			case "unknown":
				delete(details, "error")
			}
		}
		_ = json.NewEncoder(w).Encode(details)
	}))
	defer srv.Close()
	c := newBitcart(srv.URL)
	for _, scenario := range []string{"redirect", "key", "contract", "error", "currency", "wrongID", "missing", "unknown"} {
		seedReceivers(t, b, c, "shop", pool[:1])
		fault = scenario
		if err := b.syncInventory(t.Context(), c, "shop", "TRX", pool); err != errReceiverConfig {
			t.Fatal(scenario)
		}
		if b.counts("shop", "TRX") != (receiverCounts{Frozen: 1}) {
			t.Fatal("partial publication")
		}
	}
	if redirects != 0 {
		t.Fatal("followed redirect")
	}
	fault = ""
	if err := b.syncInventory(t.Context(), c, "shop", "TRX", pool); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := b.syncInventory(ctx, c, "shop", "TRX", nil); err == nil {
		t.Fatal("cancelled change")
	}
	if b.counts("shop", "TRX") != (receiverCounts{Frozen: 2}) {
		t.Fatal("cancelled list applied")
	}
	if err := b.syncInventory(t.Context(), c, "shop", "TRX", nil); err != nil {
		t.Fatal(err)
	}
	if b.counts("shop", "TRX") != (receiverCounts{Retired: 2}) {
		t.Fatal("retirement failed")
	}
}

func TestReceiverRefreshIsolation(t *testing.T) {
	b, err := openReceiverBook(filepath.Join(t.TempDir(), "book"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.journal.close()
	pool := []wallet{labReceiver("ETH", 1)}
	c := newBitcart("https://fixture.invalid")
	seedReceivers(t, b, c, "one", pool)
	seedReceivers(t, b, c, "two", []wallet{labReceiver("ETH", 2)})
	started, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c.hc.Transport = inventoryTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return nil, errReceiverConfig
	})
	done := make(chan error, 1)
	go func() { done <- b.syncInventory(ctx, c, "one", "ETH", pool) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("no refresh")
	}
	o := receiverOrder{"one", "order", "ETH", "EUR", "1"}
	if _, _, err := b.reserve(o, c); err != errReceiverConfig {
		t.Error("allocation during refresh")
	}
	o.Store = "two"
	if _, _, err := b.reserve(o, c); err != nil {
		t.Error("other store blocked")
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("failed refresh trusted")
	}
	if b.counts("one", "ETH") != (receiverCounts{Frozen: 1}) {
		t.Fatal("expired lease restored")
	}
}

func TestReceiverRejectIncompleteInventory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book")
	b, err := openReceiverBook(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.journal.put("inventory", map[string]any{"Instance": hash("fixture"), "Slots": "invalid"}); err != nil {
		t.Fatal(err)
	}
	if err := b.journal.close(); err != nil {
		t.Fatal(err)
	}
	if other, err := openReceiverBook(path, false); err == nil {
		other.journal.close()
		t.Fatal("accepted damaged inventory")
	}
}

func TestReceiverParallelRefresh(t *testing.T) {
	for _, scenario := range []string{"retire-other", "retire-same", "claim-same-address", "different-addresses"} {
		t.Run(scenario, func(t *testing.T) {
			b, err := openReceiverBook(filepath.Join(t.TempDir(), "book"), true)
			if err != nil {
				t.Fatal(err)
			}
			defer b.journal.close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			c := newBitcart("https://fixture.invalid")
			first := []wallet{labReceiver("ETH", 1)}
			other := []wallet{labReceiver("ETH", 2)}
			if scenario == "retire-other" {
				seedReceivers(t, b, c, "two", other)
			}
			if scenario == "retire-same" {
				seedReceivers(t, b, c, "one", first)
			}
			slow := labInventory(c, "one", first)
			transport := slow.hc.Transport
			started, release := make(chan struct{}), make(chan struct{})
			slow.hc.Transport = inventoryTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/stores/one" {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				return transport.RoundTrip(r)
			})
			done := make(chan error, 1)
			go func() { done <- b.syncInventory(ctx, slow, "one", "ETH", first) }()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("no refresh")
			}
			switch scenario {
			case "retire-other", "retire-same":
				store := "two"
				if scenario == "retire-same" {
					store = "one"
				}
				if err := b.syncInventory(ctx, c, store, "ETH", nil); err != nil {
					t.Error(err)
				}
				if b.counts(store, "ETH") != (receiverCounts{Retired: 1}) {
					t.Error("retirement blocked")
				}
			case "claim-same-address":
				seedReceivers(t, b, c, "two", first)
			default:
				seedReceivers(t, b, c, "two", other)
			}
			close(release)
			err = <-done
			if scenario == "retire-same" || scenario == "claim-same-address" {
				if err == nil || b.counts("one", "ETH").Available != 0 {
					t.Fatal("stale response accepted")
				}
			} else if err != nil || b.counts("one", "ETH").Available != 1 {
				t.Fatal("independent store failed")
			}
			if scenario == "retire-other" && b.counts("two", "ETH") != (receiverCounts{Retired: 1}) {
				t.Fatal("lost retirement")
			}
			if scenario != "retire-same" && scenario != "retire-other" && b.counts("two", "ETH").Available != 1 {
				t.Fatal("lost committed update")
			}
		})
	}
}
