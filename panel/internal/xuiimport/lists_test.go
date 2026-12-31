package xuiimport

import (
	"slices"
	"testing"
)

// TestListsWithKeys: PHP writes a list with a gap (an entry was removed) as an
// object with the positions as keys; it is the same list, in its order.
func TestListsWithKeys(t *testing.T) {
	for in, want := range map[string][]int{
		`[3,"5",9]`:               {3, 5, 9},
		`{"0":3,"2":"5","10":9}`:  {3, 5, 9},
		`{"4": 7, "1": 8}`:        {7, 8},
		`{}`:                      nil,
		`{"at":"05:00"}`:          nil,
		`{"0":3`:                  nil,
		`[1,{"a":1},"x",2]`:       {1, 2},
		`{"0":1,"2":["x"],"3":2}`: {1, 2},
	} {
		if got := intList(in); !slices.Equal(got, want) {
			t.Errorf("intList(%s) = %v, want %v", in, got, want)
		}
	}
	for in, want := range map[string][]string{
		`["http://a.example/1","http://b.example/1"]`:                 {"http://a.example/1", "http://b.example/1"},
		`{"1":"http://a.example\/1","2":"","5":"http://b.example/1"}`: {"http://a.example/1", "http://b.example/1"},
		`http://a.example/1`: {"http://a.example/1"},
		`[broken`:            nil,
		`{}`:                 nil,
	} {
		if got := strList(in); !slices.Equal(got, want) {
			t.Errorf("strList(%s) = %q, want %q", in, got, want)
		}
	}
}
