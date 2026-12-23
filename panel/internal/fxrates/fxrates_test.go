package fxrates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// fake serves a Frankfurter answer at /ff and exchange-api files at /ea and
// /eb; a nil body answers 500.
func fake(t *testing.T, ff, ea, eb *string) (*Client, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body *string
		switch {
		case r.URL.Path == "/ff":
			if got := r.URL.Query().Get("base"); got != "EUR" {
				t.Errorf("frankfurter base %q", got)
			}
			body = ff
		case r.URL.Path == "/ea/eur.json":
			body = ea
		case r.URL.Path == "/eb/eur.json":
			body = eb
		}
		if body == nil {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(*body))
	}))
	t.Cleanup(srv.Close)
	return &Client{HTTP: srv.Client(), FrankfurterURL: srv.URL + "/ff",
		ExchangeAPIURLs: []string{srv.URL + "/ea/{base}.json", srv.URL + "/eb/{base}.json"}}, &calls
}

func s(v string) *string { return &v }

func TestFrankfurterFirst(t *testing.T) {
	c, calls := fake(t, s(`{"amount":1.0,"base":"EUR","date":"2026-12-18","rates":{"USD":1.0812,"GBP":0.8455}}`), nil, nil)
	got, err := c.Fetch(context.Background(), "EUR", []string{"USD", "gbp", "EUR", "USD"})
	if err != nil {
		t.Fatal(err)
	}
	if got["USD"] != (Rate{1.0812, "2026-12-18", Frankfurter}) || got["GBP"].Value != 0.8455 || len(got) != 2 {
		t.Fatalf("rates %+v", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("%d calls, want 1 (no fallback needed)", calls.Load())
	}
}

func TestFallbackForMissingCurrency(t *testing.T) {
	// The ECB has no rate for this one: the exchange-api file fills it in.
	c, _ := fake(t, s(`{"base":"EUR","date":"2026-12-18","rates":{"USD":1.08}}`),
		s(`{"date":"2026-12-19","eur":{"usd":1.09,"aed":3.97}}`), nil)
	got, err := c.Fetch(context.Background(), "EUR", []string{"USD", "AED"})
	if err != nil {
		t.Fatal(err)
	}
	if got["USD"].Source != Frankfurter || got["USD"].Value != 1.08 {
		t.Errorf("USD %+v: Frankfurter's rate stays", got["USD"])
	}
	if got["AED"] != (Rate{3.97, "2026-12-19", ExchangeAPI}) {
		t.Errorf("AED %+v", got["AED"])
	}
}

func TestFrankfurterDownUsesBackupFile(t *testing.T) {
	c, _ := fake(t, nil, nil, s(`{"date":"2026-12-19","eur":{"try":36.5}}`))
	got, err := c.Fetch(context.Background(), "EUR", []string{"TRY"})
	if err != nil {
		t.Fatal(err)
	}
	if got["TRY"].Value != 36.5 || got["TRY"].Source != ExchangeAPI {
		t.Fatalf("TRY %+v", got["TRY"])
	}
}

func TestAllDown(t *testing.T) {
	c, _ := fake(t, nil, nil, nil)
	got, err := c.Fetch(context.Background(), "EUR", []string{"USD"})
	if err == nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want an error", got, err)
	}
	var m *MissingError
	if errors.As(err, &m) {
		t.Fatalf("every source failed: want the sources' errors, got %v", err)
	}
	if !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("error %q should say what failed", err)
	}
}

func TestMissingAndBadValues(t *testing.T) {
	c, _ := fake(t, s(`{"base":"EUR","date":"2026-12-18","rates":{"USD":0,"CHF":0.94}}`), s(`{"date":"2026-12-19","eur":{"usd":-1}}`), nil)
	got, err := c.Fetch(context.Background(), "EUR", []string{"USD", "CHF"})
	var m *MissingError
	if !errors.As(err, &m) || len(m.Currencies) != 1 || m.Currencies[0] != "USD" {
		t.Fatalf("err %v: want USD missing (0 and negative rates are no rates)", err)
	}
	if got["CHF"].Value != 0.94 {
		t.Errorf("CHF %+v: the rates found come back too", got["CHF"])
	}
}

func TestWrongBaseIsRefused(t *testing.T) {
	c, _ := fake(t, s(`{"base":"USD","date":"2026-12-18","rates":{"GBP":0.78}}`), s(`{"date":"2026-12-19","eur":{"gbp":0.85}}`), nil)
	got, err := c.Fetch(context.Background(), "EUR", []string{"GBP"})
	if err != nil || got["GBP"].Source != ExchangeAPI {
		t.Fatalf("got %+v, %v: an answer for another base is not taken", got, err)
	}
}

func TestNothingWanted(t *testing.T) {
	c, calls := fake(t, nil, nil, nil)
	if got, err := c.Fetch(context.Background(), "EUR", []string{"EUR", ""}); err != nil || len(got) != 0 || calls.Load() != 0 {
		t.Fatalf("got %v, %v, %d calls", got, err, calls.Load())
	}
}

func TestMoveAndMarkup(t *testing.T) {
	if m := Move(1.0, 1.06); m < 5.99 || m > 6.01 {
		t.Errorf("move %v", m)
	}
	if m := Move(1.0, 0.95); m < 4.99 || m > 5.01 {
		t.Errorf("move down %v", m)
	}
	if Move(0, 2) != 0 {
		t.Error("no old rate: no move")
	}
	if got := WithMarkup(1.08, 2.5); got != 1.107 {
		t.Errorf("markup %v", got)
	}
	if got := WithMarkup(36.123456789, 0); got != 36.123457 {
		t.Errorf("rounding %v", got)
	}
}
