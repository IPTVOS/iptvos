package vod

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// Subtitles Main adds to a ready file later (ingest.SetAdded). Main names
// their set in its list of files (File.SubsRev); the home node fetches a set
// it does not have from Main (File.SubsURL) and makes it the file's. The
// mirrors learn from the same name that the master playlist they keep is old.

const masterName = "hls/master.m3u8"

// MaxSubsBody bounds Main's answer with a file's added subtitles: as many
// and as large as a file can be given, as JSON (a character of clean WebVTT
// is at most twice as long there).
const MaxSubsBody = 2*ingest.MaxAdded*ingest.MaxSubtitleBytes + 1<<20

var subsRev = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// subsETag is the master playlist's ETag with a set of added subtitles.
func subsETag(rev string) string { return `"s-` + rev + `"` }

// SetSubsFetch plugs in how a set of added subtitles is read from Main
// (its link port, with the link certificate).
func (n *Node) SetSubsFetch(f func(ctx context.Context, url string) ([]byte, error)) {
	n.mu.Lock()
	n.subsFetch = f
	n.mu.Unlock()
}

// subsLoop gives the library's files the subtitles Main added: when the list
// of files changed, and again for those that failed.
func (n *Node) subsLoop(ctx context.Context) {
	t := time.NewTicker(prefetchRetry)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.subsKick:
		case <-t.C:
		}
		for _, f := range n.subsDue() {
			if ctx.Err() != nil {
				return
			}
			err := n.applySubs(ctx, f)
			n.mu.Lock()
			if err != nil {
				r := n.subsRetry[f.ID]
				wait := min(prefetchRetry<<min(r.fails, 6), prefetchMaxWait)
				n.subsRetry[f.ID] = pinRetry{fails: r.fails + 1, next: time.Now().Add(wait)}
				n.log.Warn("vod: added subtitles not taken", "file", f.ID, "err", err, "next_try_in", wait.String())
			} else {
				delete(n.subsRetry, f.ID)
			}
			n.mu.Unlock()
		}
	}
}

// subsDue are the library's files whose added subtitles are not the set
// Main names.
func (n *Node) subsDue() []File {
	if n.pipe == nil {
		return nil
	}
	now := time.Now()
	n.mu.Lock()
	var files []File
	for id, f := range n.byID {
		if r, ok := n.subsRetry[id]; ok && now.Before(r.next) {
			continue
		}
		files = append(files, f)
	}
	for id := range n.subsRetry {
		if _, ok := n.byID[id]; !ok {
			delete(n.subsRetry, id)
		}
	}
	n.mu.Unlock()
	var out []File
	for _, f := range files {
		if f.SubsRev != "" && !subsRev.MatchString(f.SubsRev) {
			continue
		}
		if j, ok := n.local(f.ID); ok && j.Output.SubsRev != f.SubsRev {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (n *Node) applySubs(ctx context.Context, f File) error {
	if f.SubsRev == "" {
		return n.pipe.SetAdded(ctx, f.ID, "", nil)
	}
	n.mu.Lock()
	fetch := n.subsFetch
	n.mu.Unlock()
	if fetch == nil || f.SubsURL == "" {
		return errors.New("Main gave no address for them")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	b, err := fetch(ctx, f.SubsURL)
	if err != nil {
		return err
	}
	var set uplink.VODSubs
	if err := json.Unmarshal(b, &set); err != nil {
		return err
	}
	if !subsRev.MatchString(set.Rev) {
		return errors.New("Main's answer names no set")
	}
	added := make([]ingest.Added, 0, len(set.Subtitles))
	for _, s := range set.Subtitles {
		added = append(added, ingest.Added{Key: s.Key, Language: s.Language, Forced: s.Forced, VTT: []byte(s.VTT)})
	}
	if err := n.pipe.SetAdded(ctx, f.ID, set.Rev, added); err != nil {
		return err
	}
	n.log.Info("vod: added subtitles taken", "file", f.ID, "subtitles", len(added))
	return nil
}

// SubsState is the set of added subtitles this node has for one of its files.
type SubsState struct{ ID, Rev string }

// SubsTaken says, for up to max of this home node's files, which set of
// added subtitles it has: of those Main asks about, and of those where it
// is not the one Main names (Main may think otherwise).
func (n *Node) SubsTaken(max int) []SubsState {
	if n.pipe == nil {
		return nil
	}
	n.mu.Lock()
	files := make([]File, 0, 8)
	for _, f := range n.byID {
		if f.SubsAsk || f.SubsRev != "" {
			files = append(files, f)
		}
	}
	n.mu.Unlock()
	sort.Slice(files, func(i, j int) bool { return files[i].ID < files[j].ID })
	var out []SubsState
	for _, f := range files {
		if len(out) >= max {
			break
		}
		if j, ok := n.local(f.ID); ok && (f.SubsAsk || j.Output.SubsRev != f.SubsRev) {
			out = append(out, SubsState{ID: f.ID, Rev: j.Output.SubsRev})
		}
	}
	return out
}

// kickSubs: the list of files changed.
func (n *Node) kickSubs() {
	select {
	case n.subsKick <- struct{}{}:
	default:
	}
}

// masterWant is what a mirror wants of file f's master playlist: the one
// with the set of added subtitles Main names. A copy kept from another set is
// dropped; while the home node does not have the set yet, its present one is
// served.
func (n *Node) masterWant(ctx context.Context, f File, key string, want cache.Want) cache.Want {
	s := n.store()
	if s == nil {
		return want
	}
	m, cached := s.Has(key)
	if f.SubsRev == "" || !subsRev.MatchString(f.SubsRev) {
		if cached && strings.HasPrefix(m.ETag, `"s-`) {
			s.Remove(key)
		}
		return want
	}
	et := subsETag(f.SubsRev)
	if cached && m.ETag == et {
		want.ETag = et
		return want
	}
	// Main names a set only once the home has it, so this is rare (a home
	// that lost it since). A try that failed is not repeated with every
	// request: for masterMiss the copy of the home's present playlist is
	// kept and served like any other file.
	now := time.Now()
	n.mu.Lock()
	for k, until := range n.masterMissed {
		if now.After(until) {
			delete(n.masterMissed, k)
		}
	}
	_, missed := n.masterMissed[key]
	n.mu.Unlock()
	if missed {
		return want
	}
	if fh, _, err := n.pull.Load().Get(ctx, key, f.Origins, cache.Want{ETag: et, ContentType: want.ContentType, Quiet: true}); err == nil {
		fh.Close()
		want.ETag = et
		return want
	}
	n.mu.Lock()
	if n.masterMissed == nil {
		n.masterMissed = map[string]time.Time{}
	}
	n.masterMissed[key] = now.Add(masterMiss)
	n.mu.Unlock()
	return want
}

// masterMiss is how long a mirror leaves a master playlist alone after the
// home did not have the set of added subtitles Main named.
var masterMiss = time.Minute
