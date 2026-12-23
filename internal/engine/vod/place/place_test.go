package place

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"testing"
)

const gb = int64(1) << 30

func TestPlace(t *testing.T) {
	nodes := []Node{
		{ID: "fra-1", Region: "eu", Online: true, Capacity: 100 * gb, Free: 40 * gb},
		{ID: "fra-2", Region: "eu", Online: true, Capacity: 100 * gb, Free: 60 * gb},
		{ID: "ams-1", Region: "eu", Online: false, Capacity: 100 * gb, Free: 90 * gb}, // offline
		{ID: "nyc-1", Region: "us", Online: true, Capacity: 100 * gb, Free: 80 * gb},
		{ID: "sgp-1", Region: "asia", Online: true, Capacity: 100 * gb, Free: 10 * gb},
		{ID: "full", Region: "eu", Online: true, Capacity: 100 * gb, Free: 6 * gb}, // would end under the headroom
	}
	cases := []struct {
		req  Request
		want Placement
	}{
		{Request{Size: 2 * gb, Region: "eu", Mirrors: 2}, Placement{Home: "fra-2", Mirrors: []string{"nyc-1", "sgp-1"}}},
		{Request{Size: 2 * gb, Region: "us", Mirrors: 1}, Placement{Home: "nyc-1", Mirrors: []string{"fra-2"}}},
		{Request{Size: 2 * gb, Mirrors: 4}, Placement{Home: "nyc-1", Mirrors: []string{"fra-2", "sgp-1", "fra-1"}}},
		{Request{Size: 20 * gb, Region: "asia", Mirrors: 1}, Placement{Home: "nyc-1", Mirrors: []string{"fra-2"}}}, // asia has no room
		{Request{Size: 2 * gb, Region: "eu"}, Placement{Home: "fra-2"}},
	}
	for i, c := range cases {
		got, err := Place(nodes, c.req)
		if err != nil || got.Home != c.want.Home || !reflect.DeepEqual(got.Mirrors, c.want.Mirrors) {
			t.Fatalf("case %d: %+v %v, want %+v", i, got, err, c.want)
		}
		for range 5 { // the order of the nodes does not matter
			sh := append([]Node(nil), nodes...)
			rand.Shuffle(len(sh), func(a, b int) { sh[a], sh[b] = sh[b], sh[a] })
			if again, _ := Place(sh, c.req); !reflect.DeepEqual(again, got) {
				t.Fatalf("case %d: %+v after shuffling, %+v before", i, again, got)
			}
		}
	}
	if _, err := Place(nodes, Request{Size: 500 * gb}); !errors.Is(err, ErrNoRoom) {
		t.Fatal(err)
	}
}

func TestOrigins(t *testing.T) {
	p := Placement{Home: "h", Mirrors: []string{"us-1", "eu-1", "eu-2"}}
	regions := map[string]string{"h": "eu", "us-1": "us", "eu-1": "eu", "eu-2": "eu"}
	if got := Origins(p, regions, "lb-9", "eu"); !reflect.DeepEqual(got, []string{"h", "eu-1", "eu-2", "us-1"}) {
		t.Fatal(got)
	}
	if got := Origins(p, regions, "eu-1", "eu"); !reflect.DeepEqual(got, []string{"h", "eu-2", "us-1"}) {
		t.Fatal(got)
	}
}
