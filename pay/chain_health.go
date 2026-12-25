package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The operator supplies Bitcart /manage/syncinfo over stdin. Do not grant
// server_management to the gateway or retain unfiltered daemon responses.
type chainSample struct {
	Currency  string `json:"currency"`
	Running   *bool  `json:"running"`
	Connected *bool  `json:"connected"`
	Synced    *bool  `json:"synchronized"`
	Height    *int64 `json:"blockchain_height"`
}
type chainReport struct {
	Imported time.Time     `json:"imported"`
	Rows     []chainSample `json:"rows"`
}
type chainStatus struct {
	Coin     string     `json:"coin"`
	State    string     `json:"state"`
	Imported *time.Time `json:"imported,omitempty"`
	Height   *int64     `json:"height,omitempty"`
}

var errSyncReport = errors.New("invalid Bitcart sync report")

func readSync(r io.Reader, v any) error {
	const max = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil || len(raw) > max || json.Unmarshal(raw, v) != nil {
		return errSyncReport
	}
	return nil
}

func acceptedChains(rows []chainSample) (map[string]chainSample, error) {
	out := map[string]chainSample{}
	for _, row := range rows {
		switch strings.ToUpper(row.Currency) {
		case "BTC", "BITCOIN":
			row.Currency = "BTC"
		case "LTC", "LITECOIN":
			row.Currency = "LTC"
		default:
			continue
		}
		if _, exists := out[row.Currency]; exists || row.Running == nil || row.Height != nil && (*row.Height < 0 || *row.Height > 1<<53-1) {
			return nil, errSyncReport
		}
		out[row.Currency] = row
	}
	if len(out) == 0 {
		return nil, errSyncReport
	}
	return out, nil
}

func importChains(dir string, input io.Reader, now time.Time) error {
	var rows []chainSample
	if readSync(input, &rows) != nil {
		return errSyncReport
	}
	selected, err := acceptedChains(rows)
	if err != nil {
		return err
	}
	report := chainReport{Imported: now.UTC()}
	for _, coin := range []string{"BTC", "LTC"} {
		if row, ok := selected[coin]; ok {
			report.Rows = append(report.Rows, row)
		}
	}
	f, err := os.CreateTemp(dir, ".sync-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(report); err != nil {
		f.Close()
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, "chain-health.json")); err != nil {
		return err
	}
	return syncDir(dir)
}

func readChains(dir string, now time.Time) (time.Time, map[string]chainSample) {
	path := filepath.Join(dir, "chain-health.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return time.Time{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, nil
	}
	defer f.Close()
	var report chainReport
	if readSync(f, &report) != nil || report.Imported.IsZero() || report.Imported.After(now) {
		return time.Time{}, nil
	}
	rows, err := acceptedChains(report.Rows)
	if err != nil {
		return time.Time{}, nil
	}
	return report.Imported, rows
}

func (s *server) chainHealth(dir string) []chainStatus {
	now := s.now()
	at, rows := readChains(dir, now)
	out := []chainStatus{}
	for _, coin := range []string{"BTC", "LTC"} {
		if !s.cfg.Coins[strings.ToLower(coin)] {
			continue
		}
		status := chainStatus{Coin: coin, State: "No report"}
		if row, ok := rows[coin]; ok {
			status.Imported = &at
			status.Height = row.Height
			switch {
			case now.Sub(at) >= 5*time.Minute:
				status.State = "Stale"
			case !*row.Running:
				status.State = "Stopped"
			case row.Connected == nil:
				status.State = "Unknown"
			case !*row.Connected:
				status.State = "Disconnected"
			case row.Synced == nil || row.Height == nil:
				status.State = "Unknown"
			case !*row.Synced || *row.Height == 0:
				status.State = "Syncing"
			default:
				status.State = "Synced"
			}
		}
		out = append(out, status)
	}
	return out
}
