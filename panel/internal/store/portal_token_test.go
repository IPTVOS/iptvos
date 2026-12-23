package store

import "testing"

func TestNewPortalToken(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		tok := NewPortalToken()
		if !ValidPortalToken(tok) {
			t.Fatalf("token %q is not 12 base62 characters", tok)
		}
		if seen[tok] {
			t.Fatalf("token %q repeated", tok)
		}
		seen[tok] = true
	}
	for _, bad := range []string{"", "short", "Gu4XUC9hT2k/", "Gu4XUC9hT2kq1", "gu4xuc9ht2k-"} {
		if ValidPortalToken(bad) {
			t.Errorf("%q accepted as a token", bad)
		}
	}
	if got := PortalURL("https://panel.example/", "Gu4XUC9hT2kq"); got != "https://panel.example/s/Gu4XUC9hT2kq/c/" {
		t.Errorf("PortalURL = %q", got)
	}
}
