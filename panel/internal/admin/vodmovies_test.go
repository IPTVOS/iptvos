package admin

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestPlanStreamMovies (#516): films go by delivery; episodes, adult ones,
// streams with their own headers and bad links stay streams.
func TestPlanStreamMovies(t *testing.T) {
	cat, two := 7, 8
	p := int64(3)
	one := []int{cat}
	streams := []store.Stream{
		{ID: 1, StreamType: "vod", Enabled: true, Name: "DE | Quiet Valley (2018)", SourceURL: "http://src.example/movie/u/p/1.mkv", CategoryID: &cat, CategoryIDs: one, ProviderID: &p, LogoURL: "https://img.example/1.jpg"},
		{ID: 2, StreamType: "vod", Enabled: true, Name: "Harbour Lights", SourceURL: "http://src.example/movie/u/p/2.mp4", CategoryID: &cat, CategoryIDs: one, Delivery: store.StreamDelivery{Direct: true}},
		{ID: 3, StreamType: "vod", Enabled: true, Name: "Show S01 E02", SourceURL: "http://src.example/series/u/p/3.mkv", CategoryID: &cat, CategoryIDs: one},
		{ID: 4, StreamType: "vod", Enabled: true, Name: "Adult film", SourceURL: "http://src.example/4.mp4", IsAdult: true, CategoryID: &cat, CategoryIDs: one},
		{ID: 5, StreamType: "vod", Enabled: true, Name: "Needs agent", SourceURL: "http://src.example/5.mp4", SourceUserAgent: "Agent/1", CategoryID: &cat, CategoryIDs: one},
		{ID: 6, StreamType: "live", Enabled: true, Name: "A channel", SourceURL: "http://src.example/6.ts"},
		{ID: 7, StreamType: "vod", Enabled: true, Name: "Bad link", SourceURL: "not a url", CategoryID: &cat, CategoryIDs: one},
		{ID: 8, StreamType: "vod", Enabled: false, Name: "Off", SourceURL: "http://src.example/8.mp4", CategoryID: &cat, CategoryIDs: one},
		{ID: 9, StreamType: "vod", Enabled: true, Name: "Two cats", SourceURL: "http://src.example/9.mp4", CategoryID: &cat, CategoryIDs: []int{cat, two}},
		{ID: 10, StreamType: "vod", Enabled: true, Name: "No cat", SourceURL: "http://src.example/10.mp4"},
		{ID: 11, StreamType: "vod", Enabled: true, Name: "In a bouquet", SourceURL: "http://src.example/11.mp4", CategoryID: &cat, CategoryIDs: one},
		{ID: 12, StreamType: "vod", Enabled: true, Name: "Backups", SourceURL: "http://src.example/12.mp4", CategoryID: &cat, CategoryIDs: one},
	}
	moves, films, kept := planStreamMovies(streams, nil, map[int64]bool{11: true}, map[int64]bool{12: true})
	want := map[string]int{"adult": 1, "headers": 1, "link": 1, "disabled": 1, "categories": 2, "bouquet": 1, "backups": 1}
	if films != 10 || len(moves["servers"]) != 1 || len(moves["direct"]) != 1 || len(kept) != len(want) {
		t.Fatalf("films %d kept %v moves %v", films, kept, moves)
	}
	for k, n := range want {
		if kept[k] != n {
			t.Fatalf("kept %v", kept)
		}
	}
	m := moves["servers"][0]
	if m.title.Key != "stream:1" || m.title.Title != "Quiet Valley" || m.title.Year != 2018 || m.title.Container != "mkv" || m.title.Poster != "https://img.example/1.jpg" || m.title.URL != streams[0].SourceURL {
		t.Fatalf("title: %+v", m.title)
	}
	if d := moves["direct"][0]; d.title.Title != "Harbour Lights" || d.title.Container != "mp4" {
		t.Fatalf("direct: %+v", d.title)
	}
	if moves, films, _ := planStreamMovies(streams, map[int64]bool{2: true}, nil, nil); films != 1 || len(moves["direct"]) != 1 || len(moves["servers"]) != 0 {
		t.Fatalf("only the given ids: %d %v", films, moves)
	}
	if urlContainer("http://x.example/a/b.MKV?token=1") != "mkv" || urlContainer("http://x.example/play/123") != "" {
		t.Fatal("urlContainer")
	}
}
