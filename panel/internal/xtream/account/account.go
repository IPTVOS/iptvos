package account

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"

	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// Customer area (/account). Two ways in:
//
//   - a customer account (e-mail + password, see customers.go): it holds all
//     of the customer's lines – bought in the shop or added with their login;
//   - the login of one line (username + password, or for a MAG line the box's
//     MAC address and device code): that line only, e.g. for customers of
//     resellers.
//
// For each line the customer sees its status, access data, where it was used
// from and its payments. Lines of the operator are renewed with a payment
// (11Pay); lines of resellers are renewed by their reseller.
//
//	POST   /api/account/login             {email, password} | {username, password} | {mac, code}
//	POST   /api/account/logout
//	GET    /api/account/session           who is signed in, what is offered
//	GET    /api/account/lines             the lines (summaries)
//	POST   /api/account/lines             account: add a line {username, password} | {mac, code}
//	GET    /api/account/lines/{id}        status, expiry, connections, ban check, devices
//	DELETE /api/account/lines/{id}        account: take the line out of the account
//	GET    /api/account/lines/{id}/access    M3U / Xtream login or portal URL
//	GET    /api/account/lines/{id}/ips       where the line was used from
//	GET    /api/account/lines/{id}/packages  renewal offers (operator lines)
//	POST   /api/account/lines/{id}/renew     {package_id} -> order with checkout_url
//	GET    /api/account/lines/{id}/line-addons  the line's add-ons, and those it can buy to its end
//	POST   /api/account/lines/{id}/line-addons  {line_addon_ids} -> order (?quote=1: the price only)
//	GET    /api/account/orders            payments
//	GET    /api/account/orders/{ref}      one payment (checks 11Pay)
//	GET    /api/account/ipcheck           is the caller's IP blocked? (no sign-in)

const (
	accountCookie = "iptvos_account"
	accountTTL    = 12 * time.Hour
	// accountCookieAge: the session (idleTTL) ends the sign-in, not the cookie
	accountCookieAge = 30 * 24 * time.Hour
)

// SetBilling enables payments (customer area renewals and the shop).
func (h *Handler) SetBilling(b *billing.Service) { h.bill = b }

// SetMailer sends customer account e-mails (verification, password reset).
func (h *Handler) SetMailer(m *mailer.Mailer) { h.mail = m }

func (h *Handler) mailReady() bool { return h.mail != nil && h.mail.Enabled() }

func (h *Handler) registerAccount(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/account/login", h.loginOpen(h.form(h.accountLogin)))
	mux.HandleFunc("POST /api/account/logout", h.accountLogout)
	mux.HandleFunc("GET /api/account/ipcheck", h.accountIPCheck)
	mux.HandleFunc("GET /api/account/session", h.account(h.accountSession))
	mux.HandleFunc("GET /api/account/rewards", h.account(h.accountRewards))
	mux.HandleFunc("POST /api/account/touch", h.account(h.accountTouch))
	mux.HandleFunc("GET /api/account/lines", h.account(h.accountLines))
	mux.HandleFunc("POST /api/account/lines", h.account(h.accountAddLine))
	mux.HandleFunc("GET /api/account/lines/{id}", h.accountLine(h.accountMe))
	mux.HandleFunc("DELETE /api/account/lines/{id}", h.accountLine(h.accountRemoveLine))
	mux.HandleFunc("GET /api/account/lines/{id}/access", h.accountLine(h.accountAccess))
	mux.HandleFunc("GET /api/account/lines/{id}/ips", h.accountLine(h.accountIPs))
	mux.HandleFunc("GET /api/account/lines/{id}/packages", h.accountLine(h.accountPackages))
	mux.HandleFunc("POST /api/account/lines/{id}/renew", h.accountLine(h.accountRenew))
	mux.HandleFunc("GET /api/account/lines/{id}/line-addons", h.accountLine(h.accountLineAddons))
	mux.HandleFunc("POST /api/account/lines/{id}/line-addons", h.accountLine(h.accountBuyLineAddons))
	mux.HandleFunc("GET /api/account/orders", h.account(h.accountOrders))
	mux.HandleFunc("POST /api/account/quote", h.account(h.accountQuote))
	mux.HandleFunc("GET /api/account/orders/{ref}", h.account(h.accountOrder))
	mux.HandleFunc("POST /api/account/orders/{ref}/cancel", h.account(h.accountCancelOrder))
	h.registerCustomers(mux)
	h.registerTickets(mux)
}

// session is who is signed in to the customer area.
type session struct {
	Customer *store.Customer // customer account …
	Line     *store.User     // … or the login of one line

	// By is the panel account that opened the customer area as this customer
	// ("view as customer"); such a session only looks, it changes nothing.
	By string
	// NoPasswords: that panel account may not read line passwords. The
	// session gets no password, no link or address that carries a login and
	// no reference that opens one (hidden()).
	NoPasswords bool
}

func accountKey(tok string) string   { return "acc:s:" + stbHash(tok) }
func accountByKey(tok string) string { return "acc:by:" + stbHash(tok) }

// noPasswordsMark ends the value of accountByKey for a session without
// passwords (a user name holds no tab).
const noPasswordsMark = "\tno-passwords"

// pwStamp ties a session to the password it was signed in with.
func pwStamp(hash string) string { return stbHash(hash)[:12] }

func (s *session) passwordHash() string {
	if s.Customer != nil {
		return s.Customer.PasswordHash
	}
	return s.Line.PasswordHash
}

// customerValue / lineValue are session values ("c:<id>:<stamp>", "l:<id>:<stamp>").
func customerValue(c *store.Customer) string {
	return "c:" + strconv.FormatInt(c.ID, 10) + ":" + pwStamp(c.PasswordHash)
}

func lineValue(u *store.User) string {
	return "l:" + strconv.FormatInt(u.ID, 10) + ":" + pwStamp(u.PasswordHash)
}

// viewAsTTL: a look from the panel, not a working session.
const viewAsTTL = time.Hour

// OpenAs signs the caller's browser in to the customer area as a customer
// ("c:<id>") or a line ("l:<id>") for the panel account by: view only, an
// hour; noPasswords: without anything that signs in to a line.
func (h *Handler) OpenAs(w http.ResponseWriter, r *http.Request, value, by string, noPasswords bool) error {
	kind, idStr, _ := strings.Cut(value, ":")
	id, _ := strconv.ParseInt(idStr, 10, 64)
	switch kind {
	case "c":
		c, err := h.st.CustomerByID(r.Context(), id)
		if err != nil {
			return err
		}
		value = customerValue(c)
	case "l":
		u, err := h.auth.UserByID(r.Context(), id)
		if err != nil {
			return err
		}
		value = lineValue(u)
	}
	tok, err := h.newSession(r.Context(), value, viewAsTTL)
	if err != nil {
		return err
	}
	if noPasswords {
		by += noPasswordsMark
	}
	if err := h.c.KVSet(r.Context(), accountByKey(tok), by, viewAsTTL); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: accountCookie, Value: tok, Path: "/", HttpOnly: true,
		Secure: httpx.Scheme(r) == "https", SameSite: http.SameSiteLaxMode, MaxAge: int(viewAsTTL.Seconds())})
	return nil
}

// csrfOK: state-changing requests must carry X-Requested-With: iptvos (the
// session cookie is SameSite=Lax on top).
func csrfOK(r *http.Request) bool { return r.Header.Get("X-Requested-With") == "iptvos" }

// session resolves the session cookie (nil = not signed in).
func (h *Handler) session(r *http.Request) (*session, error) {
	c, err := r.Cookie(accountCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	ctx := r.Context()
	val, ok, err := h.c.KVGet(ctx, accountKey(c.Value))
	if err != nil || !ok {
		return nil, err
	}
	kind, rest, _ := strings.Cut(val, ":")
	idStr, stamp, stamped := strings.Cut(rest, ":")
	id, _ := strconv.ParseInt(idStr, 10, 64)
	s := &session{}
	switch kind {
	case "c":
		cu, err := h.st.CustomerByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && cu.Status != "active") {
			_ = h.c.KVDel(ctx, accountKey(c.Value))
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		s.Customer = cu
	case "l":
		u, err := h.auth.UserByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			_ = h.c.KVDel(ctx, accountKey(c.Value))
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		s.Line = u
	default:
		return nil, nil
	}
	// A changed password ends every session signed in with the old one.
	if stamped && stamp != pwStamp(s.passwordHash()) {
		_ = h.c.KVDel(ctx, accountKey(c.Value), accountByKey(c.Value))
		return nil, nil
	}
	if by, ok, _ := h.c.KVGet(ctx, accountByKey(c.Value)); ok {
		s.By, s.NoPasswords = strings.CutSuffix(by, noPasswordsMark) // fixed lifetime: not extended
		return s, nil
	}
	// The storefront closed its customer area (PanelLogin off): the session ends.
	if _, closed := h.loginClosed(ctx, s.Line); closed {
		_ = h.c.KVDel(ctx, accountKey(c.Value))
		return nil, nil
	}
	if adminauth.Activity(r) { // background refreshes do not keep the session alive
		_ = h.c.KVExpire(ctx, accountKey(c.Value), h.idleTTL())
	}
	return s, nil
}

// account wraps an endpoint that needs a signed-in customer.
func (h *Handler) account(next func(http.ResponseWriter, *http.Request, *session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && !csrfOK(r) {
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
			return
		}
		s, err := h.session(r)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		if s == nil {
			httpx.Error(w, r, h.b, http.StatusUnauthorized, "error.unauthorized")
			return
		}
		if s.By != "" && r.Method != http.MethodGet { // payments, tickets, profile stay the customer's
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.view_only")
			return
		}
		lang := ""
		if s.Customer != nil {
			lang = s.Customer.Lang
		} else {
			lang = s.Line.LangPreference
		}
		r = r.WithContext(i18n.WithLang(r.Context(), h.b.ForRequest(r, lang)))
		next(w, r, s)
	}
}

// accountLine wraps an endpoint for one line of the session ({id}).
func (h *Handler) accountLine(next func(http.ResponseWriter, *http.Request, *session, *store.User)) http.HandlerFunc {
	return h.account(func(w http.ResponseWriter, r *http.Request, s *session) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var u *store.User
		if s.Line != nil {
			if s.Line.ID == id {
				u = s.Line
			}
		} else if l, err := h.auth.UserByID(r.Context(), id); err == nil && l.CustomerID != nil && *l.CustomerID == s.Customer.ID {
			u = l
		}
		if u == nil {
			httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
			return
		}
		next(w, r, s, u)
	})
}

// idleTTL is how long a customer session lives without activity.
func (h *Handler) idleTTL() time.Duration {
	if m := h.set.Get().CustomerIdleTimeoutMin; m > 0 {
		return time.Duration(m) * time.Minute
	}
	return accountTTL
}

// accountTouch: the customer is active (the session was extended in session()).
func (h *Handler) accountTouch(w http.ResponseWriter, r *http.Request, s *session) {
	httpx.JSON(w, http.StatusOK, h.idleState(r, s))
}

// idleState tells the page when the session ends without activity (seconds,
// timeout 0 = none; panel views have a fixed hour).
func (h *Handler) idleState(r *http.Request, s *session) map[string]int {
	out := map[string]int{"timeout": 0, "remaining": 0}
	c, err := r.Cookie(accountCookie)
	if s.By != "" || h.set.Get().CustomerIdleTimeoutMin <= 0 || err != nil {
		return out
	}
	out["timeout"] = int(h.idleTTL().Seconds())
	out["remaining"] = int(h.c.KVTTL(r.Context(), accountKey(c.Value)).Seconds())
	return out
}

// newSession stores a customer area session and returns its token.
func (h *Handler) newSession(ctx context.Context, value string, ttl time.Duration) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := base64.RawURLEncoding.EncodeToString(buf)
	return tok, h.c.KVSet(ctx, accountKey(tok), value, ttl)
}

// startSession signs in and sets the cookie (value "c:<id>" or "l:<id>").
func (h *Handler) startSession(w http.ResponseWriter, r *http.Request, value string) error {
	tok, err := h.newSession(r.Context(), value, h.idleTTL())
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: accountCookie, Value: tok, Path: "/", HttpOnly: true,
		Secure: httpx.Scheme(r) == "https", SameSite: http.SameSiteLaxMode, MaxAge: int(accountCookieAge.Seconds())})
	return nil
}

// denied answers a failed sign-in: counted towards the IP ban, slow, uniform.
func (h *Handler) denied(w http.ResponseWriter, r *http.Request, who string) {
	h.failedLogin(r, who)
	h.slowRefusal(w, r)
}

// slowRefusal is the answer to a failed sign-in, the same whatever was wrong.
func (h *Handler) slowRefusal(w http.ResponseWriter, r *http.Request) {
	select {
	case <-time.After(700 * time.Millisecond):
	case <-r.Context().Done():
		return
	}
	httpx.Error(w, r, h.b, http.StatusUnauthorized, "error.account_login")
}

type credentials struct {
	Email    string `json:"email"`
	Username string `json:"username"`
	Password string `json:"password"`
	MAC      string `json:"mac"`
	Code     string `json:"code"`
}

// errLineLocked: too many wrong passwords for this line lately, from anywhere.
// The password was not looked at, so the attempt does not count (as in
// player_api.php): else a customer with the right one would end up banned.
var errLineLocked = errors.New("line locked")

// lineByLogin checks the login of a line (nil = wrong, errLineLocked).
// Disabled, banned or expired lines pass: the customer sees why and can renew.
func (h *Handler) lineByLogin(r *http.Request, in credentials) (*store.User, error) {
	if in.MAC != "" {
		return h.accountByDevice(r, xtream.NormalizeMAC(in.MAC), strings.TrimSpace(in.Code)), nil
	}
	if lockedLogin(in, func(name string) bool { return h.xc.LineLocked(r, name) }) {
		return nil, errLineLocked
	}
	u, err := h.auth.AuthenticateFrom(r.Context(), strings.TrimSpace(in.Username), in.Password, httpx.ClientIP(r))
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrMissingCredentials):
		return nil, nil
	case err != nil && !auth.IsClientError(err):
		return nil, err
	}
	if u != nil && u.Kind == "mag" { // MAG lines: MAC + portal key
		return nil, nil
	}
	return u, nil
}

// lockedLogin: a line login (not MAC) whose username is locked out.
func lockedLogin(in credentials, locked func(username string) bool) bool {
	name := strings.TrimSpace(in.Username)
	return in.MAC == "" && name != "" && locked(name)
}

// lineLogin is the name a failed line login counts under: the one lockedLogin
// asks for, or the box (as its portal counts it).
func lineLogin(in credentials) string {
	if in.MAC != "" {
		return "mac:" + xtream.NormalizeMAC(in.MAC)
	}
	return strings.TrimSpace(in.Username)
}

func (h *Handler) accountLogin(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	if !csrfOK(r) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	var in credentials
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return
	}
	if in.Email != "" {
		h.customerLogin(w, r, in)
		return
	}
	u, err := h.lineByLogin(r, in)
	if errors.Is(err, errLineLocked) {
		h.slowRefusal(w, r)
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if u == nil {
		h.denied(w, r, lineLogin(in))
		return
	}
	if url, closed := h.loginClosed(r.Context(), u); closed { // the line's storefront closed it
		h.refuseLogin(w, r, url)
		return
	}
	if err := h.startSession(w, r, lineValue(u)); err != nil {
		h.authError(w, r, err)
		return
	}
	h.log.Info("log.account_login", "user", u.Username, "ip", httpx.ClientIP(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"type": "line"})
}

// portalKeyTries: wrong portal keys per device and 30 minutes.
const portalKeyTries = 5

// accountByDevice checks a MAG customer's MAC + portal key (the token of
// the line's portal URL, the one secret a MAG customer has).
func (h *Handler) accountByDevice(r *http.Request, mac, key string) *store.User {
	if mac == "" || !store.ValidPortalToken(key) {
		return nil
	}
	ctx := r.Context()
	dev, err := h.st.DeviceByMAC(ctx, mac)
	if err != nil {
		return nil
	}
	tries := "stb:key:" + strconv.FormatInt(dev.ID, 10)
	if n, err := h.c.Hit(ctx, tries, 30*time.Minute); err != nil || n > portalKeyTries {
		return nil
	}
	u, err := h.st.UserByID(ctx, dev.UserID)
	if err != nil || u.Kind != "mag" || u.PortalToken == "" {
		return nil
	}
	if subtle.ConstantTimeCompare([]byte(key), []byte(u.PortalToken)) != 1 {
		return nil
	}
	_ = h.c.KVDel(ctx, tries) // only wrong keys count
	return u
}

func (h *Handler) accountLogout(w http.ResponseWriter, r *http.Request) {
	if !csrfOK(r) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	if c, err := r.Cookie(accountCookie); err == nil && c.Value != "" {
		_ = h.c.KVDel(r.Context(), accountKey(c.Value), accountByKey(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: accountCookie, Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

// ipCheck tells whether an IP is blocked and for how long.
func (h *Handler) ipCheck(r *http.Request) map[string]any {
	ip := httpx.ClientIP(r)
	out := map[string]any{"ip": ip, "banned": false, "blocked": h.set.Blocked(r.Context(), ip) && !h.c.IPBanned(r.Context(), ip)}
	if ttl, ok := h.c.BanTTL(r.Context(), ip); ok {
		out["banned"], out["ban_expires_in"] = true, int(ttl.Seconds())
	}
	return out
}

func (h *Handler) accountIPCheck(w http.ResponseWriter, r *http.Request) {
	if n, err := h.c.Hit(r.Context(), "rl:ipcheck:"+clientip.RateKey(httpx.ClientIP(r)), time.Minute); err == nil && n > 30 {
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.rate_limited")
		return
	}
	httpx.JSON(w, http.StatusOK, h.ipCheck(r))
}

// offer is what the customer area and the shop offer right now.
func (h *Handler) offer(ctx context.Context) billing.Offer {
	if h.bill == nil {
		return billing.Offer{Currency: "EUR"}
	}
	return h.bill.OfferIn(ctx, storefront.From(ctx))
}

func (h *Handler) accountSession(w http.ResponseWriter, r *http.Request, s *session) {
	off := h.offer(r.Context())
	out := map[string]any{"server_name": h.serverName(), "offer": off, "mail": h.mailReady()}
	if s.Customer != nil {
		c := s.Customer
		out["type"] = "customer"
		out["customer"] = map[string]any{"id": c.ID, "email": c.Email, "name": c.Name, "lang": c.Lang,
			"email_verified": c.EmailVerified, "created_at": c.CreatedAt, "trial_used": c.TrialAt != nil, "news": c.News}
		if h.bill != nil {
			out["rewards"] = h.bill.RewardsOf(r.Context(), c)
		}
	} else {
		out["type"], out["line_id"] = "line", s.Line.ID
	}
	if s.By != "" {
		out["viewed_by"] = s.By
	}
	out["idle"] = h.idleState(r, s)
	httpx.JSON(w, http.StatusOK, out)
}

// lineState is the status a customer sees (expiry counts as a status).
func lineState(u *store.User) string {
	if u.Status != "active" {
		return u.Status
	}
	if u.ExpDate != nil && time.Now().After(*u.ExpDate) {
		return "expired"
	}
	// The provider's unlimited plan is not paid: the line does not play.
	if u.OwnerID != nil && auth.SuspendedOwner != nil && auth.SuspendedOwner(*u.OwnerID) {
		return "paused"
	}
	return "active"
}

// lineSummary is a line in the customer's list.
func (h *Handler) lineSummary(ctx context.Context, u *store.User) map[string]any {
	out := map[string]any{"id": u.ID, "username": u.Username, "kind": u.Kind, "status": lineState(u),
		"exp_date": u.PlayableUntil(), "max_connections": u.MaxConnections, "extra_connections": u.ExtraConnections, "is_trial": u.IsTrial, "package": nil}
	if u.PackageID != nil {
		if p, err := h.st.PackageByID(ctx, *u.PackageID); err == nil {
			out["package"] = p.Name
		}
	}
	if u.RestreamPackageID != nil {
		if p, err := h.st.RestreamPackageByID(ctx, *u.RestreamPackageID); err == nil {
			out["package"] = p.Name
		}
	}
	if u.Kind == "mag" {
		if list, err := h.st.LineDevices(ctx, u.ID); err == nil && len(list) > 0 {
			out["mac"] = list[0].MAC
		}
	}
	return out
}

func (h *Handler) accountLines(w http.ResponseWriter, r *http.Request, s *session) {
	ctx := r.Context()
	lines := []store.User{}
	if s.Line != nil {
		lines = append(lines, *s.Line)
	} else {
		var err error
		if lines, err = h.st.CustomerLines(ctx, s.Customer.ID); err != nil {
			h.authError(w, r, err)
			return
		}
	}
	out := make([]map[string]any, len(lines))
	for i := range lines {
		out[i] = h.lineSummary(ctx, &lines[i])
	}
	httpx.JSON(w, http.StatusOK, out)
}

// accountAddLine: a customer adds an existing line to the account by its login.
func (h *Handler) accountAddLine(w http.ResponseWriter, r *http.Request, s *session) {
	if s.Customer == nil {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	if !h.gate(w, r) {
		return
	}
	var in credentials
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return
	}
	u, err := h.lineByLogin(r, in)
	if errors.Is(err, errLineLocked) {
		h.slowRefusal(w, r)
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if u == nil {
		h.denied(w, r, lineLogin(in))
		return
	}
	if err := h.st.SetLineCustomer(r.Context(), u.ID, &s.Customer.ID); err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.line_other_account")
			return
		}
		h.authError(w, r, err)
		return
	}
	_ = h.c.DropUser(r.Context(), u)
	h.log.Info("log.customer_line_added", "customer", s.Customer.Email, "user", u.Username)
	httpx.JSON(w, http.StatusOK, h.lineSummary(r.Context(), u))
}

func (h *Handler) accountRemoveLine(w http.ResponseWriter, r *http.Request, s *session, u *store.User) {
	if s.Customer == nil {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	if err := h.st.SetLineCustomer(r.Context(), u.ID, nil); err != nil {
		h.authError(w, r, err)
		return
	}
	_ = h.c.DropUser(r.Context(), u)
	w.WriteHeader(http.StatusNoContent)
}

// vodListing: how the line's players list a title that is there in several
// languages, "work" (once) or "each"; the content language counts for the
// first only, so the page offers it there.
func (h *Handler) vodListing(u *store.User) string {
	mode := u.VODListing
	if mode == "" {
		mode = h.set.Get().VODListing
	}
	if mode != "work" {
		return "each"
	}
	return mode
}

func (h *Handler) accountMe(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	ctx := r.Context()
	out := h.lineSummary(ctx, u)
	off := h.offer(ctx)
	if h.bill != nil {
		off = h.bill.OfferForLine(ctx, u) // a reseller's line: its reseller's storefront
		// how its renewal is paid; the reward balance is the operator's
		out["pay"] = map[string]bool{"pay11": off.Pay11, "manual": off.Manual, "coupons": off.CouponsActive && u.Kind != "restream", "rewards": u.OwnerID == nil}
	}
	for k, v := range map[string]any{
		"created_at": u.CreatedAt, "active_connections": h.auth.ActiveConnections(ctx, u.ID),
		"lang": u.LangPreference, "vod_language": u.VODLanguage, "vod_listing": h.vodListing(u), "allowed_countries": nonNilStrings(u.AllowedCountries),
		"ip_restricted": len(u.AllowedIPs) > 0, "ip": h.ipCheck(r), "server_name": h.serverName(),
		"currency": off.Currency, "can_renew": h.canRenew(ctx, u) && ((u.Kind != "restream" && off.RenewEnabled) || (u.Kind == "restream" && off.Restream)),
	} {
		out[k] = v
	}
	if h.bill != nil && h.bill.LineBilledExternally(ctx, u) {
		// another shop bills the line: managed there (never its external_ref)
		out["billed_externally"] = true
		if url := h.bill.RenewURLFor(ctx, u); url != "" {
			out["renew_url"] = url
		}
	}
	if u.Kind == "restream" {
		out["allowed_ips"] = nonNilStrings(u.AllowedIPs) // the customer's servers (self service)
	} else {
		out["age_lock"] = ageLockOf(u)
	}
	if u.Kind == "mag" {
		devs := []map[string]any{}
		if list, err := h.st.LineDevices(ctx, u.ID); err == nil {
			for _, d := range list {
				devs = append(devs, map[string]any{"mac": d.MAC, "model": d.Model, "bound": d.BoundAt != nil,
					"last_seen_at": d.LastSeenAt, "last_ip": d.LastIP})
			}
		}
		out["devices"] = devs
	}
	httpx.JSON(w, http.StatusOK, out)
}

func nonNilStrings(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// customerBase is the panel address of the line's customers: the owner's
// DNS for lines of resellers, else the panel's public URL.
func (h *Handler) customerBase(r *http.Request, u *store.User) string {
	if u.OwnerID != nil {
		if dns, err := h.st.EffectiveDNS(r.Context(), *u.OwnerID); err == nil && dns != "" {
			return strings.TrimRight(dns, "/")
		}
	}
	if h.doms != nil {
		if l := h.doms.LoginURL(); l != "" {
			return l
		}
	}
	return h.panelURL(r)
}

// panelURL is the public panel address for the signed-in customer's own access data.
func (h *Handler) panelURL(r *http.Request) string {
	if h.cfg.PublicURL != "" {
		return h.cfg.PublicURL
	}
	return httpx.Scheme(r) + "://" + r.Host
}

// errNoMailBase: no trusted address for e-mail links (see linkbase).
var errNoMailBase = errors.New("no trusted panel address for e-mail links: set PUBLIC_URL")

// mailURL is the address for links in e-mails sent on a request anyone can
// make (reset, verification): never just the client's Host header, and no
// reseller domain either – a customer account belongs to no reseller, so a
// reseller's Host could send another customer's reset link to that reseller.
func (h *Handler) mailURL(r *http.Request) string {
	return h.customerMailBase(r.Context(), httpx.Scheme(r)+"://"+r.Host)
}

func (h *Handler) customerMailBase(ctx context.Context, requestBase string) string {
	if h.cfg.PublicURL != "" {
		return h.cfg.PublicURL
	}
	for i, base := range []string{requestBase, h.set.Get().PanelURL} {
		u, err := url.Parse(base)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		if h.brands != nil && h.brands.Domain(ctx, u.Hostname()) {
			continue
		}
		if h.doms != nil && h.doms.OperatorPanel(u.Hostname()) {
			return u.Scheme + "://" + u.Host
		}
		if i == 1 && (h.doms == nil || !h.doms.Reserved(u.Hostname())) {
			return u.Scheme + "://" + u.Host
		}
	}
	return ""
}

func (h *Handler) accountAccess(w http.ResponseWriter, r *http.Request, s *session, u *store.User) {
	if h.bill == nil {
		http.NotFound(w, r)
		return
	}
	a, err := h.bill.Access(r.Context(), u, h.customerBase(r, u))
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if s.NoPasswords {
		a.WithoutLogin()
	}
	httpx.JSON(w, http.StatusOK, a)
}

func (h *Handler) accountIPs(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	list, err := h.st.LineIPs(r.Context(), u.ID, 100)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// shopPackageView is a package as customers see it.
type shopPackageView struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	DurationDays   int    `json:"duration_days"`
	MaxConnections int    `json:"max_connections"`
	PriceCents     int    `json:"price_cents"`
	ExtraConnCents int    `json:"extra_conn_cents,omitempty"`
	ExtraConnMax   int    `json:"extra_conn_max,omitempty"`
	// Months: a line package's period (one entry per period sold); Periods:
	// a restream package's periods with their prices.
	Months  int            `json:"months,omitempty"`
	Periods []store.Period `json:"periods,omitempty"`
}

// restreamPackages are the restream packages on sale (price per month).
func (h *Handler) restreamPackages(ctx context.Context, f *store.Storefront) []shopPackageView {
	out := []shopPackageView{}
	list, err := h.restreamIn(ctx, f)
	if err != nil {
		return out
	}
	for _, p := range list {
		if p.TrialDays > 0 {
			continue // trials are bought once, never renewed
		}
		out = append(out, shopPackageView{ID: p.ID, Name: p.Name, MaxConnections: p.MaxConnections, PriceCents: p.PriceCents, Periods: p.Periods})
	}
	return out
}

// canRenew: the line is renewed through payments (see billing.CanRenewLine).
func (h *Handler) canRenew(ctx context.Context, u *store.User) bool {
	if h.bill == nil {
		return billing.CanRenew(u)
	}
	return h.bill.CanRenewLine(ctx, u)
}

// linePackages are the packages a line can be renewed with: those of the
// storefront its owner sells in, at that storefront's prices.
func (h *Handler) linePackages(r *http.Request, u *store.User) []shopPackageView {
	out := []shopPackageView{}
	list, err := h.bill.PackagesForLine(r.Context(), u)
	if err != nil {
		return out
	}
	for _, p := range store.ExpandPeriods(list) {
		if p.FirstOnly {
			continue // a welcome package is not for renewals
		}
		if (u.PackageID == nil || *u.PackageID != p.ID) && !p.AllowsKind(u.Kind) {
			continue // another package, for the other kind of line only
		}
		if u.Kind == "mag" {
			p.ExtraConnMax = 0 // one box, one connection
		}
		out = append(out, shopPackageView{ID: p.ID, Name: p.Name, DurationDays: p.DurationDays, MaxConnections: p.MaxConnections, PriceCents: p.PriceCents,
			ExtraConnCents: p.ExtraConnCents, ExtraConnMax: p.ExtraConnMax, Months: p.Months})
	}
	return out
}

func (h *Handler) shopPackages(r *http.Request) []shopPackageView {
	out := []shopPackageView{}
	list, err := h.packagesIn(r)
	if err != nil {
		return out
	}
	for _, p := range store.ExpandPeriods(list) {
		if p.FirstOnly {
			continue // a welcome package is not for renewals
		}
		out = append(out, shopPackageView{ID: p.ID, Name: p.Name, DurationDays: p.DurationDays, MaxConnections: p.MaxConnections, PriceCents: p.PriceCents,
			ExtraConnCents: p.ExtraConnCents, ExtraConnMax: p.ExtraConnMax, Months: p.Months})
	}
	return out
}

func (h *Handler) accountPackages(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	if u.Kind == "restream" {
		// Restream lines renew with a restream package, 1-6 months.
		if h.bill == nil || !h.bill.OfferForLine(r.Context(), u).Restream || !h.bill.CanRenewLine(r.Context(), u) {
			httpx.JSON(w, http.StatusOK, []shopPackageView{})
			return
		}
		httpx.JSON(w, http.StatusOK, h.restreamPackages(r.Context(), h.bill.FrontOfLine(r.Context(), u)))
		return
	}
	if h.bill == nil || !h.bill.OfferForLine(r.Context(), u).RenewEnabled || !h.canRenew(r.Context(), u) {
		httpx.JSON(w, http.StatusOK, []shopPackageView{})
		return
	}
	httpx.JSON(w, http.StatusOK, h.linePackages(r, u))
}

func (h *Handler) accountRenew(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	if h.bill == nil {
		http.NotFound(w, r)
		return
	}
	in, ok := h.checkoutRequest(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("quote") == "1" {
		in.Coupon = h.couponOf(r, in.Coupon)
		p, err := h.bill.Quote(r.Context(), nil, u, in.CheckoutRequest)
		if err != nil {
			h.bill.Fail(w, r, err)
			return
		}
		h.couponAnswer(r, in.Coupon, p.CouponValid)
		httpx.JSON(w, http.StatusOK, p)
		return
	}
	o, err := h.bill.Renew(r.Context(), u, in.CheckoutRequest, billing.Pay{Coupon: in.Coupon, Method: in.Method, UseRewards: in.UseRewards}, billing.Base(r), httpx.ClientIP(r))
	if err != nil {
		h.bill.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, orderView(o))
}

// accountLineAddons: the add-ons a line has (each included until a day) and
// those its shop sells for it, priced to the line's end. A line that buys
// nothing here still sees what it has.
func (h *Handler) accountLineAddons(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	if h.bill == nil {
		httpx.JSON(w, http.StatusOK, billing.LineAddonsView{Has: []billing.LineAddonHas{}, Offers: []billing.LineAddonOffer{}})
		return
	}
	v, err := h.bill.LineAddons(r.Context(), u)
	if err != nil {
		h.bill.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

// accountBuyLineAddons opens the order for add-ons of a line (?quote=1: its
// price only).
func (h *Handler) accountBuyLineAddons(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	if h.bill == nil {
		http.NotFound(w, r)
		return
	}
	var in struct {
		IDs        []int  `json:"line_addon_ids"`
		Method     string `json:"method"`
		UseRewards bool   `json:"use_rewards"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return
	}
	if r.URL.Query().Get("quote") == "1" {
		p, err := h.bill.QuoteLineAddons(r.Context(), u, in.IDs, in.UseRewards)
		if err != nil {
			h.bill.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, p)
		return
	}
	o, err := h.bill.OrderLineAddons(r.Context(), u, in.IDs, billing.Pay{Method: in.Method, UseRewards: in.UseRewards}, billing.Base(r), httpx.ClientIP(r))
	if err != nil {
		h.bill.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, orderView(o))
}

// orderView is an order as its buyer sees it.
func orderView(o *store.Order) map[string]any {
	pay := o.CheckoutURL
	if o.Method == "btcpay" {
		pay = "" // from before 2.0.2: the panel would not see the payment
	}
	return map[string]any{
		"ref": o.Ref, "kind": o.Kind, "status": o.Status, "invoice_status": o.InvoiceStatus, "description": o.Description,
		"amount_cents": o.AmountCents, "currency": o.Currency, "checkout_url": pay, "user_id": o.UserID,
		"created_at": o.CreatedAt, "paid_at": o.PaidAt, "days": o.Days, "months": o.Months, "username": o.Username,
		"method": o.Method, "discount_cents": o.DiscountCents, "coupon_code": o.CouponCode,
	}
}

// ownsOrder: an account sees its orders and those of its lines; a line login
// those of the line.
func (s *session) ownsOrder(o *store.Order) bool {
	if s.Customer != nil {
		return o.CustomerID != nil && *o.CustomerID == s.Customer.ID
	}
	return o.UserID != nil && *o.UserID == s.Line.ID
}

func (h *Handler) accountOrders(w http.ResponseWriter, r *http.Request, s *session) {
	f := store.OrderFilter{Limit: 100}
	if s.Customer != nil {
		f.CustomerID = &s.Customer.ID
	} else {
		f.UserID = &s.Line.ID
	}
	list, err := h.st.ListOrders(r.Context(), f)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	out := make([]map[string]any, len(list))
	for i := range list {
		if s.NoPasswords {
			list[i] = list[i].WithoutAccess()
		}
		out[i] = h.payable(r.Context(), &list[i], orderView(&list[i]))
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) accountOrder(w http.ResponseWriter, r *http.Request, s *session) {
	o, err := h.st.OrderByRef(r.Context(), r.PathValue("ref"))
	if err != nil || !s.ownsOrder(o) {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if h.bill != nil {
		o = h.bill.CheckOrder(r.Context(), o)
	}
	if s.NoPasswords {
		short := o.WithoutAccess()
		o = &short
	}
	out := orderView(o)
	if o.Method == "manual" && o.Status == "pending" && h.bill != nil {
		out["manual_info"] = h.bill.ManualInfoOf(r.Context(), o)
	}
	httpx.JSON(w, http.StatusOK, h.payable(r.Context(), o, out))
}

// accountCancelOrder: the customer closes its own unpaid manual order.
func (h *Handler) accountCancelOrder(w http.ResponseWriter, r *http.Request, s *session) {
	o, err := h.st.OrderByRef(r.Context(), r.PathValue("ref"))
	if err != nil || !s.ownsOrder(o) || h.bill == nil {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if err := h.bill.CancelOwn(r.Context(), o); err != nil {
		if errors.Is(err, billing.ErrNotOffered) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.order_not_cancellable")
			return
		}
		h.bill.Fail(w, r, err)
		return
	}
	h.log.Info("log.order_cancelled", "order", o.Ref[:8])
	w.WriteHeader(http.StatusNoContent)
}

// accountQuote prices a renewal or a shop package with a coupon:
// {code, scope: renew | shop, package_id}.
func (h *Handler) accountQuote(w http.ResponseWriter, r *http.Request, s *session) {
	if h.bill == nil {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Code      string `json:"code"`
		Scope     string `json:"scope"`
		PackageID int    `json:"package_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || (in.Scope != "renew" && in.Scope != "shop") {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	if h.moneyRefused(r.Context(), s) {
		h.bill.Fail(w, r, billing.ErrBilledExternally)
		return
	}
	buyer := store.Order{}
	if s.Customer != nil {
		buyer.CustomerID = &s.Customer.ID
	} else {
		buyer.UserID = &s.Line.ID
	}
	code := h.couponOf(r, in.Code)
	q := h.bill.QuoteCoupon(r.Context(), code, in.Scope, in.PackageID, buyer)
	h.couponAnswer(r, code, q.Valid)
	httpx.JSON(w, http.StatusOK, q)
}

// accountRewards: the customer's balance, what they earned, the log (the
// friends' addresses masked).
func (h *Handler) accountRewards(w http.ResponseWriter, r *http.Request, s *session) {
	if s.Customer == nil || h.bill == nil {
		http.NotFound(w, r)
		return
	}
	st, err := h.st.RewardStats(r.Context(), s.Customer.ID)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	log, err := h.st.RewardLog(r.Context(), s.Customer.ID, 50)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	for i := range log {
		log[i].OtherMail = maskMail(log[i].OtherMail)
		if s.NoPasswords { // the order's number, not what opens its page
			log[i].OrderRef = log[i].OrderRef[:min(store.OrderRefShown, len(log[i].OrderRef))]
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"stats": st, "log": log, "rewards": h.bill.RewardsOf(r.Context(), s.Customer)})
}

// maskMail: j***@example.com.
func maskMail(m string) string {
	at := strings.Index(m, "@")
	if at < 1 {
		return ""
	}
	_, n := utf8.DecodeRuneInString(m)
	return m[:n] + "***" + m[at:]
}
