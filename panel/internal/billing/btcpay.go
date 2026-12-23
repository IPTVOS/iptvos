package billing

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// btcpay talks to a BTCPay Server store through the Greenfield API
// (https://docs.btcpayserver.org/API/Greenfield/v1/). The API key needs the
// permissions btcpay.store.canviewstoresettings (the connection test reads the
// store), btcpay.store.canviewinvoices, btcpay.store.cancreateinvoice and
// – for the automatic webhook – btcpay.store.webhooks.canmodifywebhooks.
type btcpay struct {
	base  string // https://pay.example.com
	store string
	key   string
	hc    *http.Client
}

// invoice is the part of a Greenfield invoice the panel uses.
type invoice struct {
	ID           string `json:"id"`
	Status       string `json:"status"` // New | Processing | Expired | Invalid | Settled
	CheckoutLink string `json:"checkoutLink"`
	Amount       string `json:"amount"`
	Currency     string `json:"currency"`
	// None | PaidLate | PaidPartial | Marked | Invalid | PaidOver
	AdditionalStatus string `json:"additionalStatus"`
}

// apiError is a Greenfield error ({code, message} or a list of field errors).
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string { return fmt.Sprintf("BTCPay: %s (HTTP %d)", e.Message, e.Status) }

func (c *btcpay) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.base, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+c.key)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("BTCPay not reachable: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return &apiError{Status: res.StatusCode, Message: errorMessage(data, res.Status)}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func errorMessage(data []byte, fallback string) string {
	var one struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &one) == nil && one.Message != "" {
		return one.Message
	}
	var many []struct {
		Path    string `json:"path"`
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &many) == nil && len(many) > 0 {
		parts := make([]string, len(many))
		for i, m := range many {
			parts[i] = strings.TrimSpace(m.Path + " " + m.Message)
		}
		return strings.Join(parts, "; ")
	}
	return fallback
}

func (c *btcpay) storePath(rest string) string {
	return "/api/v1/stores/" + url.PathEscape(c.store) + rest
}

// StoreName checks the connection and permissions.
func (c *btcpay) StoreName(ctx context.Context) (string, error) {
	var s struct {
		Name string `json:"name"`
	}
	err := c.do(ctx, http.MethodGet, c.storePath(""), nil, &s)
	return s.Name, err
}

type newInvoice struct {
	Amount   string         `json:"amount"`
	Currency string         `json:"currency"`
	Metadata map[string]any `json:"metadata"`
	Checkout map[string]any `json:"checkout"`
}

// CreateInvoice opens an invoice; the buyer pays on its checkout page and
// is sent back to redirectURL.
func (c *btcpay) CreateInvoice(ctx context.Context, cents int, currency, orderRef, desc, email, redirectURL string) (*invoice, error) {
	meta := map[string]any{"orderId": orderRef, "itemDesc": desc, "source": "iptvos"}
	if email != "" {
		meta["buyerEmail"] = email
	}
	in := newInvoice{
		Amount: FormatAmount(cents), Currency: currency, Metadata: meta,
		Checkout: map[string]any{"redirectURL": redirectURL, "redirectAutomatically": true},
	}
	var inv invoice
	if err := c.do(ctx, http.MethodPost, c.storePath("/invoices"), in, &inv); err != nil {
		return nil, err
	}
	return &inv, nil
}

func (c *btcpay) Invoice(ctx context.Context, id string) (*invoice, error) {
	var inv invoice
	if err := c.do(ctx, http.MethodGet, c.storePath("/invoices/"+url.PathEscape(id)), nil, &inv); err != nil {
		return nil, err
	}
	return &inv, nil
}

// PaidCents is the money received for an invoice in its currency: the
// paid amount of every payment method times its rate.
func (c *btcpay) PaidCents(ctx context.Context, id string) (int, error) {
	var methods []struct {
		Rate string `json:"rate"`
		Paid string `json:"paymentMethodPaid"`
	}
	if err := c.do(ctx, http.MethodGet, c.storePath("/invoices/"+url.PathEscape(id)+"/payment-methods"), nil, &methods); err != nil {
		return 0, err
	}
	sum := new(big.Rat)
	for _, m := range methods {
		rate, ok1 := new(big.Rat).SetString(m.Rate)
		paid, ok2 := new(big.Rat).SetString(m.Paid)
		if ok1 && ok2 {
			sum.Add(sum, new(big.Rat).Mul(rate, paid))
		}
	}
	cents, _ := new(big.Rat).Mul(sum, big.NewRat(100, 1)).Float64()
	return int(math.Floor(cents + 1e-6)), nil
}

// CreateWebhook registers the panel's webhook (invoice events) and returns its id.
func (c *btcpay) CreateWebhook(ctx context.Context, hookURL, secret string) (string, error) {
	in := map[string]any{
		"url": hookURL, "enabled": true, "automaticRedelivery": true, "secret": secret,
		"authorizedEvents": map[string]any{"everything": false, "specificEvents": []string{
			"InvoiceSettled", "InvoiceProcessing", "InvoiceExpired", "InvoiceInvalid", "InvoicePaymentSettled",
		}},
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := c.do(ctx, http.MethodPost, c.storePath("/webhooks"), in, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

func (c *btcpay) DeleteWebhook(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodDelete, c.storePath("/webhooks/"+url.PathEscape(id)), nil, nil)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// validSignature checks the BTCPay-Sig header ("sha256=<hex HMAC of the body>").
func validSignature(secret string, body []byte, header string) bool {
	got, ok := strings.CutPrefix(header, "sha256=")
	if !ok || secret == "" {
		return false
	}
	want, err := hex.DecodeString(got)
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hmac.Equal(m.Sum(nil), want)
}

// FormatAmount turns cents into "12.34".
func FormatAmount(cents int) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

func newHTTPClient() *http.Client { return &http.Client{Timeout: 20 * time.Second} }

// InvoiceDetail is an invoice with its times, for an order's page.
type InvoiceDetail struct {
	ID               string `json:"id"`
	Status           string `json:"status"`
	AdditionalStatus string `json:"additionalStatus"`
	CheckoutLink     string `json:"checkoutLink"`
	Amount           string `json:"amount"`
	Currency         string `json:"currency"`
	CreatedTime      int64  `json:"createdTime"`
	ExpirationTime   int64  `json:"expirationTime"`
}

// PaymentMethod: how an invoice could be (and was) paid in one coin or
// network – Greenfield 1.x names it paymentMethod/cryptoCode, 2.x
// paymentMethodId/currency; both are kept.
type PaymentMethod struct {
	PaymentMethodID string `json:"paymentMethodId"`
	PaymentMethod   string `json:"paymentMethod"`
	Currency        string `json:"currency"`
	CryptoCode      string `json:"cryptoCode"`
	Destination     string `json:"destination"`
	Rate            string `json:"rate"`
	Amount          string `json:"amount"`
	Paid            string `json:"paymentMethodPaid"`
	TotalPaid       string `json:"totalPaid"`
	Due             string `json:"due"`
	Activated       bool   `json:"activated"`
	Payments        []struct {
		ID           string `json:"id"`
		ReceivedDate int64  `json:"receivedDate"`
		Value        string `json:"value"`
		Fee          string `json:"fee"`
		Status       string `json:"status"` // Invalid | Processing | Settled
		Destination  string `json:"destination"`
	} `json:"payments"`
}

// InvoiceWithPayments: the invoice and its payment methods.
func (c *btcpay) InvoiceWithPayments(ctx context.Context, id string) (*InvoiceDetail, []PaymentMethod, error) {
	var inv InvoiceDetail
	if err := c.do(ctx, http.MethodGet, c.storePath("/invoices/"+url.PathEscape(id)), nil, &inv); err != nil {
		return nil, nil, err
	}
	var methods []PaymentMethod
	if err := c.do(ctx, http.MethodGet, c.storePath("/invoices/"+url.PathEscape(id)+"/payment-methods"), nil, &methods); err != nil {
		return &inv, nil, err
	}
	return &inv, methods, nil
}

// InvoiceItem is an invoice of the store's list, with what we gave it.
type InvoiceItem struct {
	InvoiceDetail
	Metadata struct {
		OrderID    string `json:"orderId"`
		ItemDesc   string `json:"itemDesc"`
		BuyerEmail string `json:"buyerEmail"`
	} `json:"metadata"`
}

// ListInvoices: the store's invoices, newest first (status: New, Processing,
// Settled, Expired, Invalid; text: BTCPay's own search).
func (c *btcpay) ListInvoices(ctx context.Context, skip, take int, status []string, text string) ([]InvoiceItem, error) {
	q := url.Values{"skip": {strconv.Itoa(skip)}, "take": {strconv.Itoa(take)}}
	for _, s := range status {
		q.Add("status", s)
	}
	if text != "" {
		q.Set("textSearch", text)
	}
	var out []InvoiceItem
	if err := c.do(ctx, http.MethodGet, c.storePath("/invoices?"+q.Encode()), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// PaymentMethods: how an invoice could be (and was) paid.
func (c *btcpay) PaymentMethods(ctx context.Context, id string) ([]PaymentMethod, error) {
	var methods []PaymentMethod
	if err := c.do(ctx, http.MethodGet, c.storePath("/invoices/"+url.PathEscape(id)+"/payment-methods"), nil, &methods); err != nil {
		return nil, err
	}
	return methods, nil
}

// AdminURL: the invoice in the BTCPay server's own pages.
func (c *btcpay) AdminURL(id string) string { return c.base + "/invoices/" + url.PathEscape(id) }
