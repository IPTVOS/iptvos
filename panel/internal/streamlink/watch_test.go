package streamlink

import "testing"

func TestWatchFolderCategories(t *testing.T) {
	n := func(v int) *int { return &v }
	for _, c := range []struct {
		name string
		main *int
		all  []int
		want []int
	}{
		{"none", nil, nil, nil},
		{"the one of an older client", n(4), nil, []int{4}},
		{"several, the first is the main one", nil, []int{7, 4, 7}, []int{7, 4}},
		{"the main one named", n(4), []int{7, 4}, []int{4, 7}},
		{"a main one that is not among them", n(9), []int{7, 4}, []int{7, 4}},
	} {
		f := WatchFolder{CategoryID: c.main, CategoryIDs: c.all}
		f.setCategories()
		if len(f.CategoryIDs) != len(c.want) || (len(c.want) > 0) != (f.CategoryID != nil) {
			t.Errorf("%s: %v main %v", c.name, f.CategoryIDs, f.CategoryID)
			continue
		}
		for i, id := range c.want {
			if f.CategoryIDs[i] != id || *f.CategoryID != c.want[0] {
				t.Errorf("%s: %v main %d, want %v", c.name, f.CategoryIDs, *f.CategoryID, c.want)
			}
		}
	}
}
