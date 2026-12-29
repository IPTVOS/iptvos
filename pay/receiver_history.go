package main

import (
	"slices"
	"strings"
	"time"
)

// receiverChange is one change of where a store receives money. The values are
// public. It is kept with the store, so a wallet cannot change without it.
type receiverChange struct {
	At       time.Time
	By       string // empty for the wallet key of the API
	Coin     string // BTC, LTC or a payment network
	Old, New string `json:",omitempty"`
	Typed    bool   `json:",omitempty"` // entered by the owner, not signed
	Found    bool   `json:",omitempty"` // seen in the list later, At is not when it was added
	Event    string `json:",omitempty"` // archived, restored or deleted, New is the address
	Note     string `json:",omitempty"` // what the owner wrote when archiving it
}

func (s *server) noteReceiver(st *payStore, by, coin, old, next string) {
	st.Receivers = append(st.Receivers, receiverChange{At: s.now().UTC(), By: by, Coin: coin, Old: old, New: next})
}

// keyOf is the public key that a store uses for a coin, if any.
func (st *payStore) keyOf(coin, network string) string {
	for _, w := range st.Wallets {
		if w.Coin == coin && w.Network == network {
			return w.Key
		}
	}
	return ""
}

// listedReceivers records addresses that a payment network lists and the
// history does not have yet. It runs on every view, so an address that got in
// while the answer was lost is recorded by the next one. by names the person
// for the addresses of this request. The caller holds the store lock.
func (s *server) listedReceivers(store, by string, net *payNetwork, view *poolSnapshot, added ...string) error {
	var st payStore
	if !s.j.get("store/"+store, &st) || st.ID != store {
		return errNotFound
	}
	known := map[string]bool{}
	for _, r := range st.Receivers {
		if r.Coin == net.Name {
			known[strings.ToLower(r.New)] = r.Event != addressDeleted
		}
	}
	before := len(st.Receivers)
	for _, slot := range view.Slots {
		if !slot.Verified || slot.Address == "" || known[strings.ToLower(slot.Address)] {
			continue
		}
		var typed typedReceiver
		isTyped := s.j.get(receiverKey(net, slot.Address), &typed)
		mine := slices.ContainsFunc(added, func(a string) bool { return strings.EqualFold(a, slot.Address) })
		who := typed.By
		if mine {
			who = by
		}
		s.noteReceiver(&st, who, net.Name, "", slot.Address)
		last := &st.Receivers[len(st.Receivers)-1]
		last.Typed, last.Found = isTyped, !mine
	}
	if len(st.Receivers) == before {
		return nil
	}
	return s.j.put("store/"+store, st)
}

// receiverView shows the full public keys and their history to the owner only.
func receiverView(view map[string]any, st payStore) {
	for _, store := range view["stores"].([]map[string]any) {
		for _, w := range store["wallets"].([]map[string]string) {
			w["key"] = st.keyOf(w["coin"], w["network"])
		}
	}
	rows := []receiverChange{}
	for i := len(st.Receivers) - 1; i >= 0 && len(rows) < 100; i-- {
		rows = append(rows, st.Receivers[i])
	}
	view["receiverHistory"] = rows
	// From the whole history, the list above is cut.
	now := map[string]bool{}
	for _, r := range st.Receivers {
		if networkNamed(r.Coin) == nil {
			continue
		}
		delete(now, r.Coin+"/"+r.Old)
		if now[r.Coin+"/"+r.New] = true; r.Event == addressArchived || r.Event == addressDeleted {
			delete(now, r.Coin+"/"+r.New)
		}
	}
	view["receiving"] = len(now) > 0
}
