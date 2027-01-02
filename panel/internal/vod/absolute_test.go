package vod

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

func TestNumberedThrough(t *testing.T) {
	tm := map[int]int{0: 4, 1: 12, 2: 12, 3: 10}
	for _, c := range []struct {
		name    string
		library map[int][]int
		tmdb    map[int]int
		want    bool
	}{
		{"numbers past season 1", map[int][]int{1: {1, 2, 13, 30}}, tm, true},
		{"with specials beside them", map[int][]int{0: {1}, 1: {14}}, tm, true},
		{"only what season 1 has", map[int][]int{1: {1, 12}}, tm, false},
		{"kept in seasons", map[int][]int{1: {1, 13}, 2: {1}}, tm, false},
		{"a season other than 1", map[int][]int{2: {40}}, tm, false},
		{"TMDB has one season: it only lacks the newest episodes", map[int][]int{1: {1, 30}}, map[int]int{0: 2, 1: 24}, false},
		{"TMDB does not know season 1", map[int][]int{1: {30}}, map[int]int{2: 10, 3: 10}, false},
		{"no episodes", map[int][]int{}, tm, false},
	} {
		if season, ok := numberedThrough(c.library, c.tmdb); ok != c.want || ok && season != 1 {
			t.Errorf("%s: %v", c.name, ok)
		}
	}
}

func TestThroughPlaces(t *testing.T) {
	order := tmdb.AiredOrder(map[int]int{1: 12, 2: 12, 3: 10})
	got := throughPlaces([]int{1, 12, 13, 30, 34, 35, 0}, order)
	want := map[int]tmdb.EpisodeRef{1: {Season: 1, Episode: 1}, 12: {Season: 1, Episode: 12}, 13: {Season: 2, Episode: 1}, 30: {Season: 3, Episode: 6}, 34: {Season: 3, Episode: 10}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for n, ref := range want {
		if got[n] != ref {
			t.Errorf("number %d: %v, want %v", n, got[n], ref)
		}
	}
}
