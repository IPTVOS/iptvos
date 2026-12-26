//go:build paylab

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func labReceiver(coin string, n byte) wallet {
	id := fmt.Sprintf("test-%s-%d", coin, n)
	if coin == "TRX" {
		return wallet{id, coin, "tron", encode58(append([]byte{0x41}, bytes.Repeat([]byte{n}, 20)...))}
	}
	return wallet{id, coin, "ethereum", fmt.Sprintf("0x%040x", n)}
}

func TestReceiverIsolation(t *testing.T) {
	for _, coin := range []string{"ETH", "TRX"} {
		t.Run(coin, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "book")
			book, err := openReceiverBook(path, true)
			if err != nil {
				t.Fatal(err)
			}
			if other, err := openReceiverBook(path, false); err == nil {
				other.journal.close()
				t.Fatal("second writer")
			}
			var pool []wallet
			for n := 1; n <= 32; n++ {
				pool = append(pool, labReceiver(coin, byte(n)))
			}
			client := newBitcart("https://fixture.invalid")
			for i := range 4 {
				seedReceivers(t, book, client, fmt.Sprintf("shop%d", i), pool[i*8:i*8+8])
			}
			var successes atomic.Int32
			var seen sync.Map
			var group sync.WaitGroup
			for n := range 128 {
				group.Go(func() {
					o := receiverOrder{fmt.Sprintf("shop%d", n%4), fmt.Sprintf("order%d", n), coin, "EUR", "9.00"}
					b, fresh, err := book.reserve(o, client)
					if err == errReceiverEmpty {
						return
					}
					if err != nil || !fresh {
						t.Error("unexpected allocation result")
						return
					}
					if _, used := seen.LoadOrStore(b.Destination, true); used {
						t.Error("reused destination")
					}
					successes.Add(1)
				})
			}
			group.Wait()
			if successes.Load() != 32 {
				t.Fatal("incorrect inventory count")
			}
			history := labHistory(t, book)
			if err := book.journal.close(); err != nil {
				t.Fatal(err)
			}
			book, err = openReceiverBook(path, false)
			if err != nil {
				t.Fatal(err)
			}
			defer book.journal.close()
			if err := book.reconcileReplay(history); err != nil {
				t.Fatal(err)
			}
			seedReceivers(t, book, client, "shop0", pool[:8])
			if _, _, err := book.reserve(receiverOrder{"shop0", "new", coin, "EUR", "1"}, client); err != errReceiverEmpty {
				t.Fatal("inventory reused after restart")
			}
			data, err := os.ReadFile(path)
			if err != nil || bytes.Contains(data, []byte(pool[0].Key)) {
				t.Fatal("unexpected journal content")
			}
		})
	}
}

func TestReceiverInvoice(t *testing.T) {
	for _, coin := range []string{"ETH", "TRX"} {
		t.Run(coin, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "book")
			book, err := openReceiverBook(path, true)
			if err != nil {
				t.Fatal(err)
			}
			o := receiverOrder{"shop", "order", coin, "EUR", "9.00"}
			w := labReceiver(coin, 171)
			pool := []wallet{w}
			network := "eip155:1"
			if coin == "TRX" {
				network = "tron:728126428"
			}
			var posts atomic.Int32
			var fault atomic.Value
			fault.Store("")
			srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" {
					posts.Add(1)
					var body struct {
						Methods []string `json:"payment_methods"`
					}
					if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Methods) != 1 || body.Methods[0] != w.ID || r.URL.Path != "/invoices/order_id/"+hash("shop/order") {
						t.Error("wrong method selection")
					}
				} else if r.Method != "GET" || r.URL.Path != "/invoices/invoice" {
					t.Error("unexpected lookup")
				}
				m := map[string]any{"id": "method", "currency": strings.ToLower(coin), "wallet_id": w.ID, "payment_address": w.Key, "wallet": map[string]any{"network": network, "sender_address_required": true}}
				data := map[string]any{"id": "invoice", "store_id": "shop", "order_id": hash("shop/order"), "price": "9.00", "currency": "EUR", "status": "pending", "time_left": 200, "sent_price": "0", "payments": []any{m}, "payment_methods": []string{w.ID}}
				switch fault.Load() {
				case "partial":
					data["exception_status"] = "paid_partial"
				case "timeout":
					data["time_left"] = 0
				case "paid":
					data["sent_price"] = "1"
				case "method":
					m["id"] = "another"
				case "amount":
					data["price"] = "10"
				case "chain":
					m["wallet"] = map[string]any{"network": "different", "sender_address_required": true}
				case "address":
					m["payment_address"] = labReceiver(coin, 40).Key
				case "extra":
					data["payments"] = []any{m, m}
				case "contract":
					m["contract"] = "token"
				case "expired":
					data["status"] = "expired"
				case "other":
					data["store_id"] = "other"
				case "wallet":
					m["wallet_id"] = "other"
				case "lost":
					rw.WriteHeader(502)
					return
				}
				_ = json.NewEncoder(rw).Encode(data)
			}))
			defer srv.Close()
			client := newBitcart(srv.URL)
			ctx := context.Background()
			seedReceivers(t, book, client, "shop", pool)
			if id, err := book.create(ctx, client, o); err != nil || id != "invoice" {
				t.Fatal("initial reservation", err)
			}
			history := labHistory(t, book)
			if err := book.journal.close(); err != nil {
				t.Fatal(err)
			}
			book, err = openReceiverBook(path, false)
			if err != nil {
				t.Fatal(err)
			}
			defer book.journal.close()
			if id, err := book.create(ctx, client, o); err != errReceiverHold || id != "" {
				t.Fatal("returned invoice before reconciliation")
			}
			if err := book.reconcileReplay(history); err != nil {
				t.Fatal(err)
			}
			if id, err := book.create(ctx, client, o); err != nil || id != "invoice" {
				t.Fatal("replay", err)
			}
			for _, name := range []string{"partial", "timeout", "paid", "method", "amount", "chain", "address", "extra", "contract", "expired", "other", "wallet", "lost"} {
				fault.Store(name)
				if id, err := book.create(ctx, client, o); err != errReceiverHold || id != "" {
					t.Fatal("incorrect invoice accepted", name)
				}
			}
			o.Amount = "9.01"
			if _, err := book.create(ctx, client, o); err != errReceiverHold {
				t.Fatal("changed terms")
			}
			o.Reference = "second"
			w2 := w
			w2.ID = "different"
			if coin == "ETH" {
				w2.Key = "0x" + strings.ToUpper(w.Key[2:])
			}
			if err := book.syncInventory(ctx, labInventory(client, "shop", []wallet{w2}), "shop", coin, []wallet{w2}); err != errReceiverConfig {
				t.Fatal("address reused")
			}
			if book.counts("shop", coin) != (receiverCounts{Bound: 1}) {
				t.Fatal("lost binding")
			}
			if posts.Load() != 1 {
				t.Fatal("multiple invoice submissions")
			}
		})
	}
}

func TestReceiverUncertainSubmission(t *testing.T) {
	book, err := openReceiverBook(filepath.Join(t.TempDir(), "book"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer book.journal.close()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(502) }))
	defer srv.Close()
	client := newBitcart(srv.URL)
	order := receiverOrder{"shop", "same", "ETH", "EUR", "1"}
	pool := []wallet{labReceiver("ETH", 171), labReceiver("ETH", 172)}
	var group sync.WaitGroup
	seedReceivers(t, book, client, "shop", pool)
	for range 32 {
		group.Go(func() {
			if _, err := book.create(context.Background(), client, order); err != errReceiverHold {
				t.Error("ambiguous result")
			}
		})
	}
	group.Wait()
	if requests.Load() != 1 {
		t.Fatal("ambiguous invoice resubmitted")
	}
	order.Reference = "next"
	v, _, err := book.reserve(order, client)
	if err != nil || v.Wallet != pool[1].ID {
		t.Fatal("unknown outcome returned to inventory")
	}
}

func TestReceiverJournalFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book")
	if _, err := openReceiverBook(path, false); err == nil {
		t.Fatal("missing inventory treated as fresh")
	}
	b, err := openReceiverBook(path, true)
	if err != nil {
		t.Fatal(err)
	}
	client := newBitcart("https://fixture.invalid")
	seedReceivers(t, b, client, "store", []wallet{labReceiver("ETH", 91)})
	if _, _, err := b.reserve(receiverOrder{"store", "reference", "ETH", "EUR", "9"}, client); err != nil {
		t.Fatal(err)
	}
	if err := b.journal.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := openReceiverBook(path, true); err == nil {
		t.Fatal("reinitialized existing inventory")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := raw[:len(raw)-1]
	if err := os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openReceiverBook(path, false); err == nil {
		t.Fatal("incomplete journal accepted")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(damaged, after) {
		t.Fatal("damaged journal rewritten")
	}
	for _, coin := range []string{"ETH", "TRX"} {
		if _, err := receiverIdentity(labReceiver(coin, 0)); err == nil {
			t.Fatal("zero address accepted")
		}
	}
}

func TestReceiverRedirect(t *testing.T) {
	b, err := openReceiverBook(filepath.Join(t.TempDir(), "book"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.journal.close()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Redirect(w, r, "/redirect", http.StatusTemporaryRedirect)
		}
	}))
	defer srv.Close()
	client := newBitcart(srv.URL)
	seedReceivers(t, b, client, "store", []wallet{labReceiver("ETH", 1)})
	if _, err := b.create(context.Background(), client, receiverOrder{"store", "reference", "ETH", "EUR", "1"}); err != errReceiverHold || calls.Load() != 1 {
		t.Fatal("redirect followed")
	}
}

func TestReceiverDuplicateIdentifiers(t *testing.T) {
	pool := []wallet{labReceiver("ETH", 1), labReceiver("ETH", 2), labReceiver("ETH", 3)}
	b, err := openReceiverBook(filepath.Join(t.TempDir(), "book"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.journal.close()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(requests.Add(1)) - 1
		receiver := pool[n]
		invoice, method := "invoice", "method"
		if n == 1 {
			method = "different"
		}
		if n == 2 {
			invoice = "another"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": invoice, "order_id": strings.TrimPrefix(r.URL.Path, "/invoices/order_id/"), "store_id": "shop",
			"currency": "EUR", "price": "1", "sent_price": "0", "time_left": 60, "status": "pending",
			"payment_methods": []string{receiver.ID},
			"payments": []any{map[string]any{"id": method, "wallet_id": receiver.ID, "currency": "eth", "payment_address": receiver.Key,
				"wallet": map[string]any{"network": "eip155:1", "sender_address_required": true}}},
		})
	}))
	defer srv.Close()
	client := newBitcart(srv.URL)
	seedReceivers(t, b, client, "shop", pool)
	for n := range pool {
		order := receiverOrder{"shop", fmt.Sprint(n), "ETH", "EUR", "1"}
		id, err := b.create(context.Background(), client, order)
		if n == 0 && (id != "invoice" || err != nil) || n > 0 && (err != errReceiverHold || id != "") {
			t.Fatal("unexpected binding", n)
		}
	}
}
