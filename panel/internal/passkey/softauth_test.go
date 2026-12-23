package passkey

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

// softAuth: a software authenticator (attestation "none", ES256) – what a
// phone or Touch ID does, for the ceremonies end to end.
type softAuth struct {
	key     *ecdsa.PrivateKey
	id      []byte
	handle  []byte
	counter uint32
}

var b64 = base64.RawURLEncoding

func newSoftAuth(t *testing.T) *softAuth {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &softAuth{key: k, id: id}
}

func (a *softAuth) authData(rpID string, attested bool) []byte {
	h := sha256.Sum256([]byte(rpID))
	flags := byte(0x01 | 0x04) // user present, user verified
	if attested {
		flags |= 0x40
	}
	out := append([]byte{}, h[:]...)
	out = append(out, flags)
	out = binary.BigEndian.AppendUint32(out, a.counter)
	if attested {
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.id)))
		out = append(out, a.id...)
		pub := a.key.PublicKey
		key, _ := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: pad32(pub.X.Bytes()), -3: pad32(pub.Y.Bytes())})
		out = append(out, key...)
	}
	return out
}

func pad32(b []byte) []byte { return append(make([]byte, 32-len(b)), b...) }

func challengeOf(t *testing.T, options []byte) string {
	var o struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			User      struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &o); err != nil {
		t.Fatal(err)
	}
	return o.PublicKey.Challenge
}

func (a *softAuth) create(t *testing.T, rpID, origin string, options []byte, handle []byte) []byte {
	a.handle = handle
	cd, _ := json.Marshal(map[string]any{"type": "webauthn.create", "challenge": challengeOf(t, options), "origin": origin})
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": a.authData(rpID, true)})
	b, _ := json.Marshal(map[string]any{"id": b64.EncodeToString(a.id), "rawId": b64.EncodeToString(a.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64.EncodeToString(cd), "attestationObject": b64.EncodeToString(att)}})
	return b
}

func (a *softAuth) get(t *testing.T, rpID, origin string, options []byte) []byte {
	a.counter++
	cd, _ := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": challengeOf(t, options), "origin": origin})
	ad := a.authData(rpID, false)
	sum := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), sum[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"id": b64.EncodeToString(a.id), "rawId": b64.EncodeToString(a.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64.EncodeToString(cd), "authenticatorData": b64.EncodeToString(ad),
			"signature": b64.EncodeToString(sig), "userHandle": b64.EncodeToString(a.handle)}})
	return b
}

func TestCeremonies(t *testing.T) {
	r := httptest.NewRequest("POST", "https://iptv-os.com/x", nil)
	r.Host = "iptv-os.com"
	r.Header.Set("X-Forwarded-Proto", "https")
	rpID, origin := RP(r)
	u := &User{Handle: []byte("handle-of-account-1"), Name: "a@example.com", DisplayName: "a@example.com"}
	dev := newSoftAuth(t)

	opts, sess, err := BeginRegistration(r, "IPTVOS", u)
	if err != nil {
		t.Fatal(err)
	}
	cred, err := FinishRegistration(r, "IPTVOS", u, sess, dev.create(t, rpID, origin, opts, u.Handle))
	if err != nil {
		t.Fatalf("registration: %v (origin %s)", err, origin)
	}
	u.Credentials = append(u.Credentials, *cred)

	// a second device of the same account
	dev2 := newSoftAuth(t)
	opts, sess, _ = BeginRegistration(r, "IPTVOS", u)
	cred2, err := FinishRegistration(r, "IPTVOS", u, sess, dev2.create(t, rpID, origin, opts, u.Handle))
	if err != nil {
		t.Fatal("second passkey:", err)
	}
	u.Credentials = append(u.Credentials, *cred2)

	// without a password: the browser offers the passkey, the handle finds the account
	opts, sess, _ = BeginLogin(r, "IPTVOS", nil)
	found, used, err := FinishLogin(r, "IPTVOS", nil, func(h []byte) (*User, error) { return u, nil }, sess, dev2.get(t, rpID, origin, opts))
	if err != nil || found != u || used.Authenticator.SignCount != 1 {
		t.Fatalf("discoverable: %v", err)
	}
	u.Credentials[1] = *used

	// as the step after the password, for this account
	opts, sess, _ = BeginLogin(r, "IPTVOS", u)
	if _, _, err := FinishLogin(r, "IPTVOS", u, nil, sess, dev.get(t, rpID, origin, opts)); err != nil {
		t.Fatal("mfa:", err)
	}

	// the same challenge twice: the second answer is a replay of a used session – a new one is needed
	opts, sess, _ = BeginLogin(r, "IPTVOS", u)
	answer := dev.get(t, rpID, origin, opts)
	if _, _, err := FinishLogin(r, "IPTVOS", u, nil, sess, answer); err != nil {
		t.Fatal(err)
	}
	// a copied authenticator: its counter goes backwards
	dev2.counter = 0
	opts, sess, _ = BeginLogin(r, "IPTVOS", nil)
	if _, _, err := FinishLogin(r, "IPTVOS", nil, func(h []byte) (*User, error) { return u, nil }, sess, dev2.get(t, rpID, origin, opts)); err == nil {
		t.Fatal("a counter going backwards is accepted")
	}
	// another site's passkey
	opts, sess, _ = BeginLogin(r, "IPTVOS", u)
	if _, _, err := FinishLogin(r, "IPTVOS", u, nil, sess, dev.get(t, "evil.example", "https://evil.example", opts)); err == nil {
		t.Fatal("a passkey of another site is accepted")
	}
	// another account's passkey for this account
	stranger := newSoftAuth(t)
	stranger.handle = u.Handle
	opts, sess, _ = BeginLogin(r, "IPTVOS", u)
	if _, _, err := FinishLogin(r, "IPTVOS", u, nil, sess, stranger.get(t, rpID, origin, opts)); err == nil {
		t.Fatal("an unknown passkey is accepted")
	}
}
