package adminauth

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/credit"

	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Register mounts the public auth API (/api/auth/*). Account endpoints use
// the session; admin management lives in RegisterAdmins.
func (s *Service) Register(mux *http.ServeMux) {
	s.registerImpersonation(mux)
	mux.HandleFunc("GET /api/auth/status", s.status)
	mux.HandleFunc("POST /api/auth/setup", s.form(s.setup))
	mux.HandleFunc("POST /api/auth/login", s.form(s.login))
	mux.HandleFunc("POST /api/auth/login/2fa", s.login2FA)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("POST /api/auth/forgot", s.form(s.forgot))
	mux.HandleFunc("GET /api/auth/reset", s.resetCheck)
	mux.HandleFunc("POST /api/auth/reset", s.form(s.reset))
	mux.HandleFunc("GET /api/auth/sso", s.ssoSignIn) // a billing system's "Open in panel" (ssologin.go)

	mux.HandleFunc("POST /api/auth/register", s.form(s.register))
	mux.HandleFunc("POST /api/auth/verify", s.verifyEmail)
	mux.HandleFunc("POST /api/auth/verify/resend", s.form(s.resendVerification))

	mux.HandleFunc("GET /api/auth/me", s.protectSelf(s.me))
	mux.HandleFunc("POST /api/auth/touch", s.protectSelf(s.touch))
	s.registerAPIKeys(mux)
	mux.HandleFunc("GET /api/auth/credits", s.protectSelf(s.accountOnly(s.myCredits)))
	mux.HandleFunc("PATCH /api/auth/me", s.protectSelf(s.selfOnly(s.updateMe)))
	mux.HandleFunc("POST /api/auth/me/brand-logo", s.protectSelf(s.selfOnly(s.myBrandLogo)))
	mux.HandleFunc("GET /api/auth/me/brand", s.protectSelf(s.selfOnly(s.myBrand)))
	mux.HandleFunc("POST /api/auth/password", s.protectSelf(s.selfOnly(s.changePassword)))
	mux.HandleFunc("POST /api/auth/2fa/setup", s.protectSelf(s.selfOnly(s.totpSetup)))
	mux.HandleFunc("POST /api/auth/2fa/enable", s.protectSelf(s.selfOnly(s.totpEnable)))
	mux.HandleFunc("POST /api/auth/2fa/disable", s.protectSelf(s.selfOnly(s.totpDisable)))
	mux.HandleFunc("POST /api/auth/2fa/recovery-codes", s.protectSelf(s.selfOnly(s.recoveryCodes)))
	mux.HandleFunc("POST /api/auth/sessions/revoke-others", s.protectSelf(s.selfOnly(s.revokeOthers)))
	s.registerPasskeys(mux)
	s.registerNotice(mux)
}

// selfOnly rejects the API token on account endpoints (they need a real admin).
func (s *Service) selfOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFrom(r.Context())
		if p == nil || p.Admin == nil || p.KeyID != 0 { // passwords, 2FA and keys need a browser session
			httpx.Error(w, r, s.b, http.StatusForbidden, "error.session_required")
			return
		}
		if p.Impersonator != nil { // the account's own settings stay the account's
			httpx.Error(w, r, s.b, http.StatusForbidden, "error.impersonating")
			return
		}
		if p.SSOKeyID != 0 { // a billing system's sign-in: the account's own settings need its own sign-in
			httpx.Error(w, r, s.b, http.StatusForbidden, "error.sso_session")
			return
		}
		next(w, r)
	}
}

// accountOnly admits a signed-in account or one of its API keys.
func (s *Service) accountOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if p := PrincipalFrom(r.Context()); p == nil || p.Admin == nil {
			httpx.Error(w, r, s.b, http.StatusForbidden, "error.session_required")
			return
		}
		next(w, r)
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	return dec.Decode(v) == nil
}

func (s *Service) fail(w http.ResponseWriter, r *http.Request, status int, key string, args ...string) {
	httpx.Error(w, r, s.b, status, key, args...)
}

func (s *Service) internal(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
	s.fail(w, r, http.StatusInternalServerError, "error.internal")
}

// ---- status / setup ----------------------------------------------------------

func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.CountAdmins(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := map[string]any{
		"setup_required":       n == 0,
		"email_enabled":        s.mail.Enabled(),
		"registration_enabled": s.registrationEnabled(r.Context()),
		"server_name":          s.serverName(),
	}
	// The build version only for signed-in staff (not for anonymous visitors).
	if p, err := s.authenticate(r); err == nil && roleLevel[p.Role] > 0 {
		out["version"] = s.cfg.Version
		out["status_page"] = s.set == nil || s.set.Get().StatusPage // the footer's link to /status
	}
	httpx.JSON(w, http.StatusOK, out)
}

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,32}$`)

func validEmail(e string) bool {
	e = strings.TrimSpace(e)
	at := strings.LastIndex(e, "@")
	return at > 0 && at < len(e)-3 && strings.Contains(e[at:], ".") && len(e) <= 254 && !strings.ContainsAny(e, " <>")
}

// setup creates the first (owner) account. It requires the ADMIN_TOKEN so
// that nobody else on the network can claim a fresh installation.
func (s *Service) setup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.limited(ctx, "setup:"+clientip.RateKey(httpx.ClientIP(r)), 10, 15*time.Minute) {
		s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
		return
	}
	var in struct {
		SetupToken string `json:"setup_token"`
		Username   string `json:"username"`
		Email      string `json:"email"`
		Password   string `json:"password"`
		Access     string `json:"access"` // the admin panel's access code
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	if s.panelKind(in.Access) != "admin" {
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	}
	if n, err := s.st.CountAdmins(ctx); err != nil || n > 0 {
		s.fail(w, r, http.StatusConflict, "error.setup_done")
		return
	}
	if !secure.Equal(in.SetupToken, s.cfg.AdminToken) {
		s.fail(w, r, http.StatusUnauthorized, "error.invalid_setup_token")
		return
	}
	a, ok := s.createAdmin(w, r, accountInput{Username: in.Username, Email: in.Email, Password: in.Password, Role: "owner", Verified: true})
	if !ok {
		return
	}
	if err := s.createSession(ctx, w, r, a); err != nil {
		s.internal(w, r, err)
		return
	}
	s.log.Info("log.admin_created", "user", a.Username, "role", a.Role)
	httpx.JSON(w, http.StatusCreated, map[string]any{"admin": ownView(a)})
}

type accountInput struct {
	Username, Email, Password, Role string
	ParentID                        *int64
	GroupID                         *int // reseller accounts
	Company, DNS                    string
	Verified                        bool
	// Fee: what the account above pays for the new sub-reseller (0 = nothing).
	Fee credit.Amount
}

// createAdmin validates input and inserts an account; writes the error itself.
func (s *Service) createAdmin(w http.ResponseWriter, r *http.Request, in accountInput) (*store.Admin, bool) {
	username, email, password, role := strings.TrimSpace(in.Username), strings.ToLower(strings.TrimSpace(in.Email)), in.Password, in.Role
	if !usernameRe.MatchString(username) {
		s.fail(w, r, http.StatusBadRequest, "error.invalid_username")
		return nil, false
	}
	if !validEmail(email) {
		s.fail(w, r, http.StatusBadRequest, "error.invalid_email")
		return nil, false
	}
	if !validRoles[role] || (in.ParentID != nil && !store.IsResellerRole(role)) {
		s.fail(w, r, http.StatusBadRequest, "error.invalid_role")
		return nil, false
	}
	if in.DNS != "" && !validDNS(in.DNS) {
		s.fail(w, r, http.StatusBadRequest, "error.invalid_dns")
		return nil, false
	}
	if taken, err := s.dnsTaken(r.Context(), in.DNS, 0); err != nil || taken {
		s.dnsConflict(w, r, err)
		return nil, false
	}
	if password == "" {
		password = secure.RandomToken(24) // invited admins set their own via the e-mail link
	} else if key := validPassword(password, username, email); key != "" {
		s.fail(w, r, http.StatusBadRequest, key)
		return nil, false
	}
	h, err := hash(password)
	if err != nil {
		s.internal(w, r, err)
		return nil, false
	}
	a, err := s.st.CreateAdminFor(r.Context(), store.NewAdmin{
		Username: username, Email: email, PasswordHash: h, Role: role, Lang: i18n.LangFrom(r.Context()),
		ParentID: in.ParentID, Company: strings.TrimSpace(in.Company), DNS: strings.TrimRight(strings.TrimSpace(in.DNS), "/"),
		EmailVerified: in.Verified, GroupID: in.GroupID,
	}, in.Fee)
	if errors.Is(err, store.ErrInsufficientCredits) { // the fee for a sub-reseller: no account was made
		s.fail(w, r, http.StatusConflict, "error.sub_fee_credits", "n", in.Fee.String())
		return nil, false
	}
	if errors.Is(err, store.ErrConflict) {
		s.fail(w, r, http.StatusConflict, "error.admin_exists")
		return nil, false
	}
	if errors.Is(err, store.ErrInvalid) || errors.Is(err, store.ErrInvalidRef) { // the parent is no reseller, the group is gone
		s.fail(w, r, http.StatusBadRequest, "error.tier_mismatch")
		return nil, false
	}
	if err != nil {
		s.internal(w, r, err)
		return nil, false
	}
	s.pausedTreeGrew(r.Context(), a)
	return a, true
}

// ---- login -------------------------------------------------------------------

func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Login    string `json:"login"`
		Password string `json:"password"`
		Access   string `json:"access"` // access code of the panel the form is on
	}
	if !decode(w, r, &in) || in.Login == "" || in.Password == "" {
		s.fail(w, r, http.StatusBadRequest, "error.missing_credentials")
		return
	}
	ip := httpx.ClientIP(r)
	acct := "login:acct:" + strings.ToLower(strings.TrimSpace(in.Login))
	if s.limited(ctx, "login:ip:"+clientip.RateKey(ip), 30, 15*time.Minute) || s.limited(ctx, acct, 10, 15*time.Minute) {
		s.log.Warn("log.admin_login_limited", "login", in.Login, "ip", ip)
		s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
		return
	}

	a, err := s.st.AdminByLogin(ctx, in.Login)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		_ = s.c.Unhit(ctx, "rl:"+acct, 15*time.Minute) // only failures count against the account
		s.internal(w, r, err)
		return
	}
	if a == nil {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(in.Password)) // same timing as a real check
	}
	// A wrong panel (team account on the reseller panel or the other way
	// round, or an unknown access code) looks exactly like a wrong password.
	if a == nil || bcrypt.CompareHashAndPassword([]byte(a.PasswordHash), []byte(in.Password)) != nil || a.Disabled ||
		!s.panelAllows(s.panelKind(in.Access), a.Role) {
		s.log.Info("log.admin_login_failed", "login", in.Login, "ip", ip)
		s.AuditEvent(r, nil, in.Login, "login_failed", http.StatusUnauthorized)
		s.fail(w, r, http.StatusUnauthorized, "error.invalid_credentials")
		return
	}
	s.resetLimit(ctx, acct)
	if !a.EmailVerified {
		s.fail(w, r, http.StatusForbidden, "error.email_not_verified")
		return
	}

	second, err := s.secondFactor(r, a)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if second { // the app's code or a passkey follows
		token := secure.RandomToken(24)
		if err := s.c.KVSet(ctx, "mfa:"+secure.HashToken(token), strconv.FormatInt(a.ID, 10), mfaTTL); err == nil {
			err = s.c.SetAdd(ctx, mfaIndex(a.ID), "mfa:"+secure.HashToken(token), mfaTTL)
		}
		if err != nil {
			s.internal(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"mfa_required": true, "mfa_token": token})
		return
	}
	if err := s.createSession(ctx, w, r, a); err != nil {
		s.internal(w, r, err)
		return
	}
	s.log.Info("log.admin_login", "user", a.Username, "ip", ip)
	s.AuditEvent(r, a, a.Username, "login", http.StatusOK)
	httpx.JSON(w, http.StatusOK, map[string]any{"admin": ownView(a)})
}

// verifySecondFactor accepts a TOTP code or a recovery code.
func (s *Service) verifySecondFactor(r *http.Request, a *store.Admin, code string) bool {
	ctx := r.Context()
	if a.TOTPEnabled && a.TOTPSecret != nil {
		secret, err := s.box.Open(*a.TOTPSecret)
		if err != nil {
			s.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
			return false
		}
		if step, ok := secure.VerifyTOTP(secret, code, time.Now()); ok {
			claimed, _ := s.st.ClaimTOTPStep(ctx, a.ID, step) // a replayed code fails here
			return claimed
		}
	}
	if norm := secure.NormalizeRecoveryCode(code); len(norm) == 10 {
		used, _ := s.st.UseRecoveryCode(ctx, a.ID, secure.HashToken(norm))
		return used
	}
	return false
}

func (s *Service) login2FA(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		MFAToken string `json:"mfa_token"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &in) || in.MFAToken == "" {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "mfa_token")
		return
	}
	key := "mfa:" + secure.HashToken(in.MFAToken)
	v, ok, err := s.c.KVGet(ctx, key)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if !ok {
		s.fail(w, r, http.StatusUnauthorized, "error.mfa_expired")
		return
	}
	id, _ := strconv.ParseInt(v, 10, 64)
	if s.limited(ctx, "mfa:"+v, 8, 15*time.Minute) {
		_ = s.c.KVDel(ctx, key)
		s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
		return
	}
	a, err := s.st.AdminByID(ctx, id)
	if err != nil || a.Disabled {
		s.fail(w, r, http.StatusUnauthorized, "error.mfa_expired")
		return
	}
	if !s.verifySecondFactor(r, a, in.Code) {
		s.log.Info("log.admin_login_failed", "login", a.Username, "ip", httpx.ClientIP(r))
		s.AuditEvent(r, a, a.Username, "login_2fa_failed", http.StatusUnauthorized)
		s.fail(w, r, http.StatusUnauthorized, "error.invalid_2fa_code")
		return
	}
	_ = s.c.KVDel(ctx, key)
	s.resetLimit(ctx, "mfa:"+v)
	if err := s.createSession(ctx, w, r, a); err != nil {
		s.internal(w, r, err)
		return
	}
	s.log.Info("log.admin_login", "user", a.Username, "ip", httpx.ClientIP(r))
	s.AuditEvent(r, a, a.Username, "login", http.StatusOK)
	a, _ = s.st.AdminByID(ctx, id) // fresh recovery code count
	httpx.JSON(w, http.StatusOK, map[string]any{"admin": ownView(a)})
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if ck, err := r.Cookie(cookieName); err == nil && ck.Value != "" {
		hash := secure.HashToken(ck.Value)
		if v, ok, _ := s.c.KVGet(r.Context(), sessKey(hash)); ok {
			id, _, _ := sessValue(v)
			_ = s.c.SetRem(r.Context(), sessIndex(id), hash)
			if a, err := s.st.AdminByID(r.Context(), id); err == nil {
				s.AuditEvent(r, a, a.Username, "logout", http.StatusNoContent)
			}
		}
		_ = s.c.KVDel(r.Context(), sessKey(hash), impKey(hash))
	}
	// Signing out while signed in as someone else ends the own session too.
	if ck, err := r.Cookie(returnCookie); err == nil && ck.Value != "" {
		hash := secure.HashToken(ck.Value)
		if v, ok, _ := s.c.KVGet(r.Context(), sessKey(hash)); ok {
			id, _, _ := sessValue(v)
			_ = s.c.SetRem(r.Context(), sessIndex(id), hash)
		}
		_ = s.c.KVDel(r.Context(), sessKey(hash))
	}
	clearCookie(w, r)
	clearNamedCookie(w, r, returnCookie)
	w.WriteHeader(http.StatusNoContent)
}

// ---- password reset ------------------------------------------------------------

func resetKey(token string) string { return "pwreset:" + secure.HashToken(token) }

// resetValue is what a link stands for: the account, and the password and
// address it was made for. Once either changes, the older links are used up.
func resetValue(a *store.Admin, invite bool) string {
	v := strconv.FormatInt(a.ID, 10) + ":" + resetStamp(a)
	if invite {
		v += ":invite"
	}
	return v
}

func resetStamp(a *store.Admin) string {
	return secure.HashToken(a.PasswordHash + "\x00" + strings.ToLower(a.Email))[:16]
}

// resetAccount finds the account a link belongs to; nil when the link does
// not count any more.
func (s *Service) resetAccount(ctx context.Context, v string) (a *store.Admin, invite bool) {
	v, invite = strings.CutSuffix(v, ":invite")
	idStr, stamp, _ := strings.Cut(v, ":")
	id, _ := strconv.ParseInt(idStr, 10, 64)
	a, err := s.st.AdminByID(ctx, id)
	if err != nil || a.Disabled || (stamp != "" && stamp != resetStamp(a)) {
		return nil, false
	}
	if stamp == "" { // sent before 2.0.4: good until a password is set
		if set, err := s.st.AdminPasswordSet(ctx, id); err != nil || set {
			return nil, false
		}
	}
	return a, invite
}

// sendReset e-mails a one-time link; invite=true uses the invitation text.
func (s *Service) sendReset(r *http.Request, a *store.Admin, invite bool, inviter string) error {
	token := secure.RandomToken(32)
	ttl := resetTTL
	if invite {
		ttl = inviteTTL
	}
	base := s.baseURL(r, a)
	if base == "" {
		return errNoLinkBase
	}
	if err := s.c.KVSet(r.Context(), resetKey(token), resetValue(a, invite), ttl); err != nil {
		return err
	}
	link := base + s.panelPath(a.Role) + "/reset?token=" + token
	msg := s.resetMail(a, link, invite, inviter, ttl)
	return s.mail.Send(r.Context(), msg)
}

func (s *Service) forgot(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Email  string `json:"email"`
		Access string `json:"access"`
	}
	if !decode(w, r, &in) || !validEmail(in.Email) {
		s.fail(w, r, http.StatusBadRequest, "error.invalid_email")
		return
	}
	if !s.mail.Enabled() {
		s.fail(w, r, http.StatusServiceUnavailable, "error.email_disabled")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if s.limited(ctx, "forgot:ip:"+clientip.RateKey(httpx.ClientIP(r)), 10, 15*time.Minute) || s.limited(ctx, "forgot:mail:"+email, 3, time.Hour) {
		s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
		return
	}
	// Same response whether or not the account exists (no enumeration).
	if a, err := s.st.AdminByEmail(ctx, email); err == nil && !a.Disabled && s.panelAllows(s.panelKind(in.Access), a.Role) {
		if err := s.sendReset(r, a, false, ""); err != nil {
			s.log.Error("log.mail_failed", "to", email, "error", err.Error())
		} else {
			s.log.Info("log.admin_reset_requested", "user", a.Username)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) resetCheck(w http.ResponseWriter, r *http.Request) {
	v, ok, err := s.c.KVGet(r.Context(), resetKey(r.URL.Query().Get("token")))
	if err != nil || !ok {
		s.fail(w, r, http.StatusBadRequest, "error.reset_invalid")
		return
	}
	a, invite := s.resetAccount(r.Context(), v)
	if a == nil {
		s.fail(w, r, http.StatusBadRequest, "error.reset_invalid")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"username": a.Username, "email": a.Email, "invite": invite})
}

func (s *Service) reset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	key := resetKey(in.Token)
	v, ok, err := s.c.KVGet(ctx, key)
	if err != nil || !ok {
		s.fail(w, r, http.StatusBadRequest, "error.reset_invalid")
		return
	}
	a, _ := s.resetAccount(ctx, v)
	if a == nil {
		s.fail(w, r, http.StatusBadRequest, "error.reset_invalid")
		return
	}
	if k := validPassword(in.Password, a.Username, a.Email); k != "" {
		s.fail(w, r, http.StatusBadRequest, k)
		return
	}
	// Consume the token only once the new password is valid.
	if _, ok, _ := s.c.KVTake(ctx, key); !ok {
		s.fail(w, r, http.StatusBadRequest, "error.reset_invalid")
		return
	}
	h, err := hash(in.Password)
	if err == nil {
		err = s.st.ReplaceAdminPassword(ctx, a.ID, a.PasswordHash, h)
	}
	if errors.Is(err, store.ErrNotFound) { // another link was quicker
		s.fail(w, r, http.StatusBadRequest, "error.reset_invalid")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.RevokeSessions(ctx, a.ID, "")
	_ = s.st.DeleteAPIKeysOf(ctx, a.ID) // a stolen key must not outlive the recovery
	s.log.Info("log.admin_password_reset", "user", a.Username)
	w.WriteHeader(http.StatusNoContent)
}

// ---- own account -------------------------------------------------------------

func (s *Service) me(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	if p.Admin == nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"api_key": true, "role": p.Role})
		return
	}
	v := ownView(p.Admin)
	var err error
	if v.Passkeys, err = s.st.PasskeyCount(r.Context(), p.Admin.ID); err != nil {
		s.internal(w, r, err)
		return
	}
	body := map[string]any{"admin": v, "idle": s.idleState(r, p)}
	if ok, err := s.APIAllowed(r.Context(), p.Admin); err == nil {
		body["api_enabled"] = ok // its keys work (panel setting, own switch, the accounts above)
	}
	if store.IsResellerRole(p.Admin.Role) {
		if rights, err := s.Rights(r.Context(), p); err == nil {
			body["reseller_permissions"] = rights // what the reseller account may do
		}
		// its group requires a second factor it does not have yet: the panel
		// shows the setup and nothing else (resellergates.go)
		if p.KeyID == 0 && p.Impersonator == nil {
			if need, err := s.needsSecondFactor(r.Context(), p.Admin); err == nil && need {
				body["two_factor_setup"] = true
			}
		}
	}
	if p.Impersonator != nil {
		body["impersonator"] = map[string]any{"id": p.Impersonator.ID, "username": p.Impersonator.Username, "team": p.ByTeam()}
	}
	if p.SSOKeyID != 0 {
		body["sso_key"] = map[string]any{"id": p.SSOKeyID, "name": p.SSOKeyName} // signed in by a billing system
	}
	httpx.JSON(w, http.StatusOK, body)
}

// touch: the person is active (the session was extended in fromSession).
func (s *Service) touch(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.idleState(r, PrincipalFrom(r.Context())))
}

// idleState tells the page when the session ends without activity
// (seconds: 0 = no idle timeout).
func (s *Service) idleState(r *http.Request, p *Principal) map[string]int {
	out := map[string]int{"timeout": 0, "remaining": 0}
	if p.Admin == nil || s.set == nil || s.set.Get().IdleTimeoutMin <= 0 {
		return out
	}
	out["timeout"] = int(s.idleTTL().Seconds())
	out["remaining"] = int(s.c.KVTTL(r.Context(), sessKey(p.sessID)).Seconds())
	if p.Impersonator != nil { // fixed lifetime: no countdown of inactivity
		out["timeout"] = 0
	}
	return out
}

func (s *Service) updateMe(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var in struct {
		Username     *string `json:"username"`
		Email        *string `json:"email"`
		Lang         *string `json:"lang_preference"`
		DNS          *string `json:"dns"`
		Company      *string `json:"company"`
		BrandName    *string `json:"brand_name"`
		BrandLogo    *string `json:"brand_logo"`
		BrandColor   *string `json:"brand_color"`
		BrandSupport *string `json:"brand_support"`
		// Reseller accounts: credits.low when a line charge takes the
		// balance below this (0 = off).
		CreditsLowAt *credit.Amount `json:"credits_low_at"`
		// A new e-mail address or username needs the password: with it, a
		// stolen session could otherwise take the account over through
		// "forgot password" (or lock its owner out of the name they know).
		Current string `json:"current_password"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	if in.Email != nil && !validEmail(*in.Email) {
		s.fail(w, r, http.StatusBadRequest, "error.invalid_email")
		return
	}
	if in.Username != nil {
		u := strings.TrimSpace(*in.Username)
		if !usernameRe.MatchString(u) {
			s.fail(w, r, http.StatusBadRequest, "error.invalid_username")
			return
		}
		if u == p.Admin.Username {
			in.Username = nil
		} else {
			in.Username = &u
		}
	}
	if (in.Email != nil && !strings.EqualFold(strings.TrimSpace(*in.Email), p.Admin.Email)) || in.Username != nil {
		if !s.checkPassword(w, r, p.Admin, in.Current) {
			return
		}
	}
	if in.Lang != nil {
		l := s.b.Match(*in.Lang)
		if l == "" {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "lang_preference")
			return
		}
		in.Lang = &l
	}
	if in.DNS != nil {
		d := strings.TrimRight(strings.TrimSpace(*in.DNS), "/")
		if !p.Admin.MayBrand() || (!p.IsStaff() && d != "" && d != p.Admin.DNS) {
			s.fail(w, r, http.StatusForbidden, "error.dns_inherited")
			return
		}
		if d != "" && !validDNS(d) {
			s.fail(w, r, http.StatusBadRequest, "error.invalid_dns")
			return
		}
		if taken, err := s.dnsTaken(r.Context(), d, p.Admin.ID); err != nil || taken {
			s.dnsConflict(w, r, err)
			return
		}
		in.DNS = &d
	}
	if in.CreditsLowAt != nil {
		if !store.IsResellerRole(p.Admin.Role) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "credits_low_at is for reseller accounts")
			return
		}
		if *in.CreditsLowAt < 0 || *in.CreditsLowAt > credit.Whole(1000000) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "credits_low_at must be 0-1000000 (0 = off)")
			return
		}
	}
	branded := in.BrandName != nil || in.BrandLogo != nil || in.BrandColor != nil || in.BrandSupport != nil
	if branded {
		if !store.IsResellerRole(p.Admin.Role) || !p.Admin.MayBrand() {
			s.fail(w, r, http.StatusForbidden, "error.dns_inherited")
			return
		}
		if msg := branding.Validate(in.BrandName, in.BrandLogo, in.BrandColor, in.BrandSupport); msg != "" {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", msg)
			return
		}
	}
	a, err := s.st.UpdateAdmin(r.Context(), p.Admin.ID, store.AdminPatch{Username: in.Username, Email: in.Email, Lang: in.Lang, DNS: in.DNS, Company: in.Company,
		BrandName: trimPtr(in.BrandName), BrandLogo: in.BrandLogo, BrandColor: in.BrandColor, BrandSupport: trimPtr(in.BrandSupport), CreditsLowAt: in.CreditsLowAt})
	if in.DNS != nil || branded {
		s.brands.Invalidate()
	}
	if errors.Is(err, store.ErrConflict) {
		key := "error.admin_exists"
		if in.Username != nil {
			if o, e := s.st.AdminByLogin(r.Context(), *in.Username); e == nil && o.ID != p.Admin.ID {
				key = "error.username_taken"
			}
		}
		s.fail(w, r, http.StatusConflict, key)
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if in.Username != nil {
		s.log.Info("log.admin_renamed", "from", p.Admin.Username, "to", a.Username)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"admin": ownView(a)})
}

// checkPassword asks for the account's password again before a change and
// answers the request when it is not right. Ten wrong ones in 15 minutes stop
// it, whatever comes next; a right one is taken back from the count.
func (s *Service) checkPassword(w http.ResponseWriter, r *http.Request, a *store.Admin, pw string) bool {
	key := "pwcheck:" + strconv.FormatInt(a.ID, 10)
	if s.limited(r.Context(), key, 10, 15*time.Minute) {
		s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
		return false
	}
	if bcrypt.CompareHashAndPassword([]byte(a.PasswordHash), []byte(pw)) != nil {
		s.fail(w, r, http.StatusBadRequest, "error.wrong_password")
		return false
	}
	_ = s.c.Unhit(r.Context(), "rl:"+key, 15*time.Minute)
	return true
}

func (s *Service) changePassword(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	if !s.checkPassword(w, r, p.Admin, in.Current) {
		return
	}
	if k := validPassword(in.New, p.Admin.Username, p.Admin.Email); k != "" {
		s.fail(w, r, http.StatusBadRequest, k)
		return
	}
	h, err := hash(in.New)
	if err == nil {
		err = s.st.SetAdminPassword(r.Context(), p.Admin.ID, h)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.RevokeSessions(r.Context(), p.Admin.ID, p.sessID) // other devices must log in again
	w.WriteHeader(http.StatusNoContent)
}

func totpPendingKey(id int64) string { return "totp-pending:" + strconv.FormatInt(id, 10) }

func (s *Service) totpSetup(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	if p.Admin.TOTPEnabled {
		s.fail(w, r, http.StatusConflict, "error.2fa_already_enabled")
		return
	}
	secret := secure.NewTOTPSecret()
	if err := s.c.KVSet(r.Context(), totpPendingKey(p.Admin.ID), s.box.Seal(secret), totpSetupTTL); err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{
		"secret":      secret,
		"otpauth_url": secure.OTPAuthURL("IPTVOS", p.Admin.Username, secret),
	})
}

func (s *Service) totpEnable(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := PrincipalFrom(ctx)
	var in struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	sealed, ok, err := s.c.KVGet(ctx, totpPendingKey(p.Admin.ID))
	if err != nil || !ok {
		s.fail(w, r, http.StatusBadRequest, "error.2fa_setup_expired")
		return
	}
	secret, err := s.box.Open(sealed)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if s.limited(ctx, "totp-enable:"+strconv.FormatInt(p.Admin.ID, 10), 10, 15*time.Minute) {
		s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
		return
	}
	step, valid := secure.VerifyTOTP(secret, in.Code, time.Now())
	if !valid {
		s.fail(w, r, http.StatusBadRequest, "error.invalid_2fa_code")
		return
	}
	codes, hashes := secure.RecoveryCodes(10)
	if err := s.st.SetAdminTOTP(ctx, p.Admin.ID, &sealed, true, hashes); err != nil {
		s.internal(w, r, err)
		return
	}
	_, _ = s.st.ClaimTOTPStep(ctx, p.Admin.ID, step)
	_ = s.c.KVDel(ctx, totpPendingKey(p.Admin.ID))
	s.log.Info("log.admin_2fa_enabled", "user", p.Admin.Username)
	httpx.JSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (s *Service) totpDisable(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var in struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	if !s.checkPassword(w, r, p.Admin, in.Password) {
		return
	}
	var keep []string // the recovery codes stay while a passkey is there
	n, err := s.st.PasskeyCount(r.Context(), p.Admin.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if n == 0 { // the last second factor of an account whose group requires one stays
		if rights, err := s.Rights(r.Context(), p); err != nil {
			s.internal(w, r, err)
			return
		} else if rights.Require2FA {
			s.fail(w, r, http.StatusConflict, "error.2fa_required_by_group")
			return
		}
	}
	if n > 0 {
		keep = p.Admin.RecoveryCodes
	}
	if err := s.st.SetAdminTOTP(r.Context(), p.Admin.ID, nil, false, keep); err != nil {
		s.internal(w, r, err)
		return
	}
	s.log.Info("log.admin_2fa_disabled", "user", p.Admin.Username)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) recoveryCodes(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var in struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	if !s.checkPassword(w, r, p.Admin, in.Password) {
		return
	}
	if second, err := s.secondFactor(r, p.Admin); err != nil {
		s.internal(w, r, err)
		return
	} else if !second {
		s.fail(w, r, http.StatusConflict, "error.2fa_not_enabled")
		return
	}
	codes, hashes := secure.RecoveryCodes(10)
	if err := s.st.SetAdminTOTP(r.Context(), p.Admin.ID, p.Admin.TOTPSecret, p.Admin.TOTPEnabled, hashes); err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (s *Service) revokeOthers(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	s.RevokeSessions(r.Context(), p.Admin.ID, p.sessID)
	w.WriteHeader(http.StatusNoContent)
}

// SetAltcha protects the public forms (sign-in, registration, password reset).
func (s *Service) SetAltcha(a *altcha.Service) { s.altcha = a }

// form requires an ALTCHA solution when it is set up and switched on.
func (s *Service) form(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.altcha == nil {
			next(w, r)
			return
		}
		s.altcha.Require(next)(w, r)
	}
}
