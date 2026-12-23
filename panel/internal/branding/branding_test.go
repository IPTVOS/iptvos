package branding

import "testing"

func TestValidate(t *testing.T) {
	s := func(v string) *string { return &v }
	ok := []struct{ name, logo, color, support *string }{
		{s("TV Plus"), s("/brand/3-1700000000.png"), s("#ff8800"), s("WhatsApp +49 …")},
		{s(""), s(""), s(""), s("")},
		{nil, s("https://cdn.example.com/logo.png"), nil, nil},
	}
	for _, c := range ok {
		if msg := Validate(c.name, c.logo, c.color, c.support); msg != "" {
			t.Errorf("valid input refused: %s", msg)
		}
	}
	bad := []struct{ name, logo, color, support *string }{
		{nil, s("http://insecure.example.com/logo.png"), nil, nil},
		{nil, s("javascript:alert(1)"), nil, nil},
		{nil, nil, s("red"), nil},
	}
	for _, c := range bad {
		if Validate(c.name, c.logo, c.color, c.support) == "" {
			t.Errorf("invalid input accepted: %+v", c)
		}
	}
}

func TestHostOnly(t *testing.T) {
	for in, want := range map[string]string{"TV.Example.com:8080": "tv.example.com", "tv.example.com.": "tv.example.com", "[::1]:80": "::1"} {
		if got := hostOnly(in); got != want {
			t.Errorf("hostOnly(%q) = %q, want %q", in, got, want)
		}
	}
}
