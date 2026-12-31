package account

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Customer accounts (e-mail + password) of the customer area:
//
//	POST  /api/account/register        {email, password, name}
//	POST  /api/account/verify          {token} (link from the e-mail)
//	POST  /api/account/verify/resend
//	POST  /api/account/forgot          {email} -> reset link by e-mail
//	POST  /api/account/reset           {token, password}
//	PATCH /api/account/profile         {name, lang, current_password, new_password}
//
// With SMTP set up, a new account confirms its e-mail before buying; without
// it, accounts are confirmed at once (and there is no reset by e-mail).

const (
	verifyTTL = 48 * time.Hour
	resetTTL  = time.Hour
)

func (h *Handler) registerCustomers(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/account/register", h.loginOpen(h.form(h.customerRegister)))
	mux.HandleFunc("POST /api/account/verify", h.loginOpen(h.customerVerify))
	mux.HandleFunc("POST /api/account/verify/resend", h.account(h.customerResend))
	mux.HandleFunc("POST /api/account/forgot", h.loginOpen(h.form(h.customerForgot)))
	mux.HandleFunc("POST /api/account/reset", h.loginOpen(h.form(h.customerReset)))
	mux.HandleFunc("PATCH /api/account/profile", h.account(h.customerProfile))
	// the newsletter's unsubscribe link: one click from the mail program (RFC 8058) or the page
	mux.HandleFunc("POST /api/account/news/unsubscribe", h.newsUnsubscribe)
}

func validCustomerPassword(pw string) bool { return len(pw) >= 8 && len(pw) <= 72 }

func newToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeJSON reads a small JSON body; it answers 400 itself.
func (h *Handler) decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(v); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return false
	}
	return true
}

// publicPost guards the public customer endpoints (IP gate, CSRF header).
func (h *Handler) publicPost(w http.ResponseWriter, r *http.Request) bool {
	if !h.gate(w, r) {
		return false
	}
	if !csrfOK(r) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return false
	}
	return true
}

func (h *Handler) customerRegister(w http.ResponseWriter, r *http.Request) {
	if !h.publicPost(w, r) {
		return
	}
	if !h.offer(r.Context()).SignupEnabled {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.signup_closed")
		return
	}
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Name     string `json:"name"`
		Ref      string `json:"ref"`  // an invitation code (rewards)
		News     bool   `json:"news"` // the newsletter: checked by default on the form, with a notice
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	ctx, ip := r.Context(), httpx.ClientIP(r)
	in.Email, in.Name = strings.ToLower(strings.TrimSpace(in.Email)), strings.TrimSpace(in.Name)
	switch {
	case !billing.ValidEmail(in.Email):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.email_invalid")
		return
	case !validCustomerPassword(in.Password):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.customer_password")
		return
	case utf8.RuneCountInString(in.Name) > 100:
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", "name too long")
		return
	}
	if n, err := h.c.Hit(ctx, "rl:register:"+clientip.RateKey(ip), time.Hour); err == nil && n > 5 {
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.rate_limited")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	c, err := h.st.CreateCustomer(ctx, in.Email, in.Name, hash, i18n.LangFrom(ctx), !h.mailReady(), ip)
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.email_taken")
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if id := storefront.ID(ctx); id != nil {
		_ = h.st.SetCustomerStorefront(ctx, c.ID, *id) // where the customer signed up
	}
	if in.News {
		_ = h.st.SetCustomerNews(ctx, c.ID, true)
	}
	h.log.Info("log.customer_registered", "email", c.Email, "ip", ip)
	h.recordReferral(ctx, c, in.Ref, ip)
	h.hooks.Publish(ctx, "customer.registered", nil, map[string]any{"id": c.ID, "email": c.Email, "name": c.Name, "created_at": c.CreatedAt})
	if !c.EmailVerified {
		h.sendVerify(r, c)
	}
	if err := h.startSession(w, r, customerValue(c)); err != nil {
		h.authError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"type": "customer", "email_verified": c.EmailVerified})
}

// mailTemplate sends a customer one of the panel's e-mail templates
// (internal/mailtpl) in the background, in the customer's language.
func (h *Handler) mailTemplate(ctx context.Context, c *store.Customer, key string, vals map[string]string) {
	if !h.mailReady() {
		return
	}
	if h.tpl == nil { // no templates (tests): the plain texts
		switch key {
		case "verify":
			h.mailCustomer(ctx, c, "mail.verify_subject", "mail.verify_text", "name", h.serverName(), "url", vals["link"])
		case "reset":
			h.mailCustomer(ctx, c, "mail.reset_subject", "mail.reset_text", "url", vals["link"])
		case "invite":
			h.mailCustomer(ctx, c, "mail.invite_subject", "mail.invite_text", "name", h.serverName(), "url", vals["link"])
		}
		return
	}
	vals["customer.name"], vals["customer.email"] = c.Name, c.Email
	ctx = context.WithoutCancel(ctx)
	go func() {
		msg, err := h.tpl.Message(ctx, key, c.Lang, c.Email, vals)
		if err == nil {
			err = h.mail.Send(ctx, msg)
		}
		if err != nil {
			h.log.Warn("log.customer_mail_failed", "email", c.Email, "error", err.Error())
		}
	}()
}

// SetTemplates gives the handler the e-mail templates.
func (h *Handler) SetTemplates(t *mailtpl.Service) { h.tpl = t }

// mailCustomer sends in the background (the request may end first).
func (h *Handler) mailCustomer(ctx context.Context, c *store.Customer, subjectKey, textKey string, args ...string) {
	if !h.mailReady() {
		return
	}
	lang := h.b.Resolve(c.Lang, "", "")
	ctx = context.WithoutCancel(ctx)
	go func() {
		err := h.mail.Send(ctx, mailer.Message{Category: "account", To: c.Email,
			Subject: h.b.T(lang, subjectKey, "name", h.serverName()), Text: h.b.T(lang, textKey, args...)})
		if err != nil {
			h.log.Warn("log.customer_mail_failed", "email", c.Email, "error", err.Error())
		}
	}()
}

// InviteCustomer mails a customer created in the panel a link to set the
// password (valid 72 hours); base is the panel address for the link.
func (h *Handler) InviteCustomer(ctx context.Context, c *store.Customer, base string) error {
	if !h.mailReady() {
		return errors.New("e-mail is not set up")
	}
	base = h.customerMailBase(ctx, base)
	if base == "" {
		return errNoMailBase
	}
	tok := newToken()
	if err := h.c.KVSet(ctx, "cust:reset:"+stbHash(tok), resetValue(c), 72*time.Hour); err != nil {
		return err
	}

	h.mailTemplate(ctx, c, "invite", map[string]string{"link": base + "/account/reset?token=" + tok, "account.url": base + "/account"})
	return nil
}

// resetValue is what a password link stands for: the customer and the
// password it was made for. Once a password is set, the older links are used up.
func resetValue(c *store.Customer) string {
	return strconv.FormatInt(c.ID, 10) + ":" + pwStamp(c.PasswordHash)
}

func (h *Handler) sendVerify(r *http.Request, c *store.Customer) {
	base := h.mailURL(r)
	if base == "" {
		h.log.Warn("log.customer_mail_failed", "email", c.Email, "error", errNoMailBase.Error())
		return
	}
	tok := newToken()
	if err := h.c.KVSet(r.Context(), "cust:verify:"+stbHash(tok), strconv.FormatInt(c.ID, 10), verifyTTL); err != nil {
		return
	}
	link := base + "/account/verify?token=" + tok
	h.mailTemplate(r.Context(), c, "verify", map[string]string{"link": link, "account.url": base + "/account"})
}

func (h *Handler) customerVerify(w http.ResponseWriter, r *http.Request) {
	if !h.publicPost(w, r) {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	val, ok, err := h.c.KVTake(r.Context(), "cust:verify:"+stbHash(in.Token))
	id, _ := strconv.ParseInt(val, 10, 64)
	if err != nil || !ok || id == 0 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.token_invalid")
		return
	}
	t := true
	if _, err := h.st.UpdateCustomer(r.Context(), id, store.CustomerPatch{EmailVerified: &t}); err != nil {
		h.authError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) customerResend(w http.ResponseWriter, r *http.Request, s *session) {
	if s.Customer == nil || s.Customer.EmailVerified {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if n, err := h.c.Hit(r.Context(), "rl:verify:"+strconv.FormatInt(s.Customer.ID, 10), time.Hour); err == nil && n > 3 {
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.rate_limited")
		return
	}
	h.sendVerify(r, s.Customer)
	w.WriteHeader(http.StatusNoContent)
}

// customerForgot always answers the same (no hint whether the e-mail exists).
func (h *Handler) customerForgot(w http.ResponseWriter, r *http.Request) {
	if !h.publicPost(w, r) {
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	if !h.mailReady() {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.mail_not_configured")
		return
	}
	ip := httpx.ClientIP(r)
	if n, err := h.c.Hit(r.Context(), "rl:forgot:"+clientip.RateKey(ip), time.Hour); err == nil && n > 5 {
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.rate_limited")
		return
	}
	if c, err := h.st.CustomerByEmail(r.Context(), strings.TrimSpace(in.Email)); err == nil && c.Status == "active" {
		tok, base := newToken(), h.mailURL(r)
		if base == "" {
			h.log.Warn("log.customer_mail_failed", "email", c.Email, "error", errNoMailBase.Error())
		} else if err := h.c.KVSet(r.Context(), "cust:reset:"+stbHash(tok), resetValue(c), resetTTL); err == nil {
			link := base + "/account/reset?token=" + tok
			h.mailTemplate(r.Context(), c, "reset", map[string]string{"link": link, "account.url": base + "/account"})
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) customerReset(w http.ResponseWriter, r *http.Request) {
	if !h.publicPost(w, r) {
		return
	}
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	if !validCustomerPassword(in.Password) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.customer_password")
		return
	}
	val, ok, err := h.c.KVTake(r.Context(), "cust:reset:"+stbHash(in.Token))
	idStr, stamp, _ := strings.Cut(val, ":")
	id, _ := strconv.ParseInt(idStr, 10, 64)
	var c *store.Customer
	if err == nil && ok {
		c, err = h.st.CustomerByID(r.Context(), id)
	}
	if err == nil && ok {
		if stamp != "" {
			ok = resetValue(c) == val
		} else { // sent before 2.0.4: good until a password is set
			var set bool
			set, err = h.st.CustomerPasswordSet(r.Context(), id)
			ok = !set
		}
	}
	if err != nil || !ok {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.token_invalid")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	err = h.st.ResetCustomerPassword(r.Context(), id, c.PasswordHash, hash)
	if errors.Is(err, store.ErrNotFound) { // another link was quicker
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.token_invalid")
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var dummy struct {
	once sync.Once
	hash string
}

func dummyHash() string {
	dummy.once.Do(func() {
		b, _ := bcrypt.GenerateFromPassword([]byte(newToken()), bcrypt.DefaultCost)
		dummy.hash = string(b)
	})
	return dummy.hash
}

// customerName is the name a customer's failed sign-ins count under.
func customerName(email string) string {
	return "customer:" + strings.ToLower(strings.TrimSpace(email))
}

func (h *Handler) customerLogin(w http.ResponseWriter, r *http.Request, in credentials) {
	who := customerName(in.Email)
	if h.xc.LineLocked(r, who) { // as for a line: not looked at, not counted
		h.slowRefusal(w, r)
		return
	}
	c, err := h.st.CustomerByEmail(r.Context(), strings.TrimSpace(in.Email))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		h.authError(w, r, err)
		return
	}
	hash := dummyHash() // equal timing for unknown e-mails
	if c != nil {
		hash = c.PasswordHash
	}
	okPw := bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) == nil
	if c == nil || !okPw || c.Status != "active" {
		h.denied(w, r, who)
		return
	}
	if err := h.startSession(w, r, customerValue(c)); err != nil {
		h.authError(w, r, err)
		return
	}
	h.st.TouchCustomerLogin(r.Context(), c.ID)
	h.log.Info("log.customer_login", "email", c.Email, "ip", httpx.ClientIP(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"type": "customer"})
}

func (h *Handler) customerProfile(w http.ResponseWriter, r *http.Request, s *session) {
	if s.Customer == nil {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	var in struct {
		Name            *string `json:"name"`
		Lang            *string `json:"lang"`
		News            *bool   `json:"news"`
		CurrentPassword string  `json:"current_password"`
		NewPassword     string  `json:"new_password"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	if in.News != nil {
		if err := h.st.SetCustomerNews(r.Context(), s.Customer.ID, *in.News); err != nil {
			h.authError(w, r, err)
			return
		}
	}
	p := store.CustomerPatch{}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if utf8.RuneCountInString(n) > 100 {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", "name too long")
			return
		}
		p.Name = &n
	}
	if in.Lang != nil {
		l := h.b.Match(*in.Lang)
		if l == "" {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", "unsupported language")
			return
		}
		p.Lang = &l
	}
	if in.NewPassword != "" {
		if bcrypt.CompareHashAndPassword([]byte(s.Customer.PasswordHash), []byte(in.CurrentPassword)) != nil {
			h.failedLogin(r, customerName(s.Customer.Email))
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.current_password")
			return
		}
		if !validCustomerPassword(in.NewPassword) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.customer_password")
			return
		}
		hash, err := auth.HashPassword(in.NewPassword)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		p.PasswordHash = &hash
	}
	c, err := h.st.UpdateCustomer(r.Context(), s.Customer.ID, p)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if p.PasswordHash != nil { // other sessions end with the old password; this one goes on
		if err := h.startSession(w, r, customerValue(c)); err != nil {
			h.authError(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"email": c.Email, "name": c.Name, "lang": c.Lang, "email_verified": c.EmailVerified})
}

// SetAltcha protects the customer area's public forms.
func (h *Handler) SetAltcha(a *altcha.Service) { h.altcha = a }

func (h *Handler) form(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.altcha == nil {
			next(w, r)
			return
		}
		h.altcha.Require(next)(w, r)
	}
}

// recordReferral notes who invited a new customer: a valid code of another
// customer who did not sign up from the same address (no self-invites).
func (h *Handler) recordReferral(ctx context.Context, c *store.Customer, code, ip string) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" || h.bill == nil || !h.bill.Rewards(ctx).Enabled {
		return
	}
	inviter, err := h.st.CustomerByRefCode(ctx, code)
	if err != nil || inviter.ID == c.ID || (sameAddress(ip, inviter.SignupIP)) {
		return
	}
	_ = h.st.SetReferredBy(ctx, c.ID, inviter.ID)
}

// sameAddress: both signed up from the same public address (a self-invite);
// private and loopback addresses (one NAT, a dev panel) do not count.
func sameAddress(a, b string) bool {
	if a == "" || a != b {
		return false
	}
	ip := net.ParseIP(a)
	return ip != nil && !ip.IsLoopback() && !ip.IsPrivate()
}

// newsUnsubscribe: the token of the link is the key; no session, no CSRF
// header (mail programs post the one-click form themselves).
func (h *Handler) newsUnsubscribe(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	tok, nl := r.URL.Query().Get("t"), r.URL.Query().Get("n")
	if tok == "" {
		var in struct {
			Token      string `json:"token"`
			Newsletter string `json:"n"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in)
		tok, nl = in.Token, in.Newsletter
	}
	known, changed, err := h.st.UnsubscribeNews(r.Context(), tok)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if !known {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if id, err := strconv.ParseInt(nl, 10, 64); err == nil && id > 0 && changed { // once, however often the link is used
		h.st.NewsUnsubscribedFrom(r.Context(), id) // the newsletter's count
	}
	w.WriteHeader(http.StatusNoContent)
}
