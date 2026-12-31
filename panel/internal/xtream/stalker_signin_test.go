package xtream

import (
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
)

// TestStalkerSignInText: what a device says about itself is cut between
// characters and holds only what the database takes.
func TestStalkerSignInText(t *testing.T) {
	r := httptest.NewRequest("GET", "/portal.php?stb_type="+strings.Repeat("a", 63)+"%C3%BC&sn=12%FF34&device_id=ab%00cd", nil)
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	in := stalkerSignIn(r, "00:1A:79:00:00:01", "")
	if in.model != strings.Repeat("a", 63) || in.serial != "1234" || in.devID != "abcd" {
		t.Errorf("model %q, serial %q, device id %q", in.model, in.serial, in.devID)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{b: b, set: settings.New(nil)}
	if got, _ := h.stalkerProfileOf(r, &stalkerSession{}, 0, "")["stb_type"].(string); !utf8.ValidString(got) || len(got) != 63 {
		t.Errorf("stb_type %q", got)
	}
}
