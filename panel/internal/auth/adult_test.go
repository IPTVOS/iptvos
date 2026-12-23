package auth

import "testing"

func TestValidAdultPin(t *testing.T) {
	for pin, want := range map[string]bool{
		"1234": true, "12345678": true, "0000": true,
		"": false, "123": false, "123456789": false, "12a4": false, " 1234": false, "１２３４": false,
	} {
		if got := ValidAdultPin(pin); got != want {
			t.Errorf("ValidAdultPin(%q) = %v, want %v", pin, got, want)
		}
	}
	for m, want := range map[string]bool{"allow": true, "pin": true, "hide": true, "": false, "HIDE": false} {
		if got := ValidAdultMode(m); got != want {
			t.Errorf("ValidAdultMode(%q) = %v, want %v", m, got, want)
		}
	}
}
