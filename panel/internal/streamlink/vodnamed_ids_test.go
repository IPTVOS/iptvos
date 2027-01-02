package streamlink

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The ids in a file's name go with its title: TMDB is asked for exactly that one.
func TestVODNamedIDs(t *testing.T) {
	for _, c := range []struct {
		kind, file, title string
		tmdb              int
		imdb              string
		tvdb              int
	}{
		{"movie", "Some Film (2019) {imdb-tt1234567}.mkv", "Some Film", 0, "tt1234567", 0},
		{"movie", "Some Film (2019) {tvdb-4321}.mkv", "Some Film", 0, "", 0}, // TMDB finds series by it only
		{"series", "Made Up Show {tvdb-99999999999} S01E01.mkv", "Made Up Show", 0, "", 0},
		{"series", "Made Up Show {tvdb-4321} S01E137.mkv", "Made Up Show", 0, "", 4321},
		{"series", "Made Up Show {imdb-tt7654321} S02E05.mkv", "Made Up Show", 0, "tt7654321", 0},
		{"series", "Made Up Show {tmdb-99} E137.mkv", "Made Up Show", 99, "", 0},
	} {
		got, ok := vodNamed(c.kind, c.file, store.RemoteEpisode{})
		if !ok || got.Title != c.title || got.TMDB != c.tmdb || got.IMDB != c.imdb || got.TVDB != c.tvdb {
			t.Errorf("%s %q: %v %q tmdb %d imdb %q tvdb %d", c.kind, c.file, ok, got.Title, got.TMDB, got.IMDB, got.TVDB)
		}
		if c.kind == "series" && ok && c.file[len(c.file)-8:] == "E137.mkv" && (len(got.Episodes) != 1 || got.Episodes[0].Season != 1 || got.Episodes[0].Episode != 137) {
			t.Errorf("%q: episodes %+v", c.file, got.Episodes)
		}
	}
}
