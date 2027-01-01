package vod

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// A film lies on one server's disk, so a file that went bad has no other
// source to play from: the node checks its library and tells Main which
// files have something wrong, for the operator to delete or replace them.
// Nothing is deleted, moved or taken from the viewers by a check.
//
//   - every hour: is each file there, with its size (no file is read);
//   - once a week per file: its content against the import's hash (the first
//     and last 4 MB), one file a second at most;
//   - once after the import: short parts decoded (ffx.Damaged), in an import
//     slot and never more than half the time;
//   - at once: a file a viewer could not be given, and one Main asks about;
//   - every hour again: a file that could not be read (a disk or a mount may
//     have failed for a moment).
const (
	checkLook  = time.Hour
	checkEvery = 7 * 24 * time.Hour
	checkPause = time.Second
	checkStart = time.Minute // after the start: viewers and the import first
	checkAgain = 100         // unreadable files looked at again every hour
	checkSave  = time.Minute // how often checks that found nothing new are written
	maxFaults  = 500
	maxChecked = 100
)

// A file is short when it misses more than 5 % and a minute of its source.
const (
	shortPart = 0.95
	shortLeft = 60.0
)

// checkState is what is known of one file (state_dir/checks.json).
type checkState struct {
	At      time.Time `json:"at"`                // the last check of its content
	Sampled bool      `json:"sampled,omitempty"` // parts of it were decoded
	Reason  string    `json:"reason,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	Since   time.Time `json:"since,omitzero"`
}

type checker struct {
	n      *Node
	file   string
	damage func(ctx context.Context, path string, duration float64) (string, error)
	decode func() bool // FFmpeg is there
	now    func() time.Time

	mu   sync.Mutex
	m    map[string]checkState
	ask  map[string]bool // files to check now; true: decode parts again
	done []string        // files checked because they were asked for, the newest last
	gone bool
	wake chan struct{}

	dirty bool // m has more than the file says
	saved time.Time
}

func newChecker(n *Node) *checker {
	c := &checker{n: n, file: filepath.Join(n.cfg.StateDir, "checks.json"), now: time.Now, m: map[string]checkState{}, ask: map[string]bool{}, done: []string{},
		wake: make(chan struct{}, 1), damage: n.runner.Damaged,
		decode: func() bool { return n.ffmpeg && n.runner.Available() == nil }}
	b, err := os.ReadFile(c.file)
	if err == nil {
		err = json.Unmarshal(b, &c.m)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		n.log.Warn("vod: file checks unreadable, started over", "err", err)
	}
	if c.m == nil {
		c.m = map[string]checkState{}
	}
	return c
}

// CheckFile checks a file of the library again, at once.
func (n *Node) CheckFile(id string) {
	if _, ok := n.local(id); ok {
		n.check.soon(id, true)
	}
}

func (c *checker) soon(id string, sample bool) {
	c.mu.Lock()
	c.ask[id] = c.ask[id] || sample
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *checker) run(ctx context.Context) {
	wait := time.NewTimer(checkStart)
	defer wait.Stop()
	var looked time.Time
	for {
		select {
		case <-ctx.Done():
			c.flush(0)
			return
		case <-wait.C:
		case <-c.wake:
		}
		if c.now().Sub(looked) >= checkLook {
			c.look()
			c.again()
			looked = c.now()
		}
		pause := time.Minute
		if id, sample, ok := c.next(); ok {
			start := time.Now()
			c.one(ctx, id, sample)
			if sample && ctx.Err() == nil {
				c.told(id)
			}
			pause = max(checkPause, time.Since(start))
			if c.asked() {
				pause = 0
			}
		}
		c.flush(checkSave)
		wait.Reset(pause)
	}
}

// told notes that a file Main asked about was checked: what faults says of it
// from now on is the answer. Not while the library's disk is away.
func (c *checker) told(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gone {
		return
	}
	c.done = append(slices.DeleteFunc(c.done, func(d string) bool { return d == id }), id)
	c.done = c.done[max(0, len(c.done)-maxChecked):]
}

func (c *checker) checked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string{}, c.done...)
}

// again has the files checked now that could not be read.
func (c *checker) again() {
	c.mu.Lock()
	defer c.mu.Unlock()
	left := checkAgain
	for id, s := range c.m {
		if s.Reason == uplink.VODFaultUnreadable && left > 0 {
			c.ask[id] = c.ask[id]
			left--
		}
	}
}

// flush writes the checks when the last time is at least after ago.
func (c *checker) flush(after time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dirty && c.now().Sub(c.saved) >= after {
		c.save()
	}
}

func (c *checker) asked() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.ask) > 0
}

// next is the file to check now: one that was asked for, else the one
// checked longest ago, when that is due.
func (c *checker) next() (id string, sample, ok bool) {
	jobs, decode := c.n.pipe.Ready(), c.decode()
	c.mu.Lock()
	defer c.mu.Unlock()
	for a, s := range c.ask {
		delete(c.ask, a)
		return a, s, true
	}
	if c.gone {
		return "", false, false
	}
	var at time.Time
	for _, j := range jobs {
		s := c.m[j.ID]
		if s.Reason == uplink.VODFaultMissing {
			continue // look sees it come back
		}
		due := s.At
		if !s.Sampled && s.Reason == "" && decode { // one with a fault has its turn in a week: it must not keep the others waiting
			due = time.Time{}
		}
		if c.now().Sub(due) >= checkEvery && (!ok || due.Before(at)) {
			id, at, ok = j.ID, due, true
		}
	}
	return id, false, ok
}

func (c *checker) path(id string) string { return filepath.Join(c.n.cfg.Library, id, "vod.mp4") }

// look sees which files are there, and forgets those no longer in the library.
func (c *checker) look() {
	jobs := c.n.pipe.Ready()
	missing := map[string]bool{}
	size := map[string]string{}
	for _, j := range jobs {
		st, err := os.Stat(c.path(j.ID))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing[j.ID] = true
		case err == nil && st.Size() != j.Output.Size:
			size[j.ID] = sizes(st.Size(), j.Output.Size)
		}
	}
	gone := len(jobs) > 1 && len(missing) == len(jobs)
	c.mu.Lock()
	defer c.mu.Unlock()
	if gone && !c.gone {
		c.n.log.Error("vod: no file of the library is there: is its disk mounted?", "library", c.n.cfg.Library, "files", len(jobs))
	}
	c.gone = gone
	if gone {
		return // nothing to say about the files themselves
	}
	known, changed := map[string]bool{}, false
	for _, j := range jobs {
		known[j.ID] = true
		s := c.m[j.ID]
		switch {
		case missing[j.ID]:
			changed = c.set(j, s, uplink.VODFaultMissing, "") || changed
		case size[j.ID] != "":
			changed = c.set(j, s, uplink.VODFaultChanged, size[j.ID]) || changed
		case s.Reason == uplink.VODFaultMissing, s.Reason == uplink.VODFaultChanged && s.Detail != "": // back, or of its size again: its content is checked next
			c.m[j.ID], changed = checkState{}, true
		}
	}
	for id := range c.m {
		if !known[id] {
			delete(c.m, id)
			changed = true
		}
	}
	if changed {
		c.save()
	}
}

func sizes(now, was int64) string { return fmt.Sprintf("%d/%d", now, was) }

// set notes a fault ("": none) of a file (c.mu held); false: as before.
func (c *checker) set(j ingest.Job, s checkState, reason, detail string) bool {
	if s.Reason == reason && s.Detail == detail {
		c.m[j.ID] = s
		return false
	}
	if reason == "" {
		c.n.log.Info("vod: file is in order again", "file", j.ID, "name", filepath.Base(j.Source))
	} else {
		c.n.log.Warn("vod: something is wrong with a file", "file", j.ID, "name", filepath.Base(j.Source), "reason", reason, "detail", detail)
	}
	if s.Reason != reason {
		s.Since = time.Time{}
		if reason != "" {
			s.Since = c.now().UTC()
		}
	}
	s.Reason, s.Detail = reason, detail
	c.m[j.ID] = s
	return true
}

// one checks a file's content; sample: also decode parts of it again.
func (c *checker) one(ctx context.Context, id string, sample bool) {
	j, ok := c.n.local(id)
	if !ok {
		return
	}
	c.mu.Lock()
	s, away := c.m[id], c.gone
	c.mu.Unlock()
	if away {
		c.look() // the disk may be back
	}
	reason, detail := c.content(j)
	if ctx.Err() != nil {
		return
	}
	if reason == "" && c.decode() && (sample || !s.Sampled) {
		said, err := c.sample(ctx, j)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil: // it took too long or was killed: no word about the file
			c.n.log.Warn("vod: file not decoded for its check", "file", id, "err", err)
			if s.Reason == uplink.VODFaultDamaged {
				reason, detail = s.Reason, s.Detail
			}
		case said != "":
			reason, detail = uplink.VODFaultDamaged, said
		}
		s.Sampled = true
	} else if reason == "" && s.Reason == uplink.VODFaultDamaged {
		reason, detail = s.Reason, s.Detail // found by decoding: only that clears it
	}
	if (reason == uplink.VODFaultMissing || reason == uplink.VODFaultUnreadable) && !c.anyThere() {
		c.look() // all of them gone is the disk's fault, not the file's
	}
	if _, ok := c.n.local(id); !ok {
		return // deleted meanwhile
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gone {
		return
	}
	s.At = c.now().UTC()
	cur := c.m[id]
	s.Reason, s.Detail, s.Since = cur.Reason, cur.Detail, cur.Since
	if c.dirty = true; c.set(j, s, reason, detail) {
		c.save()
	}
}

// anyThere: a file of the library is on the disk.
func (c *checker) anyThere() bool {
	for _, j := range c.n.pipe.Ready() {
		if _, err := os.Stat(c.path(j.ID)); err == nil {
			return true
		}
	}
	return false
}

// content compares a file with what was imported.
func (c *checker) content(j ingest.Job) (reason, detail string) {
	hash, size, err := ingest.QuickHash(c.path(j.ID))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return uplink.VODFaultMissing, ""
	case err != nil:
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err // without the path: Main shows it
		}
		return uplink.VODFaultUnreadable, err.Error()
	case size != j.Output.Size:
		return uplink.VODFaultChanged, sizes(size, j.Output.Size)
	case j.Output.ETag != `"`+hash[:32]+`"`:
		return uplink.VODFaultChanged, ""
	}
	if p := j.Output.Probe; p != nil && len(p.Streams) > 0 {
		if _, ok := p.Video(); !ok {
			return uplink.VODFaultNoVideo, ""
		}
	}
	if got, want, ok := short(j); ok {
		return uplink.VODFaultShort, fmt.Sprintf("%.0f/%.0f", got, want)
	}
	return "", ""
}

// short: the file ends long before its source said it would, as an
// incomplete download does. Only containers that state their length count;
// a transport stream's is a guess from its clock.
func short(j ingest.Job) (got, want float64, ok bool) {
	if j.Probe == nil || j.Output.Probe == nil || !statesLength(*j.Probe) {
		return 0, 0, false
	}
	got, want = j.Output.Probe.Duration, j.Probe.Duration
	return got, want, got > 0 && got < want*shortPart && want-got > shortLeft
}

func statesLength(p ffx.Probe) bool {
	return strings.Contains(p.Format, "matroska") || strings.Contains(p.Format, "mp4")
}

func (c *checker) sample(ctx context.Context, j ingest.Job) (string, error) {
	release, err := c.n.slots.Acquire(ctx, ffx.Import)
	if err != nil {
		return "", err
	}
	defer release()
	return c.damage(ctx, c.path(j.ID), j.Output.Duration)
}

// save writes the checks (c.mu held).
func (c *checker) save() {
	b, err := json.Marshal(c.m)
	if err == nil {
		tmp := c.file + ".tmp"
		if err = os.WriteFile(tmp, b, 0o640); err == nil {
			err = os.Rename(tmp, c.file)
		}
	}
	if err != nil {
		c.n.log.Warn("vod: file checks not saved", "err", err)
	}
	c.dirty, c.saved = false, c.now()
}

// faulty: something is wrong with the file (the import asks, holding its
// own lock: nothing here may ask the import while c.mu is held).
func (c *checker) faulty(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[id].Reason != ""
}

// faults lists the files with something wrong, the newest first, at most max.
func (c *checker) faults(max int) (list []uplink.VODFault, more, gone bool) {
	c.mu.Lock()
	gone = c.gone
	for id, s := range c.m {
		if s.Reason != "" {
			list = append(list, uplink.VODFault{ID: id, Reason: s.Reason, Detail: s.Detail, Since: s.Since})
		}
	}
	c.mu.Unlock()
	list = slices.DeleteFunc(list, func(f uplink.VODFault) bool { _, ok := c.n.local(f.ID); return !ok }) // deleted since the last look
	sort.Slice(list, func(a, b int) bool {
		if !list[a].Since.Equal(list[b].Since) {
			return list[a].Since.After(list[b].Since)
		}
		return list[a].ID < list[b].ID
	})
	if len(list) > max {
		list, more = list[:max], true
	}
	return list, more, gone
}
