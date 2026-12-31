package billing

import (
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestCouponNoteCountsCharacters: a limit of 200 characters is 200 letters in
// every language, not 200 bytes.
func TestCouponNoteCountsCharacters(t *testing.T) {
	c := func(n int) *store.Coupon {
		return &store.Coupon{Code: "TEST10", Kind: "percent", Value: 10, Scope: "all", Note: strings.Repeat("ş", n)}
	}
	if msg := validCoupon(c(200), nil); msg != "" {
		t.Errorf("200 letters: %s", msg)
	}
	if msg := validCoupon(c(201), nil); msg == "" {
		t.Error("201 letters taken")
	}
}
