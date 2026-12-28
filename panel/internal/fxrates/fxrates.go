// Package fxrates reads exchange rates from Frankfurter
// (https://frankfurter.dev) for the shop's currencies (Shop › Payment setup ›
// Currencies, "Automatic"). Nothing here runs while no currency is automatic.
//
// Frankfurter needs no key and has no quota; it asks callers to keep what
// they read. The panel therefore reads all its currencies in one request,
// every 12 or 24 hours, and works with the stored rates in between.
package fxrates

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

// Frankfurter is the source name as stored with a rate.
const Frankfurter = "frankfurter"

const (
	// FrankfurterURL is the newest rate of each currency (API v2).
	FrankfurterURL = "https://api.frankfurter.dev/v2/rates"
	maxBody        = 1 << 20
	timeout        = 15 * time.Second
)

// Rate is one currency's rate: units of it per unit of the base currency,
// the day it is for (as the source writes it, YYYY-MM-DD) and its source.
type Rate struct {
	Value  float64 `json:"rate"`
	Date   string  `json:"date"`
	Source string  `json:"source"`
}

// Client fetches rates. The zero value is not usable; use New.
type Client struct {
	HTTP *http.Client
	URL  string
	// UserAgent sent with every request.
	UserAgent string
}

// New returns a client for the public service with a short timeout.
func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: timeout}, URL: FrankfurterURL, UserAgent: "IPTVOS-panel"}
}

// MissingError: Frankfurter had no rate for these currencies.
type MissingError struct{ Currencies []string }

func (e *MissingError) Error() string {
	return "no rate for " + strings.Join(e.Currencies, ", ")
}

// Fetch returns the rates of want against base in one request. The rates
// found are returned with a *MissingError when some are missing.
func (c *Client) Fetch(ctx context.Context, base string, want []string) (map[string]Rate, error) {
	base = strings.ToUpper(strings.TrimSpace(base))
	out := map[string]Rate{}
	var need []string
	for _, w := range want {
		w = strings.ToUpper(strings.TrimSpace(w))
		if w != "" && w != base && !slices.Contains(need, w) {
			need = append(need, w)
		}
	}
	if len(need) == 0 {
		return out, nil
	}
	var rows []struct {
		Date  string  `json:"date"`
		Base  string  `json:"base"`
		Quote string  `json:"quote"`
		Rate  float64 `json:"rate"`
	}
	q := url.Values{"base": {base}, "quotes": {strings.Join(need, ",")}}
	if err := c.get(ctx, c.URL+"?"+q.Encode(), &rows); err != nil {
		return out, fmt.Errorf("Frankfurter: %w", err)
	}
	for _, r := range rows {
		if r.Base == base && slices.Contains(need, r.Quote) && valid(r.Rate) {
			out[r.Quote] = Rate{Value: r.Rate, Date: r.Date, Source: Frankfurter}
		}
	}
	var missing []string
	for _, w := range need {
		if _, ok := out[w]; !ok {
			missing = append(missing, w)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return out, &MissingError{Currencies: missing}
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, u string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body := io.LimitReader(res.Body, maxBody)
	if res.StatusCode != http.StatusOK {
		var e struct {
			Message string `json:"message"`
		}
		if json.NewDecoder(body).Decode(&e) == nil && e.Message != "" {
			return fmt.Errorf("%s (HTTP %d)", e.Message, res.StatusCode)
		}
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(body).Decode(into)
}

// Move is how far a new rate is from an old one, in percent (always ≥ 0).
func Move(old, new float64) float64 {
	if old <= 0 {
		return 0
	}
	return math.Abs(new-old) / old * 100
}

// WithMarkup is a rate raised by a markup in percent, kept to six digits.
func WithMarkup(rate, pct float64) float64 {
	return math.Round(rate*(1+pct/100)*1e6) / 1e6
}

func valid(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
