package tmdb

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestAbsoluteOrder(t *testing.T) {
	// the parts and their episodes come in any order; a special is no numbered episode
	var groups []episodeGroup
	if err := json.Unmarshal([]byte(`[
		{"order": 2, "episodes": [{"season_number": 2, "episode_number": 2, "order": 1}, {"season_number": 2, "episode_number": 1, "order": 0}]},
		{"order": 1, "episodes": [{"season_number": 1, "episode_number": 1, "order": 0}, {"season_number": 0, "episode_number": 1, "order": 1},
			{"season_number": 1, "episode_number": 2, "order": 2}]}]`), &groups); err != nil {
		t.Fatal(err)
	}
	want := []EpisodeRef{{1, 1}, {1, 2}, {2, 1}, {2, 2}}
	if got := absoluteOrder(groups); !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	if got := AiredOrder(map[int]int{0: 3, 2: 1, 1: 2, 3: 0}); !slices.Equal(got, []EpisodeRef{{1, 1}, {1, 2}, {2, 1}}) {
		t.Errorf("aired order: %v", got)
	}
}
