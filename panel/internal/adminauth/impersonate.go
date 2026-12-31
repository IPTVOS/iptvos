package adminauth

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// "Sign in as": the team (or an account above in the reseller tree) opens the
// reseller panel as one of its reseller accounts – to see exactly what the
// reseller sees, or to help. The own session is kept in a second cookie and
// comes back with "Back to my account"; account security (password, 2FA, API
// keys, sessions) stays closed while signed in as someone else, and every
// change is audited with both names.

const returnCookie = "iptvos_return"

// session hash -> "<id of the account behind it>:<hash of its own session>"
func impKey(hash string) string { return "asi:" + hash }

func (s *Service) registerImpersonation(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/accounts/{id}/impersonate", s.ProtectAny(s.impersonate))
	mux.HandleFunc("POST /api/auth/impersonate/end", s.endImpersonation)
}

// mayImpersonate: owners and admins may sign in as every reseller account,
// reseller accounts as every account further down their tree. Staff with
// custom rights and viewers may not: as the reseller they would have all of
// its rights, beyond their own.
func (s *Service) mayImpersonate(ctx context.Context, p *Principal, t *store.Admin) bool {
	if p.Admin == nil || !store.IsResellerRole(t.Role) || t.ID == p.Admin.ID {
		return false
	}
	switch {
	case p.Role == "owner" || p.Role == "admin":
		return true
	case store.IsResellerRole(p.Role):
		if canManage(p, t) {
			return true
		}
		ok, err := s.st.IsAncestor(ctx, p.ID(), t.ID)
		return err == nil && ok
	}
	return false
}

func (s *Service) impersonate(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	if p.Admin == nil || p.KeyID != 0 {
		s.fail(w, r, http.StatusForbidden, "error.session_required") // needs the browser session to come back to
		return
	}
	if p.Impersonator != nil {
		s.fail(w, r, http.StatusConflict, "error.impersonating")
		return
	}
	if p.SSOKeyID != 0 { // a billing system's sign-in stays the key's account
		s.fail(w, r, http.StatusForbidden, "error.sso_session")
		return
	}
	a, ok := s.target(w, r, true)
	if !ok {
		return
	}
	if !s.mayImpersonate(r.Context(), p, a) {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	if a.Disabled {
		s.fail(w, r, http.StatusConflict, "error.account_disabled")
		return
	}
	own, err := r.Cookie(cookieName)
	if err != nil || own.Value == "" {
		s.fail(w, r, http.StatusForbidden, "error.session_required")
		return
	}
	ctx := r.Context()
	token := secure.RandomToken(32)
	hash := secure.HashToken(token)
	// Bound to the own session: it ends when that one does (sign-out, revoked, password changed).
	if err := s.c.KVSet(ctx, impKey(hash), strconv.FormatInt(p.Admin.ID, 10)+":"+p.sessID, s.cfg.SessionTTL); err != nil {
		s.internal(w, r, err)
		return
	}
	if err := s.c.KVSet(ctx, sessKey(hash), strconv.FormatInt(a.ID, 10), s.cfg.SessionTTL); err != nil {
		s.internal(w, r, err)
		return
	}
	_ = s.c.SetAdd(ctx, sessIndex(a.ID), hash, 30*24*time.Hour) // ends with the account's other sessions
	// No TouchAdminLogin: the account's last sign-in stays the reseller's own.
	setSessionCookie(w, r, returnCookie, own.Value)
	setSessionCookie(w, r, cookieName, token)
	s.log.Info("log.admin_impersonate", "user", p.Admin.Username, "as", a.Username, "ip", httpx.ClientIP(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"admin": ownView(a), "panel": s.panelPath(a.Role)})
}

// endImpersonation closes the session as the other account and brings the own
// session back. Without one (expired, signed out elsewhere) the caller is
// simply signed out.
func (s *Service) endImpersonation(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(csrfHeader) != "iptvos" {
		httpx.Error(w, r, s.b, http.StatusForbidden, "error.forbidden")
		return
	}
	ctx := r.Context()
	panel := ""
	if ck, err := r.Cookie(cookieName); err == nil && ck.Value != "" {
		hash := secure.HashToken(ck.Value)
		if by, ok, _ := s.c.KVGet(ctx, impKey(hash)); ok {
			as := ""
			if v, ok, _ := s.c.KVGet(ctx, sessKey(hash)); ok {
				id, _, _ := sessValue(v)
				_ = s.c.SetRem(ctx, sessIndex(id), hash)
				if t, err := s.st.AdminByID(ctx, id); err == nil {
					as = t.Username
				}
			}
			_ = s.c.KVDel(ctx, sessKey(hash), impKey(hash))
			if byID, _, _ := parseImp(by); byID > 0 {
				if a, err := s.st.AdminByID(ctx, byID); err == nil {
					s.auditImpersonation(r, a, as, "impersonate_end")
				}
			}
		}
	}
	clearNamedCookie(w, r, returnCookie)
	if back, err := r.Cookie(returnCookie); err == nil && back.Value != "" {
		if v, ok, _ := s.c.KVGet(ctx, sessKey(secure.HashToken(back.Value))); ok {
			id, _, _ := sessValue(v)
			if a, err := s.st.AdminByID(ctx, id); err == nil && !a.Disabled {
				setSessionCookie(w, r, cookieName, back.Value)
				panel = s.panelPath(a.Role)
			}
		}
	}
	if panel == "" {
		clearCookie(w, r)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"panel": panel})
}

func parseImp(v string) (byID int64, ownHash string, ok bool) {
	id, own, found := strings.Cut(v, ":")
	byID, _ = strconv.ParseInt(id, 10, 64)
	return byID, own, found && byID > 0 && own != ""
}

// impersonator returns the account behind a session opened with "sign in as"
// (nil for an ordinary session). The session is no longer valid (ok false)
// once that account is gone or disabled, its own session has ended, or it may
// no longer sign in as the target. Its lifetime is fixed (not extended by use);
// the own session is kept alive meanwhile.
func (s *Service) impersonator(ctx context.Context, hash string, target *store.Admin) (by *store.Admin, ok bool) {
	v, found, err := s.c.KVGet(ctx, impKey(hash))
	if err != nil || !found {
		return nil, err == nil
	}
	id, ownHash, valid := parseImp(v)
	if !valid {
		return nil, false
	}
	if own, found, err := s.c.KVGet(ctx, sessKey(ownHash)); err != nil || !found || own != strconv.FormatInt(id, 10) {
		return nil, false
	}
	a, err := s.st.AdminByID(ctx, id)
	if err != nil || a.Disabled || !s.mayImpersonate(ctx, &Principal{Admin: a, Role: a.Role}, target) {
		return nil, false
	}
	_ = s.c.KVExpire(ctx, sessKey(ownHash), s.cfg.SessionTTL)
	return a, true
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, name, value string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r)})
}

func clearNamedCookie(w http.ResponseWriter, r *http.Request, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r)})
}

func (s *Service) auditImpersonation(r *http.Request, by *store.Admin, as, action string) {
	id := by.ID
	s.recordAudit(store.AuditEntry{Action: "auth." + action, TargetType: "auth", TargetName: as, Status: http.StatusOK,
		IP: httpx.ClientIP(r), ActorID: &id, Actor: by.Username, Role: by.Role})
}
