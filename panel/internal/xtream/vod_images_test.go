package xtream

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Pictures the panel hosts have its address in front, the backdrop as well as
// the poster.
func TestPicturesHaveAnAddress(t *testing.T) {
	const base = "http://tv.example"
	e := (&Handler{}).seriesEntry(base, 1, libraryView{lc: &libCats{}, memo: map[int64][]int{0: {2}}}, &store.VODItem{Title: "Plain show", Poster: "/logos/p.png", Backdrop: "/logos/b.png"}, 2)
	if e["cover"] != base+"/logos/p.png" {
		t.Errorf("cover %v", e["cover"])
	}
	if b := e["backdrop_path"].([]string); len(b) != 1 || b[0] != base+"/logos/b.png" {
		t.Errorf("backdrop %v", b)
	}
	if b := backdrops(base, &store.VODItem{Backdrop: "https://images.example/b.jpg"}); b[0] != "https://images.example/b.jpg" {
		t.Errorf("another host's: %v", b)
	}
	if b := backdrops(base, &store.VODItem{}); b == nil || len(b) != 0 {
		t.Errorf("none: %v", b)
	}
}
