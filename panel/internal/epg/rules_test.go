package epg

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The rule table on invented names: what is sure, what is only suggested and
// what is never matched.
func TestRuleMatcher(t *testing.T) {
	m := newMatcher([]store.EPGChannel{
		{ChannelID: "Sample.One.uk", Name: "Sample One"},
		{ChannelID: "Sample.Two.uk", Name: "Sample Two HD"},
		{ChannelID: "Rock.And.Roll.de", Name: "Rock & Roll TV"},
		{ChannelID: "Nova.Sport.1.de", Name: "Nova Sport 1"},
		{ChannelID: "Nova.Sport.2.de", Name: "Nova Sport 2"},
		{ChannelID: "Lumen.us", Name: "Lumen"},
		{ChannelID: "Lumen.West.us", Name: "Lumen Pacific"},
		{ChannelID: "Orbit.Movies.us", Name: "Orbit Movies East"},
		{ChannelID: "Kino.Uno.de", Name: "Kino Uno HD"},
		{ChannelID: "Vista.UHD.fr", Name: "Vista UHD"},
		{ChannelID: "Mondo.it", Name: "Mondo"},
		{ChannelID: "Terra.es", Name: "Terra"},
		{ChannelID: "Terra.mx", Name: "Terra"},
		{ChannelID: "WZZQ.us", Name: "WZZQ-DT"},
		{ChannelID: "Local.12.us", Name: "Local 12 (KQQX) Sampletown"},
		{ChannelID: "CFQX.ca", Name: "CFQX-DT"},
		{ChannelID: "Arena.de", Name: "Arena"},
		{ChannelID: "Plain", Name: "Plain Vision"},
	})
	none := func(string) bool { return false }
	for _, c := range []struct {
		name, country string
		id            string // "": nothing
		sure          bool
		why           string
	}{
		// written two ways, glued, quality and codec words
		{"UK: Sample 1 FHD HEVC", "", "Sample.One.uk", true, WhySpelling},
		{"UK: SAMPLE2 1080p 50fps", "", "Sample.Two.uk", true, WhySpelling},
		{"DE: Rock und Roll", "", "Rock.And.Roll.de", true, WhySpelling},
		{"DE | Rock and Roll H265 (2)", "", "Rock.And.Roll.de", true, WhySpelling},
		{"DE: NovaSport1", "", "Nova.Sport.1.de", true, WhySpelling},
		// numbered siblings
		{"DE: Nova Sport 3", "", "", false, ""},
		{"DE: Nova Sport", "", "", false, ""}, // 1 or 2: nobody can tell
		{"DE: Arena 1", "", "Arena.de", false, WhyNumber},
		// feeds
		{"US: Lumen West", "", "Lumen.West.us", true, WhySpelling},
		{"US: Lumen +1", "", "Lumen.us", false, WhyFeed},
		{"US: Lumen East", "", "Lumen.us", false, WhyFeed},
		{"US: Orbit Movies", "", "Orbit.Movies.us", false, WhyFeed},
		{"US: Orbit Movies West", "", "", false, ""}, // East is not West
		// UHD is a channel of its own
		{"DE: Kino Uno 4K", "", "Kino.Uno.de", false, WhyUHD},
		{"FR: Vista HD", "", "Vista.UHD.fr", false, WhyUHD},
		// countries
		{"DE: Mondo", "", "", false, ""},
		{"Mondo", "", "Mondo.it", false, WhyCountry},
		{"Mondo", "de", "", false, ""},
		{"IT: Mondo HEVC", "fr", "", false, ""}, // the name and the id name two countries
		{"Terra", "", "", false, ""},            // in two countries
		{"ES: Terra HD", "", "Terra.es", true, WhySpelling},
		{"UK: Plain Vision", "", "Plain", false, WhyCountry},
		{"VIP: Sample 1", "", "Sample.One.uk", false, WhyCountry},
		// call signs
		{"US: Sample Net 7 (WZZQ) Sampletown", "", "WZZQ.us", true, WhyCallSign},
		{"US: KQQX-TV", "", "Local.12.us", true, WhyCallSign},
		{"US: SAMPLE NET WZZQ", "", "WZZQ.us", false, WhySign},
		{"CA: Sample (CFQX)", "", "CFQX.ca", true, WhyCallSign},
		{"UK: Sample (WZZQ)", "", "", false, ""},
		{"Sample (WZZQ)", "", "", false, ""},
	} {
		got, ok := m.match(c.name, c.country, none)
		if !ok {
			got = Match{}
		}
		if got.Channel.ChannelID != c.id || got.Sure != c.sure || got.Why != c.why {
			t.Errorf("%q: %q sure=%v why=%q, want %q sure=%v why=%q", c.name, got.Channel.ChannelID, got.Sure, got.Why, c.id, c.sure, c.why)
		}
	}
	// what a person ruled out is not found again
	if got, ok := m.match("US: Lumen +1", "", func(id string) bool { return id == "Lumen.us" }); ok {
		t.Errorf("a refused guide channel was found again: %+v", got)
	}
}
