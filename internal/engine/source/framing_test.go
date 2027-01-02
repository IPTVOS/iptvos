package source

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

// TestFramingAnyCut reads a body in every framing, cut anywhere, with the
// state going through JSON at the cut.
func TestFramingAnyCut(t *testing.T) {
	want := []byte("one" + strings.Repeat("x", 300) + "\r\nthree\n")
	var chunked bytes.Buffer
	for _, c := range [][]byte{want[:3], want[3:303], want[303:]} {
		fmt.Fprintf(&chunked, "%x;ext=1\r\n%s\r\n", len(c), c)
	}
	chunked.WriteString("0\r\nTrailer: a\r\n\r\n")
	for _, tc := range []struct {
		f   framing
		raw []byte
		eof bool
	}{
		{framing{Kind: untilClose}, want, false},
		{framing{Kind: byLength, Left: int64(len(want))}, want, true},
		{framing{Kind: byChunks}, chunked.Bytes(), true},
	} {
		for cut := 0; cut <= len(tc.raw); cut++ {
			var got []byte
			add := func(b []byte) { got = append(got, b...) }
			f := tc.f
			err := f.each(tc.raw[:cut], add)
			if err == nil {
				b, _ := json.Marshal(f)
				var g framing
				if jerr := json.Unmarshal(b, &g); jerr != nil {
					t.Fatal(jerr)
				}
				err = g.each(tc.raw[cut:], add)
			}
			if !bytes.Equal(got, want) || (err == io.EOF) != tc.eof || err != nil && err != io.EOF {
				t.Fatalf("%s cut at %d: %d bytes, %v", tc.f.Kind, cut, len(got), err)
			}
		}
	}
	for _, bad := range []string{"zz\r\n", "-1\r\n", "2\r\nabc\r\n", strings.Repeat("1", 5000)} {
		f := framing{Kind: byChunks}
		if err := f.each([]byte(bad), func([]byte) {}); err == nil || err == io.EOF {
			t.Errorf("%.10q: %v", bad, err)
		}
	}
}
