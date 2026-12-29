package main

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
)

// ledgerPool enrols like the monitor: one candidate at a time, each with a
// secret that only the console sees.
type ledgerPool struct {
	rows     []watchRow
	mode     string
	revision int64
	slots    []poolReceiver
	pending  *poolReceiver
	mute     bool // the next proof counts, but its answer and all later ones are lost
	silent   bool
	noise    int  // changes by others that are still to come
	busy     bool // a payment window is still open
	stop     int  // refuse once this many receivers are listed
	seen     []string
}

func (p *ledgerPool) Apply(_ context.Context, store, _ string, in poolCommand) (*poolSnapshot, error) {
	p.seen = append(p.seen, in.Action)
	if p.silent {
		return nil, io.EOF
	}
	defer func() {
		if p.noise > 0 {
			p.noise--
			p.revision++
		}
	}()
	if in.Action != "view" {
		if in.Revision != p.revision {
			return nil, io.EOF
		}
		switch in.Action {
		case "enroll":
			if p.stop > 0 && len(p.slots) >= p.stop {
				return nil, io.EOF
			}
			p.pending = &poolReceiver{Number: len(p.slots) + 1, Address: in.Candidate, State: "Pending signature", Challenge: token(16)}
		case "prove":
			if p.pending == nil || in.Slot != p.pending.Number || in.ProofNonce != p.pending.Challenge {
				return nil, io.EOF
			}
			p.slots = append(p.slots, poolReceiver{Number: in.Slot, Address: p.pending.Address, State: "Available", Verified: true})
			p.pending = nil
			if p.mute {
				p.mute, p.silent = false, true
				return nil, io.EOF
			}
		case "pause", "resume":
			i := slices.IndexFunc(p.slots, func(s poolReceiver) bool { return s.Number == in.Slot })
			if i < 0 || (p.slots[i].State == "Paused") == (in.Action == "pause") {
				return nil, io.EOF
			}
			p.slots[i].State = map[string]string{"pause": "Paused", "resume": "Available"}[in.Action]
		case "remove":
			i := slices.IndexFunc(p.slots, func(s poolReceiver) bool { return s.Number == in.Slot && s.State == "Paused" })
			if i < 0 {
				return nil, io.EOF
			}
			if p.busy {
				return nil, receiverBusy
			}
			p.slots = slices.Delete(p.slots, i, i+1)
			if p.mute {
				p.mute, p.silent = false, true
				p.revision++
				return nil, io.EOF
			}
		default:
			return nil, io.EOF
		}
		p.revision++
	}
	out := append([]poolReceiver{}, p.slots...)
	if p.pending != nil {
		out = append(out, *p.pending)
	}
	return &poolSnapshot{Store: store, Mode: p.mode, Revision: p.revision, Current: true, Enrollment: true, Slots: out, Tracking: p.rows, Now: 1000}, nil
}

const (
	typedA = "0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed" // from EIP-55
	typedB = "0xfB6916095ca1df60bB79Ce92cE3Ea74c37c5d359"
	typedT = "TLa2f6VPqDgRE67v1736s7bJ8Ray5wYjU7"
)

func TestTypedReceivers(t *testing.T) {
	x, _ := newLiveRig(t)
	c, id, pw := x.s.console, x.s.console.Users[0].Store, token(18)
	eth, bsc := &ledgerPool{mode: "Ethereum", revision: 1}, &ledgerPool{mode: "BSC", revision: 1}
	tron := &ledgerPool{mode: tronMain, revision: 1}
	c.pool, c.pools = tron, map[string]tronPool{"Ethereum": eth, "BSC": bsc}
	x.b.store = id
	code := token(32)
	c.Users[0].Digest = hash(code)
	x.b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	x.b.call("password", map[string]string{"current": code, "new": pw}, 204)
	add := func(network string, revision int64, proof string, owned bool, want int, addresses ...string) map[string]any {
		t.Helper()
		return x.b.call("pool-change", map[string]any{"Action": "add", "Network": network, "Revision": revision, "Addresses": addresses, "Owned": owned, "Current": proof}, want)
	}
	for name, bad := range map[string][]string{
		"none": {}, "other network": {typedT}, "no checksum": {strings.ToLower(typedA)}, "typing error": {typedA[:41] + "e"},
		"token": {"0xdAC17F958D2ee523a2206206994597C13D831ec7"}, "nobody": {"0x0000000000000000000000000000000000000000"},
		"twice": {typedA, typedA}, "too many": strings.Split(strings.Repeat(typedA+",", 11), ","),
	} {
		if v := add("Ethereum", 1, pw, true, 422, bad...); v == nil || len(eth.seen) != 0 {
			t.Fatal(name, eth.seen)
		}
	}
	add(tronMain, 1, pw, true, 422, "T9yD14Nj9j7xAB4dbGeiX9h8unkKHxuWwb") // the zero address
	add("Ethereum", 1, pw, false, 422, typedA)                            // not confirmed
	add("Ethereum", 1, "wrong password", true, 422, typedA)
	if len(eth.slots) != 0 || eth.pending != nil {
		t.Fatal("listed without a proof")
	}
	// Payments change the ledger meanwhile, also after each of the steps.
	eth.noise = 3
	slots := add("Ethereum", 1, pw, true, 200, typedA, " "+typedB+" ")["Slots"].([]any)
	if len(slots) != 2 || len(eth.slots) != 2 {
		t.Fatal(slots)
	}
	for _, v := range slots {
		if s := v.(map[string]any); s["Typed"] != true || s["Verified"] != true || s["Challenge"] != "" {
			t.Fatal(s)
		}
	}
	add("Ethereum", eth.revision, pw, true, 422, typedB) // listed
	add("BSC", 1, pw, true, 422, typedA)                 // receives on Ethereum
	add(tronMain, 1, pw, true, 200, typedT)
	history := x.b.call("overview", nil, 200)["receiverHistory"].([]any)
	if len(history) != 3 {
		t.Fatal(history)
	}
	for i, want := range []string{typedT, typedB, typedA} {
		if h := history[i].(map[string]any); h["New"] != want || h["Typed"] != true || h["By"] != "owner" {
			t.Fatal(i, h)
		}
	}
	// An address that got in while every answer was lost is recorded by the
	// next view, once.
	eth.mute = true
	lost := "0x52908400098527886E0F7030069857D2E4169EE7"
	add("Ethereum", eth.revision, pw, true, 422, lost)
	eth.silent = false
	for range 2 {
		x.b.call("pool-view", map[string]any{"Action": "view", "Network": "Ethereum"}, 200)
	}
	history = x.b.call("overview", nil, 200)["receiverHistory"].([]any)
	if h := history[0].(map[string]any); len(history) != 4 || h["New"] != lost || h["Found"] != true || h["By"] != "owner" || h["Typed"] != true {
		t.Fatal(history)
	}
	// The browser cannot name the secret or use the other fields.
	x.b.call("pool-change", map[string]any{"Action": "add", "Network": "BSC", "Revision": 1, "Addresses": []string{typedA}, "Owned": true, "Current": pw, "ProofNonce": "x"}, 422)
	x.b.call("pool-view", map[string]any{"Action": "view", "Network": "BSC", "Addresses": []string{typedA}}, 422)
	// A failure half way says so. What was added stays.
	eth.stop = len(eth.slots) + 1
	// Signing needs the same proof where the money is real.
	x.b.call("pool-change", map[string]any{"Action": "enroll", "Network": "Ethereum", "Revision": eth.revision, "Candidate": typedB[:41] + "0"}, 422)
	free := []string{"0xdbF03B407c01E7cD3CBea99509d93f8DDDC8C6FB", "0xD1220A0cf47c7B9Be7A2E6BA89F429762e7b9aDb"}
	if v := add("Ethereum", eth.revision, pw, true, 422, free...); v["error"].(map[string]any)["code"] != "receiver_partial" || len(eth.slots) != eth.stop {
		t.Fatal(v, len(eth.slots))
	}
	// The monitor deleted two addresses, but the answers were lost and nobody
	// tried again. Added later, typed or signed, they are not in the archive.
	eth.stop = 0
	for _, address := range []string{typedA, typedB} {
		x.b.call("address", map[string]any{"Action": "archive", "Network": "Ethereum", "Address": address, "Note": "old"}, 200)
	}
	eth.slots = eth.slots[2:]
	add("Ethereum", eth.revision, "wrong password", true, 422, typedA)
	stored := func(address string) (bool, []string) {
		var st payStore
		x.s.j.get("store/"+id, &st)
		var events []string
		for _, r := range st.Receivers {
			if r.New == address {
				events = append(events, r.Event+r.Note)
			}
		}
		return st.archived(networkNamed("Ethereum"), address), events
	}
	if archived, _ := stored(typedA); !archived {
		t.Fatal("changed without a proof")
	}
	eth.slots = append([]poolReceiver{}, eth.slots...)
	for i := range eth.slots {
		eth.slots[i].Number = i + 1
	}
	add("Ethereum", eth.revision, pw, true, 200, typedA)
	if archived, events := stored(typedA); archived || strings.Join(events, " ") != " archivedold deletedold " {
		t.Fatalf("%v %q", archived, events)
	}
	x.b.call("pool-change", map[string]any{"Action": "enroll", "Network": "Ethereum", "Revision": eth.revision, "Candidate": typedB, "Current": pw}, 200)
	if archived, events := stored(typedB); archived || strings.Join(events, " ") != " archivedold deletedold" {
		t.Fatalf("%v %q", archived, events)
	}
}

func TestCoinSwitch(t *testing.T) {
	x, pools := newLiveRig(t)
	id, code := x.s.console.Users[0].Store, token(32)
	x.s.console.Users[0].Digest = hash(code)
	x.b.store = id
	x.b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	set := func(network, asset string, on bool, want int) {
		t.Helper()
		x.b.call("coin", map[string]any{"network": network, "asset": asset, "on": on}, want)
	}
	link := x.open("A")
	set("Ethereum", "USDC", false, 204)
	set("Ethereum", "USDC", false, 204)
	set(tronMain, "TRX", false, 204)
	set("Sepolia", "USDC", false, 404)
	set("Ethereum", "DOGE", false, 404)
	set("", "USDT", false, 404)
	// With no other wallet the last coin stays on.
	var st payStore
	x.s.j.get("store/"+id, &st)
	before := st
	st.Bitcart, st.Wallets, st.CoinsOff = "", nil, []string{"TRON/TRX", "Ethereum/USDT", "Ethereum/USDC", "Ethereum/ETH", "BSC/USDT", "BSC/USDC", "BSC/BNB"}
	x.s.j.put("store/"+id, st)
	set(tronMain, "USDT", false, 422)
	x.s.j.put("store/"+id, before)
	if got := x.offers(link); strings.Contains(got, "Ethereum/USDC") || strings.Contains(got, "TRX") || !strings.Contains(got, "BSC/USDC") || !strings.Contains(got, "TRON/USDT") {
		t.Fatal(got)
	}
	x.pick(link, "Ethereum", "USDC", 422)
	if pools["Ethereum"].opened != 0 {
		t.Fatal("reserved for a coin that is off")
	}
	if off := x.b.call("overview", nil, 200)["coinsOff"].([]any); len(off) != 2 {
		t.Fatal(off)
	}
	// A buyer who already chose keeps the coin.
	x.pick(link, "BSC", "USDC", 200)
	set("BSC", "USDC", false, 204)
	if b := x.b.call("test-invoice", map[string]string{"Link": link}, 200)["Bill"].(map[string]any); b["Asset"] != "USDC" || b["State"] != "Waiting" {
		t.Fatal(b)
	}
	set("Ethereum", "USDC", true, 204)
	if got := x.offers(x.open("B")); !strings.Contains(got, "Ethereum/USDC") || strings.Contains(got, "BSC/USDC") {
		t.Fatal(got)
	}
}
