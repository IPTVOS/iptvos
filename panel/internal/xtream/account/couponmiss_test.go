package account

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
)

func TestCouponMisses(t *testing.T) {
	mr := miniredis.RunT(t)
	c, err := cache.New(context.Background(), cache.Options{Addr: mr.Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{c: c}
	from := func(ip string) func(code string, valid bool) string {
		r := httptest.NewRequest("POST", "/api/shop/quote", nil)
		r.RemoteAddr = ip + ":1234"
		return func(code string, valid bool) string {
			got := h.couponOf(r, code)
			h.couponAnswer(r, got, valid)
			return got
		}
	}
	a, b := from("192.0.2.1"), from("192.0.2.2")
	for range couponMisses - 1 {
		a("WRONG", false)
	}
	for range 5 {
		if a("RIGHT", true) != "RIGHT" || a("", false) != "" {
			t.Fatal("a valid code or none counts as a miss")
		}
	}
	a("WRONG", false)
	if a("RIGHT", true) != "" {
		t.Error("no limit")
	}
	if b("RIGHT", true) != "RIGHT" {
		t.Error("another address has its own count")
	}
	mr.FastForward(time.Hour + time.Second)
	if a("RIGHT", true) != "RIGHT" {
		t.Error("the limit does not end")
	}
}
