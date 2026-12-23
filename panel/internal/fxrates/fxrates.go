// Package fxrates reads daily exchange rates from public sources for the
// shop's currencies (Shop › Payments › Currencies, "Live"). Nothing here runs
// unless the operator switched a currency to live rates: the panel then
// contacts these services once a day.
//
//   - Frankfurter (https://frankfurter.dev): the European Central Bank's
//     reference rates, no key. The default source.
//   - fawazahmed0/exchange-api (https://github.com/fawazahmed0/exchange-api):
//     a daily JSON file on a CDN, with a second address as fallback. Used for
//     the currencies the ECB does not publish and when Frankfurter fails.
package fxrates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Source names as stored with a rate.
const (
	Frankfurter = "frankfurter"
	ExchangeAPI = "exchange-api"
)

// Default addresses.
const (
	FrankfurterURL     = "https://api.frankfurter.dev/v1/latest"
	ExchangeAPIURL     = "https://cdn.jsdelivr.net/npm/@fawazahmed0/currency-api@latest/v1/currencies/{base}.json"
	ExchangeAPIBackup  = "https://latest.currency-api.pages.dev/v1/currencies/{base}.json"
	maxBody            = 2 << 20 // a day's file of every currency is well below this
	defaultHTTPTimeout = 15 * time.Second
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
	// Addresses ({base} is replaced by the base currency in lower case).
	FrankfurterURL  string
	ExchangeAPIURLs []string
	// UserAgent sent with every request.
	UserAgent string
}

// New returns a client for the public sources with a short timeout.
func New() *Client {
	return &Client{
		HTTP:            &http.Client{Timeout: defaultHTTPTimeout},
		FrankfurterURL:  FrankfurterURL,
		ExchangeAPIURLs: []string{ExchangeAPIURL, ExchangeAPIBackup},
		UserAgent:       "IPTVOS-panel",
	}
}

// MissingError: no source had a rate for these currencies.
type MissingError struct{ Currencies []string }

func (e *MissingError) Error() string {
	return "no rate for " + strings.Join(e.Currencies, ", ")
}

// Fetch returns the rates of want against base: Frankfurter first, the
// exchange-api file for what Frankfurter does not have (or when it fails).
// The rates found are returned with an error when some are missing
// (*MissingError) or every source failed.
func (c *Client) Fetch(ctx context.Context, base string, want []string) (map[string]Rate, error) {
	base = strings.ToUpper(strings.TrimSpace(base))
	out := map[string]Rate{}
	var need []string
	for _, w := range want {
		w = strings.ToUpper(strings.TrimSpace(w))
		if w != "" && w != base && !contains(need, w) {
			need = append(need, w)
		}
	}
	if len(need) == 0 {
		return out, nil
	}
	var errs []error
	if c.FrankfurterURL != "" {
		rates, err := c.frankfurter(ctx, base, need)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", Frankfurter, err))
		}
		for k, v := range rates {
			out[k] = v
		}
	}
	if rest := missing(need, out); len(rest) > 0 {
		for _, u := range c.ExchangeAPIURLs {
			rates, err := c.exchangeAPI(ctx, u, base, rest)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", ExchangeAPI, err))
				continue
			}
			for k, v := range rates {
				out[k] = v
			}
			break
		}
	}
	if rest := missing(need, out); len(rest) > 0 {
		if len(out) == 0 && len(errs) > 0 {
			return out, errors.Join(errs...)
		}
		return out, &MissingError{Currencies: rest}
	}
	return out, nil
}

func (c *Client) frankfurter(ctx context.Context, base string, want []string) (map[string]Rate, error) {
	u, err := url.Parse(c.FrankfurterURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("base", base)
	q.Set("symbols", strings.Join(want, ","))
	u.RawQuery = q.Encode()
	var body struct {
		Base  string             `json:"base"`
		Date  string             `json:"date"`
		Rates map[string]float64 `json:"rates"`
	}
	if err := c.get(ctx, u.String(), &body); err != nil {
		return nil, err
	}
	if !strings.EqualFold(body.Base, base) {
		return nil, fmt.Errorf("answered for base %q", body.Base)
	}
	out := map[string]Rate{}
	for _, w := range want {
		if v, ok := body.Rates[w]; ok && valid(v) {
			out[w] = Rate{Value: v, Date: body.Date, Source: Frankfurter}
		}
	}
	return out, nil
}

func (c *Client) exchangeAPI(ctx context.Context, tpl, base string, want []string) (map[string]Rate, error) {
	lb := strings.ToLower(base)
	var body map[string]json.RawMessage
	if err := c.get(ctx, strings.ReplaceAll(tpl, "{base}", lb), &body); err != nil {
		return nil, err
	}
	var date string
	if raw, ok := body["date"]; ok {
		_ = json.Unmarshal(raw, &date)
	}
	var rates map[string]float64
	if raw, ok := body[lb]; !ok || json.Unmarshal(raw, &rates) != nil {
		return nil, errors.New("no rates for " + base)
	}
	out := map[string]Rate{}
	for _, w := range want {
		if v, ok := rates[strings.ToLower(w)]; ok && valid(v) {
			out[w] = Rate{Value: v, Date: date, Source: ExchangeAPI}
		}
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, u string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultHTTPTimeout}
	}
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(into)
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

func missing(want []string, have map[string]Rate) []string {
	var out []string
	for _, w := range want {
		if _, ok := have[w]; !ok {
			out = append(out, w)
		}
	}
	sort.Strings(out)
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
