package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAddressBook(t *testing.T) {
	x, _ := newLiveRig(t)
	c, id := x.s.console, x.s.console.Users[0].Store
	eth, bsc := &ledgerPool{mode: "Ethereum", revision: 1}, &ledgerPool{mode: "BSC", revision: 1}
	tron := &ledgerPool{mode: tronMain, revision: 1}
	c.pool, c.pools = tron, map[string]tronPool{"Ethereum": eth, "BSC": bsc}
	for i, a := range []string{typedA, typedB} {
		eth.slots = append(eth.slots, poolReceiver{Number: i + 1, Address: a, State: "Available", Verified: true})
	}
	x.b.store = id
	code := token(32)
	c.Users[0].Digest = hash(code)
	x.b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	do := func(want int, action, address string, more ...string) map[string]any {
		t.Helper()
		in := map[string]any{"Action": action, "Network": "Ethereum", "Address": address}
		for i := 0; i < len(more); i += 2 {
			in[more[i]] = more[i+1]
		}
		return x.b.call("address", in, want)
	}
	info := func(v map[string]any, i int) map[string]any {
		return v["Slots"].([]any)[i].(map[string]any)["Info"].(map[string]any)
	}
	for _, in := range []map[string]any{{"Network": "TRON"}, {"Network": ""}, {"Network": "Dogecoin"}, {"Address": ""}, {"Address": typedT}} {
		body := map[string]any{"Action": "archive", "Network": "Ethereum", "Address": typedA}
		for k, v := range in {
			body[k] = v
		}
		x.b.call("address", body, 404)
	}
	do(422, "delete", typedA, "Confirm", "1BeAed") // not archived
	do(422, "name", typedA, "Label", strings.Repeat("x", 41))
	do(422, "name", typedA, "Label", "two\nlines")
	do(422, "name", typedA, "Label", "right\u202eleft")
	do(422, "archive", typedA, "Note", strings.Repeat("x", 201))
	do(422, "restore", typedA) // not archived
	if v := do(200, "name", strings.ToLower(typedA), "Label", " Ledger 1 "); info(v, 0)["Label"] != "Ledger 1" {
		t.Fatal(v)
	}

	// An open invoice keeps the address in the list, also when it is paused.
	eth.slots[0].State = "Reserved"
	do(422, "archive", typedA)
	eth.slots[0].State = "Paused"
	eth.rows = []watchRow{{Order: "pay-1", State: "Waiting", Slot: 1, Until: 2000}}
	do(422, "archive", typedA)
	eth.rows[0].State = "Partial" // the buyer still owes the rest
	do(422, "archive", typedA)
	eth.rows[0].State = "Observed"
	if (&poolSnapshot{Now: 1000, Tracking: eth.rows}).openOn(eth.slots[0]) {
		t.Fatal("a paid order keeps the address")
	}
	eth.rows[0] = watchRow{Order: "pay-1", State: "Waiting", Slot: 1, Until: 900}
	eth.slots[0].State = "Available"
	if eth.revision != 1 {
		t.Fatal("changed the monitor")
	}

	// Paused before it is stored, also when a payment changes the ledger.
	eth.noise = 2
	v := do(200, "archive", typedA, "Note", "old wallet")
	if a := info(v, 0); eth.slots[0].State != "Paused" || a["Note"] != "old wallet" || a["By"] != "owner" || a["Archived"] == nil || a["Label"] != "Ledger 1" {
		t.Fatal(a, eth.slots[0])
	}
	if a := info(v, 1); len(a) != 0 || eth.slots[1].State != "Available" {
		t.Fatal(a)
	}
	do(422, "archive", typedA)
	resume := map[string]any{"Action": "resume", "Network": "Ethereum", "Slot": 1, "Revision": eth.revision}
	x.b.call("pool-change", resume, 422)
	if eth.slots[0].State != "Paused" {
		t.Fatal("an archived address takes payments")
	}
	// A restored backup of the monitor knows neither the proof nor the pause.
	eth.slots[0].Verified, eth.slots[0].State = false, "Verify address"
	for _, action := range []string{"challenge", "prove", "enroll"} {
		in := map[string]any{"Action": action, "Network": "Ethereum", "Revision": eth.revision}
		if action == "enroll" {
			in["Candidate"] = typedA
		} else {
			in["Slot"] = 1
		}
		if action == "prove" {
			in["Signature"] = "0x00"
		}
		if v := x.b.call("pool-change", in, 422); v["error"].(map[string]any)["code"] != "address_archived" {
			t.Fatal(action, v)
		}
	}
	eth.slots[0].Verified, eth.slots[0].State = true, "Paused"
	got := x.b.call("overview", nil, 200)["receiverHistory"].([]any)
	if h := got[0].(map[string]any); h["Event"] != addressArchived || h["Note"] != "old wallet" || h["New"] != typedA || h["By"] != "owner" {
		t.Fatal(got)
	}

	// The archive survives a restart of the store record, and ends with restore.
	var st payStore
	if !x.s.j.get("store/"+id, &st) || !st.archived(networkNamed("Ethereum"), typedA) || st.archived(networkNamed("BSC"), typedA) {
		t.Fatal(st.Addresses)
	}
	history := func(events ...string) any {
		s := payStore{}
		for _, e := range events {
			s.Receivers = append(s.Receivers, receiverChange{Coin: "Ethereum", New: typedA, Event: e})
		}
		v := map[string]any{"stores": []map[string]any{}}
		receiverView(v, s)
		return v["receiving"]
	}
	if history() != false || history("") != true || history("", addressArchived) != false || history("", addressArchived, addressDeleted) != false || history("", addressArchived, addressRestored) != true {
		t.Fatal("wrong first steps")
	}
	v = do(200, "restore", typedA)
	if a := info(v, 0); a["Archived"] != nil || a["Note"] != nil || a["Label"] != "Ledger 1" || eth.slots[0].State != "Paused" {
		t.Fatal(a)
	}
	resume["Revision"] = eth.revision
	x.b.call("pool-change", resume, 200)
	do(200, "name", typedA)
	st = payStore{}
	x.s.j.get("store/"+id, &st)
	if raw, _ := json.Marshal(st); strings.Contains(string(raw), `"addresses"`) || eth.slots[0].State != "Available" {
		t.Fatal(string(raw))
	}

	// Only an archived address is deleted, with its last characters typed.
	do(200, "archive", typedA, "Note", "sold the wallet")
	do(422, "delete", typedA)
	do(422, "delete", typedA, "Confirm", "5d359f")
	eth.busy = true
	if v := do(422, "delete", typedA, "Confirm", "1BeAed"); v["error"].(map[string]any)["code"] != "address_open" {
		t.Fatal(v)
	}
	eth.busy = false
	// The answer of the monitor is lost. The second try finishes the rest.
	eth.mute = true
	do(422, "delete", typedA, "Confirm", "1beaed")
	eth.silent = false
	if len(eth.slots) != 1 {
		t.Fatal(eth.slots)
	}
	v = do(200, "delete", typedA, "Confirm", "1beaed")
	if s := v["Slots"].([]any); len(s) != 1 || s[0].(map[string]any)["Address"] != typedB {
		t.Fatal(v)
	}
	do(404, "delete", typedA, "Confirm", "1beaed")
	do(404, "restore", typedA)
	st = payStore{}
	x.s.j.get("store/"+id, &st)
	if last := st.Receivers[len(st.Receivers)-1]; len(st.Addresses) != 0 || last.Event != addressDeleted || last.Note != "sold the wallet" || last.New != typedA {
		t.Fatal(st.Addresses, last)
	}
	// Added again it is a new entry in the history.
	eth.slots = append(eth.slots, poolReceiver{Number: 1, Address: typedA, State: "Available", Verified: true})
	x.b.call("pool-view", map[string]any{"Action": "view", "Network": "Ethereum"}, 200)
	st = payStore{}
	x.s.j.get("store/"+id, &st)
	if last := st.Receivers[len(st.Receivers)-1]; last.Event != "" || last.New != typedA {
		t.Fatal(last)
	}

	// Nobody but the owner, and nothing while the monitor is silent.
	eth.silent = true
	do(422, "archive", typedB)
	eth.silent = false
	x.b.store = "st0000000000000000"
	do(404, "archive", typedB)
}
