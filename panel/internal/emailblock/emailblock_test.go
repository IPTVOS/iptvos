package emailblock

import (
	"slices"
	"strings"
	"testing"
)

func TestLookup(t *testing.T) {
	g := &Guard{}
	g.lists.Store(&lists{
		domains: map[string]string{"spam.example": "src"},
		rules:   map[string]string{"ok.spam.example": "allow", "bad.example": "block", "mailinator.com": "allow"},
	})
	for d, want := range map[string]Verdict{
		"spam.example":     {Blocked: true, Reason: "list", Source: "src", Matched: "spam.example"},
		"a.spam.example":   {Blocked: true, Reason: "list", Source: "src", Matched: "spam.example"},
		"ok.spam.example":  {Reason: "allow", Matched: "ok.spam.example"}, // an allow rule beats the list
		"x.bad.example":    {Blocked: true, Reason: "rule", Matched: "bad.example"},
		"mailinator.com":   {Reason: "allow", Matched: "mailinator.com"}, // also over the built-in list
		"YOPMAIL.COM":      {Blocked: true, Reason: "list", Source: "builtin", Matched: "yopmail.com"},
		"x.mailinator.net": {Blocked: true, Reason: "list", Source: "builtin", Matched: "mailinator.net"},
		"gmail.com":        {Reason: "none"},
		"com":              {Reason: "none"},
	} {
		if got := g.Lookup(d); got != want {
			t.Errorf("%s: %+v, want %+v", d, got, want)
		}
	}
	if (&Guard{}).Lookup("yopmail.com").Reason != "list" { // nothing loaded: the built-in list still applies
		t.Error("the built-in list must apply before a load")
	}
}

func TestParseList(t *testing.T) {
	in := "# list\n0-mail.com\nMAIL.CARSIK.COM\n10.11.9+ubu2404\ngmail.com\n0-mail.com\n\nspam.example.\n"
	list, skipped, err := ParseList(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"0-mail.com", "mail.carsik.com", "spam.example"}; !slices.Equal(list, want) {
		t.Errorf("list %v, want %v", list, want)
	}
	if skipped != 3 { // the bad line, gmail.com (protected), the repeat
		t.Errorf("skipped %d, want 3", skipped)
	}
}

func TestNormEmail(t *testing.T) {
	for in, want := range map[string]string{
		"Ali.Veli+trial2@GMail.com": "aliveli@gmail.com",
		"a.li@googlemail.com":       "ali@gmail.com",
		"john+x@example.com":        "john@example.com",
		"jo.hn@example.com":         "jo.hn@example.com", // dots count elsewhere
		"broken":                    "broken",
	} {
		if got := NormEmail(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
