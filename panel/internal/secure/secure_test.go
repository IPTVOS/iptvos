package secure

import (
	"encoding/base32"
	"testing"
	"time"
)

// RFC 6238 Appendix B test vectors (SHA1, secret "12345678901234567890").
func TestTOTPVectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	cases := map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"}
	for unix, want := range cases {
		step, ok := VerifyTOTP(secret, want, time.Unix(unix, 0))
		if !ok || step != unix/30 {
			t.Fatalf("t=%d: code %s not accepted (step %d)", unix, want, step)
		}
	}
	if _, ok := VerifyTOTP(secret, "000000", time.Unix(59, 0)); ok {
		t.Fatal("wrong code accepted")
	}
}

func TestBoxRoundTrip(t *testing.T) {
	b, err := NewBox("a-sufficiently-long-secret")
	if err != nil {
		t.Fatal(err)
	}
	sealed := b.Seal("JBSWY3DPEHPK3PXP")
	got, err := b.Open(sealed)
	if err != nil || got != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("round trip failed: %q %v", got, err)
	}
	other, _ := NewBox("another-long-secret-value")
	if _, err := other.Open(sealed); err == nil {
		t.Fatal("opened with the wrong key")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := RecoveryCodes(10)
	if len(codes) != 10 || len(hashes) != 10 || len(codes[0]) != 11 {
		t.Fatalf("unexpected codes: %v", codes)
	}
	if HashToken(NormalizeRecoveryCode(" "+codes[3][:5]+codes[3][6:]+" ")) != hashes[3] {
		t.Fatal("normalization mismatch")
	}
}
