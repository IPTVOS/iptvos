package xtream

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// GuideCacheDir is where finished guides lie in DATA_DIR (not in backups).
const GuideCacheDir = "xmltv"

const (
	guideCacheBytes = 1 << 30         // all guides together
	guideCacheAge   = 2 * time.Hour   // longer than one is asked for (guideStep)
	guideRenders    = 2               // guides made at a time
	guideRenderTime = 5 * time.Minute // for one
)

// guideCache keeps finished XMLTV documents, packed, as files. The key of a
// document is the hash of everything it is made of (Handler.xmltvFor), so two
// requests share a file only when their documents are the same, and a change
// of the guide, the channels or the names makes a new one. An old file is not
// asked for again and goes by its age.
type guideCache struct {
	dir   string // "" = off
	mu    sync.Mutex
	files map[string]*guideFile
	once  sync.Once
	group singleflight.Group
	slots chan struct{}
}

type guideFile struct {
	size       int64
	made, used time.Time
}

func newGuideCache(dataDir string) *guideCache {
	c := &guideCache{files: map[string]*guideFile{}, slots: make(chan struct{}, guideRenders)}
	if dataDir != "" {
		c.dir = filepath.Join(dataDir, GuideCacheDir)
	}
	return c
}

func (c *guideCache) path(key string) string { return filepath.Join(c.dir, key+".xml.gz") }

// open returns the packed document of a key, made by render if there is none.
func (c *guideCache) open(ctx context.Context, key string, render func(context.Context, io.Writer) error) (*os.File, error) {
	if c.dir == "" {
		return nil, errors.New("no guide cache")
	}
	c.once.Do(func() { // files of the process before: nothing here knows them
		_ = os.RemoveAll(c.dir)
		_ = os.MkdirAll(c.dir, 0o700)
	})
	if f := c.have(key); f != nil {
		return f, nil
	}
	ch := c.group.DoChan(key, func() (any, error) {
		// for everyone who waits: not cancelled with the first player that hangs up
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), guideRenderTime)
		defer cancel()
		return nil, c.make(rctx, key, render)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
	}
	if f := c.have(key); f != nil {
		return f, nil
	}
	return nil, errors.New("the guide was removed at once")
}

func (c *guideCache) have(key string) *os.File {
	c.mu.Lock()
	defer c.mu.Unlock()
	g := c.files[key]
	if g == nil {
		return nil
	}
	f, err := os.Open(c.path(key))
	if err != nil {
		delete(c.files, key)
		return nil
	}
	g.used = time.Now()
	return f
}

func (c *guideCache) make(ctx context.Context, key string, render func(context.Context, io.Writer) error) error {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	f, err := os.CreateTemp(c.dir, ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	gz, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	if err := render(ctx, gz); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.Rename(f.Name(), c.path(key)); err != nil {
		return err
	}
	now := time.Now()
	c.files[key] = &guideFile{size: st.Size(), made: now, used: now}
	c.trim(key, now)
	return nil
}

// trim removes old files and, past guideCacheBytes, those not asked for the
// longest; keep stays (c.mu held). A file being read stays readable.
func (c *guideCache) trim(keep string, now time.Time) {
	drop := func(k string) {
		_ = os.Remove(c.path(k))
		delete(c.files, k)
	}
	var sum int64
	for k, g := range c.files {
		if k != keep && now.Sub(g.made) > guideCacheAge {
			drop(k)
			continue
		}
		sum += g.size
	}
	for sum > guideCacheBytes {
		oldest := ""
		for k, g := range c.files {
			if k != keep && (oldest == "" || g.used.Before(c.files[oldest].used)) {
				oldest = k
			}
		}
		if oldest == "" {
			return
		}
		sum -= c.files[oldest].size
		drop(oldest)
	}
}

// serve sends a packed document: as it is to a player that takes gzip,
// unpacked to any other. A player that names the document it has gets 304.
func (c *guideCache) serve(w http.ResponseWriter, r *http.Request, key string, f *os.File) {
	packed := strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
	tag := `"` + key[:32] + `"`
	if packed {
		tag = `"` + key[:32] + `-gz"`
	}
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "private, no-cache") // the player's own copy only, and asked about each time
	w.Header().Set("Vary", "Accept-Encoding")
	for _, t := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		if strings.TrimPrefix(strings.TrimSpace(t), "W/") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	if packed {
		w.Header().Set("Content-Encoding", "gzip")
		if st, err := f.Stat(); err == nil {
			w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
		}
		_, _ = io.Copy(w, f)
		return
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	_, _ = io.Copy(w, gz)
}
