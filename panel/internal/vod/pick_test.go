package vod

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

// TestPick: a hit must fit the title or the year; otherwise the title stays
// without a match instead of showing another film.
func TestPick(t *testing.T) {
	hit := func(id int, title, orig, date string) tmdb.SearchResult {
		return tmdb.SearchResult{ID: id, Title: title, OrigT: orig, Date: date}
	}
	for _, c := range []struct {
		name  string
		res   []tmdb.SearchResult
		title string
		year  int
		want  int
	}{
		{"nothing", nil, "Harbor Lights", 2020, 0},
		{"only a word in common, another year", []tmdb.SearchResult{hit(1, "Lights of Tomorrow", "", "1987-01-01")}, "Harbor Lights", 2020, 0},
		{"only a word in common, no year known", []tmdb.SearchResult{hit(1, "Lights of Tomorrow", "", "1987-01-01")}, "Harbor Lights", 0, 0},
		{"the same title before a more popular one", []tmdb.SearchResult{hit(1, "Harbor Lights Forever", "", "2020-01-01"), hit(2, "Harbor Lights", "", "2020-05-01")}, "harbor lights", 2020, 2},
		{"a year off", []tmdb.SearchResult{hit(1, "Harbor Lights", "", "1950-01-01"), hit(2, "Harbor Lights", "", "2019-12-30")}, "Harbor Lights", 2020, 2},
		{"the original title", []tmdb.SearchResult{hit(1, "Something Else", "", "1999-01-01"), hit(2, "Lichter im Hafen", "Harbor Lights", "2005-01-01")}, "Harbor Lights", 0, 2},
		{"a translated title: the year", []tmdb.SearchResult{hit(3, "Las luces", "Las luces", "2020-01-01")}, "Harbor Lights", 2020, 3},
		{"title and a year off before the year alone", []tmdb.SearchResult{hit(1, "Lights Out", "", "2020-01-01"), hit(2, "Harbor Lights", "", "2019-12-30")}, "Harbor Lights", 2020, 2},
		{"accents and a missing letter", []tmdb.SearchResult{hit(4, "Le Café Étoile", "", "")}, "Le Cafe Etoil", 0, 4},
		{"another part", []tmdb.SearchResult{hit(5, "Harbor Lights 3", "", "1999-01-01")}, "Harbor Lights 2", 2020, 0},
		{"the same title, a remake", []tmdb.SearchResult{hit(6, "Harbor Lights", "", "1950-01-01")}, "Harbor Lights", 2020, 6},
	} {
		if got := pick(c.res, c.title, c.year); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
