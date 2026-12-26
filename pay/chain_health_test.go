package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSyncReport(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	s := server{cfg: config{Coins: map[string]bool{"btc": true, "ltc": true}}, now: func() time.Time { return now }}
	if s.chainHealth(dir)[0].State != "No report" {
		t.Fatal("missing sync data")
	}
	sample := `[{"currency":"BTC","running":true,"connected":true,"synchronized":true,"blockchain_height":42,"unexpected":"discard-me"},{"currency":"LTC","running":false},{"currency":"other","running":true}]`
	if err := importChains(dir, strings.NewReader(sample), now); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"null", "[]", sample + sample, strings.Repeat(" ", 65536) + sample, strings.Replace(sample, "LTC", "btc", 1), strings.Replace(sample, "42", "-1", 1)} {
		if importChains(dir, strings.NewReader(input), now) == nil {
			t.Fatal("accepted invalid report")
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "chain-health.json"))
	if err != nil || strings.Contains(string(data), "discard-me") || strings.Contains(string(data), "other") {
		t.Fatal("unfiltered data")
	}
	v := s.chainHealth(dir)
	if len(v) != 2 || v[0].State != "Synced" || *v[0].Height != 42 || v[1].State != "Unavailable" {
		t.Fatal("wrong status")
	}
	now = now.Add(5 * time.Minute)
	if s.chainHealth(dir)[0].State != "Stale" {
		t.Fatal("stale report")
	}
	now = now.Add(-6 * time.Minute)
	if s.chainHealth(dir)[0].State != "No report" {
		t.Fatal("future report")
	}
	s.cfg.Coins["ltc"] = false
	raw, _ := json.Marshal(s.chainHealth(dir))
	if strings.Contains(string(raw), "LTC") {
		t.Fatal("disabled chain visible")
	}
}

func TestAdditionalChainObservations(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	s := server{cfg: config{Coins: map[string]bool{"btc": true}}, now: func() time.Time { return now }}
	s.cfg.Coins["eth"] = true
	if rows := s.chainHealth(dir); len(rows) != 1 || rows[0].Coin != "BTC" {
		t.Fatal("unreported daemon shown")
	}
	delete(s.cfg.Coins, "eth")
	sample := `[
        {"currency":"ETH","running":true,"connected":true,"synchronized":true,"blockchain_height":87,"server_height":90,"server":"discard"},
        {"currency":"TRX","running":true,"connected":false,"blockchain_height":0},
        {"currency":"bnb","running":true,"connected":true,"synchronized":true,"blockchain_height":-1},
        {"currency":"matic","running":true,"connected":true,"synchronized":true,"blockchain_height":91,"server_height":91},
        {"currency":"USDT","running":true}
    ]`
	if err := importChains(dir, strings.NewReader(sample), now); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"-2", "9007199254740992", "false", "0.5"} {
		if importChains(dir, strings.NewReader(strings.Replace(sample, "90", bad, 1)), now) == nil {
			t.Fatal("invalid server height")
		}
	}
	rows := s.chainHealth(dir)
	if len(rows) != 5 || rows[0].MonitorOnly || rows[0].State != "No report" ||
		!rows[1].MonitorOnly || rows[1].Coin != "ETH" || rows[1].State != "Syncing" ||
		rows[1].ServerHeight == nil || *rows[1].ServerHeight != 90 ||
		rows[2].State != "Disconnected" || rows[2].Height != nil ||
		rows[3].State != "Unknown" || rows[4].State != "Synced" {
		t.Fatalf("unexpected observations: %+v", rows)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "chain-health.json"))
	if err != nil || strings.Contains(string(raw), "discard") || strings.Contains(string(raw), "USDT") || len(s.cfg.Coins) != 1 {
		t.Fatal("unexpected data or configuration change")
	}
	now = now.Add(5 * time.Minute)
	if s.chainHealth(dir)[4].State != "Stale" {
		t.Fatal("expired observation")
	}
}
