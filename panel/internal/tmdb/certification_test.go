package tmdb

import "testing"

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
	d := detailsJSON{}
	d.ReleaseDates.Results = append(d.ReleaseDates.Results, struct {
		Country string `json:"iso_3166_1"`
		Dates   []struct {
			Certification string `json:"certification"`
			Type          int    `json:"type"`
		} `json:"release_dates"`
	}{Country: "DE", Dates: []struct {
		Certification string `json:"certification"`
		Type          int    `json:"type"`
	}{{"", 1}, {"16", 4}, {"12", 3}, {"18", 5}}})
	if got := d.certifications()["DE"]; got != "12" {
		t.Errorf("the cinema release counts: %q", got)
	}
}
