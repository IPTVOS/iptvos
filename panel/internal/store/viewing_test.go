package store

import "testing"

func TestEpisodeLabel(t *testing.T) {
	if got := EpisodeLabel("Sample Show", 1, 2, ""); got != "Sample Show · S01E02" {
		t.Fatalf("%q", got)
	}
	if got := EpisodeLabel("Sample Show", 10, 12, "Pilot"); got != "Sample Show · S10E12 – Pilot" {
		t.Fatalf("%q", got)
	}
}
