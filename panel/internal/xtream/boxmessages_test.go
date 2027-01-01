package xtream

import (
	"html"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// What goes to a protocol client holds nothing it could take for HTML, not
// even after it decoded entities.
func TestInertBoxText(t *testing.T) {
	for in, want := range map[string]string{
		`Tom & Jerry, 5 € – Q&A`:              `Tom & Jerry, 5 € – Q&A`,
		`<script>alert("1")</script>`:         `‹script›alert(”1”)‹/script›`,
		`&lt;img src=x onerror='a()'&gt;`:     `& lt;img src=x onerror=’a()’& gt;`,
		`&#60;b&#62; &amp;lt;i&AMP;gt; &LT b`: `& #60;b& #62; & amp;lt;i& AMP;gt; & LT b`,
	} {
		got := inertBoxText(in)
		if got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
		if s := html.UnescapeString(html.UnescapeString(got)); strings.ContainsAny(s, "<>\"'`") {
			t.Errorf("%s decodes to %s", in, s)
		}
	}
}

func TestCleanBoxText(t *testing.T) {
	if got := store.CleanBoxText(" a\r\nb\x00\x1b[31m\u202ec\td\u2028e \n"); got != "a\nb[31mc d\ne" {
		t.Errorf("%q", got)
	}
}

// The portal page shows a message over everything as text, takes the keys
// until it is closed, and then goes on where it was.
func TestPortalShowsMessage(t *testing.T) {
	r := runPlayer(t, map[string]any{"box": true, "messages": []string{"<img src=x onerror=a()>", "second"},
		"steps": []any{"message", "down", "message", "ok", "message", 60000, "message", "back", "message", "ok", "ok"}})
	if len(r.Looks) != 5 {
		t.Fatalf("looks: %q", r.Looks)
	}
	if first := r.Looks[0]; !strings.Contains(first, "&lt;img src=x onerror=a()&gt;") || strings.Contains(first, "<img") || r.Looks[1] != first {
		t.Errorf("first message: %q, then %q", first, r.Looks[1])
	}
	if r.Looks[2] != "" || !strings.Contains(r.Looks[3], "second") || r.Looks[4] != "" {
		t.Errorf("closed, next, closed: %q", r.Looks[2:])
	}
	if len(r.Played) != 1 || !strings.Contains(r.Played[0], "/7.ts") {
		t.Errorf("played %q after the messages, want the first channel", r.Played)
	}
}
