package adminauth

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Single sign-on of a billing system ("Open in panel" in WHMCS): with a key
// that has panel:login, POST /api/v1/sso asks for a sign-in link to the
// panel as the key's account. The link is good once and for 60 seconds, and
// only while its key is: when the link is opened, the key must still be
// there with panel:login, the API still allowed for the account, and the
// address the link was asked from still in the key's allow-list.
//
// The session it starts is the account's rights in the panel, but marked as
// the key's (the session's value, see sessValue): it ends when the key is
// revoked or loses panel:login, or the account loses the API; it lasts at
// most ssoSessionTTL (the idle timeout still applies); and it cannot change
// the account itself (selfOnly: password, second factor, passkeys, API keys,
// other sessions, profile) nor sign in as another account. The account's
// password, second factor and last sign-in stay as they are. The request is
// in the audit log like every API write, the sign-in in the panel's log
// with the key, and the session's writes in the audit log with the key.

const (
	ssoLinkTTL    = 60 * time.Second
	ssoSessionTTL = 2 * time.Hour
)

func ssoKey(hash string) string { return "asso:" + hash }

// ssoGrant is what a sign-in link stands for.
type ssoGrant struct {
	AdminID int64  `json:"a"`
	KeyID   int64  `json:"k"`
	IP      string `json:"ip"` // the address the link was asked from
	Page    string `json:"p"`
}

// SSOLink returns a one-time sign-in link for the account of the key p is
// signed in with; it opens the panel at page (a path inside the account's
// panel, "" = its start).
func (s *Service) SSOLink(ctx context.Context, r *http.Request, p *Principal, page string) (string, time.Time, error) {
	if p == nil || p.Admin == nil || p.KeyID == 0 {
		return "", time.Time{}, errors.New("sign-in links are made with a personal API key")
	}
	base := s.baseURL(r, p.Admin)
	if base == "" {
		return "", time.Time{}, errNoLinkBase
	}
	v, err := json.Marshal(ssoGrant{AdminID: p.Admin.ID, KeyID: p.KeyID, IP: httpx.ClientIP(r), Page: page})
	if err != nil {
		return "", time.Time{}, err
	}
	token := secure.RandomToken(32)
	if err := s.c.KVSet(ctx, ssoKey(secure.HashToken(token)), string(v), ssoLinkTTL); err != nil {
		return "", time.Time{}, err
	}
	return base + "/api/auth/sso?t=" + token, time.Now().Add(ssoLinkTTL), nil
}

// ssoKeyValid returns the key behind a sign-in link or an SSO session while
// it may still sign in as account a: there, of a, with panel:login, and the
// API allowed for a. ok false otherwise (err only for a failed lookup).
func (s *Service) ssoKeyValid(ctx context.Context, a *store.Admin, keyID int64) (*store.APIKey, bool, error) {
	k, err := s.st.APIKeyByID(ctx, keyID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if k.AdminID != a.ID || !slices.Contains(k.Scopes, ScopePanelLogin) || k.Expired(time.Now()) {
		return nil, false, nil
	}
	ok, err := s.APIAllowed(ctx, a)
	if err != nil || !ok {
		return nil, false, err
	}
	return k, true, nil
}

// ssoSignIn opens the link: the token is taken (it works once), the key is
// checked again, the session starts and a small page sends the browser on
// (see supportSignIn for why not a redirect).
func (s *Service) ssoSignIn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	token := r.URL.Query().Get("t")
	v, ok, err := s.c.KVTake(ctx, ssoKey(secure.HashToken(token)))
	var g ssoGrant
	if token == "" || err != nil || !ok || json.Unmarshal([]byte(v), &g) != nil || g.KeyID == 0 {
		http.Error(w, "This sign-in link is not valid any more. Open it again from your billing system.", http.StatusGone)
		return
	}
	a, err := s.st.AdminByID(ctx, g.AdminID)
	if err != nil || a.Disabled {
		http.Error(w, "This account is not available.", http.StatusGone)
		return
	}
	k, ok, err := s.ssoKeyValid(ctx, a, g.KeyID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if !ok || !ipAllowed(k.AllowedIPs, g.IP) {
		http.Error(w, "The API key of this sign-in link no longer allows it. Check the key in the panel, then open the link again from your billing system.", http.StatusGone)
		return
	}
	if err := s.ssoSession(ctx, w, r, a, k.ID); err != nil {
		s.internal(w, r, err)
		return
	}
	s.log.Info("log.admin_sso_signin", "user", a.Username, "key", k.Name+" (#"+strconv.FormatInt(k.ID, 10)+")", "ip", httpx.ClientIP(r))
	to := html.EscapeString(s.panelPath(a.Role) + "/" + strings.TrimPrefix(g.Page, "/"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta name="robots" content="noindex">` +
		`<meta http-equiv="refresh" content="0;url=` + to + `"><title>Signing in</title><a href="` + to + `">Continue</a>`))
}

// ssoSession is a session of the account marked as key keyID's, started
// now; like supportSession it leaves the last sign-in and the learned
// address alone.
func (s *Service) ssoSession(ctx context.Context, w http.ResponseWriter, r *http.Request, a *store.Admin, keyID int64) error {
	token := secure.RandomToken(32)
	hash := secure.HashToken(token)
	if err := s.c.KVSet(ctx, sessKey(hash), ssoSessValue(a.ID, keyID, time.Now()), min(s.idleTTL(), ssoSessionTTL)); err != nil {
		return err
	}
	_ = s.c.SetAdd(ctx, sessIndex(a.ID), hash, 30*24*time.Hour) // ends with the account's other sessions
	setSessionCookie(w, r, cookieName, token)
	return nil
}

// A session's value is the account's id; an SSO session's adds the key and
// its start: "<admin id> sso <key id> <unix start>".
func ssoSessValue(adminID, keyID int64, start time.Time) string {
	return strconv.FormatInt(adminID, 10) + " sso " + strconv.FormatInt(keyID, 10) + " " + strconv.FormatInt(start.Unix(), 10)
}

// sessValue reads a session's value: the account, and for an SSO session
// its key and start (keyID 0 = an ordinary session). A value that is
// neither gives id 0, which no account has.
func sessValue(v string) (adminID, keyID int64, start time.Time) {
	f := strings.Fields(v)
	switch {
	case len(f) == 1:
		adminID, _ = strconv.ParseInt(f[0], 10, 64)
		return adminID, 0, time.Time{}
	case len(f) == 4 && f[1] == "sso":
		id, err1 := strconv.ParseInt(f[0], 10, 64)
		k, err2 := strconv.ParseInt(f[2], 10, 64)
		t, err3 := strconv.ParseInt(f[3], 10, 64)
		if err1 == nil && err2 == nil && err3 == nil && k > 0 {
			return id, k, time.Unix(t, 0)
		}
	}
	return 0, 0, time.Time{}
}
