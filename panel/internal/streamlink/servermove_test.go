package streamlink

import (
	"reflect"
	"testing"
)

// TestMoveServer: the other server takes the place of the one that is
// emptied; the order, the source and the relays stay sensible.
func TestMoveServer(t *testing.T) {
	for _, c := range []struct {
		name string
		in   chanConf
		want chanConf
	}{
		{"the source server: the other one holds the source now, its relays follow",
			chanConf{Mode: "single", Dist: "strict_rr", Timeshift: 1, Thumbnail: 2, Servers: []chanServer{{ID: 1, Source: true}, {ID: 2, Parent: 1}, {ID: 3, Parent: 2}}},
			chanConf{Mode: "single", Dist: "strict_rr", Timeshift: 9, Thumbnail: 2, Servers: []chanServer{{ID: 9, Source: true}, {ID: 2, Parent: 9}, {ID: 3, Parent: 2}}}},
		{"a relay in the middle: the same place and the same parent",
			chanConf{Mode: "single", Servers: []chanServer{{ID: 2}, {ID: 1, Parent: 2}, {ID: 3, Parent: 1}}},
			chanConf{Mode: "single", Servers: []chanServer{{ID: 2}, {ID: 9, Parent: 2}, {ID: 3, Parent: 9}}}},
		{"the other one is in the list already: one entry, at the earlier place, with its own pin",
			chanConf{Mode: "multi", Thumbnail: 1, Servers: []chanServer{{ID: 2}, {ID: 9, Parent: 2}, {ID: 1, Parent: 9}, {ID: 3, Parent: 1}}},
			chanConf{Mode: "multi", Thumbnail: 9, Servers: []chanServer{{ID: 2}, {ID: 9, Parent: 2}, {ID: 3, Parent: 9}}}},
		{"the other one pulled from it: it takes its parent and its place",
			chanConf{Servers: []chanServer{{ID: 1, Source: true}, {ID: 2, Parent: 1}, {ID: 9, Parent: 1}}},
			chanConf{Servers: []chanServer{{ID: 9, Source: true}, {ID: 2, Parent: 9}}}},
		{"a ring would close: the other one pulls from the source",
			chanConf{Servers: []chanServer{{ID: 4}, {ID: 1, Parent: 4}, {ID: 2, Parent: 1}, {ID: 9, Parent: 2}}},
			chanConf{Servers: []chanServer{{ID: 4}, {ID: 9}, {ID: 2, Parent: 9}}}},
		{"the only server", chanConf{Servers: []chanServer{{ID: 1}}}, chanConf{Servers: []chanServer{{ID: 9}}}},
	} {
		got, ok := moveServer(c.in, 1, 9)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
		known := map[uint32]bool{2: true, 3: true, 4: true, 9: true}
		if err := got.check(known); err != nil {
			t.Errorf("%s: the new list does not pass the channel editor's check", c.name)
		}
	}
	for _, c := range []chanConf{{}, {Servers: []chanServer{{ID: 2}, {ID: 9, Parent: 2}}}} {
		if _, ok := moveServer(c, 1, 9); ok {
			t.Errorf("a channel that does not name the server moved: %+v", c)
		}
	}
	if _, ok := moveServer(chanConf{Servers: []chanServer{{ID: 1}}}, 1, 1); ok {
		t.Error("moved to itself")
	}
}
