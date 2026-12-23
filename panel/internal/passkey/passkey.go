// Package passkey: WebAuthn (passkeys – Touch ID, Face ID, Windows Hello,
// a phone, a security key) for the panel's accounts. An account can have several; each opens it on its own
// (user verification is required, so a passkey is both factors), at the
// sign-in without a password, as the second step after the password, or for
// a sensitive action. The relying party is the host the page was opened on.
//
// The caller keeps the credentials (one JSON each) and the ceremonies'
// session data (a few minutes); this package only speaks WebAuthn.
package passkey

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// CeremonyTTL: how long a started registration or sign-in may take.
const CeremonyTTL = 5 * time.Minute

// Credential is what is kept per passkey (the library's, as JSON).
type Credential = webauthn.Credential

// User is an account with its passkeys.
type User struct {
	Handle      []byte // stable and opaque (not the e-mail); at most 64 bytes
	Name        string // e.g. the e-mail
	DisplayName string
	Credentials []Credential
}

func (u *User) WebAuthnID() []byte                         { return u.Handle }
func (u *User) WebAuthnName() string                       { return u.Name }
func (u *User) WebAuthnDisplayName() string                { return u.DisplayName }
func (u *User) WebAuthnCredentials() []webauthn.Credential { return u.Credentials }

// RP: the relying party of a request – its host (without the port) and origin.
func RP(r *http.Request) (id, origin string) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	scheme := "http"
	if httpx.IsHTTPS(r) {
		scheme = "https"
	}
	return strings.ToLower(host), scheme + "://" + r.Host
}

func newWA(r *http.Request, name string) (*webauthn.WebAuthn, error) {
	id, origin := RP(r)
	return webauthn.New(&webauthn.Config{RPID: id, RPDisplayName: name, RPOrigins: []string{origin}})
}

// BeginRegistration: the options for navigator.credentials.create and the
// session data to keep; a discoverable credential (sign-in without the
// e-mail), with user verification; the account's passkeys are excluded.
func BeginRegistration(r *http.Request, rpName string, u *User) (options json.RawMessage, session []byte, err error) {
	wa, err := newWA(r, rpName)
	if err != nil {
		return nil, nil, err
	}
	excl := make([]protocol.CredentialDescriptor, 0, len(u.Credentials))
	for _, c := range u.Credentials {
		excl = append(excl, c.Descriptor())
	}
	creation, sd, err := wa.BeginRegistration(u,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(), UserVerification: protocol.VerificationRequired}),
		webauthn.WithExclusions(excl))
	if err != nil {
		return nil, nil, err
	}
	return marshalPair(creation, sd)
}

// FinishRegistration checks the browser's answer (response: the credential JSON).
func FinishRegistration(r *http.Request, rpName string, u *User, session, response []byte) (*Credential, error) {
	wa, err := newWA(r, rpName)
	if err != nil {
		return nil, err
	}
	var sd webauthn.SessionData
	if err := json.Unmarshal(session, &sd); err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return nil, describe(err)
	}
	c, err := wa.CreateCredential(u, sd, parsed)
	return c, describe(err)
}

// BeginLogin: for one account (u: its passkeys only) or for any (u nil: the
// browser offers the passkeys it has for this site).
func BeginLogin(r *http.Request, rpName string, u *User) (options json.RawMessage, session []byte, err error) {
	wa, err := newWA(r, rpName)
	if err != nil {
		return nil, nil, err
	}
	uv := webauthn.WithUserVerification(protocol.VerificationRequired)
	if u == nil {
		a, sd, err := wa.BeginDiscoverableLogin(uv)
		if err != nil {
			return nil, nil, err
		}
		return marshalPair(a, sd)
	}
	if len(u.Credentials) == 0 {
		return nil, nil, errors.New("no passkey")
	}
	a, sd, err := wa.BeginLogin(u, uv)
	if err != nil {
		return nil, nil, err
	}
	return marshalPair(a, sd)
}

// FinishLogin checks an assertion. For one account (u) or – u nil – the
// account found by its user handle (find). It returns the credential with its
// new counters, to be kept again.
func FinishLogin(r *http.Request, rpName string, u *User, find func(handle []byte) (*User, error), session, response []byte) (*User, *Credential, error) {
	wa, err := newWA(r, rpName)
	if err != nil {
		return nil, nil, err
	}
	var sd webauthn.SessionData
	if err := json.Unmarshal(session, &sd); err != nil {
		return nil, nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return nil, nil, describe(err)
	}
	if u != nil {
		c, err := wa.ValidateLogin(u, sd, parsed)
		if err != nil {
			return nil, nil, describe(err)
		}
		return u, c, cloned(c)
	}
	var found *User
	c, err := wa.ValidateDiscoverableLogin(func(_, handle []byte) (webauthn.User, error) {
		v, err := find(handle)
		found = v
		return v, err
	}, sd, parsed)
	if err != nil {
		return nil, nil, describe(err)
	}
	return found, c, cloned(c)
}

// cloned: a counter that went backwards means a copied authenticator – refused.
func cloned(c *Credential) error {
	if c != nil && c.Authenticator.CloneWarning {
		return errors.New("this passkey's counter went backwards – it may have been copied; remove it and add it again")
	}
	return nil
}

func marshalPair(options any, sd *webauthn.SessionData) (json.RawMessage, []byte, error) {
	o, err := json.Marshal(options)
	if err != nil {
		return nil, nil, err
	}
	s, err := json.Marshal(sd)
	return o, s, err
}

// describe: the library's error with its detail (what the browser did wrong).
func describe(err error) error {
	var pe *protocol.Error
	if errors.As(err, &pe) && pe.DevInfo != "" {
		return errors.New(pe.Details + ": " + pe.DevInfo)
	}
	return err
}
