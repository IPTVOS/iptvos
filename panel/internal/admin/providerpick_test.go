package admin

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func pickEntries() []store.ImportEntry {
	return []store.ImportEntry{
		{Name: "News One", Group: "News", Type: "live", URL: "http://p.example/live/u/p/1.ts"},
		{Name: "DE | Quiet Harbour (2019)", Group: "DE | Filme 4K", Type: "vod", URL: "http://p.example/movie/u/p/10.mkv", Logo: "https://img.example/10.jpg"},
		{Name: "Quiet Harbour 2 (2022)", Group: "EN | Movies", Type: "vod", URL: "http://p.example/movie/u/p/11.mkv"},
		{Name: "Harbour Nights S01 E01", Group: "EN | Series", Type: "vod", URL: "http://p.example/series/u/p/20.mkv", Logo: "https://img.example/20.jpg"},
		{Name: "Harbour Nights S01 E02", Group: "EN | Series", Type: "vod", URL: "http://p.example/series/u/p/21.mkv"},
		{Name: "Harbour Nights S02 E01", Group: "EN | Series", Type: "vod", URL: "http://p.example/series/u/p/22.mkv"},
	}
}

func TestPickIndex(t *testing.T) {
	idx := buildPickIndex(pickEntries())
	if len(idx.movies) != 2 || len(idx.series) != 1 {
		t.Fatalf("%d films, %d series", len(idx.movies), len(idx.series))
	}
	m := idx.movies[0]
	if m.title != "Quiet Harbour" || m.year != 2019 || m.quality != "4K" || m.language != "de" || m.poster == "" || len(m.entries) != 1 {
		t.Errorf("film: %+v", m)
	}
	s := idx.series[0]
	if s.title != "Harbour Nights" || s.seasons != 2 || len(s.entries) != 3 || s.language != "en" || s.poster == "" {
		t.Errorf("series: %+v", s)
	}
	// every word, in any order, the year as a word; the title that begins with the search first
	hits, n := idx.search("movie", pickWords("Harbour quiet"), 1, nil)
	if n != 2 || len(hits) != 2 {
		t.Fatalf("two words: %d", n)
	}
	if hits, n = idx.search("movie", pickWords("harbour 2022"), 1, nil); n != 1 || hits[0].t.year != 2022 {
		t.Errorf("with the year: %d", n)
	}
	if _, n = idx.search("movie", pickWords("nights"), 1, nil); n != 0 {
		t.Error("a series among the films")
	}
	hits, _ = idx.search("movie", pickWords("quiet"), 1, nil)
	if best := pickBest(hits, 1); len(best) != 1 || best[0].t.year != 2019 {
		t.Errorf("the shorter title first: %+v", best[0].t)
	}
	if m.key == idx.movies[1].key || m.key == "" {
		t.Error("keys")
	}
}

func TestPickQuality(t *testing.T) {
	for in, want := range map[string]string{"Film 1080p": "1080p", "Film (2020) UHD": "4K", "Shade": "", "Film HD": "720p", "4K | Film": "4K"} {
		if got := pickQuality(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	// the title's own counts before its group's
	idx := buildPickIndex([]store.ImportEntry{{Name: "Film", Group: "Movies FHD", Type: "vod"}, {Name: "Film 4K", Group: "Movies FHD", Type: "vod"}})
	if idx.movies[0].quality != "1080p" || idx.movies[1].quality != "4K" {
		t.Errorf("the group's quality: %+v", idx.movies)
	}
}

// A search reads every film of a playlist: 20,000 here, 200,000 in
// BenchmarkPickSearch (30 ms).
func TestPickSearchIsFast(t *testing.T) {
	entries := make([]store.ImportEntry, 20000)
	for i := range entries {
		entries[i] = store.ImportEntry{Name: fmt.Sprintf("EN | Sample Picture Number %d (%d)", i, 1950+i%75), Group: "EN | Movies", Type: "vod", Kind: "movie",
			URL: fmt.Sprintf("http://p.example/movie/u/p/%d.mkv", i)}
	}
	start := time.Now()
	idx := buildPickIndex(entries)
	t.Logf("index of %d films: %s", len(entries), time.Since(start))
	if len(idx.movies) != len(entries) {
		t.Fatalf("%d films", len(idx.movies))
	}
	slowest := time.Duration(0)
	for _, q := range []string{"number 1999", "sample picture", "zz", "picture 15 2001"} {
		start := time.Now()
		hits, _ := idx.search("movie", pickWords(q), 1, nil)
		pickBest(hits, pickLimit)
		slowest = max(slowest, time.Since(start))
	}
	t.Logf("slowest search over %d films: %s", len(entries), slowest)
	if !testing.Short() && slowest > 200*time.Millisecond {
		t.Errorf("a search took %s", slowest)
	}
}

func BenchmarkPickSearch(b *testing.B) {
	entries := make([]store.ImportEntry, 200000)
	for i := range entries {
		entries[i] = store.ImportEntry{Name: fmt.Sprintf("EN | Sample Picture Number %d (%d)", i, 1950+i%75), Group: "EN | Movies", Type: "vod", Kind: "movie",
			URL: fmt.Sprintf("http://p.example/movie/u/p/%d.mkv", i)}
	}
	idx := buildPickIndex(entries)
	words := pickWords("picture 1999")
	b.ResetTimer()
	for b.Loop() {
		hits, _ := idx.search("movie", words, 1, nil)
		pickBest(hits, pickLimit)
	}
}

func BenchmarkPickIndex(b *testing.B) {
	entries := make([]store.ImportEntry, 200000)
	for i := range entries {
		entries[i] = store.ImportEntry{Name: fmt.Sprintf("EN | Sample Picture Number %d (%d)", i, 1950+i%75), Group: "EN | Movies", Type: "vod", Kind: "movie",
			URL: fmt.Sprintf("http://p.example/movie/u/p/%d.mkv", i)}
	}
	for b.Loop() {
		buildPickIndex(entries)
	}
}
