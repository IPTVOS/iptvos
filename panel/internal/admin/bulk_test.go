package admin

import (
	"reflect"
	"testing"
)

func TestMerge(t *testing.T) {
	cur := []int{5, 2, 9}
	for _, c := range []struct {
		mode   string
		values []int
		want   []int
	}{
		{"add", []int{9, 1}, []int{5, 2, 9, 1}}, // keeps order, no duplicates
		{"remove", []int{2, 7}, []int{5, 9}},    // unknown ids ignored
		{"set", []int{3, 5}, []int{5, 3}},       // existing first (primary stays primary)
		{"remove", []int{5, 2, 9}, []int{}},     // empty result
	} {
		if got := merge(cur, c.values, c.mode); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %v: got %v, want %v", c.mode, c.values, got, c.want)
		}
	}
}
