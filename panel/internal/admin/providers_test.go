package admin

import "testing"

func TestMatchKey(t *testing.T) {
	same := [][2]string{
		{"DE: Demo Sport 1 HD", "DE | DEMO SPORT 1 FHD"},
		{"DE: Demo Two HD", "DE: Demo Two"},
		{"TR: Demo Three HD RAW", "TR: Demo Three"},
		{"Demo One ᴴᴰ", "demo one"},
	}
	for _, p := range same {
		if a, b := matchKey(p[0]), matchKey(p[1]); a != b {
			t.Errorf("%q (%s) != %q (%s)", p[0], a, p[1], b)
		}
	}
	if matchKey("DE: Demo One") == matchKey("AT: Demo One") {
		t.Error("country prefixes must not match")
	}
}
