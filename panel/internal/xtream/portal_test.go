package xtream

import (
	"strings"
	"testing"
)

func TestResolveCSSVars(t *testing.T) {
	css := ":root { --accent: #3b82f6; --panel: rgba(1, 2, 3, 0.5); }\n.a { color: var(--accent); background: var(--panel); border: var(--unknown); }"
	out := resolveCSSVars(css, map[string]string{"--accent": "#ff0000"})
	for _, want := range []string{"color: #ff0000;", "background: rgba(1, 2, 3, 0.5);", "border: var(--unknown);"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	if out2 := resolveCSSVars(css, map[string]string{"--accent": ""}); !strings.Contains(out2, "color: #3b82f6;") {
		t.Errorf("empty override must keep the default: %s", out2)
	}
}

func TestNormalizeMAC(t *testing.T) {
	for in, want := range map[string]string{
		"00:1a:79:12:34:56": "00:1A:79:12:34:56", "00-1A-79-12-34-56": "00:1A:79:12:34:56", "001a79123456": "00:1A:79:12:34:56",
		"00:1A:79:12:34": "", "zz:1A:79:12:34:56": "", "": "",
	} {
		if got := NormalizeMAC(in); got != want {
			t.Errorf("NormalizeMAC(%q) = %q, want %q", in, got, want)
		}
	}
}
