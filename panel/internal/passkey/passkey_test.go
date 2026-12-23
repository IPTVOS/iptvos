package passkey

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestRPAndOptions(t *testing.T) {
	r := httptest.NewRequest("POST", "https://iptv-os.com/api/customer/passkeys/begin", nil)
	r.Host = "iptv-os.com:443"
	if id, origin := RP(r); id != "iptv-os.com" || origin != "https://iptv-os.com:443" {
		t.Fatalf("%s %s", id, origin)
	}
	r.Host = "iptv-os.com"
	u := &User{Handle: []byte("0123456789abcdef"), Name: "a@example.com", DisplayName: "A"}
	opts, sess, err := BeginRegistration(r, "IPTVOS", u)
	if err != nil || len(sess) == 0 {
		t.Fatal(err)
	}
	var o struct {
		PublicKey struct {
			RP                     struct{ ID string } `json:"rp"`
			AuthenticatorSelection struct {
				ResidentKey, UserVerification string
			} `json:"authenticatorSelection"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(opts, &o); err != nil || o.PublicKey.RP.ID != "iptv-os.com" ||
		o.PublicKey.AuthenticatorSelection.ResidentKey != "required" || o.PublicKey.AuthenticatorSelection.UserVerification != "required" {
		t.Fatalf("%s", opts)
	}
	if _, _, err := BeginLogin(r, "IPTVOS", u); err == nil {
		t.Fatal("a sign-in for an account without passkeys")
	}
	if _, s, err := BeginLogin(r, "IPTVOS", nil); err != nil || len(s) == 0 {
		t.Fatal("discoverable", err)
	}
	if _, _, err := FinishLogin(r, "IPTVOS", nil, nil, sess, []byte(`{}`)); err == nil {
		t.Fatal("an empty answer is accepted")
	}
}
