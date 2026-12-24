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
	Expires          time.Time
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
	u, err := url.Parse(c.Origin)
	if err != nil {
		return nil, errNotFound
	}
	wa, err := webauthn.New(&webauthn.Config{RPID: u.Hostname(), RPDisplayName: "11Pay", RPOrigins: []string{c.Origin}, AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired, ResidentKey: protocol.ResidentKeyRequirementRequired}})
	if err != nil {
		return nil, bad("origin", "Check the console origin.")
	}
	var in struct {
		proofFields
		ID       string
		Response json.RawMessage
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if c.ceremonies == nil {
		c.ceremonies = map[string]ceremony{}
	}
	for k, v := range c.ceremonies {
		if !now.Before(v.Expires) {
			delete(c.ceremonies, k)
		}
	}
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
			flow.Browser, flow.Binding = sessionID(r), hash(string(sec.Verifier)+identityBinding(a))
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
	if !ok || len(in.Response) == 0 || register != (flow.Browser != "") {
		return nil, denied
	}
	delete(c.ceremonies, in.ID)
	req, _ := http.NewRequest(http.MethodPost, c.Origin, bytes.NewReader(in.Response))
	req.Header.Set("Content-Type", "application/json")
	if register {
		if flow.Browser != sessionID(r) || flow.Binding != hash(string(sec.Verifier)+identityBinding(a)) || len(sec.Keys) >= 8 {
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
		return nil, s.j.put(securityKey(a), sec)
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
		if err := c.signIn(w, r, actor, now); err != nil {
			return nil, err
		}
		s.logAction(actor.Name, actor.Store, "passkey login", "Success")
		return c.workspace(s, actor, actor), nil
	}
	return nil, denied
}
func (c *console) signIn(w http.ResponseWriter, r *http.Request, a operator, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, v := range c.sessions {
		if !now.Before(v.Expires) {
			delete(c.sessions, id)
		}
	}
	delete(c.sessions, sessionID(r))
	if len(c.sessions) >= 512 {
		return busy
	}
	key := token(32)
	c.sessions[hash(key)] = consoleSession{User: a, Expires: now.Add(8 * time.Hour), Started: now}
	http.SetCookie(w, &http.Cookie{Name: sessionName, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Value: key, MaxAge: 8 * 3600})
	return nil
}
