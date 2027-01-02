package vod

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// prefetchRetry is how long a pinned file that could not be fetched waits
// at first; each further failure doubles it, up to prefetchMaxWait.
var (
	prefetchRetry   = time.Minute
	prefetchMaxWait = time.Hour
)

// pinRetry is a pinned file that could not be fetched: when it is tried again.
type pinRetry struct {
	fails int
	next  time.Time
}

// prefetchLoop fills the cache of a mirror with its pinned files (Main pins
// a file on the servers it chose as the file's mirrors, and the popular
// ones): one at a time, the file itself (derivatives come on request), so
// the mirror can serve it when the home node is away.
func (n *Node) prefetchLoop(ctx context.Context) {
	t := time.NewTicker(prefetchRetry)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.prefetch:
		case <-t.C:
		}
		for _, f := range n.missingPins() {
			if ctx.Err() != nil {
				return
			}
			if !n.pinDue(f) {
				continue
			}
			if !n.cached(f) {
				fh, _, err := n.pull.Load().Get(ctx, f.ID, f.Origins, cache.Want{ETag: f.ETag, ContentType: "video/mp4"})
				if err != nil {
					wait := n.pinFailed(f.ID)
					n.log.Warn("vod: pinned file not fetched", "file", f.ID, "err", err, "next_try_in", wait.String())
					continue
				}
				fh.Close()
				n.log.Info("vod: pinned file cached", "file", f.ID)
			}
			if err := n.prefetchSubs(ctx, f); err != nil {
				wait := n.pinFailed(f.ID)
				n.log.Info("vod: subtitles of a pinned file not fetched", "file", f.ID, "err", err, "next_try_in", wait.String())
				continue
			}
			n.mu.Lock()
			delete(n.pinRetry, f.ID)
			n.mu.Unlock()
		}
	}
}

// pinDue says whether a missing pinned file is fetched now: one larger
// than the cache's hot tier never fits (pinned files stay on it): it is
// not fetched, an alarm goes out once and the status lists it (#71); one
// that failed waits for its next try.
func (n *Node) pinDue(f File) bool {
	limit := n.store().HotMax()
	n.mu.Lock()
	defer n.mu.Unlock()
	if f.Size > limit {
		if !n.pinsTooBig[f.ID] {
			n.pinsTooBig[f.ID] = true
			n.log.Error("vod: a pinned file is larger than the cache: not fetched", "file", f.ID, "size", f.Size, "cache", limit)
			n.alarms = append(n.alarms, cache.Alarm{Key: f.ID, At: time.Now().UTC(), Error: fmt.Sprintf("pinned file larger than the cache (%d > %d bytes)", f.Size, limit)})
			if len(n.alarms) > 100 { // as alarm()
				n.alarms = n.alarms[len(n.alarms)-100:]
			}
		}
		return false
	}
	delete(n.pinsTooBig, f.ID)
	r, ok := n.pinRetry[f.ID]
	return !ok || !time.Now().Before(r.next)
}

// pinFailed notes a failed fetch; it returns the wait until the next try.
func (n *Node) pinFailed(id string) time.Duration {
	n.mu.Lock()
	defer n.mu.Unlock()
	r := n.pinRetry[id]
	wait := prefetchRetry
	for i := 0; i < r.fails && wait < prefetchMaxWait; i++ {
		wait *= 2
	}
	wait = min(wait, prefetchMaxWait)
	r.fails++
	r.next = time.Now().Add(wait)
	n.pinRetry[id] = r
	return wait
}

// cached: the file itself is in the cache with its ETag.
func (n *Node) cached(f File) bool {
	m, ok := n.store().Has(f.ID)
	return ok && (f.ETag == "" || m.ETag == f.ETag)
}

// maxSubsList bounds a subtitle list read from the cache or an origin.
const maxSubsList = 1 << 20

// cachedSubs is a file's subtitle list in the cache.
func (n *Node) cachedSubs(id string) (SubList, bool) {
	fh, _, ok := n.store().Open(id + "/" + SubsList)
	if !ok {
		return SubList{}, false
	}
	defer fh.Close()
	var l SubList
	if err := json.NewDecoder(io.LimitReader(fh, maxSubsList)).Decode(&l); err != nil {
		return SubList{}, false
	}
	return l, true
}

// subsMissing: the file's subtitle list, or one of its subtitles, is not
// in the cache.
func (n *Node) subsMissing(id string) bool {
	n.mu.Lock()
	none := n.noSubs[id]
	n.mu.Unlock()
	if none {
		return false
	}
	l, ok := n.cachedSubs(id)
	if !ok {
		return true
	}
	for _, s := range l.Subtitles {
		if _, ok := n.store().Has(id + "/" + s.Name); s.Valid() && !ok {
			return true
		}
	}
	return false
}

// prefetchSubs fetches a pinned file's subtitles (SubsList, then each):
// a mirror that holds them can give them to a new home of the file when
// its home is lost (#94). They are pinned with the file.
func (n *Node) prefetchSubs(ctx context.Context, f File) error {
	if !n.subsMissing(f.ID) {
		return nil
	}
	fh, _, err := n.pull.Load().Get(ctx, f.ID+"/"+SubsList, f.Origins, cache.Want{ContentType: "application/json", Quiet: true})
	if cache.NotOnAnyOrigin(err) { // every origin is there and has none (older servers): not asked again
		n.mu.Lock()
		n.noSubs[f.ID] = true
		n.mu.Unlock()
		return nil
	}
	if err != nil {
		return err
	}
	fh.Close()
	l, ok := n.cachedSubs(f.ID)
	if !ok {
		n.store().Remove(f.ID + "/" + SubsList)
		return errors.New("the subtitle list is unreadable")
	}
	for _, s := range l.Subtitles {
		if !s.Valid() {
			continue
		}
		fh, _, err := n.pull.Load().Get(ctx, f.ID+"/"+s.Name, f.Origins, cache.Want{ContentType: contentType(s.Name), Quiet: true})
		if err != nil {
			return err
		}
		fh.Close()
	}
	return nil
}

// missingPins are the pinned files that are neither in the library nor
// cached with their ETag.
func (n *Node) missingPins() []File {
	if n.store() == nil {
		return nil // it waits for its disk (openCache)
	}
	n.mu.Lock()
	var pinned []File
	for _, f := range n.byID {
		if f.Pinned && len(f.Origins) > 0 {
			pinned = append(pinned, f)
		}
	}
	n.mu.Unlock()
	var out []File
	missing, pinnedIDs := map[string]bool{}, map[string]bool{}
	for _, f := range pinned {
		pinnedIDs[f.ID] = true
		if _, ok := n.local(f.ID); ok {
			continue
		}
		if n.cached(f) && !n.subsMissing(f.ID) {
			continue
		}
		out = append(out, f)
		missing[f.ID] = true
	}
	n.mu.Lock()
	for id := range n.pinsTooBig { // unpinned or there meanwhile: no longer a problem
		if !missing[id] {
			delete(n.pinsTooBig, id)
		}
	}
	for id := range n.pinRetry {
		if !missing[id] {
			delete(n.pinRetry, id)
		}
	}
	for id := range n.noSubs {
		if !pinnedIDs[id] {
			delete(n.noSubs, id)
		}
	}
	n.mu.Unlock()
	return out
}

// Status is what the node tells Main about its VOD part (the report).
type Status struct {
	Library    bool
	Cache      bool
	Queue      []ingest.JobView // not ready: waiting, running, failed, duplicates (oldest first)
	NoFFmpeg   bool             // the library's imports wait for FFmpeg
	PinsTooBig []string         // pinned files larger than the cache (sorted)
	// the library's files with something wrong (check.go)
	Faults      []uplink.VODFault
	FaultsMore  bool
	LibraryGone bool
	Checked     []string
}

// Status returns the node's VOD status; at most max jobs of the queue.
func (n *Node) Status(max int) Status {
	st := Status{Library: n.pipe != nil, Cache: n.store() != nil}
	n.mu.Lock()
	for id := range n.pinsTooBig {
		st.PinsTooBig = append(st.PinsTooBig, id)
	}
	n.mu.Unlock()
	sort.Strings(st.PinsTooBig)
	if n.pipe == nil {
		return st
	}
	if n.ffmpeg {
		st.NoFFmpeg = n.runner.Available() != nil
	}
	st.Checked = n.check.checked() // before the faults: these have the results then
	st.Faults, st.FaultsMore, st.LibraryGone = n.check.faults(maxFaults)
	for _, j := range n.pipe.Queue().Jobs {
		if j.Stage == ingest.StageReady || j.Stage == ingest.StageRemoved {
			continue
		}
		if len(st.Queue) >= max {
			break
		}
		st.Queue = append(st.Queue, j)
	}
	return st
}

// LibraryDir is the library's directory ("" without one).
func (n *Node) LibraryDir() string { return n.cfg.Library }

// StateDir is the import's state directory ("" without a library).
func (n *Node) StateDir() string { return n.cfg.StateDir }

// WatchFolders are the Watch Folders of the node's config.
func (n *Node) WatchFolders() []ingest.Folder { return n.cfg.WatchFolders }

// Watch is the node's Watch Folders, the config's and the panel's (nil
// without a library).
func (n *Node) Watch() *ingest.Watcher { return n.watch }

// ImportFolders are the folders Main may import files from by path: the
// Watch Folders that are scanned.
func (n *Node) ImportFolders() []string {
	if n.watch == nil {
		return nil
	}
	return n.watch.ImportFolders()
}
