package xtream

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestE2RefCustomSID: the Custom Channel SID (#102) becomes the service
// reference of the bouquet entry; without one the channel id is the SID.
func TestE2RefCustomSID(t *testing.T) {
	for sid, want := range map[string]string{
		"":                                "0:1:2A:0:0:0:0:0:0",
		"1:0:19:2b66:3F3:1:C00000:0:0:0":  "0:19:2B66:3F3:1:C00000:0:0:0",
		"1:0:19:2B66:3F3:1:C00000:0:0:0:": "0:19:2B66:3F3:1:C00000:0:0:0",
		"2b66":                            "0:1:2B66:0:0:0:0:0:0",
		"not a sid":                       "0:1:2A:0:0:0:0:0:0",
	} {
		s := store.Stream{ID: 42}
		s.EngineOptions.CustomSID = sid
		if got := e2Ref(s); got != want {
			t.Errorf("%q: %q, want %q", sid, got, want)
		}
	}
}

// key= of get.php narrows a list and never widens it.
func TestListKinds(t *testing.T) {
	all := listKinds{true, true, true}
	for _, c := range []struct {
		key      string
		channels bool
		want     listKinds
	}{
		{"", false, all},
		{"live", false, listKinds{live: true}},
		{"movie, series", false, listKinds{movie: true, series: true}},
		{"live,created_live,nothing", false, listKinds{live: true}},
		{"all", false, listKinds{}},
		{"*", false, listKinds{}},
		{",", false, listKinds{}},
		{"LIVE", false, listKinds{}},
		{"", true, listKinds{live: true}},
		{"movie,series", true, listKinds{}}, // a bouquet holds channels, whatever is asked
	} {
		if got := kindsOf(c.key, c.channels); got != c.want {
			t.Errorf("key=%q channels=%v: %+v, want %+v", c.key, c.channels, got, c.want)
		}
	}
	if k := (listKinds{live: true}); !k.stream("live") || k.stream("vod") {
		t.Error("a VOD stream is a movie")
	}
}
