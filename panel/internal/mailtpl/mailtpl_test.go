package mailtpl

import (
	"regexp"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

func TestFill(t *testing.T) {
	v := map[string]string{"customer.name": "Alex", "coupon": "SAVE10"}
	got := Fill("Hi {{ customer.name }}!\n\n{{#coupon}}Code: {{coupon}}{{/coupon}}{{^coupon}}No code{{/coupon}}\n\n\n\n{{#renew}}renew{{/renew}}{{unknown}}End", v)
	if got != "Hi Alex!\n\nCode: SAVE10\n\nEnd" {
		t.Fatalf("%q", got)
	}
	if got := Fill("{{^coupon}}none{{/coupon}}", nil); got != "none" {
		t.Fatalf("%q", got)
	}
}

func TestCheck(t *testing.T) {
	d := ByKey("recover")
	if bad := Check(d, Content{Subject: "x {{panel.name}}", Body: "{{#coupon}}{{coupon}}{{/coupon}} {{link}}"}); len(bad) != 0 {
		t.Fatalf("good template: %v", bad)
	}
	bad := Check(d, Content{Subject: "{{nope}}", Body: "{{#coupon}} open"})
	if strings.Join(bad, ",") != "#coupon,nope" {
		t.Fatalf("%v", bad)
	}
}

// Every default, in every language, uses only its own placeholders and renders without leftovers.
func TestDefaults(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{b: b}
	for _, d := range Defs {
		for _, l := range b.Supported() {
			c := s.Default(d, l)
			if bad := Check(d, c); len(bad) > 0 {
				t.Errorf("%s/%s: %v", d.Key, l, bad)
			}
			out := Fill(c.Subject+"\n"+c.Body+"\n"+c.Button, Examples(d))
			if strings.Contains(out, "{{") || strings.Contains(out, "{") && strings.Contains(out, "}") && !strings.Contains(out, "{}") && strings.Count(out, "{") != strings.Count(out, "}") {
				t.Errorf("%s/%s: leftovers in %q", d.Key, l, out)
			}
			if missingKey.MatchString(out) {
				t.Errorf("%s/%s: missing text: %q", d.Key, l, out)
			}
		}
	}
}

var missingKey = regexp.MustCompile(`(^|[^-\w])(mail|mailtpl)\.[a-z]+_[a-z_]+`)
