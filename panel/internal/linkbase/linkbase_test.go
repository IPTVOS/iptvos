package linkbase

import (
	"net/http/httptest"
	"testing"
)

func TestBase(t *testing.T) {
	known := func(h string) bool { return h == "tv.reseller.example" }
	cases := []struct{ host, public, learned, want string }{
		{"evil.example", "", "http://203.0.113.5:8080", "http://203.0.113.5:8080"}, // unknown host: never trusted
		{"evil.example", "", "", ""},
		{"tv.reseller.example", "", "http://203.0.113.5:8080", "http://tv.reseller.example"},
		{"localhost:8080", "", "", "http://localhost:8080"},
		{"127.0.0.1:8080", "", "http://203.0.113.5:8080", "http://127.0.0.1:8080"},
		{"evil.example", "https://panel.example.com", "", "https://panel.example.com"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/api/account/forgot", nil)
		r.Host = c.host
		if got := Base(r, c.public, c.learned, known); got != c.want {
			t.Errorf("Base(%q) = %q, want %q", c.host, got, c.want)
		}
	}
}

func TestLearnAndValid(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.Host = "203.0.113.5:8080"
	if got := Learn(r, ""); got != "http://203.0.113.5:8080" || !Valid(got) {
		t.Error(got)
	}
	r.Host = "localhost:8080"
	if got := Learn(r, ""); got != "" {
		t.Error(got)
	}
	for _, bad := range []string{"javascript:alert(1)", "http://a/b", "http://u:p@a", "http://a?x=1", ""} {
		if Valid(bad) {
			t.Error(bad)
		}
	}
}
