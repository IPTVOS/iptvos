package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

type securityKeyEntry struct {
	ID    string
	Added time.Time
	Key   webauthn.Credential
}
type passIdentity struct {
	account operator
	keys    []securityKeyEntry
}

func (u passIdentity) WebAuthnID() []byte {
	return []byte(hash("passkey/" + securityKey(u.account) + identityBinding(u.account)))
}
func (u passIdentity) WebAuthnName() string        { return u.account.Name }
func (u passIdentity) WebAuthnDisplayName() string { return u.account.Name }
func (u passIdentity) WebAuthnCredentials() []webauthn.Credential {
	var out []webauthn.Credential
	for _, k := range u.keys {
		out = append(out, k.Key)
	}
	return out
}

type ceremony struct {
	Session          webauthn.SessionData
	Browser, Binding string
	Action           string // the one action that a proof is good for
	Expires          time.Time
}

type passkeyAnswer struct {
	ID       string
	Response json.RawMessage
}

func (c *console) webauthn() (*webauthn.WebAuthn, error) {
	u, err := url.Parse(c.Origin)
	if err != nil {
		return nil, errNotFound
	}
	wa, err := webauthn.New(&webauthn.Config{RPID: u.Hostname(), RPDisplayName: "11Pay", RPOrigins: []string{c.Origin}, AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired, ResidentKey: protocol.ResidentKeyRequirementRequired}})
	if err != nil {
		return nil, bad("origin", "Check the console origin.")
	}
	return wa, nil
}

func proofBinding(a operator, sec accountSecurity) string {
	return hash(string(sec.Verifier) + identityBinding(a))
}

// beginProof asks a passkey of the signed-in user to confirm one action.
func (c *console) beginProof(s *server, a operator, r *http.Request) (any, error) {
	var in struct{ For string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	now, sec := s.now(), s.security(a)
	if !c.sessionActive(s, a, r) {
		return nil, denied
	}
	c.expireCeremonies(now)
	if len(sec.Keys) == 0 || in.For == "" || len(in.For) > 40 {
		return nil, errNotFound
	}
	wa, err := c.webauthn()
	if err != nil {
		return nil, err
	}
	options, sd, err := wa.BeginLogin(passIdentity{a, sec.Keys}, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, denied
	}
	id := token(24)
	// One open proof per session. Visitors at the sign-in page cannot fill these.
	for k, v := range c.proofs {
		if v.Browser == sessionID(r) {
			delete(c.proofs, k)
		}
	}
	c.proofs[id] = ceremony{Session: *sd, Browser: sessionID(r), Binding: proofBinding(a, sec), Action: in.For, Expires: now.Add(3 * time.Minute)}
	return map[string]any{"id": id, "options": options}, nil
}

func (c *console) expireCeremonies(now time.Time) {
	if c.ceremonies == nil {
		c.ceremonies = map[string]ceremony{}
	}
	if c.proofs == nil {
		c.proofs = map[string]ceremony{}
	}
	for _, open := range []map[string]ceremony{c.ceremonies, c.proofs} {
		for k, v := range open {
			if !now.Before(v.Expires) {
				delete(open, k)
			}
		}
	}
}

// passkeyProof checks the answer. It holds once, in the same session, for the
// action it was requested for. The caller holds authMu.
func (c *console) passkeyProof(s *server, a operator, r *http.Request, p passkeyAnswer, now time.Time) error {
	invalid := bad("proof", "The passkey was not confirmed. Try again.")
	sec := s.security(a)
	flow, ok := c.proofs[p.ID]
	if !ok || flow.Action == "" || len(p.Response) == 0 {
		return invalid
	}
	delete(c.proofs, p.ID)
	if !now.Before(flow.Expires) || flow.Action != r.PathValue("action") || flow.Browser != sessionID(r) || flow.Binding != proofBinding(a, sec) || sec.Binding != identityBinding(a) {
		return invalid
	}
	wa, err := c.webauthn()
	if err != nil {
		return err
	}
	req, _ := http.NewRequest(http.MethodPost, c.Origin, bytes.NewReader(p.Response))
	req.Header.Set("Content-Type", "application/json")
	key, err := wa.FinishLogin(passIdentity{a, sec.Keys}, flow.Session, req)
	if err != nil || key.Authenticator.CloneWarning || !key.Flags.UserVerified {
		return invalid
	}
	for i, k := range sec.Keys {
		if bytes.Equal(k.Key.ID, key.ID) {
			sec.Keys[i].Key = *key
			return s.j.put(securityKey(a), sec)
		}
	}
	return invalid
}

func (c *console) passkeys(s *server, w http.ResponseWriter, r *http.Request, a operator) (any, error) {
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	now := s.now()
	if err := c.budget(now); err != nil {
		return nil, err
	}
	c.attempts--
	action := r.PathValue("action")
	wa, err := c.webauthn()
	if err != nil {
		return nil, err
	}
	var in struct {
		proofFields
		ID       string
		Response json.RawMessage
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	c.expireCeremonies(now)
	register := action == "passkey-add" || action == "passkey-save"
	if register || action == "passkey-remove" {
		if !c.sessionActive(s, a, r) {
			return nil, denied
		}
		if action != "passkey-save" {
			if err := c.permission(s, a, r, in.proofFields); err != nil {
				return nil, err
			}
		}
	}
	sec := s.security(a)
	identity := passIdentity{a, sec.Keys}
	switch action {
	case "passkey-remove":
		for i, k := range sec.Keys {
			if k.ID == in.ID {
				sec.Keys = append(sec.Keys[:i], sec.Keys[i+1:]...)
				if err := s.j.put(securityKey(a), sec); err != nil {
					return nil, err
				}
				c.revokeUser(a.Name)
				return nil, nil
			}
		}
		return nil, errNotFound
	case "passkey-options", "passkey-add":
		if len(c.ceremonies) >= 128 {
			return nil, busy
		}
		var options any
		var sd *webauthn.SessionData
		flow := ceremony{Expires: now.Add(3 * time.Minute)}
		if register {
			if len(sec.Keys) >= 8 {
				return nil, bad("limit", "Remove an existing passkey first.")
			}
			options, sd, err = wa.BeginRegistration(identity, webauthn.WithExclusions(webauthn.Credentials(identity.WebAuthnCredentials()).CredentialDescriptors()))
			flow.Browser, flow.Binding = sessionID(r), proofBinding(a, sec)
		} else {
			options, sd, err = wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
		}
		if err != nil {
			return nil, denied
		}
		flow.Session = *sd
		id := token(24)
		c.ceremonies[id] = flow
		return map[string]any{"id": id, "options": options}, nil
	}
	flow, ok := c.ceremonies[in.ID]
	if !ok || flow.Action != "" || len(in.Response) == 0 || register != (flow.Browser != "") {
		return nil, denied
	}
	delete(c.ceremonies, in.ID)
	req, _ := http.NewRequest(http.MethodPost, c.Origin, bytes.NewReader(in.Response))
	req.Header.Set("Content-Type", "application/json")
	if register {
		if flow.Browser != sessionID(r) || flow.Binding != proofBinding(a, sec) || len(sec.Keys) >= 8 {
			return nil, denied
		}
		credential, err := wa.FinishRegistration(identity, flow.Session, req)
		if err != nil || !credential.Flags.UserVerified {
			return nil, denied
		}
		for _, v := range sec.Keys {
			if bytes.Equal(v.Key.ID, credential.ID) {
				return nil, bad("duplicate", "This passkey is already enrolled.")
			}
		}
		sec.Keys = append(sec.Keys, securityKeyEntry{token(12), now, *credential})
		if err := s.j.put(securityKey(a), sec); err != nil {
			return nil, err
		}
		// Whoever else is signed in may have started to add a factor of
		// their own before this passkey protected the account.
		c.mu.Lock()
		defer c.mu.Unlock()
		for id, v := range c.sessions {
			if v.User.Name != a.Name {
				continue
			}
			if id != sessionID(r) {
				delete(c.sessions, id)
				continue
			}
			v.Pending, v.Until = "", time.Time{}
			c.sessions[id] = v
		}
		return nil, nil
	}
	user, key, err := wa.FinishPasskeyLogin(func(rawID, handle []byte) (webauthn.User, error) {
		for _, m := range c.directory(s) {
			if m.blocked() {
				continue
			}
			p := passIdentity{account: m.User}
			if !bytes.Equal(p.WebAuthnID(), handle) {
				continue
			}
			sec = s.security(m.User)
			if sec.Binding != identityBinding(m.User) {
				return nil, denied
			}
			p.keys = sec.Keys
			return p, nil
		}
		return nil, denied
	}, flow.Session, req)
	if err != nil || key.Authenticator.CloneWarning || !key.Flags.UserVerified {
		return nil, denied
	}
	actor := user.(passIdentity).account
	for i, k := range sec.Keys {
		if !bytes.Equal(k.Key.ID, key.ID) {
			continue
		}
		sec.Keys[i].Key = *key
		if err := s.j.put(securityKey(actor), sec); err != nil {
			return nil, err
		}
		if err := c.signIn(s, w, r, actor, now); err != nil {
			return nil, err
		}
		s.logAction(actor.Name, actor.Store, "passkey login", "Success")
		return c.workspace(s, actor, actor), nil
	}
	return nil, denied
}

// A user keeps the ten newest sessions. When the total that bounds memory is
// reached, the oldest one that is not of the administrator ends.
const userSessions, allSessions = 10, 4096

func (c *console) signIn(s *server, w http.ResponseWriter, r *http.Request, a operator, now time.Time) error {
	runs := map[string]bool{}
	for _, m := range c.directory(s) {
		runs[m.User.Name] = m.Platform || m.Access == "admin"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	mine, oldest, drop := 0, "", ""
	for id, v := range c.sessions {
		if id == sessionID(r) || !now.Before(v.Expires) {
			delete(c.sessions, id)
			continue
		}
		if !runs[v.User.Name] && (drop == "" || v.Started.Before(c.sessions[drop].Started)) {
			drop = id
		}
		if v.User.Name == a.Name {
			mine++
			if oldest == "" || v.Started.Before(c.sessions[oldest].Started) {
				oldest = id
			}
		}
	}
	if mine >= userSessions {
		delete(c.sessions, oldest)
	} else if len(c.sessions) >= allSessions {
		if drop == "" {
			return busy
		}
		delete(c.sessions, drop)
	}
	key := token(32)
	c.sessions[hash(key)] = consoleSession{User: a, Expires: now.Add(8 * time.Hour), Started: now}
	http.SetCookie(w, &http.Cookie{Name: sessionName, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Value: key, MaxAge: 8 * 3600})
	return nil
}

// resetPasskeys is for a user who lost every passkey. Only the operator can
// call it, on the server itself. Password and authenticator stay.
func (s *server) resetPasskeys(r *http.Request) (any, error) {
	c := s.console
	if c == nil {
		return nil, errNotFound
	}
	c.authMu.Lock()
	defer c.authMu.Unlock()
	m, ok := c.member(s, r.PathValue("name"))
	if !ok || m.User.Name != r.PathValue("name") {
		return nil, errNotFound
	}
	sec := s.security(m.User)
	sec.Keys = nil
	if err := s.j.put(securityKey(m.User), sec); err != nil {
		return nil, err
	}
	c.revokeUser(m.User.Name)
	s.logAction(m.User.Name, m.User.Store, "passkeys reset on the server", "Success")
	return map[string]string{"status": "passkeys removed"}, nil
}
