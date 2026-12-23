package playout

import "testing"

func TestSplitEPGKey(t *testing.T) {
	cases := []struct {
		in  string
		id  string
		off int
	}{
		{"das.erste.de", "das.erste.de", 0},
		{"das.erste.de@+60", "das.erste.de", 60},
		{"bbc.uk@-30", "bbc.uk", -30},
		{"weird@name", "weird@name", 0},
		{"x@+5000", "x@+5000", 0}, // out of range: not an offset
		{"@+60", "@+60", 0},
	}
	for _, c := range cases {
		id, off := SplitEPGKey(c.in)
		if id != c.id || off != c.off {
			t.Errorf("SplitEPGKey(%q) = %q, %d; want %q, %d", c.in, id, off, c.id, c.off)
		}
	}
}
