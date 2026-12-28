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

// fake serves one Frankfurter v2 answer.
func fake(t *testing.T, code int, body string) (*Client, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if q := r.URL.Query(); q.Get("base") != "EUR" || q.Get("quotes") == "" {
			t.Errorf("asked %s", r.URL)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &Client{HTTP: srv.Client(), URL: srv.URL}, &calls
}

func TestFetch(t *testing.T) {
	c, calls := fake(t, 200, `[{"date":"2026-12-29","base":"EUR","quote":"USD","rate":1.0686},{"date":"2026-12-28","base":"EUR","quote":"GBP","rate":0.8455}]`)
	got, err := c.Fetch(context.Background(), "eur", []string{"USD", "gbp", "EUR", "USD"})
	if err != nil {
		t.Fatal(err)
	}
	if got["USD"] != (Rate{1.0686, "2026-12-29", Frankfurter}) || got["GBP"].Value != 0.8455 || len(got) != 2 {
		t.Fatalf("rates %+v", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("%d calls, want one for all currencies", calls.Load())
	}
}

func TestDown(t *testing.T) {
	c, _ := fake(t, 503, `{"message":"try later"}`)
	got, err := c.Fetch(context.Background(), "EUR", []string{"USD"})
	var m *MissingError
	if err == nil || len(got) != 0 || errors.As(err, &m) || !strings.Contains(err.Error(), "try later (HTTP 503)") {
		t.Fatalf("got %v, %v; want what failed", got, err)
	}
}

func TestMissingAndBadValues(t *testing.T) {
	c, _ := fake(t, 200, `[{"base":"EUR","quote":"USD","rate":0},{"base":"USD","quote":"GBP","rate":0.78},{"base":"EUR","quote":"CHF","rate":0.94},{"base":"EUR","quote":"JPY","rate":170}]`)
	got, err := c.Fetch(context.Background(), "EUR", []string{"USD", "CHF", "GBP"})
	var m *MissingError
	if !errors.As(err, &m) || strings.Join(m.Currencies, ",") != "GBP,USD" {
		t.Fatalf("err %v: a zero rate and one for another base are no rates", err)
	}
	if len(got) != 1 || got["CHF"].Value != 0.94 {
		t.Errorf("%+v: only the rates asked for, also when some are missing", got)
	}
}

func TestNothingWanted(t *testing.T) {
	c, calls := fake(t, 200, "[]")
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
