package tmdb

import (
	"encoding/json"
	"testing"
)

func TestAge(t *testing.T) {
	for _, c := range []struct {
		country, cert string
		age           int
		ok            bool
	}{
		{"DE", "16", 16, true}, {"DE", "0", 0, true}, {"US", "PG-13", 13, true}, {"US", "R", 17, true}, {"US", "TV-MA", 17, true}, {"US", "NR", 0, false},
		{"GB", "12A", 12, true}, {"GB", "U", 0, true}, {"AU", "MA15+", 15, true}, {"AU", "R18+", 18, true}, {"IT", "VM14", 14, true},
		{"ES", "A", 0, true}, {"IN", "A", 18, true}, {"FR", "", 0, false}, {"XX", "Unrated", 0, false}, {"XX", "16+", 16, true}, {"XX", "1999", 0, false},
		{"us", " pg ", 10, true},
	} {
		if age, ok := Age(c.country, c.cert); age != c.age || ok != c.ok {
			t.Errorf("%s %q: %d %v, want %d %v", c.country, c.cert, age, ok, c.age, c.ok)
		}
	}
}

func TestPickCertification(t *testing.T) {
	certs := map[string]string{"DE": "12", "US": "PG-13", "ZZ": "7", "FR": "NC"}
	for country, want := range map[string]string{"DE": "12 (DE)", "de": "12 (DE)", "TR": "PG-13 (US)", "FR": "PG-13 (US)", "": "PG-13 (US)"} {
		if c, ok := PickCertification(certs, country); !ok || c.Label() != want {
			t.Errorf("%q: %q %v, want %q", country, c.Label(), ok, want)
		}
	}
	// no country of the list: any other that can be read, by its code
	if c, ok := PickCertification(map[string]string{"ZZ": "7", "YY": "Unrated"}, "DE"); !ok || c.Country != "ZZ" || c.Age != 7 {
		t.Errorf("rest: %+v %v", c, ok)
	}
	if _, ok := PickCertification(map[string]string{"US": "NR"}, "US"); ok {
		t.Error("a title that is not rated has a rating")
	}
}

// TestCertifications: of the ratings a country has for a title the cinema's
// count first, of several the highest, and one that says no age replaces none.
func TestCertifications(t *testing.T) {
	release := func(country, dates string) string {
		return `{"iso_3166_1":"` + country + `","release_dates":[` + dates + `]}`
	}
	for name, c := range map[string]struct{ js, want string }{
		"the cinema before the others": {release("DE", `{"certification":"","type":1},{"certification":"16","type":4},{"certification":"12","type":3},{"certification":"18","type":5}`), "12 (DE)"},
		"two cinema releases":          {release("DE", `{"certification":"16","type":3},{"certification":"12","type":3}`), "16 (DE)"},
		"in either order":              {release("DE", `{"certification":"12","type":2},{"certification":"16","type":3}`), "16 (DE)"},
		"two releases at home":         {release("DE", `{"certification":"12","type":4},{"certification":"16","type":5},{"certification":"6","type":6}`), "16 (DE)"},
		"not rated in the cinema":      {release("US", `{"certification":"R","type":4},{"certification":"NR","type":3}`), "R (US)"},
		"not rated anywhere":           {release("US", `{"certification":"NR","type":3}`), ""},
		"none in the wanted country":   {release("DE", `{"certification":"","type":3}`) + "," + release("US", `{"certification":"PG","type":3}`), "PG (US)"},
	} {
		var d detailsJSON
		if err := json.Unmarshal([]byte(`{"release_dates":{"results":[`+c.js+`]}}`), &d); err != nil {
			t.Fatal(err)
		}
		got := ""
		if x, ok := PickCertification(d.certifications(), "DE"); ok {
			got = x.Label()
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	var d detailsJSON
	if err := json.Unmarshal([]byte(`{"content_ratings":{"results":[{"iso_3166_1":"US","rating":"TV-14"},{"iso_3166_1":"US","rating":"TV-MA"},{"iso_3166_1":"US","rating":"NR"}]}}`), &d); err != nil {
		t.Fatal(err)
	}
	if got := d.certifications()["US"]; got != "TV-MA" {
		t.Errorf("a series: %q, want TV-MA", got)
	}
}
