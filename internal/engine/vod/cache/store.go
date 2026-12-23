// Package cache is the VOD file cache of a mirror or an LB, and VOD
// delivery: a pull-through cache from the file's home node with failover
// to its mirrors, kept on two tiers (hot: SSD, cold: HDD) with LRU
// eviction, where pinned titles are never evicted. It is a pool of its own:
// the live buffers and the live HLS directory are never counted here.
package cache

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// TierConfig is one storage tier.
type TierConfig struct {
	Dir   string `json:"dir"`
	MaxMB int64  `json:"max_mb"`
}

// Config of a cache: hot (SSD) is required, cold (HDD) optional.
type Config struct {
	Hot  TierConfig  `json:"hot"`
	Cold *TierConfig `json:"cold,omitempty"`
}

// Meta describes a cached file.
type Meta struct {
	Key         string    `json:"key"` // file id, or id/<derivative path>
	Size        int64     `json:"size"`
	ETag        string    `json:"etag"`
	ContentType string    `json:"content_type,omitempty"`
	ModTime     time.Time `json:"mod_time"`
	Pinned      bool      `json:"pinned,omitempty"`
	LastUse     time.Time `json:"last_use"`
}

// Tier indexes.
const (
	Hot  = 0
	Cold = 1
)

type tier struct {
	dir  string
	max  int64
	used int64
	lru  *list.List // of *entry; front: used last
}

type entry struct {
	meta   Meta
	tier   int
	elem   *list.Element // nil while it moves between tiers
	path   string
	moving bool
}

// Store is the cache's index and files.
type Store struct {
	log   *slog.Logger
	tiers []*tier
	now   func() time.Time

	mu      sync.Mutex
	entries map[string]*entry
	pins    map[string]bool // pinned file ids, also those not cached yet
	moves   sync.WaitGroup
	stats   Stats
}

// Stats are the cache's counters.
type Stats struct {
	Hits       uint64 `json:"hits"`
	Misses     uint64 `json:"misses"`
	Evicted    uint64 `json:"evicted"`
	Demoted    uint64 `json:"demoted"`
	Promoted   uint64 `json:"promoted"`
	OverPinned bool   `json:"over_pinned"` // a tier is over its size because of pinned files
}

// Open loads the cache from its directories (files a previous run left are
// kept; partial downloads are removed).
func Open(c Config, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.Default()
	}
	if c.Hot.Dir == "" || c.Hot.MaxMB <= 0 {
		return nil, errors.New("cache: the hot tier needs a dir and max_mb")
	}
	s := &Store{log: log, now: time.Now, entries: map[string]*entry{}, pins: map[string]bool{}}
	cfgs := []TierConfig{c.Hot}
	if c.Cold != nil {
		if c.Cold.Dir == "" || c.Cold.MaxMB <= 0 {
			return nil, errors.New("cache: the cold tier needs a dir and max_mb")
		}
		cfgs = append(cfgs, *c.Cold)
	}
	for i, tc := range cfgs {
		if err := os.MkdirAll(tc.Dir, 0o750); err != nil {
			return nil, err
		}
		t := &tier{dir: tc.Dir, max: tc.MaxMB << 20, lru: list.New()}
		s.tiers = append(s.tiers, t)
		if err := s.load(i); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	for i := range s.tiers {
		s.evict(i)
	}
	s.mu.Unlock()
	return s, nil
}

func name(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:16])
}

func (s *Store) load(i int) error {
	t := s.tiers[i]
	ents, err := os.ReadDir(t.dir)
	if err != nil {
		return err
	}
	var loaded []*entry
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".tmp-") {
			os.Remove(filepath.Join(t.dir, n))
			continue
		}
		if !strings.HasSuffix(n, ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(t.dir, n))
		var m Meta
		if err != nil || json.Unmarshal(b, &m) != nil || name(m.Key)+".json" != n {
			os.Remove(filepath.Join(t.dir, n))
			continue
		}
		data := filepath.Join(t.dir, name(m.Key)+".data")
		st, err := os.Stat(data)
		if err != nil || st.Size() != m.Size {
			os.Remove(data)
			os.Remove(filepath.Join(t.dir, n))
			continue
		}
		if old := s.entries[m.Key]; old != nil { // in both tiers (a move cut off): keep the first
			os.Remove(data)
			os.Remove(filepath.Join(t.dir, n))
			continue
		}
		en := &entry{meta: m, tier: i, path: data}
		s.entries[m.Key] = en
		if m.Pinned {
			s.pins[fileID(m.Key)] = true
		}
		loaded = append(loaded, en)
	}
	sort.Slice(loaded, func(a, b int) bool { return loaded[a].meta.LastUse.After(loaded[b].meta.LastUse) })
	for _, en := range loaded {
		en.elem = t.lru.PushBack(en)
		t.used += en.meta.Size
	}
	// data files without metadata are leftovers
	for _, e := range ents {
		if n, ok := strings.CutSuffix(e.Name(), ".data"); ok {
			if _, err := os.Stat(filepath.Join(t.dir, n+".json")); err != nil {
				os.Remove(filepath.Join(t.dir, e.Name()))
			}
		}
	}
	return nil
}

// Open returns the cached file for key, opened, and marks it used. A file
// on the cold tier is moved to the hot tier in the background.
func (s *Store) Open(key string) (*os.File, Meta, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[key]
	if e == nil {
		s.stats.Misses++
		return nil, Meta{}, false
	}
	f, err := os.Open(e.path)
	if err != nil {
		s.log.Warn("vod cache: file gone", "key", key, "err", err)
		s.drop(e)
		s.stats.Misses++
		return nil, Meta{}, false
	}
	s.stats.Hits++
	e.meta.LastUse = s.now()
	if e.elem != nil {
		s.tiers[e.tier].lru.MoveToFront(e.elem)
	}
	if e.tier == Cold && !e.moving {
		s.move(e, Hot)
		s.stats.Promoted++
	}
	return f, e.meta, true
}

// Has reports whether key is cached (without using it).
func (s *Store) Has(key string) (Meta, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.entries[key]; e != nil {
		return e.meta, true
	}
	return Meta{}, false
}

// TempFile is where a download goes before Put (on the hot tier, so Put
// is a rename).
func (s *Store) TempFile() (*os.File, error) {
	return os.CreateTemp(s.tiers[Hot].dir, ".tmp-*")
}

// Put adds a downloaded file (from TempFile) under m.Key on the hot tier
// and evicts what no longer fits.
func (s *Store) Put(tmp string, m Meta) error {
	st, err := os.Stat(tmp)
	if err != nil {
		return err
	}
	if st.Size() != m.Size {
		os.Remove(tmp)
		return fmt.Errorf("cache: %s is %d bytes, want %d", m.Key, st.Size(), m.Size)
	}
	t := s.tiers[Hot]
	data := filepath.Join(t.dir, name(m.Key)+".data")
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.entries[m.Key]; old != nil {
		if old.moving { // being moved: keep it, this copy is not needed
			os.Remove(tmp)
			return nil
		}
		s.drop(old)
	}
	m.Pinned = s.pins[fileID(m.Key)]
	m.LastUse = s.now()
	if err := writeMeta(filepath.Join(t.dir, name(m.Key)+".json"), m); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, data); err != nil {
		os.Remove(filepath.Join(t.dir, name(m.Key)+".json"))
		os.Remove(tmp)
		return err
	}
	e := &entry{meta: m, tier: Hot, path: data}
	e.elem = t.lru.PushFront(e)
	t.used += m.Size
	s.entries[m.Key] = e
	s.evict(Hot)
	return nil
}

func writeMeta(path string, m Meta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Remove drops key (a stale copy).
func (s *Store) Remove(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.entries[key]; e != nil && !e.moving {
		s.drop(e)
	}
}

// drop removes an entry and its files. Called with mu held.
func (s *Store) drop(e *entry) {
	if e.elem != nil {
		t := s.tiers[e.tier]
		t.lru.Remove(e.elem)
		t.used -= e.meta.Size
		e.elem = nil
	}
	delete(s.entries, e.meta.Key)
	os.Remove(e.path)
	os.Remove(strings.TrimSuffix(e.path, ".data") + ".json")
}

// fileID is the file a key belongs to: "<id>" or "<id>/<derivative>".
func fileID(key string) string {
	id, _, _ := strings.Cut(key, "/")
	return id
}

// Pin marks a file (and its derivatives) as pinned: never evicted, never
// moved to the cold tier. It also applies to what is cached later.
func (s *Store) Pin(id string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setPin(id, on)
}

// SetPins replaces the pinned set with ids (Main sends the whole list).
func (s *Store) SetPins(ids []string) {
	want := map[string]bool{}
	for _, id := range ids {
		want[fileID(id)] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.pins {
		if !want[id] {
			s.setPin(id, false)
		}
	}
	for id := range want {
		s.setPin(id, true)
	}
}

// setPin is Pin with mu held.
func (s *Store) setPin(id string, on bool) {
	id = fileID(id)
	if on {
		s.pins[id] = true
	} else {
		delete(s.pins, id)
	}
	tiers := map[int]bool{}
	for k, e := range s.entries {
		if fileID(k) != id || e.meta.Pinned == on {
			continue
		}
		e.meta.Pinned = on
		if err := writeMeta(strings.TrimSuffix(e.path, ".data")+".json", e.meta); err != nil {
			s.log.Warn("vod cache: pin not saved", "key", k, "err", err)
		}
		if !on && !e.moving {
			tiers[e.tier] = true
		}
	}
	for t := range tiers {
		s.evict(t)
	}
}

// evict brings tier i under its size: least recently used first, pinned
// files never; from the hot tier files move to the cold tier (when there
// is one), from the cold tier they are deleted. Called with mu held.
func (s *Store) evict(i int) {
	t := s.tiers[i]
	over := false
	for el := t.lru.Back(); el != nil && t.used > t.max; {
		e := el.Value.(*entry)
		prev := el.Prev()
		switch {
		case e.meta.Pinned:
			over = true
		case i == Hot && len(s.tiers) > 1:
			s.move(e, Cold)
			s.stats.Demoted++
		default:
			s.drop(e)
			s.stats.Evicted++
		}
		el = prev
	}
	s.stats.OverPinned = over && t.used > t.max
	if s.stats.OverPinned {
		s.log.Warn("vod cache: tier over its size with pinned files", "dir", t.dir, "used", t.used, "max", t.max)
	}
}

// move takes e off its tier now and copies it to tier to in the
// background; until the copy is done, e is served from where it was.
// Called with mu held.
func (s *Store) move(e *entry, to int) {
	from := s.tiers[e.tier]
	from.lru.Remove(e.elem)
	from.used -= e.meta.Size
	e.elem, e.moving = nil, true
	src, m := e.path, e.meta // m.Key only: the entry's meta may change meanwhile
	s.moves.Add(1)
	go func() {
		defer s.moves.Done()
		t := s.tiers[to]
		dst := filepath.Join(t.dir, name(m.Key)+".data")
		err := moveFile(src, dst, t.dir)
		s.mu.Lock()
		defer s.mu.Unlock()
		e.moving = false
		if s.entries[m.Key] != e { // dropped meanwhile
			if err == nil {
				os.Remove(dst)
				os.Remove(filepath.Join(t.dir, name(m.Key)+".json"))
			}
			return
		}
		if err != nil {
			s.log.Warn("vod cache: move between tiers failed, dropped", "key", m.Key, "err", err)
			e.elem = nil
			delete(s.entries, m.Key)
			os.Remove(src)
			os.Remove(strings.TrimSuffix(src, ".data") + ".json")
			return
		}
		if err := writeMeta(filepath.Join(t.dir, name(m.Key)+".json"), e.meta); err != nil {
			s.log.Warn("vod cache: metadata not written after a move", "key", m.Key, "err", err)
		}
		old := e.path
		e.path, e.tier = dst, to
		e.elem = t.lru.PushFront(e)
		t.used += e.meta.Size
		// readers that opened the old path keep their file
		os.Remove(old)
		os.Remove(strings.TrimSuffix(old, ".data") + ".json")
		s.evict(to)
	}()
}

// moveFile renames src to dst, or copies it when the tiers are on
// different file systems.
func moveFile(src, dst, dir string) error {
	if err := os.Link(src, dst); err == nil {
		return nil // the old name is removed by the caller
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(out.Name())
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(out.Name())
		return err
	}
	return os.Rename(out.Name(), dst)
}

// Wait waits for moves between tiers (tests, shutdown).
func (s *Store) Wait() { s.moves.Wait() }

// TierStats is one tier's use.
type TierStats struct {
	Dir   string `json:"dir"`
	Used  int64  `json:"used"`
	Max   int64  `json:"max"`
	Files int    `json:"files"`
}

// View is the cache's state for the status page and the metrics.
type View struct {
	Tiers  []TierStats `json:"tiers"`
	Pinned int         `json:"pinned"`
	Stats  Stats       `json:"stats"`
}

// HotMax is the hot tier's size in bytes: the largest file the cache can
// keep pinned (pinned files never leave it).
func (s *Store) HotMax() int64 { return s.tiers[Hot].max }

// View returns the cache's state.
func (s *Store) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := View{Stats: s.stats}
	for _, t := range s.tiers {
		v.Tiers = append(v.Tiers, TierStats{Dir: t.dir, Used: t.used, Max: t.max, Files: t.lru.Len()})
	}
	for _, e := range s.entries {
		if e.meta.Pinned {
			v.Pinned++
		}
	}
	return v
}

// Tier returns the tier key is on (-1: not cached or moving).
func (s *Store) Tier(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.entries[key]; e != nil && !e.moving {
		return e.tier
	}
	return -1
}
