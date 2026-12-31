package restream

import (
	"testing"
	"unicode/utf8"
)

// TestTrimCharacters: a name in the reasons is cut between characters.
func TestTrimCharacters(t *testing.T) {
	if got := trim("Übertragung", 1); !utf8.ValidString(got) {
		t.Errorf("%q", got)
	}
	if got := trim("Übertragung", 5); got != "Über…" {
		t.Errorf("%q", got)
	}
}
