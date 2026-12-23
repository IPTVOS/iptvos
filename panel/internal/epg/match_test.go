package epg

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestCountryOf(t *testing.T) {
	for id, want := range map[string]string{"ZDF.de": "de", "CNN.HD.us2": "us", "BBC.One.gb": "uk", "X.int": "int", "NoCountry": "", "A.B.tv1x": ""} {
		if got := countryOf(id); got != want {
			t.Errorf("countryOf(%q) = %q, want %q", id, got, want)
		}
	}
}

// Stream names from provider playlists against epgshare01 channels.
func TestStreamMatchesEPG(t *testing.T) {
	epg := []store.EPGChannel{
		{ChannelID: "CNN.HD.us2", Name: "CNN HD"},
		{ChannelID: "Fox.News.Channel.HD.us2", Name: "Fox News Channel HD"},
		{ChannelID: "Newsmax.TV.HD.us2", Name: "Newsmax TV HD"},
		{ChannelID: "The.Weather.Channel.HD.us2", Name: "The Weather Channel HD"},
		{ChannelID: "Das.Erste.HD.de", Name: "Das Erste HD"},
	}
	byKey := map[string]string{}
	for _, c := range epg { // exact keys first, then loose ones
		byKey[channelKey(c)] = c.ChannelID
	}
	for _, c := range epg {
		for _, k := range channelKeys(c)[1:] {
			if _, ok := byKey[k]; !ok {
				byKey[k] = c.ChannelID
			}
		}
	}
	cases := map[string]string{
		"US: CNN SD":                 "CNN.HD.us2",
		"US: FOX NEWS FHD":           "Fox.News.Channel.HD.us2",
		"US: NEWSMAX HD":             "Newsmax.TV.HD.us2",
		"US: THE WEATHER CHANNEL HD": "The.Weather.Channel.HD.us2",
		"DE: DAS ERSTE HD":           "Das.Erste.HD.de",
		"TR: CNN TÜRK":               "", // other country, other channel
		"UK: CNN HD":                 "", // no UK guide
	}
	for name, want := range cases {
		got := ""
		for _, k := range streamKeys(name) {
			if id, ok := byKey[k]; ok {
				got = id
				break
			}
		}
		if got != want {
			t.Errorf("%q -> %q, want %q (keys %v)", name, got, want, streamKeys(name))
		}
	}
}
