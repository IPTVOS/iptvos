package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/sha3"
)

// An owner may enter receiving addresses instead of signing with each one.
// Nothing proves such an address, so it needs its checksum, the owner's word
// that it is their own wallet, and a fresh proof of who is asking.
const addAtOnce = 10

type typedReceiver struct {
	By string
	At time.Time
}

func receiverKey(net *payNetwork, address string) string {
	return "receiver/" + net.Name + "/" + strings.ToLower(address)
}

// checksummed reports whether the letters of an EVM address have the case
// that EIP-55 gives them. Wallets show it that way. A typing error does not
// pass, except with a chance of about one in several thousand.
func checksummed(address string) bool {
	if !evmAddress.MatchString(address) {
		return false
	}
	low := strings.ToLower(address[2:])
	h := sha3.NewLegacyKeccak256()
	h.Write([]byte(low))
	sum := hex.EncodeToString(h.Sum(nil))
	for i := range low {
		want := low[i]
		if want >= 'a' && sum[i] >= '8' {
			want -= 'a' - 'A'
		}
		if address[2+i] != want {
			return false
		}
	}
	return true
}

func badAddress(address, why string) error {
	if len(address) > 12 {
		address = address[:6] + "…" + address[len(address)-4:]
	}
	return bad("receiver_address", address+": "+why)
}

func (n *payNetwork) typed(raw []string) ([]string, error) {
	var out []string
	for _, a := range raw {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if !n.address(a) {
			return nil, badAddress(a, "this is not a "+n.Name+" address.")
		}
		if n.EVM && !checksummed(a) {
			return nil, badAddress(a, "copy the address from your wallet with its upper and lower case letters.")
		}
		empty := strings.HasPrefix(strings.ToLower(a), "0x00000000000000000000")
		if raw, ok := base58Check(a); !n.EVM && ok {
			empty = bytes.Equal(raw[1:11], make([]byte, 10))
		}
		if empty {
			return nil, badAddress(a, "nobody owns this address.")
		}
		for _, other := range payNetworks {
			for _, x := range other.Assets {
				if strings.EqualFold(x.Contract, a) {
					return nil, badAddress(a, "this is the contract of a coin, not a wallet.")
				}
			}
		}
		if slices.ContainsFunc(out, func(b string) bool { return strings.EqualFold(a, b) }) {
			return nil, badAddress(a, "the address is listed twice.")
		}
		out = append(out, a)
	}
	if len(out) == 0 || len(out) > addAtOnce {
		return nil, bad("receiver_address", "Enter one to ten addresses.")
	}
	return out, nil
}

// addTyped enrols addresses one by one. The monitor accepts one only with the
// secret that it gave to the console for this enrolment. The caller holds the
// store lock.
func (c *console) addTyped(s *server, r *http.Request, net *payNetwork, st payStore, m membership, addresses []string, p proofFields) (*poolSnapshot, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	pool, actor := c.poolOf(net.Name), m.User.Name
	changed := bad("pool_changed", "Pool unavailable or changed. Refresh and check the latest state.")
	apply := func(cmd poolCommand) *poolSnapshot {
		v, err := pool.Apply(ctx, st.ID, actor, cmd)
		if err != nil || v == nil || v.Store != st.ID || v.Mode != net.Name || v.Revision < 1 || cmd.Action != "view" && v.Revision <= cmd.Revision {
			return nil
		}
		return v
	}
	view := apply(poolCommand{Action: "view"})
	if view == nil || !view.Enrollment {
		return nil, changed
	}
	used := 0
	for _, slot := range view.Slots {
		if slot.State == "Pending signature" {
			continue
		}
		used++
		for _, a := range addresses {
			if strings.EqualFold(slot.Address, a) {
				if st.archived(net, a) {
					return nil, badAddress(a, "the address is in the archive. Restore it there.")
				}
				return nil, badAddress(a, "the address is already listed.")
			}
		}
	}
	if used+len(addresses) > 64 {
		return nil, bad("receiver_address", "A network holds up to 64 addresses.")
	}
	for _, a := range addresses {
		if err := c.usedOnAnother(ctx, net, st.ID, actor, a); err != nil {
			return nil, err
		}
	}
	if err := c.freshProof(s, m, r, p); err != nil {
		return nil, err
	}
	for _, a := range addresses {
		if st.archived(net, a) { // not listed, see above
			if err := s.finishDelete(st.ID, actor, net, a); err != nil {
				return nil, err
			}
		}
	}
	for i, a := range addresses {
		next := c.addOne(ctx, s, net, apply, a, actor)
		if next == nil {
			if i == 0 {
				return nil, changed
			}
			return nil, bad("receiver_partial", "Not all addresses were added. Check the list and add the missing ones.")
		}
		if err := s.listedReceivers(st.ID, actor, net, next, a); err != nil {
			return nil, err
		}
		view = next
	}
	return view, nil
}

// addOne tries again when a payment changed the ledger between its steps.
func (c *console) addOne(ctx context.Context, s *server, net *payNetwork, apply func(poolCommand) *poolSnapshot, address, actor string) *poolSnapshot {
	find := func(v *poolSnapshot) *poolReceiver {
		if v != nil {
			for i := range v.Slots {
				if strings.EqualFold(v.Slots[i].Address, address) {
					return &v.Slots[i]
				}
			}
		}
		return nil
	}
	// Recorded first, so the console never calls the address signed.
	if s.j.put(receiverKey(net, address), typedReceiver{actor, s.now()}) != nil {
		return nil
	}
	for try := range 6 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(100 * time.Millisecond):
			}
		}
		view := apply(poolCommand{Action: "view"})
		if slot := find(view); slot != nil && slot.Verified {
			return view // an earlier try got through, only its answer was lost
		}
		if view == nil {
			continue
		}
		asked := apply(poolCommand{Action: "enroll", Candidate: address, Revision: view.Revision})
		slot := find(asked)
		if slot == nil || slot.Challenge == "" || slot.Verified {
			continue
		}
		done := apply(poolCommand{Action: "prove", Slot: slot.Number, ProofNonce: slot.Challenge, Revision: asked.Revision})
		if slot = find(done); slot != nil && slot.Verified {
			return done
		}
	}
	return nil
}

// takes reports whether a store accepts this coin on this network.
func (st payStore) takes(network, asset string) bool {
	return !slices.Contains(st.CoinsOff, network+"/"+asset)
}

// switchCoin changes what new buyers may choose. An invoice whose coin is
// already chosen stays as it is.
func (c *console) switchCoin(s *server, id string, r *http.Request) (any, error) {
	var in struct {
		Network, Asset string
		On             bool
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	net := c.network(in.Network)
	if in.Network == "" || net.asset(in.Asset) == nil || c.poolOf(net.Name) == nil {
		return nil, errNotFound
	}
	defer s.lock("store/" + id)()
	var st payStore
	if !s.j.get("store/"+id, &st) || !c.poolAvailable(s, st) {
		return nil, errNotFound
	}
	key := net.Name + "/" + in.Asset
	var off []string
	for _, x := range st.CoinsOff {
		if x != key {
			off = append(off, x)
		}
	}
	if !in.On {
		off = append(off, key)
		st.CoinsOff = off
		left := len(s.bitcartCoins(st))
		for _, name := range c.networks() {
			for _, a := range networkNamed(name).Assets {
				if st.takes(name, a.Name) {
					left++
				}
			}
		}
		if left == 0 {
			return nil, bad("last_coin", "Keep at least one coin on, or buyers cannot pay.")
		}
	}
	st.CoinsOff = off
	return nil, s.j.put("store/"+id, st)
}
