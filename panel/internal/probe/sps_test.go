package probe

import (
	"testing"
	"time"
)

// bits packs "0"/"1" text.
func bits(s string) []byte {
	var out []byte
	n := 0
	for _, c := range s {
		if c == ' ' {
			continue
		}
		if n%8 == 0 {
			out = append(out, 0)
		}
		if c == '1' {
			out[n/8] |= 0x80 >> (n % 8)
		}
		n++
	}
	return out
}

// A damaged parameter set ends the search for the picture size at once.
func TestDamagedParameterSet(t *testing.T) {
	// profile 66, level 30, id 0, max_frame_num 0, order type 1 (010), its
	// flag and two offsets, then a cycle length of 2^31-1
	b := bits("01000010 00000000 00011110 1 1 010 0 1 1 0000000000000000000000000000000 1 0000000000000000000000000000000")
	start := time.Now()
	if w, h := h264SPS(b); w != 0 || h != 0 {
		t.Fatal(w, h)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("took %s", d)
	}
}
