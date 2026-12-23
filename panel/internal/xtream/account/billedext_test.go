package account

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// whmcsFront is an operator's storefront billed by WHMCS (login: readonly, off).
func whmcsFront(login string) *store.Storefront {
	f := &store.Storefront{ID: 7, Status: "published"}
	f.Options.OrderVia.Mode = "external"
	f.Options.OrderVia.External = store.SFExternal{URL: "https://billing.example.com/cart.php",
		RenewURL: "https://billing.example.com/clientarea.php", PanelTrials: true, PanelLogin: login}
	return f
}

func billedHandler(t *testing.T) *Handler {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	return &Handler{b: b, log: log, bill: billing.New(nil, nil, nil, nil, b, log, nil, "")}
}

func billedRequest(f *store.Storefront, method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Requested-With", "iptvos")
	if f != nil {
		r = r.WithContext(storefront.With(r.Context(), f))
	}
	return r
}

// errorCode is the code of an error answer ("" = none).
func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Error.Code
}

// PanelLogin off: POST /api/account/login is refused before any credential
// is looked at, with the client area of the other shop; read-only (and a
// storefront the panel bills) signs in as before.
func TestLoginOff(t *testing.T) {
	h := billedHandler(t)
	reached := false
	login := h.loginOpen(func(http.ResponseWriter, *http.Request) { reached = true })

	rec := httptest.NewRecorder()
	login(rec, billedRequest(whmcsFront(store.PanelLoginOff), http.MethodPost, "/api/account/login", `{"username":"harbor42","password":"x"}`))
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		ManageURL string `json:"manage_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusForbidden || out.Error.Code != "error.panel_login_off" || out.Error.Message == "" || out.Error.Message == out.Error.Code ||
		out.ManageURL != "https://billing.example.com/clientarea.php" || reached {
		t.Errorf("off: %d %s (handler reached: %v)", rec.Code, rec.Body.String(), reached)
	}

	for name, f := range map[string]*store.Storefront{"readonly": whmcsFront(store.PanelLoginReadonly), "default": whmcsFront(""), "panel": nil} {
		reached = false
		login(httptest.NewRecorder(), billedRequest(f, http.MethodPost, "/api/account/login", `{}`))
		if !reached {
			t.Errorf("%s: the sign-in was refused", name)
		}
	}
	// the line's storefront counts too (a line signing in on another address)
	if _, closed := h.loginClosed(storefront.With(context.Background(), whmcsFront(store.PanelLoginOff)), &store.User{ID: 1}); !closed {
		t.Error("the line's storefront closed the customer area")
	}
}

// PanelLogin off closes every way into the customer area: sign-up, e-mail
// verification and password reset (they sign in) and the reset mail answer
// error.panel_login_off as the sign-in does.
func TestLoginOffClosesSignUp(t *testing.T) {
	h := billedHandler(t)
	mux := http.NewServeMux()
	h.registerCustomers(mux)
	for _, path := range []string{"/api/account/register", "/api/account/verify", "/api/account/forgot", "/api/account/reset"} {
		rec := httptest.NewRecorder()
		r := billedRequest(whmcsFront(store.PanelLoginOff), http.MethodPost, path, `{"email":"harbor@example.test","password":"x","token":"x"}`)
		r.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "error.panel_login_off" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

// The customer area of a storefront billed by WHMCS (read-only) prices and
// charges nothing: renew, renew?quote=1, package change, extra connections
// and the coupon quote answer error.billed_externally – as they do for a
// line a billing system made in a storefront the panel bills.
func TestCustomerAreaTakesNoMoney(t *testing.T) {
	h := billedHandler(t)
	line := &store.User{ID: 1, Username: "harbor42", Kind: "line"}
	customer := &session{Customer: &store.Customer{ID: 3, Email: "buyer@example.test"}}
	panelFront := whmcsFront("")
	panelFront.Options.OrderVia.Mode = ""
	refLine := &store.User{ID: 2, Username: "quay9", Kind: "line", ExternalRef: "whmcs-77"}

	for name, c := range map[string]struct {
		f    *store.Storefront
		call func(w http.ResponseWriter, r *http.Request)
		body string
	}{
		"renew":          {whmcsFront(""), func(w http.ResponseWriter, r *http.Request) { h.accountRenew(w, r, customer, line) }, `{"package_id":1}`},
		"renew quote":    {whmcsFront(""), func(w http.ResponseWriter, r *http.Request) { h.accountRenew(w, r, customer, line) }, `{"package_id":1}`},
		"package change": {whmcsFront(""), func(w http.ResponseWriter, r *http.Request) { h.accountRenew(w, r, customer, line) }, `{"package_id":2}`},
		"extras":         {whmcsFront(""), func(w http.ResponseWriter, r *http.Request) { h.accountRenew(w, r, customer, line) }, `{"package_id":1,"extra_connections":2}`},
		"coupon quote":   {whmcsFront(""), func(w http.ResponseWriter, r *http.Request) { h.accountQuote(w, r, customer) }, `{"code":"SAVE10","scope":"shop","package_id":1}`},
		"renew coupon":   {whmcsFront(""), func(w http.ResponseWriter, r *http.Request) { h.accountQuote(w, r, customer) }, `{"code":"SAVE10","scope":"renew","package_id":1}`},
		"ref renew":      {panelFront, func(w http.ResponseWriter, r *http.Request) { h.accountRenew(w, r, customer, refLine) }, `{"package_id":1}`},
		"ref quote":      {panelFront, func(w http.ResponseWriter, r *http.Request) { h.accountRenew(w, r, customer, refLine) }, `{"package_id":1}`},
		"ref coupon":     {panelFront, func(w http.ResponseWriter, r *http.Request) { h.accountQuote(w, r, &session{Line: refLine}) }, `{"code":"SAVE10","scope":"renew"}`},
	} {
		path := "/api/account/lines/1/renew"
		if strings.Contains(name, "quote") {
			path += "?quote=1"
		}
		rec := httptest.NewRecorder()
		c.call(rec, billedRequest(c.f, http.MethodPost, path, c.body))
		if rec.Code != http.StatusConflict || errorCode(t, rec) != "error.billed_externally" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

// An open order of the checkout stays (nothing is cancelled), but once the
// storefront is billed by WHMCS the customer is not shown how to pay it.
func TestOpenOrderNotPayable(t *testing.T) {
	h := billedHandler(t)
	o := &store.Order{Ref: "r1", Status: "pending", CheckoutURL: "https://pay.example.com/i/1", Method: "btcpay"}
	ctx := storefront.With(context.Background(), whmcsFront(""))
	out := h.payable(ctx, o, orderView(o))
	if _, ok := out["checkout_url"]; ok || out["billed_externally"] != true || out["status"] != "pending" {
		t.Errorf("open order: %v", out)
	}
	paid := &store.Order{Ref: "r2", Status: "paid", CheckoutURL: "https://pay.example.com/i/2"}
	if out := h.payable(ctx, paid, orderView(paid)); out["checkout_url"] == nil {
		t.Error("a paid order lost its link")
	}
	if out := h.payable(context.Background(), o, orderView(o)); out["checkout_url"] == nil || out["billed_externally"] != nil {
		t.Errorf("a storefront the panel bills: %v", out)
	}
}
