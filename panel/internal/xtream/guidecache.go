package xtream

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/sysmon"
	"golang.org/x/sync/singleflight"
)

// GuideCacheDir is where finished guides lie in DATA_DIR (not in backups).
const GuideCacheDir = "xmltv"

const (
	guideCacheBytes = 1 << 30       // all guides together
	guideCacheAge   = 2 * time.Hour // longer than one is asked for (guideStep)
	guideRenders    = 2             // guides made at a time
	guideFreeBytes  = 1 << 30       // left free on the disk: with less, no files
	guideMemBytes   = 128 << 20     // all guides in memory together, when there are no files
	guideMemAge     = time.Minute   // one in memory after its last player
	guideVariants   = 2             // of one guide: the documents in a line's own language kept besides the one for everybody
)

// guideWait: how long a guide waits for its turn before the player is asked
// to come back.
var guideWait = time.Minute

// guideRenderTime: how long one guide may take to be made.
var guideRenderTime = 5 * time.Minute

// edgeWait: how long a player behind Cloudflare waits for its guide at all.
var edgeWait = httpx.EdgeWait

// errEdgeWait: the player behind Cloudflare waited edgeWait; its guide goes
// on being made.
var errEdgeWait = errors.New("the guide was not ready within the time a request behind Cloudflare has")

// errGuideBusy: too many guides are made or sent now.
var errGuideBusy = errors.New("too many guides are requested at once")

// errGuideVariant: a guide's document in a line's own language is not there
// and is not made now; the one for everybody is the answer.
var errGuideVariant = errors.New("no guide in the line's language now")

// guideCache keeps finished XMLTV documents, packed, as files. The key of a
// document is the hash of everything it is made of (Handler.xmltvFor), so two
// requests share a file only when their documents are the same, and a change
// of the guide, the channels or the names makes a new one. An old file is not
// asked for again and goes by its age.
//
// Without a place for files (none given, the disk nearly full or not
// writable) the documents are kept in memory while players read them, at most
// guideMemBytes together. Either way a document is finished before the first
// byte goes to a player: how fast a player reads never decides how long a
// database connection is held.
type guideCache struct {
	dir     string // "" = none
	mu      sync.Mutex
	files   map[string]*guideFile
	mem     map[string]*guideMem
	asked   map[string]int    // players in open, by key: what they wait for is not removed
	making  map[string]string // variants in the making: key -> of
	once    sync.Once
	group   singleflight.Group
	slots   chan struct{}
	memory  chan struct{}               // one at a time
	free    func(dir string) (n uint64) // bytes free on its disk
	noFiles func(error)                 // told when files stop being possible
	off     bool                        // they are not now
}

// guideMem is a document in memory; readers use it now.
type guideMem struct {
	of      string // variant of (a key), "" = none
	data    []byte
	readers int
	used    time.Time
}

// A guide in a line's own language (playout.Viewer) is a variant of the guide
// every line with these channels gets: as large, and one more for every
// language lines have. So of one guide (of, the key of the document for
// everybody) at most guideVariants variants are kept, and one is made at a
// time. A line whose language is not among them gets the document for
// everybody: it waits for one document at most, never for a row of them, and
// the languages of a panel's lines cannot fill the cache.

// guideDoc is a finished document, packed.
type guideDoc struct {
	io.Reader
	size  int64
	Close func()
}

type guideFile struct {
	of         string // variant of (a key), "" = none
	size       int64
	made, used time.Time
}

func newGuideCache(dataDir string) *guideCache {
	c := &guideCache{files: map[string]*guideFile{}, mem: map[string]*guideMem{}, asked: map[string]int{}, making: map[string]string{}, slots: make(chan struct{}, guideRenders), memory: make(chan struct{}, 1),
		free: func(dir string) uint64 {
			used, total, ok := sysmon.DiskUsage(dir)
			if !ok {
				return 0
			}
			return total - used
		}}
	if dataDir != "" {
		c.dir = filepath.Join(dataDir, GuideCacheDir)
	}
	return c
}

func (c *guideCache) path(key string) string { return filepath.Join(c.dir, key+".xml.gz") }

// open returns the packed document of a key, made by render if there is none.
// of: the key of the document this one is a variant of ("" = of none).
// errGuideBusy: not now. errGuideVariant: this variant is not there and not
// made; nothing was waited for.
func (c *guideCache) open(ctx context.Context, key, of string, render func(context.Context, io.Writer) error) (*guideDoc, error) {
	c.once.Do(func() { // files of the process before: nothing here knows them
		if c.dir != "" {
			_ = os.RemoveAll(c.dir)
			_ = os.MkdirAll(c.dir, 0o700)
		}
	})
	c.mu.Lock()
	if of != "" && !c.admit(key, of) {
		c.mu.Unlock()
		return nil, errGuideVariant
	}
	c.asked[key]++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.asked[key]--; c.asked[key] == 0 {
			delete(c.asked, key)
		}
		c.mu.Unlock()
	}()
	if d := c.have(key); d != nil {
		return d, nil
	}
	ch := c.group.DoChan(key, func() (any, error) {
		c.mu.Lock()
		made := c.mem[key] != nil || c.files[key] != nil // since this player looked
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			delete(c.making, key)
			c.mu.Unlock()
		}()
		if made {
			return nil, nil
		}
		// for everyone who waits: not cancelled with the first player that hangs up
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), guideRenderTime)
		defer cancel()
		return nil, c.make(rctx, key, of, render)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
	}
	if d := c.have(key); d != nil {
		return d, nil
	}
	return nil, errGuideBusy // gone at once
}

// admit: the variant key of a guide is there, is being made, or may be made
// now; then it counts as in the making (c.mu held).
func (c *guideCache) admit(key, of string) bool {
	if c.mem[key] != nil || c.files[key] != nil || c.making[key] != "" {
		return true
	}
	for _, o := range c.making {
		if o == of {
			return false // one at a time
		}
	}
	n := 0
	for _, g := range c.files {
		if g.of == of {
			n++
		}
	}
	for _, m := range c.mem {
		if m.of == of {
			n++
		}
	}
	if n >= guideVariants {
		return false
	}
	c.making[key] = of
	return true
}

func (c *guideCache) have(key string) *guideDoc {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m := c.mem[key]; m != nil {
		m.readers++
		return &guideDoc{Reader: bytes.NewReader(m.data), size: int64(len(m.data)), Close: sync.OnceFunc(func() { c.release(key, m) })}
	}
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
	return &guideDoc{Reader: f, size: g.size, Close: func() { _ = f.Close() }}
}

// release: a player is done with a document in memory.
func (c *guideCache) release(key string, m *guideMem) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m.readers--
	m.used = time.Now()
	time.AfterFunc(guideMemAge, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.mem[key] == m && c.idle(key, m) && time.Since(m.used) >= guideMemAge {
			delete(c.mem, key)
		}
	})
}

// idle: nobody reads a document in memory or waits for it (c.mu held).
func (c *guideCache) idle(key string, m *guideMem) bool { return m.readers == 0 && c.asked[key] == 0 }

// take waits for a place in slots.
func take(ctx context.Context, slots chan struct{}) error {
	t := time.NewTimer(guideWait)
	defer t.Stop()
	select {
	case slots <- struct{}{}:
		return nil
	case <-t.C:
		return errGuideBusy
	case <-ctx.Done():
		return ctx.Err()
	}
}

// diskError is a file that could not be written, not a guide that could not be made.
type diskError struct{ error }

type diskWriter struct{ f *os.File }

func (d diskWriter) Write(p []byte) (int, error) {
	n, err := d.f.Write(p)
	if err != nil {
		err = diskError{err}
	}
	return n, err
}

func (c *guideCache) make(ctx context.Context, key, of string, render func(context.Context, io.Writer) error) error {
	if err := take(ctx, c.slots); err != nil {
		return err
	}
	defer func() { <-c.slots }()
	err := c.makeFile(ctx, key, of, render)
	var disk diskError
	isDisk := errors.As(err, &disk)
	c.mu.Lock()
	first := isDisk && !c.off
	c.off = isDisk
	c.mu.Unlock()
	if !isDisk {
		return err
	}
	if first && c.noFiles != nil {
		c.noFiles(disk.error)
	}
	return c.makeMem(ctx, key, of, render)
}

func (c *guideCache) makeFile(ctx context.Context, key, of string, render func(context.Context, io.Writer) error) error {
	if c.dir == "" {
		return diskError{errors.New("no data folder")}
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil { // somebody may have removed it
		return diskError{err}
	}
	if n := c.free(c.dir); n < guideFreeBytes {
		return diskError{fmt.Errorf("%d MB free on the disk", n>>20)}
	}
	f, err := os.CreateTemp(c.dir, ".new-*")
	if err != nil {
		return diskError{err}
	}
	defer os.Remove(f.Name())
	defer f.Close()
	gz, _ := gzip.NewWriterLevel(diskWriter{f}, gzip.BestSpeed)
	if err := render(ctx, gz); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		return diskError{err}
	}
	if err := f.Close(); err != nil {
		return diskError{err}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.Rename(f.Name(), c.path(key)); err != nil {
		return diskError{err}
	}
	now := time.Now()
	c.files[key] = &guideFile{of: of, size: st.Size(), made: now, used: now}
	c.trim(key, now)
	return nil
}

// memWriter holds a document in the making. It has left bytes of the memory
// for guides; when they are used up, documents nobody needs now go.
type memWriter struct {
	bytes.Buffer
	c    *guideCache
	left int64
}

func (m *memWriter) Write(p []byte) (int, error) {
	m.left -= int64(len(p))
	for m.left < 0 {
		n := m.c.dropIdle()
		if n == 0 {
			return 0, errGuideBusy
		}
		m.left += n
	}
	return m.Buffer.Write(p)
}

// dropIdle removes the idle document in memory that was read last the longest
// ago and returns its size; 0 = there is none.
func (c *guideCache) dropIdle() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	oldest := ""
	for k, m := range c.mem {
		if c.idle(k, m) && (oldest == "" || m.used.Before(c.mem[oldest].used)) {
			oldest = k
		}
	}
	if oldest == "" {
		return 0
	}
	n := int64(len(c.mem[oldest].data))
	delete(c.mem, oldest)
	return n
}

func (c *guideCache) makeMem(ctx context.Context, key, of string, render func(context.Context, io.Writer) error) error {
	if err := take(ctx, c.memory); err != nil {
		return err
	}
	defer func() { <-c.memory }()
	buf := &memWriter{c: c, left: guideMemBytes}
	c.mu.Lock()
	for _, m := range c.mem {
		buf.left -= int64(len(m.data))
	}
	c.mu.Unlock()
	gz, _ := gzip.NewWriterLevel(buf, gzip.BestSpeed)
	if err := render(ctx, gz); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	m := &guideMem{of: of, data: buf.Bytes(), readers: 1}
	c.mu.Lock()
	c.mem[key] = m
	c.mu.Unlock()
	c.release(key, m) // nobody may come for it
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
		if k != keep && c.asked[k] == 0 && now.Sub(g.made) > guideCacheAge {
			drop(k)
			continue
		}
		sum += g.size
	}
	for sum > guideCacheBytes {
		oldest := ""
		for k, g := range c.files {
			if k != keep && c.asked[k] == 0 && (oldest == "" || g.used.Before(c.files[oldest].used)) {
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
func (c *guideCache) serve(w http.ResponseWriter, r *http.Request, key string, d *guideDoc) {
	if guideAsFile(r) { // /epg/…/gz: the packed file itself, whatever the client says it accepts
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", `attachment; filename="epg.xml.gz"`)
		w.Header().Set("Content-Length", strconv.FormatInt(d.size, 10))
		_, _ = io.Copy(w, d)
		return
	}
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
		w.Header().Set("Content-Length", strconv.FormatInt(d.size, 10))
		_, _ = io.Copy(w, d)
		return
	}
	gz, err := gzip.NewReader(d)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	_, _ = io.Copy(w, gz)
}
