package store

import (
	"strings"
	"testing"
)

func TestCleanSourceHeaders(t *testing.T) {
	got, err := CleanSourceHeaders(map[string]string{" cookie ": " a=1 ", "x-token": "abc"})
	if err != nil || len(got) != 2 || got["Cookie"] != "a=1" || got["X-Token"] != "abc" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []map[string]string{
		{"Host": "example.com"},          // hop / framing header
		{"Connection": "close"},          // hop header
		{"X-A": "line\r\nX-B: injected"}, // control characters
		{"Bad Name": "x"},                // not a token
		{"User-Agent": "x"},              // has its own field
		{"Referer": "https://example.com/"},
		{"X-Long": strings.Repeat("a", 1025)},
	} {
		if _, err := CleanSourceHeaders(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	many := map[string]string{}
	for i := range MaxSourceHeaders + 1 {
		many["X-H"+strings.Repeat("a", i)] = "v"
	}
	if _, err := CleanSourceHeaders(many); err == nil {
		t.Error("17 headers accepted")
	}
}
