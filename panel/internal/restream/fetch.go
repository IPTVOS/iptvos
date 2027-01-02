package restream

import (
	"context"
	"math/bits"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
)

// A line that copies the library: it fetches many movies or episodes nearly
// whole in far less time than they take to watch. A viewer cannot: what a
// line's screens can show in an hour is an hour of film each.
//
// It is a hint, not a finding. A player that loads whole files ahead, an
// app with a download button and a bar with many screens all fetch more
// than is watched; the thresholds leave them out, and the reason alone never
// notifies the team (copyPoints). What it does not find is in the manual: a
// copy of fewer than copyTitles titles or less than copyFilmHours of film a
// day, a copy no faster than twice watching speed, a copy spread over as
// many connections as it has titles at once on a line without a limit,
// titles that play as HLS.
//
// Counted is what was sent, per line and title: the stream servers report
// every session's bytes and the parts of the file they are from, the panel
// counts the titles it passes on itself. A title counts as fetched nearly
// whole when copyWhole of its bytes went out and as many of its file's 64
// parts were touched: a part read many times (a player that loops, a skip
// back) is one part. Nothing is kept of a title before fetchFloor of it
// went out, so a box that reads the beginning of many films for its
// previews, or a player that reads an index, leaves no trace. Restream lines
// are not counted. The counts are written to Redis once a minute and live
// there for a day: a restart of the panel loses at most that minute.
const (
	fetchEvery = time.Minute
	// fetchFloor: a title is counted once this much of it was sent.
	fetchFloor = 32 << 20
	// fetchIdle: what is kept in memory of a title nobody reads any more.
	fetchIdle = 10 * time.Minute
	// fetchFresh: a session first seen later than this after it started was
	// seen before (a paused film that goes on, a restart of the panel): only
	// what it grows by from then on is counted, never its bytes twice.
	fetchFresh = 2 * time.Minute

	// copyWindow: the titles a line started on within this time count.
	copyWindow = 24 * time.Hour
	// copyWhole: a title was fetched "nearly whole" from this share of its
	// size on, in bytes and in parts of the file (52 of 64). A viewer who
	// leaves at the credits is at about 0.95; one who looks into a film and
	// searches through it stays far below.
	copyWhole = 0.8
	copyParts = 52
	// copyTitles and copyFilmHours: below them nothing is said. A child that
	// goes through thirty episodes in an afternoon with a player that loads
	// whole files, or a season saved in an app for a journey, is many titles
	// but not more film than a day has hours.
	copyTitles    = 20
	copyFilmHours = 24
	// copyFactor: the line fetched more than this many times what all its
	// screens could have shown in the time. Two, so that watching at double
	// speed on every screen is still no copy, while a copy at the slowest
	// pace the panel can set (three times the film's bitrate) is one.
	copyFactor = 2
	// copyPoints: listed (from listFrom on), but below notifyFrom. With a
	// server address or a streaming tool as player it notifies.
	copyPoints = 40
)

// FetchStore keeps the counts (cache.Cache).
type FetchStore interface {
	AddFetched(ctx context.Context, list []cache.Fetched) error
	FetchedSince(ctx context.Context, lines []int64, since time.Time) (map[int64][]cache.Fetched, error)
}

// Fetches counts what the lines fetch of the library's titles.
type Fetches struct {
	st    FetchStore
	now   func() time.Time
	since time.Time // when this process began: older sessions were counted by the one before

	mu   sync.Mutex
	sess map[string]*fetchSession
	pend map[fetchKey]*fetchPending
}

type fetchSession struct {
	bytes int64
	seen  time.Time
}

type fetchKey struct {
	line  int64
	title string
}

type fetchPending struct {
	bytes, size int64
	parts       uint64 // the parts of the file these bytes are from (uplink.FileParts)
	first, last time.Time
	counted     bool // it passed fetchFloor: all of it goes to the store
}

// NewFetches returns the count; Run writes it to st.
func NewFetches(st FetchStore) *Fetches {
	return &Fetches{st: st, now: time.Now, since: time.Now(), sess: map[string]*fetchSession{}, pend: map[fetchKey]*fetchPending{}}
}

func fetchTitle(itemID, episodeID int64) string {
	if episodeID > 0 {
		return "e" + strconv.FormatInt(episodeID, 10)
	}
	return "m" + strconv.FormatInt(itemID, 10)
}

// Observe takes a stream server's count for a session: the bytes it was
// sent since it started and the parts of the file they are from.
func (f *Fetches) Observe(session string, started time.Time, line, itemID, episodeID, bytes, size int64, parts uint64) {
	if f == nil || line <= 0 || (itemID <= 0 && episodeID <= 0) {
		return
	}
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sess[session]
	if s == nil {
		s = &fetchSession{}
		f.sess[session] = s
		if started.Before(f.since) || now.Sub(started) > fetchFresh {
			s.bytes = bytes
		}
	}
	s.seen = now
	n := bytes - s.bytes
	s.bytes = bytes
	if n > 0 {
		f.add(fetchKey{line, fetchTitle(itemID, episodeID)}, n, size, parts, now)
	}
}

// Add counts n bytes of a title the panel passed on itself, from the parts
// of its file.
func (f *Fetches) Add(line, itemID, episodeID, n, size int64, parts uint64) {
	if f == nil || line <= 0 || n <= 0 || (itemID <= 0 && episodeID <= 0) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.add(fetchKey{line, fetchTitle(itemID, episodeID)}, n, size, parts, f.now())
}

func (f *Fetches) add(k fetchKey, n, size int64, parts uint64, now time.Time) {
	p := f.pend[k]
	if p == nil {
		p = &fetchPending{first: now}
		f.pend[k] = p
	}
	p.bytes += n
	p.parts |= parts
	p.last = now
	if size > 0 {
		p.size = size
	}
}

// Flush writes what came together to the store and forgets what nobody
// reads any more.
func (f *Fetches) Flush(ctx context.Context) error {
	if f == nil {
		return nil
	}
	now := f.now()
	var out []cache.Fetched
	f.mu.Lock()
	for id, s := range f.sess {
		if now.Sub(s.seen) > fetchIdle {
			delete(f.sess, id)
		}
	}
	for k, p := range f.pend {
		if p.bytes > 0 && (p.counted || p.bytes >= fetchFloor) {
			out = append(out, cache.Fetched{Line: k.line, Title: k.title, Bytes: p.bytes, Size: p.size, Parts: p.parts, First: p.first, Last: p.last})
			p.bytes, p.parts, p.counted = 0, 0, true
		}
		if now.Sub(p.last) > fetchIdle {
			delete(f.pend, k)
		}
	}
	f.mu.Unlock()
	return f.st.AddFetched(ctx, out)
}

// Run writes the count to the store every minute.
func (f *Fetches) Run(ctx context.Context) {
	t := time.NewTicker(fetchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = f.Flush(ctx)
		}
	}
}

// Copy is what a line fetched nearly whole within copyWindow.
type Copy struct {
	Titles  int
	Film    time.Duration // their length together
	Span    time.Duration // from the first one's start to the last one's end
	Screens int           // the line's connections (0: no limit)
	AtOnce  int           // how many of the titles it was fetching at the same time at most
}

// screens is what the line can show at once: its connections, and without a
// limit as many as it was really seen using.
func (c Copy) screens() int {
	if c.Screens > 0 {
		return c.Screens
	}
	return max(1, c.AtOnce)
}

// Suspect: far more than the line's screens can show.
func (c Copy) Suspect() bool {
	return c.Titles >= copyTitles && c.Film >= copyFilmHours*time.Hour &&
		c.Film > time.Duration(copyFactor*c.screens())*max(c.Span, time.Hour)
}

// atOnce is the largest number of the spans that lie over one moment.
func atOnce(list []cache.Fetched) int {
	type edge struct {
		at   time.Time
		step int
	}
	edges := make([]edge, 0, 2*len(list))
	for _, f := range list {
		edges = append(edges, edge{f.First, 1}, edge{f.Last, -1})
	}
	slices.SortFunc(edges, func(a, b edge) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return a.step - b.step // one that ends as another begins is not beside it
	})
	n, most := 0, 0
	for _, e := range edges {
		n += e.step
		most = max(most, n)
	}
	return most
}

// detail is the reason as the team reads it; the page puts the three
// numbers into a sentence of its language.
func (c Copy) detail() string {
	return strconv.Itoa(c.Titles) + " titles, " + strconv.Itoa(int(c.Film.Hours()+0.5)) + " h of film in " +
		strconv.Itoa(int(max(c.Span, time.Hour).Hours()+0.5)) + " h"
}

// copies reads what the lines fetched and returns those that fetched at
// least copyTitles titles nearly whole.
func (s *Service) copies(ctx context.Context, lines []int64) (map[int64]Copy, error) {
	out := map[int64]Copy{}
	if s.fetch == nil {
		return out, nil
	}
	if err := s.fetch.Flush(ctx); err != nil {
		return nil, err
	}
	got, err := s.fetch.st.FetchedSince(ctx, lines, s.fetch.now().Add(-copyWindow))
	if err != nil {
		return nil, err
	}
	whole := map[int64][]cache.Fetched{}
	var ids, movies, episodes []int64
	for line, list := range got {
		var w []cache.Fetched
		for _, f := range list {
			if f.Size > 0 && float64(f.Bytes) >= copyWhole*float64(f.Size) && bits.OnesCount64(f.Parts) >= copyParts {
				w = append(w, f)
			}
		}
		if len(w) < copyTitles {
			continue
		}
		whole[line] = w
		ids = append(ids, line)
		for _, f := range w {
			id, _ := strconv.ParseInt(f.Title[1:], 10, 64)
			if f.Title[0] == 'e' {
				episodes = append(episodes, id)
			} else {
				movies = append(movies, id)
			}
		}
	}
	if len(whole) == 0 {
		return out, nil
	}
	screens, err := s.st.LineScreens(ctx, ids)
	if err != nil {
		return nil, err
	}
	mlen, elen, err := s.st.TitleDurations(ctx, movies, episodes)
	if err != nil {
		return nil, err
	}
	for line, w := range whole {
		c := Copy{Screens: screens[line]}
		var first, last time.Time
		var counted []cache.Fetched
		for _, f := range w {
			id, _ := strconv.ParseInt(f.Title[1:], 10, 64)
			ms := mlen[id]
			if f.Title[0] == 'e' {
				ms = elen[id]
			}
			if ms <= 0 {
				continue // a title of unknown length says nothing about hours
			}
			counted = append(counted, f)
			c.Titles++
			c.Film += time.Duration(ms) * time.Millisecond
			if first.IsZero() || f.First.Before(first) {
				first = f.First
			}
			if f.Last.After(last) {
				last = f.Last
			}
		}
		c.Span, c.AtOnce = last.Sub(first), atOnce(counted)
		out[line] = c
	}
	return out, nil
}
