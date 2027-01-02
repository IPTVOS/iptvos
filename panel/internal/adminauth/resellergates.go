package adminauth

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// What stops a reseller account before any handler runs, on every route it
// can reach (the panel's API and /api/v1 alike: both go through protect):
//
//   - a maintenance window that leaves the reseller panel open for reading:
//     every change is refused, for sessions and API keys;
//   - the group's right "require_2fa": a session of an account without a
//     second factor reaches only its own account, the two-factor setup and
//     its passkeys until it has one. API keys are no sign-in and keep
//     working; a new key needs a session, so it needs the second factor.
//     A session a billing system's sign-in link opened cannot set one up
//     (selfOnly): it is refused with the way to do it, the account's own
//     sign-in.

// SetResellerReadOnly sets what tells whether the reseller panel is read
// only now (a running maintenance window, admin.Handler).
func (s *Service) SetResellerReadOnly(fn func() bool) { s.readOnly = fn }

// readOnlyOpen: the writes a read-only reseller panel still takes. They
// change nothing of the panel's data: the session's idle clock, a notice
// marked as read, and the account's own sign-in (its second factor, its
// passkeys, closing its other sessions), so an account that has to set up a
// second factor can do so during the window. (Signing out is no protected
// route.)
func readOnlyOpen(path string) bool {
	return path == "/api/auth/touch" || path == "/api/auth/notice/dismiss" || path == "/api/auth/sessions/revoke-others" ||
		strings.HasPrefix(path, "/api/auth/2fa/") || strings.HasPrefix(path, "/api/auth/passkeys")
}

// setupOpen: what an account reaches while it still has to set up its
// second factor.
func setupOpen(path string, write bool) bool {
	return (path == "/api/auth/me" && !write) || path == "/api/auth/touch" ||
		strings.HasPrefix(path, "/api/auth/2fa/") || strings.HasPrefix(path, "/api/auth/passkeys")
}

// resellerMay applies both rules; it writes the refusal itself.
func (s *Service) resellerMay(w http.ResponseWriter, r *http.Request, p *Principal, write bool) bool {
	if p.Admin == nil || !store.IsResellerRole(p.Role) {
		return true
	}
	path := r.URL.Path
	if write && s.readOnly != nil && s.readOnly() && !readOnlyOpen(path) {
		httpx.Error(w, r, s.b, http.StatusServiceUnavailable, "error.maintenance_read_only")
		return false
	}
	// A key is no sign-in; whoever signed in as the account (the team, the
	// account above) cannot set up its second factor and is not held up.
	if p.KeyID != 0 || p.Impersonator != nil || setupOpen(path, write) {
		return true
	}
	need, err := s.needsSecondFactor(r.Context(), p.Admin)
	if err != nil {
		s.internal(w, r, err)
		return false
	}
	if need {
		key := "error.2fa_setup_required"
		if p.SSOKeyID != 0 { // a billing system's sign-in sets up nothing of the account: it says where to
			key = "error.2fa_setup_sso"
		}
		httpx.Error(w, r, s.b, http.StatusForbidden, key)
		return false
	}
	return true
}

// needsSecondFactor: the account's group (or one above it) requires
// two-factor sign-in and the account has neither an authenticator app nor a
// passkey yet.
func (s *Service) needsSecondFactor(ctx context.Context, a *store.Admin) (bool, error) {
	if a == nil || !store.IsResellerRole(a.Role) || a.TOTPEnabled {
		return false, nil
	}
	rights, err := s.st.EffectiveRights(ctx, a, s.TrialDefaults())
	if err != nil || !rights.Require2FA {
		return false, err
	}
	n, err := s.st.PasskeyCount(ctx, a.ID)
	return n == 0, err
}

// ---- the group's notice ------------------------------------------------------
//
//	GET  /api/auth/notice          {notice: {text, until, dismissable} | null}
//	POST /api/auth/notice/dismiss  the account has read it (a notice that may be dismissed)
func (s *Service) registerNotice(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/notice", s.protectSelf(s.accountOnly(s.myNotice)))
	mux.HandleFunc("POST /api/auth/notice/dismiss", s.protectSelf(s.selfOnly(s.dismissNotice)))
}

func (s *Service) myNotice(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var n *store.GroupNotice
	if store.IsResellerRole(p.Role) {
		var err error
		if n, err = s.st.NoticeFor(r.Context(), p.ID()); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"notice": n})
}

func (s *Service) dismissNotice(w http.ResponseWriter, r *http.Request) {
	// ErrNotFound: nothing to dismiss, or a notice that stays – the same answer
	if err := s.st.DismissNotice(r.Context(), PrincipalFrom(r.Context()).ID()); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
