// Package catalog serves the VOD libraries to the player API: cached
// catalogs per library and the source of a remote title.
// It only reads the database (no scans, no TMDB: package vod).
package catalog

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const catalogTTL = 60 * time.Second

// Catalog caches the libraries' catalogs.
type Catalog struct {
	st *store.Store

	catMu sync.Mutex
	cat   map[int]*Lib
	load  singleflight.Group // one load per library and state, however many lines ask
	gen   atomic.Int64
	works *works // the works with several versions, read when a line lists one per title
}

type works struct {
	gen int64
	at  time.Time
	idx *store.WorkIndex
}

func New(st *store.Store) *Catalog {
	return &Catalog{st: st, cat: map[int]*Lib{}}
}

// Lib is the catalog of one library.
type Lib struct {
	gen    int64
	at     time.Time
	items  []store.VODItem
	byID   map[int64]*store.VODItem
	genres []string // by frequency
}

// Invalidate drops cached catalogs (after scans and metadata updates).
func (s *Catalog) Invalidate() { s.gen.Add(1) }

// Library returns the cached catalog of a library.
func (s *Catalog) Library(ctx context.Context, libID int) (*Lib, error) {
	s.catMu.Lock()
	c := s.cat[libID]
	s.catMu.Unlock()
	if c != nil && c.gen == s.gen.Load() && time.Since(c.at) < catalogTTL {
		return c, nil
	}
	gen := s.gen.Load()
	v, err, _ := s.load.Do(fmt.Sprintf("%d/%d", libID, gen), func() (any, error) {
		// not the asking player's context: others wait for the same load
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		return s.read(ctx, libID, gen)
	})
	if err != nil {
		return nil, err
	}
	return v.(*Lib), nil
}

func (s *Catalog) read(ctx context.Context, libID int, gen int64) (*Lib, error) {
	items, err := s.st.CatalogItems(ctx, libID)
	if err != nil {
		return nil, err
	}
	c := &Lib{gen: gen, at: time.Now(), items: items, byID: make(map[int64]*store.VODItem, len(items))}
	count := map[string]int{}
	for i := range items {
		c.byID[items[i].ID] = &items[i]
		for _, g := range items[i].Genres {
			count[g]++
		}
	}
	for g := range count {
		c.genres = append(c.genres, g)
	}
	sortByCount(c.genres, count)
	s.catMu.Lock()
	s.cat[libID] = c
	s.catMu.Unlock()
	return c, nil
}

// Works returns the cached index of the works that have several versions
// (store.WorkIndex): read once for all lines, like a library's catalog.
func (s *Catalog) Works(ctx context.Context) (*store.WorkIndex, error) {
	s.catMu.Lock()
	w := s.works
	s.catMu.Unlock()
	if w != nil && w.gen == s.gen.Load() && time.Since(w.at) < catalogTTL {
		return w.idx, nil
	}
	gen := s.gen.Load()
	v, err, _ := s.load.Do(fmt.Sprintf("works/%d", gen), func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		idx, err := s.st.WorkIndex(ctx)
		if err != nil {
			return nil, err
		}
		s.catMu.Lock()
		s.works = &works{gen: gen, at: time.Now(), idx: idx}
		s.catMu.Unlock()
		return idx, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*store.WorkIndex), nil
}

func (c *Lib) Items() []store.VODItem               { return c.items }
func (c *Lib) Genres() []string                     { return c.genres }
func (c *Lib) Item(id int64) (*store.VODItem, bool) { it, ok := c.byID[id]; return it, ok }

func sortByCount(list []string, count map[string]int) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && (count[list[j]] > count[list[j-1]] || (count[list[j]] == count[list[j-1]] && list[j] < list[j-1])); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}
