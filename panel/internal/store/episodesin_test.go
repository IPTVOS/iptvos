package store

import "testing"

// A playlist's entry of two episodes stays the one both were made from: a
// refresh does not take the second one for another title.
func TestTwoEpisodesInOneName(t *testing.T) {
	entry := identityOf("Quiet Valley S01E01-E02", true)
	for n, want := range map[int]likeness{1: sameTitle, 2: sameTitle, 3: otherTitle} {
		if got := compareTitles(libraryIdentity("Quiet Valley", 0, 1, n), entry); got != want {
			t.Errorf("episode %d: %v, want %v", n, got, want)
		}
	}
}
