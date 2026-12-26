//go:build paylab

package main

import (
	"context"
	"net/http"
	"slices"
	"time"
)

// Inventory is scoped to one Bitcart instance. Only wallet IDs and hashes
// of public destinations survive a restart. Never trust a persisted lease.
type receiverSlot struct {
	Store, Coin, Wallet, Destination string
	Retired                          bool
}

type receiverInventory struct {
	Instance string
	Slots    []receiverSlot
}

type receiverCounts struct {
	Available, Frozen, Retired, Held, Bound int
}

func (i receiverInventory) valid() bool {
	if !txID.MatchString(i.Instance) || len(i.Slots) > 4096 {
		return false
	}
	seen := map[string]bool{}
	for _, s := range i.Slots {
		if !upstreamID.MatchString(s.Store) || (s.Coin != "ETH" && s.Coin != "TRX") ||
			!upstreamID.MatchString(s.Wallet) || !txID.MatchString(s.Destination) ||
			seen["wallet/"+s.Wallet] || seen[s.Destination] {
			return false
		}
		seen["wallet/"+s.Wallet], seen[s.Destination] = true, true
	}
	return true
}

func receiverClient(client *bitcart) *bitcart {
	hc := *client.hc
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	upstream := &bitcart{base: client.base, hc: &hc}
	upstream.token.Store(client.token.Load().(string))
	return upstream
}

type receiverRefresh struct{ cancel context.CancelFunc }

// Build against the latest committed snapshot. Another store can claim
// the same wallet between our initial check and the final journal write.
func (current receiverInventory) replace(instance, store, coin string, expected []wallet) (receiverInventory, error) {
	next := receiverInventory{Instance: instance, Slots: slices.Clone(current.Slots)}
	if len(expected) > 256 || current.Instance != "" && current.Instance != next.Instance {
		return receiverInventory{}, errReceiverConfig
	}
	byID := map[string]receiverSlot{}
	for _, w := range expected {
		dest, err := receiverIdentity(w)
		if err != nil || w.Coin != coin || byID[w.ID].Wallet != "" {
			return receiverInventory{}, errReceiverConfig
		}
		byID[w.ID] = receiverSlot{Store: store, Coin: coin, Wallet: w.ID, Destination: dest}
	}
	for n, s := range next.Slots {
		if s.Store != store || s.Coin != coin {
			continue
		}
		if candidate, ok := byID[s.Wallet]; ok {
			if candidate != s {
				return receiverInventory{}, errReceiverConfig
			}
			delete(byID, s.Wallet)
		} else {
			next.Slots[n].Retired = true
		}
	}
	for _, w := range expected {
		if s, ok := byID[w.ID]; ok {
			next.Slots = append(next.Slots, s)
		}
	}
	if !next.valid() {
		return receiverInventory{}, errReceiverConfig
	}
	return next, nil
}

// Replace the operator's complete allowlist for one store and asset.
// Removed slots remain tombstones. This verifies linkage, not ownership,
// previous use or the completeness of a restored journal.
func (b *receiverBook) syncInventory(ctx context.Context, client *bitcart, store, coin string, expected []wallet) error {
	if !upstreamID.MatchString(store) || (coin != "ETH" && coin != "TRX") {
		return errReceiverConfig
	}
	scope := store + "/" + coin
	expires := time.Now().Add(5 * time.Minute)
	ctx, cancel := context.WithDeadline(ctx, expires)
	defer cancel()
	request := &receiverRefresh{cancel: cancel}
	b.mu.Lock()
	if b.replayLocked {
		b.mu.Unlock()
		return errReceiverHold
	}
	if old := b.refreshing[scope]; old != nil {
		old.cancel()
	}
	b.refreshing[scope] = request
	delete(b.verified, scope)
	current := b.inventory
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.refreshing[scope] == request {
			delete(b.refreshing, scope)
		}
	}()
	if client == nil || client.base == "" || client.hc == nil {
		return errReceiverConfig
	}
	instance := hash(client.base)
	if _, err := current.replace(instance, store, coin, expected); err != nil {
		return err
	}
	if len(expected) > 0 {
		upstream := receiverClient(client)
		ids, err := (&server{b: upstream}).remoteWallets(ctx, payStore{Bitcart: store})
		if err != nil {
			return errReceiverConfig
		}
		for _, w := range expected {
			var details struct {
				ID, Currency, Xpub, Contract string
				Error                        *bool
			}
			if !slices.Contains(ids, w.ID) || upstream.do(ctx, http.MethodGet, "/wallets/"+w.ID, nil, &details) != nil ||
				details.ID != w.ID || details.Error == nil || *details.Error || details.Contract != "" ||
				details.Currency != assets[coin+"/"+w.Network].Currency {
				return errReceiverConfig
			}
			remote := w
			remote.Key = details.Xpub
			want, _ := receiverIdentity(w)
			if got, err := receiverIdentity(remote); err != nil || got != want {
				return errReceiverConfig
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refreshing[scope] != request || ctx.Err() != nil || !time.Now().Before(expires) {
		return errReceiverConfig
	}
	next, err := b.inventory.replace(instance, store, coin, expected)
	if err != nil {
		return err
	}
	if next.Instance != b.inventory.Instance || !slices.Equal(next.Slots, b.inventory.Slots) {
		if err := b.journal.put("inventory", next); err != nil {
			return err
		}
		b.inventory = next
	}
	b.verified[scope] = expires
	return nil
}

// Allocation takes precedence over retirement in the mutually exclusive
// counts: a removed wallet can still have an unresolved invoice.
func (b *receiverBook) counts(store, coin string) receiverCounts {
	b.mu.Lock()
	defer b.mu.Unlock()
	var c receiverCounts
	active := time.Now().Before(b.verified[store+"/"+coin])
	for _, s := range b.inventory.Slots {
		if s.Store != store || s.Coin != coin {
			continue
		}
		switch {
		case b.taken["bound/"+s.Wallet]:
			c.Bound++
		case b.taken[s.Destination]:
			c.Held++
		case s.Retired:
			c.Retired++
		case active:
			c.Available++
		default:
			c.Frozen++
		}
	}
	return c
}
