package store

import "testing"

// A package takes its own order address, else the storefront's; without
// either it is not shown (there is no mixed mode: the other shop sells
// everything the storefront offers).
func TestSFExternal(t *testing.T) {
	e := SFExternal{Packages: map[string]string{"1": "https://shop.example/1", "9": "https://shop.example/trial"}}
	if e.OrderURL(1) != "https://shop.example/1" || e.OrderURL(2) != "" || !e.Hides(2) || e.Hides(1) {
		t.Errorf("per package: %+v", e)
	}
	e.URL = "https://shop.example/cart"
	if e.OrderURL(2) != e.URL || e.OrderURL(1) != "https://shop.example/1" || e.Hides(2) {
		t.Errorf("fallback: %+v", e)
	}
	if e.TrialURL([]int{4, 9}) != "https://shop.example/trial" || e.TrialURL([]int{4}) != "" || e.TrialURL(nil) != "" {
		t.Error("the trial takes the address of its own package only")
	}
	if e.ManageURL() != e.URL {
		t.Errorf("manage without a client area: %q", e.ManageURL())
	}
	e.RenewURL = "https://shop.example/clientarea.php"
	if e.ManageURL() != e.RenewURL {
		t.Errorf("manage: %q", e.ManageURL())
	}
	if e.LoginOff() {
		t.Error(`"" is read-only`)
	}
	for v, off := range map[string]bool{PanelLoginReadonly: false, PanelLoginOff: true} {
		if e.PanelLogin = v; e.LoginOff() != off {
			t.Errorf("%s: LoginOff = %v", v, e.LoginOff())
		}
	}
}
