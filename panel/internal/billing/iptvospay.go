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
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// iptvosPay talks to an 11Pay server: the hosted one or the operator's
// own. Both speak the same API; only base differs.
// The key belongs to one store and may create and read payments, and manage
// webhooks. It can never move money: wallets there are receive only.
type iptvosPay struct {
	expected *store.Order
	base     string // https://pay.example.com
	key      string
	hc       *http.Client
}

// payment is a payment as 11Pay reports it.
type payment struct {
	ID          string `json:"id"`
	Status      string `json:"status"` // pending | confirming | paid | expired | failed
	CheckoutURL string `json:"checkout_url"`
	OrderID     string `json:"order_id"`
	Amount      string `json:"amount"`
	Paid        string `json:"paid_amount"`
	Currency    string `json:"currency"`
	Exception   string `json:"exception"` // review: a transfer needs a person
}

// payError is an error answer: {"error":{"code","message"}}.
type payError struct {
	Status  int
	Code    string
	Message string
}

func (e *payError) Error() string {
	return fmt.Sprintf("11Pay: %s (HTTP %d)", e.Message, e.Status)
}

func (c *iptvosPay) do(ctx context.Context, method, path, idem string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.base, "/")+"/v1"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("11Pay not reachable: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("11Pay not reachable: %w", err)
	}
	if res.StatusCode >= 300 {
		pe := &payError{Status: res.StatusCode, Message: res.Status}
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error.Message != "" {
			pe.Code, pe.Message = e.Error.Code, e.Error.Message
		}
		return pe
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("11Pay: unreadable answer: %w", err)
	}
	return nil
}

var paymentDecimal = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,24})?$`)

func invoiceCents(s string) (int, error) {
	_, fraction, _ := strings.Cut(s, ".")
	if len(fraction) > 2 && strings.Trim(fraction[2:], "0") != "" {
		return 0, errPay11
	}
	return moneyCents(s)
}

// moneyCents reads "12.34" exactly (no float), rounding down below a cent.
func moneyCents(s string) (int, error) {
	if !paymentDecimal.MatchString(s) {
		return 0, errPay11
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || r.Sign() < 0 || strings.ContainsAny(s, "eE/") {
		return 0, errPay11
	}
	r.Mul(r, big.NewRat(100, 1))
	n := new(big.Int).Quo(r.Num(), r.Denom())
	if !n.IsInt64() || n.Int64() > 1<<31-1 {
		return 0, errPay11
	}
	return int(n.Int64()), nil
}

// invoice translates a payment into the panel's terms. An unknown status is
// an error, never "nothing happened": the order stays open and is asked again.
func (p *payment) invoice() (*invoice, error) {
	want, err := invoiceCents(p.Amount)
	if err != nil {
		return nil, err
	}
	paid, err := p.paidCents()
	if err != nil {
		return nil, err
	}
	inv := &invoice{ID: p.ID, CheckoutLink: p.CheckoutURL, Amount: p.Amount, Currency: p.Currency, AdditionalStatus: "None"}
	switch p.Status {
	case "pending":
		inv.Status = "New"
	case "confirming":
		inv.Status = "Processing"
	case "paid":
		inv.Status = "Settled"
		if paid > want {
			inv.AdditionalStatus = "PaidOver"
		}
		// Accepted at 11Pay by hand or within a tolerance: the seller decides
		// about this order, too.
		if paid < want {
			inv.Status, inv.AdditionalStatus = "Invalid", "Review"
		}
	case "expired":
		inv.Status = "Expired"
		if paid > 0 {
			inv.AdditionalStatus = "PaidPartial"
		}
	case "failed":
		inv.Status = "Invalid"
	default:
		return nil, errPay11
	}
	// Money that came late, or that 11Pay could not match, never delivers an
	// order by itself, whatever the status says.
	if p.Exception == "review" || p.Exception == "paid_late" {
		inv.Status, inv.AdditionalStatus = "Invalid", "Review"
	}
	return inv, nil
}

func (p *payment) paidCents() (int, error) {
	if p.Paid == "" {
		return 0, nil
	}
	return moneyCents(p.Paid)
}

func (c *iptvosPay) StoreName(ctx context.Context) (string, error) {
	var s struct {
		Name string `json:"name"`
	}
	err := c.do(ctx, http.MethodGet, "/store", "", nil, &s)
	return s.Name, err
}

// CreateInvoice opens a payment. The order reference is the idempotency key:
// asking twice for one order gives the same payment, not a second one.
func (c *iptvosPay) CreateInvoice(ctx context.Context, cents int, currency, orderRef, desc, email, redirectURL string) (*invoice, error) {
	in := map[string]any{
		"amount": FormatAmount(cents), "currency": currency, "order_id": orderRef,
		"description": desc, "redirect_url": redirectURL,
	}
	if email != "" {
		in["customer_email"] = email
	}
	var p payment
	if err := c.do(ctx, http.MethodPost, "/payments", "iptvos:"+orderRef, in, &p); err != nil {
		return nil, err
	}
	got, err := invoiceCents(p.Amount)
	if err != nil {
		return nil, err
	}
	// A server that answers with another order or price must not be trusted
	// with the buyer.
	if !pay11ID.MatchString(p.ID) || p.OrderID != orderRef || got != cents || !strings.EqualFold(p.Currency, currency) {
		return nil, errors.New("11Pay answered with a different order or amount")
	}
	return p.invoice()
}

func (c *iptvosPay) payment(ctx context.Context, id string) (*payment, error) {
	var p payment
	if err := c.do(ctx, http.MethodGet, "/payments/"+url.PathEscape(id), "", nil, &p); err != nil {
		return nil, errPay11
	}
	if o := c.expected; o != nil {
		amount, err := invoiceCents(p.Amount)
		if err != nil || o.Ref != p.OrderID || amount != o.AmountCents || !strings.EqualFold(o.Currency, p.Currency) || id != o.InvoiceID {
			return nil, errPay11
		}
	}
	if p.ID != id {
		return nil, errors.New("11Pay answered with a different payment")
	}
	return &p, nil
}

func (c *iptvosPay) Invoice(ctx context.Context, id string) (*invoice, error) {
	p, err := c.payment(ctx, id)
	if err != nil {
		return nil, err
	}
	return p.invoice()
}

func (c *iptvosPay) PaidCents(ctx context.Context, id string) (int, error) {
	p, err := c.payment(ctx, id)
	if err != nil {
		return 0, err
	}
	return p.paidCents()
}

func (c *iptvosPay) CreateWebhook(ctx context.Context, hookURL, secret string) (string, error) {
	in := map[string]any{"url": hookURL, "secret": secret, "events": []string{"payment.updated"}}
	var out struct {
		ID string `json:"id"`
	}
	if err := c.do(ctx, http.MethodPost, "/webhooks", "", in, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("11Pay: webhook without id")
	}
	return out.ID, nil
}

func (c *iptvosPay) DeleteWebhook(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodDelete, "/webhooks/"+url.PathEscape(id), "", nil, nil)
	var pe *payError
	if errors.As(err, &pe) && pe.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// PaySignatureHeader carries "t=<unix seconds>,v1=<hex HMAC-SHA256 of t.body>".
const PaySignatureHeader = "IPTVOS-Pay-Signature"

const paySignatureAge = 5 * time.Minute

// validPaySignature checks a webhook's signature and that it is fresh, so a
// recorded call cannot be replayed later.
func validPaySignature(secret string, body []byte, header string, now time.Time) bool {
	if secret == "" {
		return false
	}
	var ts, sig string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sig = v
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	if age := now.Sub(time.Unix(sec, 0)); age > paySignatureAge || age < -paySignatureAge {
		return false
	}
	want, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(body)
	return hmac.Equal(m.Sum(nil), want)
}
