package provider

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestCountEntries(t *testing.T) {
	got := CountEntries([]store.ImportEntry{
		{Name: "Live A", URL: "http://h.example/u/p/1", Type: "live"},
		{Name: "Live B", URL: "http://h.example/live/u/p/2.ts", Type: "live"},
		{Name: "Film A", URL: "http://h.example/movie/u/p/3.mp4", Type: "vod"},
		{Name: "Film B", URL: "http://h.example/v/4.mkv", Type: "vod", Kind: "movie"},
		{Name: "Film C", URL: "http://h.example/v/5.mp4", Type: "vod"},                      // VOD, no kind: a movie
		{Name: "Show S01E01", URL: "http://h.example/series/u/p/6.mkv", Type: "vod"},        // by path
		{Name: "Show S01E02", URL: "http://h.example/v/7.mkv", Type: "vod", Kind: "series"}, // by tvg-type
	})
	want := store.EntryCounts{Live: 2, Movies: 3, Series: 2}
	if got != want {
		t.Fatalf("CountEntries = %+v, want %+v", got, want)
	}
	if n := CountEntries(nil); n != (store.EntryCounts{}) {
		t.Fatalf("empty playlist = %+v", n)
	}
}
