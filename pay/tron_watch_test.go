package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestWatchConfiguration(t *testing.T) {
	id := "st1111111111111111"
	c := &console{Network: "mainnet", TronWatchStore: id}
	if err := c.attachWatch("/data"); err != nil || c.pool.(watchSocket).network != tronMain {
		t.Fatal("main network", err)
	}
	c.Network = "" // neither the live nor the test console
	if c.attachWatch("/data") == nil {
		t.Fatal("no network")
	}
	c.Network = "testnet"
	c.TronWatchStore = "../other"
	if c.attachWatch("/data") == nil {
		t.Fatal("invalid store")
	}
	dir, err := os.MkdirTemp("", "tw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	c.TronWatchStore = id
	if err := c.attachWatch(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "tron-watch"), 0700); err != nil {
		t.Fatal(err)
	}
	w := c.pool.(watchSocket)
	listener, err := net.Listen("unix", w.path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		var msg []json.RawMessage
		if err := json.NewDecoder(conn).Decode(&msg); err != nil || len(msg) != 3 || string(msg[0]) != `"st1111111111111111"` {
			done <- errNotFound
			return
		}
		done <- json.NewEncoder(conn).Encode(poolSnapshot{Mode: "Shasta", Store: id, Revision: 1})
	}()
	if _, err := w.Apply(context.Background(), "other", "owner", poolCommand{Action: "view"}); err == nil {
		t.Fatal("other store")
	}
	if _, err := w.Apply(context.Background(), id, "owner", poolCommand{Action: "link"}); err == nil {
		t.Fatal("link permitted")
	}
	if _, err := w.Apply(context.Background(), id, "owner", poolCommand{Action: "view"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestWatchBoundaries(t *testing.T) {
	r, b, code := consoleRig(t)
	c := r.s.console
	id := c.Users[0].Store
	p := &poolStub{}
	c.Network, c.AllowSetup, c.pool, c.TronWatchStore = "testnet", false, p, id
	if err := r.s.j.put("store/"+id, payStore{ID: id, Name: "Lab", Currency: "EUR"}); err != nil {
		t.Fatal(err)
	}
	b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	b.store = id
	for _, input := range []poolCommand{
		{Action: "enroll", Candidate: "invalid"}, {Action: "view", Candidate: "not allowed"}, {Action: "challenge", Slot: 4097}, {Action: "prove", Slot: 1}, {Action: "challenge", Slot: 1, ProofNonce: "client"},
		{Action: "windows", Minutes: 4, Grace: 10}, {Action: "windows", Minutes: 30, Grace: 0},
		{Action: "windows", Minutes: 30, Grace: 1441}, {Action: "flag", Case: "receipt", Minutes: 30},
		{Action: "track", Order: "X", Expected: "1e2", Asset: "TRX"},
		{Action: "track", Order: "X", Expected: "0.000000", Asset: "TRX"},
		{Action: "track", Order: "X", Expected: "1.0000001", Asset: "TRX"},
		{Action: "track", Order: "X", Expected: "1", Asset: "BTC"},
		{Action: "link", Order: "INV-104", Reason: "verified-late", Case: "transfer-1_0"},
	} {
		input.Revision = 1
		b.call("pool-change", input, 422)
	}
	b.call("pool-change", poolCommand{Action: "windows", Revision: 1, Minutes: 45, Grace: 20}, 200)
	b.call("pool-change", poolCommand{Action: "track", Revision: 2, Order: "X", Expected: "1.000001", Asset: "TRX"}, 200)
	if p.calls != 2 {
		t.Fatal("invalid input reached provider")
	}
}
