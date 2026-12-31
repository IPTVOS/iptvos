package provider

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// diffNames is how many names of each kind a stored diff keeps.
const diffNames = 50

// Diff is what changed in a provider's playlist between two reloads. Names
// are kept for up to diffNames entries of each kind; the counts are exact.
// Key is a hash of the entry's URL (the URL itself holds the credentials).
type Diff struct {
	AddedCount      int          `json:"added_count"`
	RemovedCount    int          `json:"removed_count"`
	RenamedCount    int          `json:"renamed_count"`
	URLChangedCount int          `json:"url_changed_count"`
	Added           []DiffEntry  `json:"added"`
	Removed         []DiffEntry  `json:"removed"`
	Renamed         []DiffRename `json:"renamed"`
	URLChanged      []DiffEntry  `json:"url_changed"`
	Previous        time.Time    `json:"previous"` // when the snapshot it was compared with was taken
}

type DiffEntry struct {
	Name  string `json:"name"`
	Group string `json:"group"`
	Key   string `json:"key"`
}

type DiffRename struct {
	From string `json:"from"`
	To   string `json:"to"`
	Key  string `json:"key"`
}

// Empty reports a diff without any change.
func (d *Diff) Empty() bool {
	return d.AddedCount == 0 && d.RemovedCount == 0 && d.RenamedCount == 0 && d.URLChangedCount == 0
}

// EntryKey hashes a source URL for snapshots and diffs.
func EntryKey(rawURL string) string {
	sum := sha1.Sum([]byte(rawURL))
	return hex.EncodeToString(sum[:8])
}

// Snapshot turns a playlist into its compact stored form.
func Snapshot(entries []store.ImportEntry) []store.SnapshotEntry {
	out := make([]store.SnapshotEntry, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		k := EntryKey(e.URL)
		if seen[k] {
			continue // a URL repeated in the playlist counts once
		}
		seen[k] = true
		out = append(out, store.SnapshotEntry{Key: k, Name: e.Name, Group: e.Group})
	}
	return out
}

// Compare computes the diff from the previous snapshot to the current one.
// Entries are matched by URL; an entry gone by URL whose name and group
// reappear under another URL counts as "URL changed", not as gone and new.
func Compare(prev, cur []store.SnapshotEntry) *Diff {
	d := &Diff{Added: []DiffEntry{}, Removed: []DiffEntry{}, Renamed: []DiffRename{}, URLChanged: []DiffEntry{}}
	old := make(map[string]store.SnapshotEntry, len(prev))
	for _, e := range prev {
		old[e.Key] = e
	}
	now := make(map[string]bool, len(cur))
	type nameKey struct{ name, group string }
	added := map[nameKey][]store.SnapshotEntry{}
	var addedOrder []store.SnapshotEntry
	for _, e := range cur {
		now[e.Key] = true
		o, ok := old[e.Key]
		switch {
		case !ok:
			nk := nameKey{e.Name, e.Group}
			added[nk] = append(added[nk], e)
			addedOrder = append(addedOrder, e)
		case o.Name != e.Name:
			d.RenamedCount++
			if len(d.Renamed) < diffNames {
				d.Renamed = append(d.Renamed, DiffRename{From: o.Name, To: e.Name, Key: e.Key})
			}
		}
	}
	moved := map[string]bool{} // keys of added entries that are URL changes
	for _, e := range prev {
		if now[e.Key] {
			continue
		}
		nk := nameKey{e.Name, e.Group}
		if cands := added[nk]; len(cands) > 0 {
			moved[cands[0].Key] = true
			added[nk] = cands[1:]
			d.URLChangedCount++
			if len(d.URLChanged) < diffNames {
				d.URLChanged = append(d.URLChanged, DiffEntry{Name: e.Name, Group: e.Group, Key: cands[0].Key})
			}
			continue
		}
		d.RemovedCount++
		if len(d.Removed) < diffNames {
			d.Removed = append(d.Removed, DiffEntry{Name: e.Name, Group: e.Group, Key: e.Key})
		}
	}
	for _, e := range addedOrder {
		if moved[e.Key] {
			continue
		}
		d.AddedCount++
		if len(d.Added) < diffNames {
			d.Added = append(d.Added, DiffEntry{Name: e.Name, Group: e.Group, Key: e.Key})
		}
	}
	return d
}

// shortList is what the last playlist did not have when it had less than half
// of the known channels or library titles (store.ShortList; nil: it had more).
// What the next one does not have either is gone.
type shortList struct{ channels, library map[int64]bool }

// afterFetch records what a reload changed: the diff against the previous
// snapshot, the new snapshot, and the channels whose entry disappeared.
// It runs once per download and never opens a stream connection.
func (s *Service) afterFetch(ctx context.Context, p *store.Provider, entries []store.ImportEntry) {
	ctx = context.WithoutCancel(ctx)
	cur := Snapshot(entries)
	prev, takenAt, had, err := s.st.ProviderSnapshot(ctx, p.ID)
	if err != nil {
		s.log.Warn("log.provider_diff_failed", "provider", p.Name, "error", err.Error())
		return
	}
	var diff []byte
	if had {
		d := Compare(prev, cur)
		d.Previous = takenAt
		diff, _ = json.Marshal(d)
		if !d.Empty() {
			s.log.Info("log.provider_playlist_changed", "provider", p.Name,
				"added", strconv.Itoa(d.AddedCount), "removed", strconv.Itoa(d.RemovedCount), "renamed", strconv.Itoa(d.RenamedCount))
		}
	}
	if err := s.st.SaveProviderSnapshot(ctx, p.ID, cur, diff); err != nil {
		s.log.Warn("log.provider_diff_failed", "provider", p.Name, "error", err.Error())
	}

	urls := make([]string, len(entries))
	for i, e := range entries {
		urls[i] = e.URL
	}
	s.mu.Lock()
	before := s.short[p.ID] // what the download before this one did not have, if it was a short one
	s.mu.Unlock()
	gone, live, err := s.st.MarkMissingSources(ctx, p.ID, urls, before.channels)
	if err != nil {
		s.log.Warn("log.provider_diff_failed", "provider", p.Name, "error", err.Error())
	}
	names := make([]string, 0, 5)
	for _, g := range gone[:min(len(gone), 5)] {
		names = append(names, g.Name)
	}
	// the library's films and episodes from this playlist: new addresses, missing ones
	old := make(map[string]string, len(prev))
	for _, e := range prev {
		old[e.Key] = e.Name
	}
	n := len(gone)
	if lib, err := s.st.SyncProviderFiles(ctx, p.ID, entries, func(u string) string { return old[EntryKey(u)] }, before.library); err != nil {
		s.log.Warn("log.provider_diff_failed", "provider", p.Name, "error", err.Error())
	} else {
		short := shortList{channels: live.Missing, library: lib.List.Missing}
		s.mu.Lock()
		s.short[p.ID] = short
		s.mu.Unlock()
		if (short.channels != nil && before.channels == nil) || (short.library != nil && before.library == nil) {
			s.log.Warn("log.provider_list_short", "provider", p.Name, "listed", strconv.Itoa(live.Listed+lib.List.Listed), "known", strconv.Itoa(live.Known+lib.List.Known))
		}
		if lib.Relinked > 0 {
			s.log.Info("log.provider_titles_relinked", "provider", p.Name, "count", strconv.Itoa(lib.Relinked), "merged", strconv.Itoa(lib.Merged))
		}
		n += lib.Missing
		for _, t := range lib.Titles[:min(len(lib.Titles), 5-len(names))] {
			names = append(names, t.Title)
		}
	}
	if n == 0 {
		return
	}
	list := strings.Join(names, ", ")
	if n > len(names) {
		list += " …"
	}
	s.log.Warn("log.provider_sources_missing", "provider", p.Name, "count", strconv.Itoa(n), "channels", list)
	s.notify.Notify(notify.Event{Type: notify.TypeHealth, Level: notify.LevelWarning, Key: "notify.provider_sources_missing",
		Args: map[string]string{"provider": p.Name, "n": strconv.Itoa(n), "list": list},
		Link: "/providers/" + strconv.FormatInt(p.ID, 10), Dedupe: "provider_sources_missing:" + strconv.FormatInt(p.ID, 10), Window: 24 * time.Hour, ResolveAfter: 25 * time.Hour})
}
