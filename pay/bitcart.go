package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// bitcart calls an unmodified Bitcart through its public API.
type bitcart struct {
	base  string
	token atomic.Value // string
	hc    *http.Client
}

func newBitcart(base string) *bitcart {
	b := &bitcart{base: strings.TrimRight(base, "/"), hc: &http.Client{Timeout: 30 * time.Second}}
	b.token.Store("")
	return b
}

type bitcartError struct {
	Status int
	Detail string
}

func (e *bitcartError) Error() string { return fmt.Sprintf("Bitcart: HTTP %d %s", e.Status, e.Detail) }

func bitcartStatus(err error) int {
	var e *bitcartError
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

func (b *bitcart) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, body)
	if err != nil {
		return err
	}
	if t := b.token.Load().(string); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := b.hc.Do(req)
	if err != nil {
		return fmt.Errorf("Bitcart not reachable: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("Bitcart not reachable: %w", err)
	}
	if res.StatusCode >= 300 {
		// Only a plain message: a validation answer can repeat what was sent.
		var e struct{ Detail any }
		_ = json.Unmarshal(data, &e)
		msg, _ := e.Detail.(string)
		return &bitcartError{res.StatusCode, msg}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

type bcInvoice struct {
	Checkout   string            `json:"-"` // set for payments that do not use Bitcart's page
	Exception  string            `json:"exception_status"`
	TimeLeft   *int              `json:"time_left"`
	PaidDate   string            `json:"paid_date"`
	TxHashes   []string          `json:"tx_hashes"`
	PaymentID  string            `json:"payment_id"`
	Created    string            `json:"created"`
	ID         string            `json:"id"`
	StoreID    string            `json:"store_id"`
	OrderID    string            `json:"order_id"`
	Status     string            `json:"status"`
	Price      string            `json:"price"`
	SentPrice  string            `json:"sent_price"`
	SentAmount string            `json:"sent_amount"` // in the coin that was sent
	Currency   string            `json:"currency"`
	Payments   []json.RawMessage `json:"payments"`
}

func (b *bitcart) invoice(ctx context.Context, id string) (*bcInvoice, error) {
	var v bcInvoice
	if err := b.do(ctx, http.MethodGet, "/invoices/"+url.PathEscape(id), nil, &v); err != nil {
		return nil, err
	}
	if v.ID != id {
		return nil, errors.New("Bitcart answered with another invoice")
	}
	return &v, nil
}

// bootstrap makes the service account on a fresh Bitcart: its first account
// is the server's administrator. Only a limited token is kept.
func (b *bitcart) bootstrap(ctx context.Context, email, password, hookHost string) (string, error) {
	var u struct {
		Token string `json:"token"`
	}
	if err := b.do(ctx, http.MethodPost, "/users", map[string]any{"email": email, "password": password}, &u); err != nil {
		if st := bitcartStatus(err); st < 400 || st > 499 {
			return "", err
		}
		// Refused: the account is ours from a start that was cut short, or
		// somebody else's. Logging in tells which.
		var l struct {
			Token string `json:"access_token"`
		}
		if err := b.do(ctx, http.MethodPost, "/token", map[string]any{"email": email, "password": password,
			"app_id": "iptvos-pay-setup", "permissions": []string{"full_control"}}, &l); err != nil {
			return "", err
		}
		u.Token = l.Token
	}
	if u.Token == "" {
		return "", errors.New("Bitcart gave no token for the new account")
	}
	full := newBitcart(b.base)
	full.token.Store(u.Token)
	// Only the fields sent are changed.
	pol := map[string]any{"disable_registration": true, "allow_file_uploads": false, "allow_anonymous_configurator": false,
		"allowed_internal_hosts": []string{hookHost}} // Bitcart may call us inside the Docker network
	if err := full.do(ctx, http.MethodPost, "/manage/policies", pol, nil); err != nil {
		return "", err
	}
	var t struct {
		ID          string `json:"id"`
		AccessToken string `json:"access_token"`
	}
	err := full.do(ctx, http.MethodPost, "/token", map[string]any{"app_id": "iptvos-pay",
		"permissions": []string{"store_management", "wallet_management", "invoice_management"}}, &t)
	if err != nil {
		return "", err
	}
	if t.AccessToken == "" {
		t.AccessToken = t.ID
	}
	if t.AccessToken == "" {
		return "", errors.New("Bitcart gave no limited token")
	}
	return t.AccessToken, nil
}
