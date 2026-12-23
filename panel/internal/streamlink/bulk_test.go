package streamlink

import (
	"errors"
	"reflect"
	"testing"
)

func ids(c chanConf) []uint32 {
	out := []uint32{}
	for _, s := range c.Servers {
		out = append(out, s.ID)
	}
	return out
}

func TestBulkApply(t *testing.T) {
	all := []uint32{1, 2, 3, 4}
	base := chanConf{Mode: "multi", Dist: "strict_rr", Timeshift: 3, Thumbnail: 2,
		Servers: []chanServer{{ID: 2, Source: true}, {ID: 3, Parent: 2}, {ID: 1, Parent: 3}}}
	every := chanConf{Mode: "single"}

	cases := []struct {
		name    string
		c       chanConf
		mode    string
		servers []uint32
		want    []uint32
		changed bool
		err     error
	}{
		{"set replaces in its order", base, "set", []uint32{4, 3}, []uint32{4, 3}, true, nil},
		{"set on every server", every, "set", []uint32{2}, []uint32{2}, true, nil},
		{"set to the same list", base, "set", []uint32{2, 3, 1}, []uint32{2, 3, 1}, false, nil},
		{"add at the end", base, "add", []uint32{4, 2}, []uint32{2, 3, 1, 4}, true, nil},
		{"add to no server: it gets them (#188)", every, "add", []uint32{4}, []uint32{4}, true, nil},
		{"add what is there", base, "add", []uint32{3}, []uint32{2, 3, 1}, false, nil},
		{"remove from the list", base, "remove", []uint32{3}, []uint32{2, 1}, true, nil},
		{"remove from no server: nothing", every, "remove", []uint32{3}, nil, false, nil},
		{"remove what is not there", base, "remove", []uint32{4}, []uint32{2, 3, 1}, false, nil},
		{"remove a server of no list", every, "remove", []uint32{9}, nil, false, nil},
		{"remove every one", base, "remove", []uint32{1, 2, 3}, nil, false, errEmptyList},
		{"unknown mode", base, "swap", []uint32{1}, nil, false, errBadChannel},
	}
	for _, c := range cases {
		got, changed, err := bulkApply(c.c, c.mode, c.servers, all)
		if !errors.Is(err, c.err) || changed != c.changed {
			t.Errorf("%s: changed %v err %v", c.name, changed, err)
			continue
		}
		if c.err == nil && c.want != nil && !reflect.DeepEqual(ids(got), c.want) {
			t.Errorf("%s: servers %v, want %v", c.name, ids(got), c.want)
		}
	}

	// a cancelled server (9) still in a list leaves it with the change
	withOld := chanConf{Mode: "single", Servers: []chanServer{{ID: 9}, {ID: 1}, {ID: 2, Parent: 9}}, Timeshift: 9}
	got, changed, err := bulkApply(withOld, "add", []uint32{3}, all)
	if err != nil || !changed || !reflect.DeepEqual(ids(got), []uint32{1, 2, 3}) || got.Servers[1].Parent != 0 || got.Timeshift != 0 {
		t.Errorf("add with a cancelled server: %+v %v %v", got, changed, err)
	}
	if got, changed, _ = bulkApply(withOld, "remove", []uint32{4}, all); !changed || !reflect.DeepEqual(ids(got), []uint32{1, 2}) {
		t.Errorf("remove with a cancelled server: %+v %v", got, changed)
	}

	// removing 3: the pin on it and the timeshift server fall back to
	// automatic; mode, distribution, the source flag and the other pin stay
	got, _, _ = bulkApply(base, "remove", []uint32{3}, all)
	want := chanConf{Mode: "multi", Dist: "strict_rr", Thumbnail: 2, Servers: []chanServer{{ID: 2, Source: true}, {ID: 1}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("remove: %+v, want %+v", got, want)
	}
	// set: the order decides, no source flag stays; a kept pin stays
	got, _, _ = bulkApply(base, "set", []uint32{3, 2}, all)
	want = chanConf{Mode: "multi", Dist: "strict_rr", Timeshift: 3, Thumbnail: 2, Servers: []chanServer{{ID: 3, Parent: 2}, {ID: 2}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("set: %+v, want %+v", got, want)
	}
}

// Mass Edit's tree (#146): set with parents and a source mode gives each
// channel exactly that tree; without them set keeps the pins and the mode.
func TestBulkTree(t *testing.T) {
	all := []uint32{1, 2, 3, 4}
	base := chanConf{Mode: "single", Dist: "weighted", Servers: []chanServer{{ID: 2, Source: true}, {ID: 3, Parent: 2}}}
	in := bulkServersIn{Mode: "set", Servers: []uint32{1, 2, 3}, Parents: map[uint32]uint32{3: 2, 2: 1}, Source: "multi"}
	if err := in.checkTree(); err != nil {
		t.Fatal(err)
	}
	next, changed, err := bulkApply(base, in.Mode, in.Servers, all)
	if err != nil {
		t.Fatal(err)
	}
	got, changed := withTree(base, next, changed, in)
	want := chanConf{Mode: "multi", Dist: "weighted", Servers: []chanServer{{ID: 1}, {ID: 2, Parent: 1}, {ID: 3, Parent: 2}}}
	if !changed || !reflect.DeepEqual(got, want) {
		t.Errorf("tree: %+v %v, want %+v", got, changed, want)
	}
	// the same tree again: unchanged
	next, changed, _ = bulkApply(want, in.Mode, in.Servers, all)
	if got, changed = withTree(want, next, changed, in); changed || !reflect.DeepEqual(got, want) {
		t.Errorf("same tree: %+v %v", got, changed)
	}
	// only the pins change (the list is the same): changed, and the source flag goes
	flat := bulkServersIn{Mode: "set", Servers: []uint32{2, 3}, Parents: map[uint32]uint32{}}
	next, changed, _ = bulkApply(base, flat.Mode, flat.Servers, all)
	if got, changed = withTree(base, next, changed, flat); !changed || !reflect.DeepEqual(got, chanConf{Mode: "single", Dist: "weighted", Servers: []chanServer{{ID: 2}, {ID: 3}}}) {
		t.Errorf("flat: %+v %v", got, changed)
	}
	// no tree: as before
	plain := bulkServersIn{Mode: "set", Servers: []uint32{2, 3}}
	next, changed, _ = bulkApply(base, plain.Mode, plain.Servers, all)
	if got, _ = withTree(base, next, changed, plain); !reflect.DeepEqual(got, next) {
		t.Errorf("plain: %+v", got)
	}
	for _, bad := range []bulkServersIn{
		{Mode: "set", Servers: []uint32{1}, Parents: map[uint32]uint32{1: 1}},
		{Mode: "set", Servers: []uint32{1}, Parents: map[uint32]uint32{1: 2}},
		{Mode: "set", Servers: []uint32{1, 2}, Parents: map[uint32]uint32{3: 1}},
		{Mode: "add", Servers: []uint32{1, 2}, Parents: map[uint32]uint32{2: 1}},
		{Mode: "remove", Servers: []uint32{1}, Source: "single"},
		{Mode: "set", Servers: []uint32{1}, Source: "many"},
	} {
		if bad.checkTree() == nil {
			t.Errorf("%+v: accepted", bad)
		}
	}
}
