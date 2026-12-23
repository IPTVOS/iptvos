package admin

import (
	"slices"
	"testing"
)

// TestChannelNames (#88): channel connections get their channel's name by
// slug (once per slug); library titles and unknown slugs get none.
func TestChannelNames(t *testing.T) {
	list := []connectionView{
		{ID: "a", Kind: "live", Stream: "de-news-3"},
		{ID: "b", Kind: "movie", Stream: "A Film", ItemID: 4},
		{ID: "c", Kind: "live", Stream: "de-news-3"},
		{ID: "d", Kind: "live", Stream: "gone-1"},
		{ID: "e", Kind: "episode", Stream: "A Series S01E02", ItemID: 5, EpisodeID: 9},
	}
	if got := channelSlugs(list); !slices.Equal(got, []string{"de-news-3", "gone-1"}) {
		t.Fatalf("slugs %v", got)
	}
	setChannelNames(list, map[string]string{"de-news-3": "News 3", "A Film": "not a channel"})
	want := []string{"News 3", "", "News 3", "", ""}
	for i, c := range list {
		if c.StreamName != want[i] {
			t.Fatalf("%s: name %q, want %q", c.ID, c.StreamName, want[i])
		}
	}
	if list[0].Stream != "de-news-3" || list[1].Stream != "A Film" {
		t.Fatalf("streams changed: %+v", list)
	}
}
