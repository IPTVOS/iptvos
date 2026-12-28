package billing

import "testing"

func TestFormatAmount(t *testing.T) {
	for cents, want := range map[int]string{0: "0.00", 5: "0.05", 999: "9.99", 1000: "10.00", 123456: "1234.56"} {
		if got := FormatAmount(cents); got != want {
			t.Errorf("%d: %s, want %s", cents, got, want)
		}
	}
}

func TestWebLink(t *testing.T) {
	for raw, want := range map[string]bool{"https://pay/i/inv1": true, "HTTP://pay/i": true, "javascript:alert(1)": false, "data:text/html,x": false, "//pay/i": false, "": false} {
		if webLink(raw) != want {
			t.Errorf("webLink(%q) = %v", raw, !want)
		}
	}
}
