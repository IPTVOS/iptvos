package xtream

import (
	"fmt"
	"runtime"
	"strconv"
	"testing"
	"time"
	"weak"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestSearchFold(t *testing.T) {
	for in, want := range map[string]string{
		"plain name 1": "plain name 1", "Mixed CASE": "mixed case", "Çağrı Ünlü": "cagri unlu", "IŞIK ışık": "isik isik",
		"Straße": "strasse", "Søren Ærø": "soren aero", "Élan\nVital": "elan vital",
	} {
		if got := searchFold(in); got != want {
			t.Errorf("searchFold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNameIndexFind(t *testing.T) {
	list := []store.Stream{{Name: "News One"}, {Name: "Sport"}, {Name: "Renews"}, {Name: "Old news, new News"}, {Name: "Néws Été"}, {Name: "ne"}, {Name: "ws"}}
	x := namesOf(list, streamName)
	if y := namesOf(list, streamName); x != y {
		t.Error("the names of a list are folded once")
	}
	if y := namesOf(list[:3], streamName); y == x || y.n != 3 {
		t.Error("a part of the list has its own names")
	}
	got := ""
	x.find("news", func(i int, start bool) bool { got += fmt.Sprint(i, start) + " "; return true })
	if want := "0 true 2 false 3 true 4 true "; got != want {
		t.Errorf("found %q, want %q (nothing across two names)", got, want)
	}
	got = ""
	x.find("ne", func(i int, start bool) bool { got += strconv.Itoa(i); return i < 2 })
	if got != "02" {
		t.Errorf("stopped after %q, want 02", got)
	}
	x.find("nothing", func(int, bool) bool { t.Error("found what is not there"); return true })
}

// The index of a list goes when the list does.
func TestNameIndexDropped(t *testing.T) {
	key := func() weak.Pointer[store.Stream] {
		list := make([]store.Stream, 1000)
		for i := range list {
			list[i].Name = "Name " + strconv.Itoa(i)
		}
		namesOf(list, streamName)
		return weak.Make(&list[0])
	}()
	if _, ok := nameIndexes.Load(key); !ok {
		t.Fatal("the index is not kept")
	}
	for i := 0; i < 50; i++ {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
		if _, ok := nameIndexes.Load(key); !ok {
			return
		}
	}
	t.Error("the index outlives its list")
}

func searchNames(n int) []store.Stream {
	words := []string{"Harbour", "Lights", "The Long Ferry", "Évening", "Quiet", "Garden", "Şehir", "North", "Sample", "Story"}
	list := make([]store.Stream, n)
	for i := range list {
		list[i].Name = fmt.Sprintf("%s %s %d (20%02d)", words[i%len(words)], words[(i/7)%len(words)], i, i%30)
	}
	return list
}

// A search over 150,000 names that finds nothing: one pass, nothing allocated.
func BenchmarkSearchNoMatch(b *testing.B) {
	list := searchNames(150000)
	x := namesOf(list, streamName)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		namesOf(list, streamName).find("zzyzx", func(int, bool) bool { b.Fatal("found"); return false })
	}
	b.ReportMetric(float64(len(x.blob)+4*len(x.ends))/float64(len(list)), "index-bytes/name")
}

// The same list with a text that many names contain inside a word and none begins with.
func BenchmarkSearchManyInside(b *testing.B) {
	list := searchNames(150000)
	namesOf(list, streamName)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n := 0
		namesOf(list, streamName).find("arbou", func(int, bool) bool { n++; return true })
		if n == 0 {
			b.Fatal("nothing found")
		}
	}
}

// Folding the names of a new list, once per list.
func BenchmarkSearchIndexBuild(b *testing.B) {
	list := searchNames(150000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buildNames(list, streamName)
	}
}
