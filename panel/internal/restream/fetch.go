package restream

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
)

// A line that copies the library: it fetches many movies or episodes nearly
// whole in far less time than they take to watch. A viewer cannot: what a
// line's screens can show in an hour is an hour of film each.
//
// Counted is what was sent, per line and title: the stream servers report
// every session's bytes (their reports), the panel counts the titles it
// passes on itself. Nothing is kept of a title before fetchFloor of it went
// out, so a box that reads the beginning of many films for its previews, or
// a player that reads an index, leaves no trace. The counts are written to
// Redis once a minute and live there for a day: a restart of the panel
// loses at most that minute.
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
	// size on. A viewer who leaves at the credits is at about 0.95; one who
	// looks into a film and searches through it stays far below.
	copyWhole = 0.8
	// copyTitles and copyFilmHours: below them nothing is said. An evening
	// of a series with a player that loads whole episodes ahead is a dozen
	// short titles, but never this many hours of film.
	copyTitles    = 10
	copyFilmHours = 10
	// copyFactor: the line fetched more than this many times what all its
	// screens could have shown in the time. Two, so that watching at double
	// speed on every screen is still no copy, while a copy at the slowest
	// pace the panel can set (three times the film's bitrate) is one.
	copyFactor = 2
	// copyScreens: the screens of a line without a connection limit.
	copyScreens = 8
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
// sent since it started.
func (f *Fetches) Observe(session string, started time.Time, line, itemID, episodeID, bytes, size int64) {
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
		f.add(fetchKey{line, fetchTitle(itemID, episodeID)}, n, size, now)
	}
}

// Add counts n bytes of a title the panel passed on itself.
func (f *Fetches) Add(line, itemID, episodeID, n, size int64) {
	if f == nil || line <= 0 || n <= 0 || (itemID <= 0 && episodeID <= 0) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.add(fetchKey{line, fetchTitle(itemID, episodeID)}, n, size, f.now())
}

func (f *Fetches) add(k fetchKey, n, size int64, now time.Time) {
	p := f.pend[k]
	if p == nil {
		p = &fetchPending{first: now}
		f.pend[k] = p
	}
	p.bytes += n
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
			out = append(out, cache.Fetched{Line: k.line, Title: k.title, Bytes: p.bytes, Size: p.size, First: p.first, Last: p.last})
			p.bytes, p.counted = 0, true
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
}

// Suspect: far more than the line's screens can show.
func (c Copy) Suspect() bool {
	screens := c.Screens
	if screens <= 0 {
		screens = copyScreens
	}
	return c.Titles >= copyTitles && c.Film >= copyFilmHours*time.Hour &&
		c.Film > time.Duration(copyFactor*screens)*max(c.Span, time.Hour)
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
			if f.Size > 0 && float64(f.Bytes) >= copyWhole*float64(f.Size) {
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
		for _, f := range w {
			id, _ := strconv.ParseInt(f.Title[1:], 10, 64)
			ms := mlen[id]
			if f.Title[0] == 'e' {
				ms = elen[id]
			}
			if ms <= 0 {
				continue // a title of unknown length says nothing about hours
			}
			c.Titles++
			c.Film += time.Duration(ms) * time.Millisecond
			if first.IsZero() || f.First.Before(first) {
				first = f.First
			}
			if f.Last.After(last) {
				last = f.Last
			}
		}
		c.Span = last.Sub(first)
		out[line] = c
	}
	return out, nil
}
