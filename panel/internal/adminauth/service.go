// Package adminauth implements panel operator accounts: username/e-mail +
// password login, server-side sessions in an HttpOnly cookie, TOTP 2FA with
// recovery codes, password reset / invitation by e-mail, roles and rate
// limiting. The static ADMIN_TOKEN is an owner-level key (Authorization:
// Bearer) for the host command and the first-run setup, accepted only from
// ADMIN_TOKEN_FROM (admintoken.go).
package adminauth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/credit"

	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/linkbase"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	cookieName = "iptvos_session"
	csrfHeader = "X-Requested-With" // must be "iptvos" on cookie-authenticated writes

	mfaTTL       = 5 * time.Minute
	resetTTL     = 30 * time.Minute
	inviteTTL    = 72 * time.Hour
	totpSetupTTL = 10 * time.Minute
)

// Staff role levels: viewer < admin < owner. Reseller accounts (any depth)
// have level 0, so every staff-only endpoint (Protect with a staff role)
// rejects them; endpoints they may use are wrapped with ProtectAny and scoped.
var roleLevel = map[string]int{store.RoleReseller: 0, "viewer": 1, "staff": 2, "admin": 2, "owner": 3}

var validRoles = map[string]bool{"owner": true, "admin": true, "viewer": true, "staff": true, store.RoleReseller: true}

type Service struct {
	altcha *altcha.Service // public forms
	cfg    *config.Config
	st     *store.Store
	c      *cache.Cache
	box    *secure.Box
	mail   *mailer.Mailer
	b      *i18n.Bundle
	log    *i18n.Logger

	dummyHash []byte    // equalizes login timing for unknown accounts
	tokenFrom tokenNets // where ADMIN_TOKEN is accepted from (admintoken.go)
	set       *settings.Service
	brands    *branding.Service // reseller white label (nil = off)
	// linesPaused: called after an account's lines were paused or resumed
	// (SetLinesPausedHook; the plans service reloads the paused accounts).
	linesPaused func(ctx context.Context)
	// readOnly: the reseller panel takes no changes now (resellergates.go).
	readOnly func() bool
}

// SetLinesPausedHook sets what runs after Pause / Resume all lines.
func (s *Service) SetLinesPausedHook(fn func(ctx context.Context)) { s.linesPaused = fn }

// SetSettings gives access to the panel access codes (admin / reseller path).
func (s *Service) SetSettings(set *settings.Service) { s.set = set }

// serverName is the panel's name (Settings › General).
func (s *Service) serverName() string {
	if s.set == nil {
		return s.cfg.ServerName
	}
	return s.set.Get().ServerName
}

// panelPath is the base path of the panel an account uses ("/<code>").
func (s *Service) panelPath(role string) string {
	if s.set == nil {
		return "/admin"
	}
	v := s.set.Get()
	if roleLevel[role] > 0 || role == "owner" {
		return "/" + v.AdminPath
	}
	return "/" + v.ResellerPath
}

// panelKind tells which panel an access code opens: "admin", "reseller" or
// "" (unknown code).
func (s *Service) panelKind(access string) string {
	if s.set == nil {
		return "admin"
	}
	v := s.set.Get()
	switch strings.ToLower(strings.Trim(access, "/ ")) {
	case v.AdminPath:
		return "admin"
	case v.ResellerPath:
		return "reseller"
	}
	return ""
}

// panelAllows: team accounts sign in only to the admin panel, resellers only
// to the reseller panel.
func (s *Service) panelAllows(kind, role string) bool {
	staff := roleLevel[role] > 0
	return (kind == "admin" && staff) || (kind == "reseller" && !staff)
}

func New(cfg *config.Config, st *store.Store, c *cache.Cache, b *i18n.Bundle, log *i18n.Logger, m *mailer.Mailer) (*Service, error) {
	box, err := secure.NewBox(cfg.SecretKey)
	if err != nil {
		return nil, err
	}
	from, err := parseTokenFrom(cfg.AdminTokenFrom)
	if err != nil {
		return nil, err
	}
	dummy, _ := bcrypt.GenerateFromPassword([]byte(secure.RandomToken(16)), 12) // same cost as hash()
	return &Service{cfg: cfg, st: st, c: c, box: box, mail: m, b: b, log: log, dummyHash: dummy, tokenFrom: from}, nil
}

// Principal is the authenticated caller of an admin endpoint.
type Principal struct {
	Admin  *store.Admin // nil for the API token
	Role   string
	APIKey bool   // the panel's ADMIN_TOKEN (owner rights)
	sessID string // hashed session id

	// Personal API key of Admin (KeyID 0 = not a key).
	KeyID      int64
	KeyName    string
	Scopes     []string   // what the key may do (see scopes.go)
	AllowedIPs []string   // the addresses the key works from (empty = any)
	KeyExpires *time.Time // when the key stops working (nil = never)
	rate       keyRate    // the key's requests left in this minute

	// Impersonator is the account that signed in as Admin ("sign in as"), nil otherwise.
	Impersonator *store.Admin

	// SSOKeyID is the API key whose sign-in link started the session (a
	// billing system's "Open in panel", ssologin.go), 0 otherwise.
	SSOKeyID   int64
	SSOKeyName string
}

// ByTeam: a team member is signed in as the account ("sign in as").
func (p *Principal) ByTeam() bool {
	return p != nil && p.Impersonator != nil && !store.IsResellerRole(p.Impersonator.Role)
}

type ctxKey struct{}

func PrincipalFrom(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// WithPrincipal puts a principal into a context (handler tests that bypass
// the guard; the guard itself sets it on every request).
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// ---- sessions ----------------------------------------------------------------

func sessKey(hash string) string     { return "as:" + hash }
func sessIndex(adminID int64) string { return "asx:" + strconv.FormatInt(adminID, 10) }

func (s *Service) createSession(ctx context.Context, w http.ResponseWriter, r *http.Request, a *store.Admin) error {
	_, err := s.newSession(ctx, w, r, a)
	return err
}

// indexSession lists a session with its account's others, for RevokeSessions;
// again whenever it is extended, so the list outlives every session in it.
func (s *Service) indexSession(ctx context.Context, adminID int64, hash string) {
	_ = s.c.SetAdd(ctx, sessIndex(adminID), hash, max(30*24*time.Hour, 2*s.cfg.SessionTTL))
}

// newSession is createSession that also tells the session's hashed id.
func (s *Service) newSession(ctx context.Context, w http.ResponseWriter, r *http.Request, a *store.Admin) (string, error) {
	token := secure.RandomToken(32)
	hash := secure.HashToken(token)
	if err := s.c.KVSet(ctx, sessKey(hash), strconv.FormatInt(a.ID, 10), s.idleTTL()); err != nil {
		return "", err
	}
	s.indexSession(ctx, a.ID, hash)
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r),
	})
	s.st.TouchAdminLogin(ctx, a.ID)
	s.learnPanelURL(r, a)
	return hash, nil
}

func clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r)})
}

func isHTTPS(r *http.Request) bool { return httpx.IsHTTPS(r) }

// RevokeSessions ends all sessions of an admin except keepHash ("" = all).
func (s *Service) RevokeSessions(ctx context.Context, adminID int64, keepHash string) {
	half, _ := s.c.SetMembers(ctx, mfaIndex(adminID)) // sign-ins that wait for their second factor
	if len(half) > 0 {
		_ = s.c.KVDel(ctx, half...)
		_ = s.c.SetRem(ctx, mfaIndex(adminID), half...)
	}
	hashes, _ := s.c.SetMembers(ctx, sessIndex(adminID))
	var del, rem []string
	for _, h := range hashes {
		if h == keepHash {
			continue
		}
		del = append(del, sessKey(h))
		rem = append(rem, h)
	}
	_ = s.c.KVDel(ctx, del...)
	_ = s.c.SetRem(ctx, sessIndex(adminID), rem...)
}

// mfaIndex lists an account's sign-ins that wait for the second factor.
func mfaIndex(adminID int64) string { return "mfa-open:" + strconv.FormatInt(adminID, 10) }

// fromSession resolves the cookie to an active admin and slides the TTL.
func (s *Service) fromSession(ctx context.Context, r *http.Request) (*Principal, error) {
	ck, err := r.Cookie(cookieName)
	if err != nil || ck.Value == "" {
		return nil, errUnauthenticated
	}
	hash := secure.HashToken(ck.Value)
	v, ok, err := s.c.KVGet(ctx, sessKey(hash))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errUnauthenticated
	}
	id, keyID, start := sessValue(v)
	a, err := s.st.AdminByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.Disabled) {
		_ = s.c.KVDel(ctx, sessKey(hash))
		return nil, errUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	p := &Principal{Admin: a, Role: a.Role, sessID: hash}
	ttl := s.idleTTL()
	if keyID != 0 {
		// a billing system's sign-in (ssologin.go): only while its key may
		// still sign in, and no longer than ssoSessionTTL from its start
		k, ok, err := s.ssoKeyValid(ctx, a, keyID)
		if err != nil {
			return nil, err
		}
		left := time.Until(start.Add(ssoSessionTTL))
		if !ok || left <= 0 {
			_ = s.c.KVDel(ctx, sessKey(hash))
			_ = s.c.SetRem(ctx, sessIndex(a.ID), hash)
			return nil, errUnauthenticated
		}
		p.SSOKeyID, p.SSOKeyName = k.ID, k.Name
		ttl = min(ttl, left)
	}
	by, ok := s.impersonator(ctx, hash, a)
	if !ok {
		_ = s.c.KVDel(ctx, sessKey(hash), impKey(hash))
		return nil, errUnauthenticated
	}
	p.Impersonator = by
	// Only what the person does keeps the session alive: a change, or the
	// panel's activity ping – not the panel refreshing data in the background.
	// "Sign in as" sessions keep their fixed lifetime.
	if by == nil && Activity(r) {
		_ = s.c.KVExpire(ctx, sessKey(hash), ttl)
		s.indexSession(ctx, a.ID, hash)
	}
	return p, nil
}

var errUnauthenticated = errors.New("unauthenticated")

// idleTTL is how long a session lives without activity: the panels' idle
// timeout (Settings › Security), else the long session limit.
func (s *Service) idleTTL() time.Duration {
	if s.set != nil {
		if m := s.set.Get().IdleTimeoutMin; m > 0 {
			return time.Duration(m) * time.Minute
		}
	}
	return s.cfg.SessionTTL
}

// Activity tells whether a request comes from the person (a change, or a
// request the page marks with X-Activity: 1) rather than a background refresh.
func Activity(r *http.Request) bool {
	return (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.Header.Get("X-Activity") == "1"
}

// authenticate accepts the API token (Bearer) or a session cookie.
func (s *Service) authenticate(r *http.Request) (*Principal, error) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		if tok := strings.TrimPrefix(h, "Bearer "); strings.HasPrefix(tok, apiKeyPrefix) {
			return s.fromAPIKey(r.Context(), r, tok)
		}
		return s.fromAdminToken(r, strings.TrimPrefix(h, "Bearer "))
	}
	if t := r.Header.Get("X-Admin-Token"); t != "" {
		return s.fromAdminToken(r, t)
	}
	return s.fromSession(r.Context(), r)
}

// fromAdminToken authenticates the panel's ADMIN_TOKEN: owner rights, but
// only from ADMIN_TOKEN_FROM (admintoken.go).
func (s *Service) fromAdminToken(r *http.Request, tok string) (*Principal, error) {
	if s.cfg.AdminToken == "" || !secure.Equal(tok, s.cfg.AdminToken) {
		return nil, errUnauthenticated
	}
	if ip := httpx.ClientIP(r); !s.tokenFrom.allows(ip) {
		// One log line per address and minute: a leaked token used in a loop
		// must not flood the log.
		if ok, _ := s.c.KVSetNX(r.Context(), "admintoken_deny:"+ip, "1", time.Minute); ok {
			s.log.Warn("log.admin_token_remote", "ip", ip)
		}
		return nil, errAdminTokenRemote
	}
	return &Principal{Role: "owner", APIKey: true}, nil
}

// Protect wraps an admin endpoint. minRole is the role needed to read;
// state-changing methods always need at least "admin". Cookie-authenticated
// writes must carry X-Requested-With: iptvos (CSRF defense on top of SameSite).
func (s *Service) Protect(minRole string, next http.HandlerFunc) http.HandlerFunc {
	return s.protect(minRole, true, next)
}

// ProtectLead admits the owner and admins: pages whose rights no area gives
// to staff accounts.
func (s *Service) ProtectLead(next http.HandlerFunc) http.HandlerFunc {
	return s.Protect("admin", func(w http.ResponseWriter, r *http.Request) {
		if p := PrincipalFrom(r.Context()); p != nil && p.Role == "staff" {
			httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
			return
		}
		next(w, r)
	})
}

// protectSelf is for endpoints that act on the caller's own account: any
// role (including resellers) may write (CSRF header still required).
func (s *Service) protectSelf(next http.HandlerFunc) http.HandlerFunc {
	return s.protect("", false, next)
}

// ProtectAny admits every signed-in role, including resellers; read-only
// staff (viewer) cannot write. Handlers must scope data with Scope().
func (s *Service) ProtectAny(next http.HandlerFunc) http.HandlerFunc {
	return s.protect("any", false, next)
}

func (s *Service) protect(minRole string, raiseWrites bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := s.authenticate(r)
		if err != nil {
			switch {
			case errors.Is(err, errRateLimited):
				w.Header().Set("Retry-After", "60")
				var over rateError
				if errors.As(err, &over) {
					over.headers(w.Header())
					w.Header().Set("Retry-After", strconv.Itoa(over.seconds()))
				}
				httpx.Error(w, r, s.b, http.StatusTooManyRequests, "error.rate_limited")
				return
			case errors.Is(err, errKeyIP):
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.api_key_ip_denied", "ip", httpx.ClientIP(r))
				return
			case errors.Is(err, errAdminTokenRemote):
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.admin_token_local")
				return
			case errors.Is(err, errKeyExpired):
				httpx.Error(w, r, s.b, http.StatusUnauthorized, "error.api_key_expired")
				return
			case errors.Is(err, errAPIDisabled):
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.api_disabled")
				return
			}
			if !errors.Is(err, errUnauthenticated) {
				s.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
			}
			httpx.Error(w, r, s.b, http.StatusUnauthorized, "error.unauthorized")
			return
		}
		p.rate.headers(w.Header())
		write := r.Method != http.MethodGet && r.Method != http.MethodHead
		// Header-authenticated callers (token, API key) cannot be CSRF victims.
		if write && !p.APIKey && p.KeyID == 0 && r.Header.Get(csrfHeader) != "iptvos" {
			httpx.Error(w, r, s.b, http.StatusForbidden, "error.forbidden")
			return
		}
		if p.KeyID != 0 {
			if need := scopeFor(r.Method, r.URL.Path); !hasScope(p.Scopes, need) {
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.api_key_scope", "scope", need)
				return
			}
		}
		// Staff with custom rights: the area of the request decides; owner-only
		// endpoints stay closed. The own account (minRole "") is always allowed.
		if p.Role == "staff" && p.Admin != nil && minRole != "" {
			if minRole == "owner" || !staffAllows(p.Admin.Permissions, r.URL.Path, write) {
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
				return
			}
		}
		switch minRole {
		case "": // any signed-in account
		case "any":
			if write && p.Role == "viewer" {
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
				return
			}
		default:
			need := minRole
			if raiseWrites && write && roleLevel[need] < roleLevel["admin"] {
				need = "admin"
			}
			if roleLevel[p.Role] < roleLevel[need] {
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
				return
			}
		}
		if p.Admin != nil {
			r = r.WithContext(i18n.WithLang(r.Context(), s.b.ForRequest(r, p.Admin.Lang)))
		}
		if !s.resellerMay(w, r, p, write) {
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, p))
		if write {
			s.auditWrite(w, r, p, next) // every change lands in the audit log
			return
		}
		next(w, r)
	}
}

// ---- helpers -----------------------------------------------------------------

// limited counts an attempt and reports whether the limit is exceeded.
func (s *Service) limited(ctx context.Context, key string, max int64, window time.Duration) bool {
	n, err := s.c.Hit(ctx, "rl:"+key, window)
	return err == nil && n > max
}

func (s *Service) resetLimit(ctx context.Context, key string) { _ = s.c.KVDel(ctx, "rl:"+key) }

func validPassword(pw, username, email string) string {
	switch {
	case len(pw) < 10:
		return "error.password_too_short"
	case len(pw) > 72:
		return "error.password_too_long"
	case strings.EqualFold(pw, username) || strings.EqualFold(pw, email):
		return "error.password_like_username"
	}
	return ""
}

func hash(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), 12)
	return string(h), err
}

// baseURL is the panel's public origin for e-mail links to account a: a
// reseller's domain counts only when a sits under that reseller – a reset
// asked for somebody else's account with a reseller's Host must not send
// the victim to the reseller's domain.
func (s *Service) baseURL(r *http.Request, a *store.Admin) string {
	learned := ""
	if s.set != nil {
		learned = s.set.Get().PanelURL
	}
	return linkbase.Base(r, s.cfg.PublicURL, learned, func(host string) bool {
		owner, ok := s.brands.Owner(r.Context(), host)
		return ok && a != nil && (owner == a.ID || s.st.InChain(r.Context(), owner, a.ID))
	})
}

// errNoLinkBase: no trusted address for e-mail links yet (no PUBLIC_URL, no
// known domain, the owner has not signed in yet).
var errNoLinkBase = errors.New("no trusted panel address for e-mail links: set PUBLIC_URL")

// IsNoLinkBase: err is the missing PUBLIC_URL (a configuration error the
// admin can act on, not an internal one).
func IsNoLinkBase(err error) bool { return errors.Is(err, errNoLinkBase) }

// learnPanelURL remembers the address the owner opens the panel under, for
// e-mail links while PUBLIC_URL is not set.
func (s *Service) learnPanelURL(r *http.Request, a *store.Admin) {
	if s.set == nil || a.Role != "owner" {
		return
	}
	if u := linkbase.Learn(r, s.cfg.PublicURL); u != "" && u != s.set.Get().PanelURL {
		if _, err := s.set.Update(r.Context(), map[string]any{"panel_url": u}); err != nil {
			s.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
		}
	}
}

// AdminView is the JSON shape of an admin (no secrets).
type AdminView struct {
	ID                int64             `json:"id"`
	Username          string            `json:"username"`
	Email             string            `json:"email"`
	Role              string            `json:"role"`
	Disabled          bool              `json:"disabled"`
	TOTPEnabled       bool              `json:"totp_enabled"`
	RecoveryCodes     int               `json:"recovery_codes_left"`
	Passkeys          int               `json:"passkeys"` // the signed-in account's own (me)
	Lang              string            `json:"lang_preference"`
	LastLoginAt       *time.Time        `json:"last_login_at"`
	CreatedAt         time.Time         `json:"created_at"`
	ParentID          *int64            `json:"parent_id"`
	Credits           credit.Amount     `json:"credits"`
	DNS               string            `json:"dns"`
	Company           string            `json:"company"`
	Notes             string            `json:"notes"`        // the team's, only in its answers
	ParentNotes       string            `json:"parent_notes"` // the reseller's own about an account below it, only in its answers
	EmailVerified     bool              `json:"email_verified"`
	LineCount         int               `json:"line_count"`
	Permissions       map[string]string `json:"permissions,omitempty"` // role "staff"
	BrandName         string            `json:"brand_name"`
	BrandLogo         string            `json:"brand_logo"`
	BrandColor        string            `json:"brand_color"`
	BrandSupport      string            `json:"brand_support"`
	BrandAllowed      bool              `json:"brand_allowed"`        // may set its own brand and domain (the permission "brand", it and every account above)
	CreditsLowAt      credit.Amount     `json:"credits_low_at"`       // credits.low threshold (0 = off)
	LinesPaused       bool              `json:"lines_paused"`         // its own pause (an account above may pause it too)
	LinesPausedByTeam bool              `json:"lines_paused_by_team"` // the team paused them: only the team resumes them
	GroupID           *int              `json:"group_id"`             // reseller accounts: the group
	GroupName         string            `json:"group_name"`           //
}

// view is a as p sees it: the notes about it are p's own (NotesFor).
func view(p *Principal, a *store.Admin) AdminView {
	v := AdminView{ID: a.ID, Username: a.Username, Email: a.Email, Role: a.Role, Disabled: a.Disabled,
		TOTPEnabled: a.TOTPEnabled, RecoveryCodes: len(a.RecoveryCodes), Lang: a.Lang,
		LastLoginAt: a.LastLoginAt, CreatedAt: a.CreatedAt, ParentID: a.ParentID, Credits: a.Credits,
		DNS: a.DNS, Company: a.Company, EmailVerified: a.EmailVerified,
		BrandName: a.BrandName, BrandLogo: a.BrandLogo, BrandColor: a.BrandColor, BrandSupport: a.BrandSupport, BrandAllowed: a.MayBrand(), CreditsLowAt: a.CreditsLowAt, LinesPaused: a.LinesPaused, LinesPausedByTeam: a.LinesPaused && a.LinesPausedByStaff,
		GroupID: a.GroupID, GroupName: a.GroupName}
	if a.Role == "staff" {
		v.Permissions = a.Permissions
	}
	v.Notes, v.ParentNotes = a.NotesFor(p.IsStaff(), p.ID())
	return v
}

// ownView is what a signed-in account sees of itself.
func ownView(a *store.Admin) AdminView { return view(&Principal{Admin: a, Role: a.Role}, a) }

// IsStaff: operator accounts (and the API token) see everything.
func (p *Principal) IsStaff() bool { return p.APIKey || roleLevel[p.Role] > 0 }

// ID of the signed-in account (0 for the API token).
func (p *Principal) ID() int64 {
	if p.Admin == nil {
		return 0
	}
	return p.Admin.ID
}

// Scope returns the account ids whose lines the principal may manage, or nil
// for "all" (staff). A reseller account manages its own lines and those of
// every account below it.
func (s *Service) Scope(ctx context.Context, p *Principal) ([]int64, error) {
	if p.IsStaff() {
		return nil, nil
	}
	kids, err := s.st.SubtreeIDs(ctx, p.Admin.ID)
	if err != nil {
		return nil, err
	}
	return append([]int64{p.Admin.ID}, kids...), nil
}

// TrialDefaults are the panel's default test line limits (Settings › General).
func (s *Service) TrialDefaults() store.TrialDefaults {
	if s.set == nil {
		return store.TrialDefaults{}
	}
	v := s.set.Get()
	return store.TrialDefaults{PerDay: v.TrialsPerDay, MaxActive: v.TrialsMaxActive}
}

// Rights are the effective rights of the principal (the team and the API
// token: all).
func (s *Service) Rights(ctx context.Context, p *Principal) (store.Effective, error) {
	if p.IsStaff() || p.Admin == nil {
		return store.AllRights(s.TrialDefaults()), nil
	}
	return s.st.EffectiveRights(ctx, p.Admin, s.TrialDefaults())
}

// SealPassword / OpenPassword encrypt line passwords so M3U links can be shown.
func (s *Service) SealPassword(pw string) string { return s.box.Seal(pw) }

func (s *Service) OpenPassword(sealed string) (string, error) { return s.box.Open(sealed) }
