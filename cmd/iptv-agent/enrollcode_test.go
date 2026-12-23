package main

import (
	"strings"
	"testing"
)

// TestCodeArg: -code - reads the code from standard input (its first line),
// any other value is the code itself.
func TestCodeArg(t *testing.T) {
	for _, c := range []struct{ flag, in, want string }{
		{"abc.123", "ignored\n", "abc.123"},
		{"-", "abc.123\n", "abc.123"},
		{"-", "  abc.123  \nsecond line\n", "abc.123"},
		{"-", "abc.123", "abc.123"},
		{"-", "", ""},
	} {
		got, err := codeArg(c.flag, strings.NewReader(c.in))
		if err != nil || got != c.want {
			t.Errorf("codeArg(%q, %q) = %q, %v; want %q", c.flag, c.in, got, err, c.want)
		}
	}
}
