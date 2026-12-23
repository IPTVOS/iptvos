package seed

import (
	"maps"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

// run picks n viewers, counting each into its target, and returns the
// picks in order.
func run(t *testing.T, d Distribution, targets []Target, cur *Cursor, n int) []string {
	t.Helper()
	var out []string
	for range n {
		id, ok := Pick(d, targets, cur)
		if !ok {
			t.Fatalf("no target after %v", out)
		}
		out = append(out, id)
		for i := range targets {
			if targets[i].ID == id {
				targets[i].Viewers++
				break
			}
		}
	}
	return out
}

func TestPickStrictRoundRobin(t *testing.T) {
	targets := []Target{{"a", true, 100, 90}, {"b", true, 10, 0}, {"c", true, 100, 0}}
	var cur Cursor
	got := run(t, StrictRR, targets, &cur, 7)
	if want := "a b c a b c a"; strings.Join(got, " ") != want {
		t.Fatalf("picks %v, want %s", got, want)
	}
	// an unhealthy server is skipped, the turn goes on after it
	targets[1].Healthy = false
	if got := run(t, StrictRR, targets, &cur, 3); strings.Join(got, " ") != "c a c" {
		t.Fatalf("picks %v", got)
	}
	// a full server is skipped
	targets[1].Healthy = true
	targets[0].Viewers = 100
	if got := run(t, StrictRR, targets, &cur, 3); strings.Join(got, " ") != "b c b" {
		t.Fatalf("picks %v", got)
	}
	// the last pick still assigned but no longer a candidate, at the end
	// of the list: the turn wraps around
	targets[0].Viewers = 0
	cur.Last = "c"
	targets[2].Healthy = false
	if got := run(t, StrictRR, targets, &cur, 3); strings.Join(got, " ") != "a b a" {
		t.Fatalf("wrap: picks %v", got)
	}
	targets[2].Healthy = true
	// a repeated id counts once and does not hide the servers after it
	dup := []Target{{"a", true, 99, 0}, {"b", true, 99, 0}, {"a", true, 99, 0}, {"c", true, 99, 0}}
	var dc Cursor
	if got := run(t, StrictRR, dup, &dc, 6); strings.Join(got, " ") != "a b c a b c" {
		t.Fatalf("duplicates: picks %v", got)
	}
	// the last pick no longer assigned: start at the first candidate
	cur.Last = "gone"
	if got := run(t, StrictRR, targets, &cur, 1); got[0] != "a" {
		t.Fatalf("picks %v", got)
	}
}

func TestPickWeightedByFreeCapacity(t *testing.T) {
	// free capacity 30, 10, 20: six viewers go 3/1/2, interleaved (smooth);
	// every pick lowers the picked server's free capacity
	targets := []Target{{"a", true, 1000, 970}, {"b", true, 10, 0}, {"c", true, 20, 0}}
	var cur Cursor
	got := run(t, Weighted, targets, &cur, 6)
	if want := "a c b a c a"; strings.Join(got, " ") != want {
		t.Fatalf("picks %v, want %s", got, want)
	}
	// many viewers: everybody fills up in proportion and the full ones stop
	targets = []Target{{"a", true, 300, 0}, {"b", true, 100, 0}, {"c", true, 200, 0}}
	cur = Cursor{}
	count := map[string]int{}
	for _, id := range run(t, "", targets, &cur, 300) {
		count[id]++
	}
	if count["a"] < 140 || count["a"] > 160 || count["b"] < 40 || count["b"] > 60 || count["c"] < 90 || count["c"] > 110 {
		t.Fatalf("share %v, want about 150/50/100", count)
	}
	run(t, Weighted, targets, &cur, 300)
	if _, ok := Pick(Weighted, targets, &cur); ok {
		t.Fatalf("a pick while everybody is full: %+v", targets)
	}
	// unhealthy servers are no candidates and leave the counters
	targets = []Target{{"a", false, 300, 0}, {"b", true, 100, 0}, {"b", true, 999, 0}}
	if id, ok := Pick("unknown", targets, &cur); !ok || id != "b" || len(cur.Current) != 1 {
		t.Fatalf("pick %s %v counters %v", id, ok, cur.Current)
	}
}

func TestPickNoCandidate(t *testing.T) {
	for _, d := range []Distribution{Weighted, StrictRR} {
		var cur Cursor
		if _, ok := Pick(d, nil, &cur); ok {
			t.Fatalf("%s: a pick without targets", d)
		}
		if _, ok := Pick(d, []Target{{"a", false, 10, 0}, {"b", true, 5, 5}}, &cur); ok {
			t.Fatalf("%s: a pick without a healthy server with room", d)
		}
		if !reflect.DeepEqual(cur, Cursor{}) {
			t.Fatalf("%s: cursor changed: %+v", d, cur)
		}
	}
}

func TestPickDeterministic(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for round := 0; round < 500; round++ {
		var targets []Target
		for i := range 1 + r.IntN(6) {
			targets = append(targets, Target{ID: string(rune('a' + i)), Healthy: r.IntN(4) > 0, Capacity: r.IntN(50), Viewers: r.IntN(30)})
		}
		d := []Distribution{Weighted, StrictRR}[r.IntN(2)]
		var c1, c2 Cursor
		t1 := append([]Target(nil), targets...)
		t2 := append([]Target(nil), targets...)
		for range 20 {
			id1, ok1 := Pick(d, t1, &c1)
			id2, ok2 := Pick(d, t2, &c2)
			if id1 != id2 || ok1 != ok2 || c1.Last != c2.Last || !maps.Equal(c1.Current, c2.Current) {
				t.Fatalf("round %d: %s/%v vs %s/%v", round, id1, ok1, id2, ok2)
			}
			if !ok1 {
				break
			}
			for i := range t1 {
				if t1[i].ID == id1 {
					if !t1[i].Healthy || t1[i].Viewers >= t1[i].Capacity {
						t.Fatalf("round %d: picked %+v", round, t1[i])
					}
					t1[i].Viewers++
					t2[i].Viewers++
				}
			}
		}
	}
}
