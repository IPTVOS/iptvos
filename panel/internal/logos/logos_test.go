package logos

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestBestUsesCategoryCountry(t *testing.T) {
	m := &Matcher{byKey: map[string][]store.Logo{
		"showtv": {{Path: "countries/poland/show-tv-pl.png", Code: "pl", Key: "showtv"}},
		"zdf":    {{Path: "countries/germany/zdf-de.png", Code: "de", Key: "zdf"}, {Path: "countries/austria/zdf-at.png", Code: "at", Key: "zdf"}},
		"cnn":    {{Path: "countries/united-states/cnn-us.png", Code: "us", Key: "cnn"}},
	}}
	cases := []struct {
		channel, category, want string
	}{
		{"Show TV HD", "TR | Entertainment", ""},                    // the only candidate is Polish: no logo
		{"Show TV HD", "", "countries/poland/show-tv-pl.png"},       // nothing tells the country: the unique name wins
		{"ZDF HD", "DE | News", "countries/germany/zdf-de.png"},     // country from the category
		{"AT: ZDF", "DE | News", "countries/austria/zdf-at.png"},    // the name's own prefix comes first
		{"CNN", "INT | News", "countries/united-states/cnn-us.png"}, // "INT" names no country
		{"ZDF HD", "", ""}, // two countries, none known
	}
	for _, c := range cases {
		got, ok := m.Best(c.channel, c.category)
		if (c.want == "") == ok || got.Path != c.want {
			t.Errorf("Best(%q, %q) = %q, %v; want %q", c.channel, c.category, got.Path, ok, c.want)
		}
	}
}
