package xtream

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestPlaceOrder(t *testing.T) {
	cats := []store.Category{{ID: 1, Name: "DE"}, {ID: 2, Name: "US"}}
	streams := []store.Stream{
		{ID: 10, Name: "Demo A", CategoryIDs: []int{1}},
		{ID: 11, Name: "Demo B", CategoryIDs: []int{1}},
		{ID: 20, Name: "Demo C", CategoryIDs: []int{2}},
		{ID: 21, Name: "Demo D", CategoryIDs: []int{2}},
	}
	// global order, no positions: panel category order, numbers 1..4
	got := place(streams, cats, nil)
	if got[0].s.Name != "Demo A" || got[2].s.Name != "Demo C" || got[3].num != 4 {
		t.Fatalf("global: %v", names(got))
	}
	// the line's bouquets put US first; Demo B before Demo A; US numbers from 100
	ord := store.NewOrdering(map[int]int{2: 0, 1: 1}, map[int][]int64{1: {11, 10}, 2: {21, 20}}, map[int]int{2: 100})
	got = place(streams, cats, ord)
	want := []string{"Demo D 100", "Demo C 101", "Demo B 102", "Demo A 103"}
	for i, w := range want {
		if n := got[i].s.Name + " " + itoa(got[i].num); n != w {
			t.Fatalf("ordered: %v, want %v", names(got), want)
		}
	}
	if c := categoriesOf(got, cats); c[0].CategoryName != "US" || c[1].CategoryName != "DE" {
		t.Fatalf("categories: %+v", c)
	}
}

func names(p []placement) []string {
	out := make([]string, len(p))
	for i := range p {
		out[i] = p[i].s.Name + " " + itoa(p[i].num)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}
