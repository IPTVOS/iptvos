package seed

import (
	"testing"
	"time"
)

func TestSuggestRegion(t *testing.T) {
	two := []string{"eu", "eu", "us"}
	cases := []struct {
		name    string
		enabled bool
		regions []string
		last    time.Time
		want    bool
	}{
		{"two regions, never hinted", true, two, time.Time{}, true},
		{"turned off", false, two, time.Time{}, false},
		{"one region", true, []string{"eu", "eu"}, time.Time{}, false},
		{"unknown regions do not count", true, []string{"eu", "", ""}, time.Time{}, false},
		{"no viewers", true, nil, time.Time{}, false},
		{"hinted 6 days ago", true, two, t0.Add(-6 * 24 * time.Hour), false},
		{"hinted just under 7 days ago", true, two, t0.Add(-RegionHintEvery + time.Second), false},
		{"hinted 7 days ago", true, two, t0.Add(-RegionHintEvery), true},
		{"hinted 30 days ago", true, two, t0.Add(-30 * 24 * time.Hour), true},
	}
	for _, c := range cases {
		if got := SuggestRegion(c.enabled, c.regions, c.last, t0); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
