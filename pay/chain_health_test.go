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
	if len(v) != 2 || v[0].State != "Synced" || *v[0].Height != 42 || v[1].State != "Stopped" {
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
