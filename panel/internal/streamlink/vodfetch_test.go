package streamlink

import (
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A report's sessions on titles reach the count with their title, its size
// (a file's from the catalog, a playlist title's from the server) and the
// parts that went out; a restream line's do not.
func TestFetchReport(t *testing.T) {
	type seen struct {
		session                   string
		line, item, episode, size int64
		parts                     uint64
	}
	var got []seen
	e := &Engine{}
	e.vod.byNum = map[uint64]VODFile{uint64(vodMovieOffset + 7): {Size: 900}}
	e.vodFree = []uint64{6, 9}
	e.vodFetch = func(session string, _ time.Time, line, item, episode, bytes, size int64, parts uint64) {
		got = append(got, seen{session, line, item, episode, size, parts})
	}
	e.fetchReport(3, []uplink.ReportSession{
		{Session: "a", Line: 5, Channel: uplink.VODChannel(uint64(vodMovieOffset + 7)), Bytes: 10, Parts: 3},
		{Session: "r", Line: 9, Channel: uplink.VODChannel(uint64(vodMovieOffset + 7)), Bytes: 10}, // a restream line
		{Session: "b", Line: 5, Channel: uplink.VODChannel(uint64(vodEpisodeOffset + 8)), Bytes: 10, Size: 400},
		{Session: "c", Line: 5, Channel: 12, Bytes: 10},                                                      // a channel
		{Session: "d", Line: PreviewLine, Channel: uplink.VODChannel(uint64(vodMovieOffset + 7)), Bytes: 10}, // staff
		{Session: "e", Line: 5, Channel: uplink.VODChannel(uint64(vodMovieOffset + 7))},                      // nothing sent yet
	})
	want := []seen{{"3/a", 5, 7, 0, 900, 3}, {"3/b", 5, 0, 8, 400, 0}}
	if !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
}
