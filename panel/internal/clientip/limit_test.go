package clientip

import "testing"

func TestRateKey(t *testing.T) {
	if RateKey("2001:db8:1::1") != RateKey("2001:db8:1::3") || RateKey("2001:db8:1::1") == RateKey("2001:db8:1:1::1") || RateKey("::ffff:192.0.2.5") != "192.0.2.5" {
		t.Fatal("rate key boundaries")
	}
}
