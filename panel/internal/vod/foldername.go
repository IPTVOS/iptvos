package vod

import (
	"strconv"
	"strings"
)

// FolderName is the folder name the title page suggests for a title's files
// in a library folder ("Title (Year) {tmdb-N}"; series add "Season NN"
// below it): the scan matches it to the title by the TMDB id.
func FolderName(title string, year *int, tmdbID int) string {
	base := strings.TrimSpace(strings.NewReplacer(":", " -", "/", "+", "\\", "+", "?", "", "*", "", "\"", "'", "<", "", ">", "", "|", "").Replace(title))
	if year != nil && *year > 0 {
		base += " (" + strconv.Itoa(*year) + ")"
	}
	return base + " {tmdb-" + strconv.Itoa(tmdbID) + "}"
}
