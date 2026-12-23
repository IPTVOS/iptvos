package titlesync

import (
	"reflect"
	"testing"
)

func TestXCKey(t *testing.T) {
	for in, want := range map[string]string{
		"http://Prov.example:8080/live/user/pass/12345.ts": "prov.example|live|12345",
		"http://prov.example/user/pass/12345":              "prov.example|live|12345",
		"http://prov.example/live/u2/p2/12345.m3u8":        "prov.example|live|12345",
		"http://prov.example/movie/u/p/77.mkv":             "prov.example|movie|77",
		"https://cdn.example/stream/index.m3u8":            "",
		"rtsp://cam/stream":                                "",
	} {
		if got := xcKey(in); got != want {
			t.Errorf("xcKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatch(t *testing.T) {
	entries := []Entry{
		{Name: "DE: Demo One  HD", URL: "http://prov.example/live/u/p/1.ts"},
		{Name: "DE: Demo Two FHD", URL: "http://prov.example/live/newuser/newpass/2.ts"},
		{Name: "DE: Demo Three", URL: "http://prov.example/live/u/p/3.ts"},
		{Name: "", URL: "http://prov.example/live/u/p/4.ts"},
	}
	channels := []Channel{
		{ID: 10, Name: "DE: Demo One", URL: "http://prov.example/live/u/p/1.ts"},    // renamed (exact URL)
		{ID: 11, Name: "DE: Demo Two HD", URL: "http://prov.example/live/u/p/2.ts"}, // renamed (XC id, new credentials)
		{ID: 12, Name: "DE: Demo Three", URL: "http://prov.example/live/u/p/3.ts"},  // unchanged
		{ID: 13, Name: "DE: Demo Four", URL: "http://prov.example/live/u/p/4.ts"},   // provider name empty: kept
		{ID: 14, Name: "DE: Demo Five", URL: "http://prov.example/live/u/p/99.ts"},  // gone at the provider: kept
		{ID: 15, Name: "Own feed", URL: "http://other.example/live/u/p/1.ts"},       // other host: no match
	}
	want := []Rename{
		{ID: 10, OldName: "DE: Demo One", NewName: "DE: Demo One HD"},
		{ID: 11, OldName: "DE: Demo Two HD", NewName: "DE: Demo Two FHD"},
	}
	if got := Match(channels, entries); !reflect.DeepEqual(got, want) {
		t.Fatalf("Match = %+v\nwant %+v", got, want)
	}
}
