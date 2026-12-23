package adminauth

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// TestExpiryOf: expires_days of the key form: left out keeps, 0 never,
// 1–3650 days from now, anything else is refused.
func TestExpiryOf(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{b: b}
	n := func(v int) *int { return &v }
	for _, c := range []struct {
		name   string
		days   *int
		ok     bool
		set    bool
		within time.Duration // expected distance from now (0 = no time)
	}{
		{"left out keeps", nil, true, false, 0},
		{"0 = never", n(0), true, true, 0},
		{"30 days", n(30), true, true, 30 * 24 * time.Hour},
		{"1 year", n(365), true, true, 365 * 24 * time.Hour},
		{"10 years", n(3650), true, true, 3650 * 24 * time.Hour},
		{"too long", n(3651), false, false, 0},
		{"negative", n(-1), false, false, 0},
	} {
		w := httptest.NewRecorder()
		exp, ok := s.expiryOf(w, httptest.NewRequest("POST", "/api/auth/api-keys", nil), c.days)
		if ok != c.ok || exp.Set != c.set {
			t.Errorf("%s: ok %v set %v, want %v %v (%d %s)", c.name, ok, exp.Set, c.ok, c.set, w.Code, w.Body.String())
			continue
		}
		if !ok && w.Code != 400 {
			t.Errorf("%s: status %d", c.name, w.Code)
		}
		switch {
		case c.within == 0 && exp.At != nil:
			t.Errorf("%s: at %v, want none", c.name, exp.At)
		case c.within > 0 && (exp.At == nil || time.Until(*exp.At) > c.within || time.Until(*exp.At) < c.within-time.Minute):
			t.Errorf("%s: at %v, want in %v", c.name, exp.At, c.within)
		}
	}
}
