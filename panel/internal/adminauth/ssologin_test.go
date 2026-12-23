package adminauth

import (
	"testing"
	"time"
)

func TestSessValue(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		v            string
		admin, keyID int64
		start        time.Time
	}{
		{"12", 12, 0, time.Time{}},
		{ssoSessValue(12, 3, start), 12, 3, start},
		{"12 sso 0 1800000000", 0, 0, time.Time{}}, // an SSO session without its key is none
		{"12 sso x 1800000000", 0, 0, time.Time{}},
		{"12 sso 3", 0, 0, time.Time{}},
		{"12 13", 0, 0, time.Time{}},
		{"", 0, 0, time.Time{}},
	} {
		a, k, s := sessValue(c.v)
		if a != c.admin || k != c.keyID || !s.Equal(c.start) {
			t.Errorf("sessValue(%q) = %d %d %v, want %d %d %v", c.v, a, k, s, c.admin, c.keyID, c.start)
		}
	}
}
