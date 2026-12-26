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
	Currency     string `json:"currency"`
	Running      *bool  `json:"running"`
	Connected    *bool  `json:"connected"`
	Synced       *bool  `json:"synchronized"`
	Height       *int64 `json:"blockchain_height"`
	ServerHeight *int64 `json:"server_height"`
}
type chainReport struct {
	Imported time.Time     `json:"imported"`
	Rows     []chainSample `json:"rows"`
}
type chainStatus struct {
	Coin         string     `json:"coin"`
	State        string     `json:"state"`
	Imported     *time.Time `json:"imported,omitempty"`
	Height       *int64     `json:"height,omitempty"`
	ServerHeight *int64     `json:"serverHeight,omitempty"`
	MonitorOnly  bool       `json:"monitorOnly,omitempty"`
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

var monitoredChains = [...]string{"BTC", "LTC", "ETH", "TRX", "BNB", "MATIC"}

func validHeight(value *int64) bool {
	return value == nil || (*value >= 0 && *value <= 1<<53-1)
}

func acceptedChains(rows []chainSample) (map[string]chainSample, error) {
	out := map[string]chainSample{}
	for _, row := range rows {
		switch strings.ToUpper(row.Currency) {
		case "BTC", "BITCOIN":
			row.Currency = "BTC"
		case "LTC", "LITECOIN":
			row.Currency = "LTC"
		case "ETH", "TRX", "BNB", "MATIC":
			row.Currency = strings.ToUpper(row.Currency)
			// Bitcart's block processor starts at -1 before loading its first height.
			if row.Height != nil && *row.Height == -1 {
				row.Height = nil
			}
		default:
			continue
		}
		if _, exists := out[row.Currency]; exists || row.Running == nil || !validHeight(row.Height) || !validHeight(row.ServerHeight) {
			return nil, errSyncReport
		}
		if !*row.Running || row.Connected != nil && !*row.Connected {
			row.Height, row.ServerHeight, row.Synced = nil, nil, nil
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
	for _, coin := range monitoredChains {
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
	for _, coin := range monitoredChains {
		// Only BTC and LTC are console networks. Additional rows describe
		// reported daemon observations, independent of API coin settings.
		extra := coin != "BTC" && coin != "LTC"
		row, reported := rows[coin]
		if (extra && !reported) || (!extra && !s.cfg.Coins[strings.ToLower(coin)]) {
			continue
		}
		status := chainStatus{Coin: coin, State: "No report", MonitorOnly: extra}
		if reported {
			status.Imported = &at
			status.Height = row.Height
			status.ServerHeight = row.ServerHeight
			switch {
			case now.Sub(at) >= 5*time.Minute:
				status.State = "Stale"
			case !*row.Running:
				status.State = "Unavailable"
			case row.Connected == nil:
				status.State = "Unknown"
			case !*row.Connected:
				status.State = "Disconnected"
			case row.Synced == nil || row.Height == nil:
				status.State = "Unknown"
			case !*row.Synced || *row.Height == 0 || row.ServerHeight != nil && *row.Height < *row.ServerHeight:
				status.State = "Syncing"
			default:
				status.State = "Synced"
			}
		}
		out = append(out, status)
	}
	return out
}
