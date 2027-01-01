package adminauth

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Personal API keys (Authorization: Bearer ipk_…). A key acts as its account:
// same role, same reseller scope, same credits. Keys are managed only from a
// browser session, never with a key.
//
//	GET    /api/auth/api-keys        list own keys
//	POST   /api/auth/api-keys        {name, scopes, allowed_ips, expires_days?} -> {key: "ipk_…"} (shown once);
//	                                 {read_only} without scopes still works (read or full scopes)
//	PATCH  /api/auth/api-keys/{id}   {scopes, allowed_ips, expires_days?}
//	DELETE /api/auth/api-keys/{id}   revoke
//
// A key works only while the API is allowed for its account: resellers need
// the panel setting "Resellers may use the API" and the permission "api" on
// their own account and every account above (APIAllowedChain). A key with an IP
// allow-list answers 403 to other addresses; the refusal is audited.

const (
	apiKeyPrefix   = "ipk_"
	apiKeyPerMin   = 300 // requests per key and minute
	maxKeysPerUser = 20
	touchEvery     = time.Minute
)

func (s *Service) registerAPIKeys(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/api-keys", s.protectSelf(s.selfOnly(s.listAPIKeys)))
	mux.HandleFunc("POST /api/auth/api-keys", s.protectSelf(s.selfOnly(s.createAPIKey)))
	mux.HandleFunc("PATCH /api/auth/api-keys/{id}", s.protectSelf(s.selfOnly(s.updateAPIKey)))
	mux.HandleFunc("DELETE /api/auth/api-keys/{id}", s.protectSelf(s.selfOnly(s.deleteAPIKey)))
}

var (
	errRateLimited = errors.New("api key rate limit")
	errAPIDisabled = errors.New("api not allowed for the account")
	errKeyIP       = errors.New("api key used from an address outside its allow-list")
	errKeyExpired  = errors.New("api key expired")
	// errAdminTokenRemote: the ADMIN_TOKEN from an address outside ADMIN_TOKEN_FROM.
	errAdminTokenRemote = errors.New("admin token used from outside the server")
)

// APIAllowed reports whether account a may use the API with its keys.
// Staff always may; resellers when the panel allows resellers the API and
// their account and every account above it have the permission "api".
func (s *Service) APIAllowed(ctx context.Context, a *store.Admin) (bool, error) {
	if a.IsStaff() {
		return true, nil
	}
	if s.set != nil && !s.set.Get().ResellerAPI {
		return false, nil
	}
	return s.st.APIAllowedChain(ctx, a.ID)
}

// keyRate is where a key stands in its minute.
type keyRate struct {
	known bool          // false: Redis did not answer, the request was not counted
	left  int           // requests it still has
	reset time.Duration // until the minute is over
}

// rateError: the key has no request left in its minute.
type rateError struct{ keyRate }

func (rateError) Error() string   { return errRateLimited.Error() }
func (rateError) Is(e error) bool { return e == errRateLimited }

// headers tells a client how many requests its key has left, so that it can
// slow down before it is refused.
func (k keyRate) headers(h http.Header) {
	if !k.known {
		return
	}
	h.Set("X-RateLimit-Limit", strconv.Itoa(apiKeyPerMin))
	h.Set("X-RateLimit-Remaining", strconv.Itoa(k.left))
	h.Set("X-RateLimit-Reset", strconv.Itoa(k.seconds()))
}

// seconds until the minute is over, rounded up (at least one).
func (k keyRate) seconds() int { return max(int((k.reset+time.Second-1)/time.Second), 1) }

// fromAPIKey authenticates a personal key.
func (s *Service) fromAPIKey(ctx context.Context, r *http.Request, key string) (*Principal, error) {
	k, err := s.st.APIKeyByHash(ctx, secure.HashToken(key))
	if errors.Is(err, store.ErrNotFound) {
		return nil, errUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	if k.Expired(time.Now()) {
		return nil, errKeyExpired
	}
	a, err := s.st.AdminByID(ctx, k.AdminID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.Disabled) {
		return nil, errUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	id := strconv.FormatInt(k.ID, 10)
	n, left, err := s.c.HitLeft(ctx, "rl:apikey:"+id, time.Minute)
	rate := keyRate{left: max(apiKeyPerMin-int(n), 0), reset: left, known: err == nil}
	if err == nil && n > apiKeyPerMin {
		return nil, rateError{rate}
	}
	p := &Principal{Admin: a, Role: a.Role, KeyID: k.ID, KeyName: k.Name, Scopes: k.Scopes, AllowedIPs: k.AllowedIPs, KeyExpires: k.ExpiresAt, rate: rate}
	ip := httpx.ClientIP(r)
	if !ipAllowed(k.AllowedIPs, ip) {
		// One audit entry per key, address and minute: a stolen key used in a
		// loop must not flood the log.
		if ok, _ := s.c.KVSetNX(ctx, "apikey_ipdeny:"+id+":"+ip, "1", time.Minute); ok {
			e := store.AuditEntry{Action: "api_keys.ip_denied", TargetType: "api_keys", TargetID: id, TargetName: k.Name,
				Status: http.StatusForbidden, IP: ip}
			s.fillActor(&e, p)
			s.recordAudit(e)
		}
		return nil, errKeyIP
	}
	if ok, err := s.APIAllowed(ctx, a); err != nil {
		return nil, err
	} else if !ok {
		return nil, errAPIDisabled
	}
	if ok, _ := s.c.KVSetNX(ctx, "apikey_seen:"+id, "1", touchEvery); ok {
		_ = s.st.TouchAPIKey(ctx, k.ID, ip)
	}
	s.noticeExpiry(ctx, k, a)
	return p, nil
}

// expiryNotice: a key that ends within this time tells its account once, by
// e-mail, when it is used.
const expiryNotice = 7 * 24 * time.Hour

// maxExpiryDays: the longest time a key may be given (10 years).
const maxExpiryDays = 3650

// noticeExpiry e-mails the account once when a key it uses ends within
// expiryNotice (a billing system's key is used all the time, so it hears in
// time; an unused key ends unnoticed, and nothing depends on it).
func (s *Service) noticeExpiry(ctx context.Context, k *store.APIKey, a *store.Admin) {
	if k.ExpiresAt == nil || k.ExpiryNoticedAt != nil || time.Until(*k.ExpiresAt) > expiryNotice || s.mail == nil || !s.mail.Enabled() || a.Email == "" {
		return
	}
	if ok, err := s.st.NoticeAPIKeyExpiry(ctx, k.ID); err != nil || !ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		lang := a.Lang
		if lang == "" {
			lang = s.b.Default()
		}
		date := k.ExpiresAt.UTC().Format("2006-01-02 15:04") + " UTC"
		body := s.b.T(lang, "mail.api_key_expiring_body", "name", a.Username, "key", k.Name, "prefix", k.Prefix, "date", date)
		if err := s.mail.Send(ctx, mailer.Message{Category: "api_key_expiring", To: a.Email,
			Subject: "[" + s.serverName() + "] " + s.b.T(lang, "mail.api_key_expiring_subject", "key", k.Name), Text: body}); err != nil {
			s.log.Warn("log.notify_failed", "channel", a.Email, "error", err.Error())
		}
	}()
}

// expiryOf reads a key's expiry in days from now: nil keeps it (an edit),
// 0 = never, 1 to maxExpiryDays. ok is false after an error was written.
func (s *Service) expiryOf(w http.ResponseWriter, r *http.Request, days *int) (store.KeyExpiry, bool) {
	if days == nil {
		return store.KeyExpiry{}, true
	}
	if *days < 0 || *days > maxExpiryDays {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "expires_days: 0 (never) to 3650")
		return store.KeyExpiry{}, false
	}
	if *days == 0 {
		return store.KeyExpiry{Set: true}, true
	}
	at := time.Now().Add(time.Duration(*days) * 24 * time.Hour).Truncate(time.Second)
	return store.KeyExpiry{Set: true, At: &at}, true
}

// keyInput reads the scopes and the allow-list of a key; ok is false after
// an error was written.
func (s *Service) keyInput(w http.ResponseWriter, r *http.Request, scopes *[]string, readOnly bool, ips []string) (clean []string, allowed []string, ok bool) {
	if scopes == nil {
		// older clients: a full key, but no sign-in links (only by choice)
		clean = slices.DeleteFunc(slices.Clone(AllScopes), func(s string) bool { return s == ScopePanelLogin })
		if readOnly {
			clean = ReadScopes
		}
	} else if clean, ok = CleanScopes(*scopes); !ok {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "scopes: pick at least one of "+strings.Join(AllScopes, ", "))
		return nil, nil, false
	}
	allowed, bad := CleanAllowedIPs(ips)
	if bad != "" {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "allowed_ips: not an IP address or CIDR range: "+bad)
		return nil, nil, false
	}
	return clean, allowed, true
}

func (s *Service) listAPIKeys(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	keys, err := s.st.ListAPIKeys(r.Context(), p.Admin.ID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, keys)
}

func (s *Service) createAPIKey(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var in struct {
		Name       string    `json:"name"`
		ReadOnly   bool      `json:"read_only"` // older clients: no scopes = read or full
		Scopes     *[]string `json:"scopes"`
		AllowedIPs []string  `json:"allowed_ips"`
		// ExpiresDays: the key stops working this many days from now (0 or left out = never).
		ExpiresDays *int `json:"expires_days"`
	}
	if !decode(w, r, &in) {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	exp, ok := s.expiryOf(w, r, in.ExpiresDays)
	if !ok {
		return
	}
	if ok, err := s.APIAllowed(r.Context(), p.Admin); err != nil {
		s.failErr(w, r, err)
		return
	} else if !ok {
		httpx.Error(w, r, s.b, http.StatusForbidden, "error.api_disabled")
		return
	}
	scopes, allowed, ok := s.keyInput(w, r, in.Scopes, in.ReadOnly, in.AllowedIPs)
	if !ok {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "name is required (max. 60 characters)")
		return
	}
	if keys, err := s.st.ListAPIKeys(r.Context(), p.Admin.ID); err == nil && len(keys) >= maxKeysPerUser {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "at most 20 API keys per account")
		return
	}
	key := apiKeyPrefix + secure.RandomToken(32)
	k, err := s.st.CreateAPIKey(r.Context(), store.APIKey{AdminID: p.Admin.ID, Name: in.Name, Prefix: key[:12], Hash: secure.HashToken(key),
		ReadOnly: !writeScope(scopes), Scopes: scopes, AllowedIPs: allowed, ExpiresAt: exp.At})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"key": key, "api_key": k})
}

func (s *Service) updateAPIKey(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	var in struct {
		Scopes     []string `json:"scopes"`
		AllowedIPs []string `json:"allowed_ips"`
		// ExpiresDays: left out keeps the expiry; 0 = never; n = n days from now.
		ExpiresDays *int `json:"expires_days"`
	}
	if !decode(w, r, &in) {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	scopes, allowed, ok := s.keyInput(w, r, &in.Scopes, false, in.AllowedIPs)
	if !ok {
		return
	}
	exp, ok := s.expiryOf(w, r, in.ExpiresDays)
	if !ok {
		return
	}
	k, err := s.st.UpdateAPIKey(r.Context(), p.Admin.ID, id, !writeScope(scopes), scopes, allowed, exp)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, k)
}

func (s *Service) deleteAPIKey(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	if err := s.st.DeleteAPIKey(r.Context(), p.Admin.ID, id); err != nil {
		s.failErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) failErr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	}
	s.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
	s.fail(w, r, http.StatusInternalServerError, "error.internal")
}
