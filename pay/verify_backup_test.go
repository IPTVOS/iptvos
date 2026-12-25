package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "journal")
	var report bytes.Buffer
	run := func(valid bool) {
		t.Helper()
		report.Reset()
		err := verifyBackup(dir, &report)
		if valid != (err == nil) || !valid && report.Len() != 0 {
			t.Fatalf("expected valid=%v, got %v", valid, err)
		}
	}
	run(false)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("check created data")
	}
	sec := secrets{AdminKey: token(32), Hook: token(32), Password: token(24)}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save := func(v secrets) { raw, _ := json.Marshal(v); write("secrets.json", raw) }
	save(sec)
	j, err := openJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	run(false)
	s := server{cfg: config{AdminKey: sec.AdminKey}}
	box, err := s.box("buyer/demo/ord1")
	if err != nil {
		t.Fatal(err)
	}
	rec := payRecord{Store: "demo", Order: "ord1", Buyer: &buyerContact{Cipher: box.Seal(nil, nil, []byte("demo@example.test"), nil)}}
	if j.put("store/demo", payStore{ID: "demo", Currency: "EUR", Bitcart: "bs1", Wallets: []wallet{{"w1", "BTC", "bitcoin", zpub}}, Move: &wallet{"w2", "BTC", "bitcoin", ext("04b24746", 3)}}) != nil || j.putIndexed("pay/inv1", rec, "order/demo/ref", "inv1") != nil || j.close() != nil {
		t.Fatal("fixture")
	}
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	run(true)
	var result backupAudit
	if json.Unmarshal(report.Bytes(), &result) != nil || result.Moves != 1 || result.Stores != 1 || result.Invoices != 1 || result.Orders != 1 || result.Encrypted != 1 || bytes.Contains(report.Bytes(), []byte("demo")) {
		t.Fatal("unexpected output")
	}
	current, _ := os.ReadFile(path)
	if !bytes.Equal(file, current) {
		t.Fatal("modified journal")
	}
	other := sec
	other.AdminKey = token(32)
	save(other)
	run(false)
	save(sec)
	write("journal", file[:len(file)-1])
	run(false)
	write("journal", append(file, []byte("{\"k\":\"order/demo/bad\",\"v\":\"missing\"}\n")...))
	run(false)
	for _, extra := range []entry{
		{K: "store/demo", V: json.RawMessage(`{"id":"demo","currency":"EUR","products":[{"File":"missing"}]}`)},
		{K: "pay/inv1", V: json.RawMessage(`{"store":"demo","order":"ord1","sale":{"File":"missing"}}`)},
		{K: "download/demo/missing", V: json.RawMessage(`{}`)},
		{K: "order/demo/duplicate", V: json.RawMessage(`"inv1"`)},
		{K: "pay/inv1", V: json.RawMessage(`{"store":"demo","order":"ord1","upstream_order":"demo-unrelated"}`)},
		{K: "store/demo", V: json.RawMessage(`{"id":"demo","currency":"EUR","refunds":[{"Invoice":"missing"}]}`)},
		{K: "store/demo", V: json.RawMessage(`{"id":"demo","currency":"EUR","claims":{"missing":{}}}`)},
	} {
		raw, _ := json.Marshal(extra)
		write("journal", append(append(file, raw...), '\n'))
		run(false)
	}
	write("journal", file)
	consoleCopy := console{Origin: "https://console.example.test", Network: "testnet", Users: []operator{{Name: "ops", Role: "admin", Digest: hash("sample")}}}
	raw, _ := json.Marshal(&consoleCopy)
	write("console-mainnet.json", raw)
	run(false)
	consoleCopy.Network = "mainnet"
	raw, _ = json.Marshal(&consoleCopy)
	write("console-mainnet.json", raw)
	run(true)
	if err = os.Symlink(path, filepath.Join(dir, "account-mail.json")); err != nil {
		t.Fatal(err)
	}
	run(false)
}
