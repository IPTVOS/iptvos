package store

import (
	"testing"
	"time"
)

// TestSlugSetManyAlike: a playlist whose names all give the same slug (names
// without Latin letters do) gets its slugs in moments, each of its own.
func TestSlugSetManyAlike(t *testing.T) {
	s := newSlugSet()
	s.taken["channel-3"] = true
	start := time.Now()
	var got []string
	for range 40000 {
		got = append(got, s.take("Новости"))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("40000 names took %s", d)
	}
	if got[0] != "channel" || got[1] != "channel-2" || got[2] != "channel-4" || got[39999] != "channel-40001" {
		t.Errorf("%v … %s", got[:3], got[39999])
	}
	if s := newSlugSet(); s.take("A 2") != "a-2" || s.take("A") != "a" || s.take("A") != "a-3" {
		t.Error("a name with a number of its own")
	}
}
