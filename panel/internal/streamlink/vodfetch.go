package streamlink

import (
	"slices"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// What the lines fetch of the library's titles, from the stream servers'
// reports: the restream check tells a line that copies the library by it
// (package restream, fetch.go).

// VODFetch is told what the lines fetch of the library's titles: the bytes
// a session has been sent so far and the parts of the file they are from
// (uplink.FileParts). size is the title's size (0: not known).
type VODFetch func(session string, started time.Time, line, itemID, episodeID, bytes, size int64, parts uint64)

// SetVODFetch plugs in the count of what the lines fetch.
func (e *Engine) SetVODFetch(f VODFetch) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.vodFetch = f
}

// fetchReport passes a report's sessions on titles on (e.mu held). Restream
// lines are sold to fetch films: they are not counted.
func (e *Engine) fetchReport(lb uint32, sessions []uplink.ReportSession) {
	if e.vodFetch == nil {
		return
	}
	for _, s := range sessions {
		if s.Channel&uplink.VODChannel(0) == 0 || s.Line == PreviewLine || s.Bytes <= 0 {
			continue
		}
		if _, free := slices.BinarySearch(e.vodFree, s.Line); free {
			continue
		}
		num := s.Channel &^ uplink.VODChannel(0)
		var item, episode int64
		switch n := int64(num); {
		case n >= vodEpisodeOffset:
			episode = n - vodEpisodeOffset
		case n >= vodMovieOffset:
			item = n - vodMovieOffset
		default:
			continue
		}
		size := s.Size
		e.vod.mu.Lock()
		if f, ok := e.vod.byNum[num]; ok && f.Size > 0 {
			size = f.Size
		}
		e.vod.mu.Unlock()
		e.vodFetch(strconv.FormatUint(uint64(lb), 10)+"/"+s.Session, s.Started, int64(s.Line), item, episode, s.Bytes, size, s.Parts)
	}
}
