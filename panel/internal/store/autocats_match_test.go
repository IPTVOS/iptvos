package store

import (
	"testing"
	"time"
)

func TestAutoRuleGenreTop(t *testing.T) {
	it := &VODItem{LibraryID: 1, GenreIDs: []int{28, 53, 35}} // Action, Thriller, Comedy
	for _, c := range []struct {
		genre, top int
		want       bool
	}{{28, 1, true}, {53, 1, false}, {53, 2, true}, {35, 2, false}, {35, 0, true}} {
		r := &AutoRule{Library: 1, Type: "genre", Genre: c.genre, Top: c.top}
		if got := r.Match(it, time.Now()); got != c.want {
			t.Errorf("genre %d top %d: %v, want %v", c.genre, c.top, got, c.want)
		}
	}
}

func TestAutoRuleStudio(t *testing.T) {
	r := AutoRule{Library: 1, Type: "studio", Studio: "Some Studio"}
	if !r.Match(&VODItem{LibraryID: 1, Title: "Some Studio"}, time.Now()) {
		t.Fatal("the studio's own title does not match")
	}
	if r.Match(&VODItem{LibraryID: 1, Title: "Other"}, time.Now()) || r.Match(&VODItem{LibraryID: 2, Title: "Some Studio"}, time.Now()) {
		t.Fatal("another title or library matches")
	}
}
