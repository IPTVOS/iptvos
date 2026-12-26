//go:build paylab

package main

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// Capture expected state before shutdown, separately from the backup.
// A synthetic fixture cannot establish real-world ledger freshness.
func labHistory(t *testing.T, b *receiverBook) receiverHistory {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	h := receiverHistory{Instance: b.inventory.Instance, Slots: map[string]receiverSlot{}, Bindings: map[string]receiverBinding{}}
	for _, slot := range b.inventory.Slots {
		h.Slots[slot.Wallet] = slot
	}
	for _, k := range b.journal.list("receiver/") {
		var v receiverBinding
		if !b.journal.get(k, &v) {
			t.Fatal("missing test binding")
		}
		h.Bindings[v.Order] = v
	}
	return h
}

func TestReceiverReplayGate(t *testing.T) {
	for _, coin := range []string{"ETH", "TRX"} {
		t.Run(coin, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "journal")
			b, err := openReceiverBook(path, true)
			if err != nil {
				t.Fatal(err)
			}
			client := newBitcart("https://fixture.invalid")
			pool := []wallet{labReceiver(coin, 1), labReceiver(coin, 2), labReceiver(coin, 3)}
			seedReceivers(t, b, client, "shop", pool)
			backup := func(name string) string {
				t.Helper()
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				out := filepath.Join(dir, name)
				if err := os.WriteFile(out, data, 0600); err != nil {
					t.Fatal(err)
				}
				return out
			}
			stale := backup("before-order")
			order := receiverOrder{"shop", "first", coin, "EUR", "9"}
			held, fresh, err := b.reserve(order, client)
			if err != nil || !fresh {
				t.Fatal("fixture allocation")
			}
			afterOrder := labHistory(t, b)
			beforeRetirement := backup("before-retirement")
			seedReceivers(t, b, client, "shop", pool[:2])
			expected := labHistory(t, b)
			if err := b.journal.close(); err != nil {
				t.Fatal(err)
			}
			next := receiverOrder{"shop", "second", coin, "EUR", "9"}
			blocked := func(book *receiverBook, h receiverHistory) {
				t.Helper()
				if book.reconcileReplay(h) != errReceiverHold {
					t.Fatal("accepted conflicting history")
				}
				if book.syncInventory(t.Context(), labInventory(client, "shop", pool[:2]), "shop", coin, pool[:2]) != errReceiverHold {
					t.Fatal("inventory refresh bypass")
				}
				if _, fresh, err := book.reserve(next, client); err != errReceiverHold || fresh {
					t.Fatal("allocated while frozen")
				}
				if book.counts("shop", coin).Available != 0 {
					t.Fatal("advertised frozen inventory")
				}
			}
			for _, candidate := range []struct {
				path    string
				history receiverHistory
			}{{stale, afterOrder}, {beforeRetirement, expected}} {
				restored, err := openReceiverBook(candidate.path, false)
				if err != nil {
					t.Fatal(err)
				}
				blocked(restored, candidate.history)
				if err := restored.journal.close(); err != nil {
					t.Fatal(err)
				}
			}
			current, err := openReceiverBook(path, false)
			if err != nil {
				t.Fatal(err)
			}
			defer current.journal.close()
			blocked(current, receiverHistory{})
			changed := expected
			changed.Instance = hash("other")
			blocked(current, changed)
			changed = expected
			changed.Bindings = maps.Clone(expected.Bindings)
			v := held
			v.Invoice, v.Method = "invoice", "method"
			changed.Bindings[v.Order] = v
			blocked(current, changed)
			changed = expected
			changed.Slots = maps.Clone(expected.Slots)
			slot := changed.Slots[held.Wallet]
			slot.Store = "other"
			changed.Slots[held.Wallet] = slot
			blocked(current, changed)
			// Only one reconciliation may transition the book to unlocked.
			results := make(chan error, 16)
			for range cap(results) {
				go func() { results <- current.reconcileReplay(expected) }()
			}
			successes := 0
			for range cap(results) {
				switch <-results {
				case nil:
					successes++
				case errReceiverHold:
				default:
					t.Fatal("unexpected replay result")
				}
			}
			if successes != 1 {
				t.Fatal("non-exclusive replay")
			}
			if _, _, err := current.reserve(next, client); err != errReceiverConfig {
				t.Fatal("lease restored")
			}
			seedReceivers(t, current, client, "shop", pool[:2])
			if _, _, err := current.reserve(order, client); err != errReceiverHold {
				t.Fatal("ambiguous order released")
			}
			reserved, fresh, err := current.reserve(next, client)
			if err != nil || !fresh || reserved.Wallet != pool[1].ID {
				t.Fatal("unexpected wallet after restore")
			}
		})
	}
}

func TestReceiverRestartBeforeFirstRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal")
	b, err := openReceiverBook(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.journal.close(); err != nil {
		t.Fatal(err)
	}
	b, err = openReceiverBook(path, false)
	if err != nil {
		t.Fatal(err)
	}
	first := newBitcart("https://fixture.invalid")
	other := newBitcart("https://other.invalid")
	h := receiverHistory{Instance: hash(first.base), Slots: map[string]receiverSlot{}}
	if err := b.reconcileReplay(h); err != errReceiverHold {
		t.Fatal("missing order evidence")
	}
	h.Bindings = map[string]receiverBinding{}
	if err := b.reconcileReplay(h); err != nil {
		t.Fatal(err)
	}
	if err := b.journal.close(); err != nil {
		t.Fatal(err)
	}
	b, err = openReceiverBook(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.journal.close()
	wrong := h
	wrong.Instance = hash(other.base)
	if err := b.reconcileReplay(wrong); err != errReceiverHold {
		t.Fatal("instance lost")
	}
	if err := b.reconcileReplay(h); err != nil {
		t.Fatal(err)
	}
	pool := []wallet{labReceiver("ETH", 1)}
	if err := b.syncInventory(t.Context(), labInventory(other, "shop", pool), "shop", "ETH", pool); err != errReceiverConfig {
		t.Fatal("changed instance")
	}
	seedReceivers(t, b, first, "shop", pool)
}
