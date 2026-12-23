package ingest

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Folder is a Watch Folder of a server: a directory scanned for new
// movies or series.
type Folder struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // movie or series
}

// VideoExts are the file types a Watch Folder picks up.
var VideoExts = map[string]bool{".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true, ".ts": true,
	".m2ts": true, ".mts": true, ".wmv": true, ".mpg": true, ".mpeg": true, ".webm": true, ".flv": true, ".vob": true}

// Watcher scans Watch Folders on an interval. A file is queued once it
// has the same size and time in two scans in a row (a copy still running
// is left alone); hidden files and partial downloads are skipped.
type Watcher struct {
	Folders  []Folder
	Interval time.Duration // default 5 min
	// Known says whether the pipeline already has this file; Add queues it.
	Known func(path string, size int64, mod time.Time) bool
	Add   func(path, kind string) error
	Log   *slog.Logger

	mu   sync.Mutex
	seen map[string]fileState // path → size and time at the last scan
}

type fileState struct {
	size int64
	mod  time.Time
}

func partial(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	for _, s := range []string{".part", ".tmp", ".crdownload", ".!qb", ".partial"} {
		if strings.HasSuffix(strings.ToLower(name), s) {
			return true
		}
	}
	return false
}

// Scan does one pass over every folder and returns how many files it
// queued.
func (w *Watcher) Scan(ctx context.Context) int {
	log := w.Log
	if log == nil {
		log = slog.Default()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	now := map[string]fileState{}
	added := 0
	for _, f := range w.Folders {
		root, err := filepath.Abs(f.Path)
		if err != nil {
			continue
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				log.Warn("watch folder: not readable", "path", path, "err", err)
				return nil
			}
			if path != root && partial(d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !VideoExts[strings.ToLower(filepath.Ext(path))] {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			st := fileState{size: info.Size(), mod: info.ModTime()}
			now[path] = st
			if w.Known != nil && w.Known(path, st.size, st.mod) {
				return nil
			}
			if prev, ok := w.seen[path]; !ok || prev.size != st.size || !prev.mod.Equal(st.mod) || st.size == 0 {
				return nil // new or still growing: wait for the next scan
			}
			if err := w.Add(path, f.Kind); err != nil {
				log.Warn("watch folder: not queued", "path", path, "err", err)
				return nil
			}
			added++
			return nil
		})
		if err != nil && ctx.Err() == nil {
			log.Warn("watch folder: scan", "folder", root, "err", err)
		}
	}
	w.seen = now
	return added
}

// Run scans until ctx ends: once at the start, then every interval.
func (w *Watcher) Run(ctx context.Context) {
	iv := w.Interval
	if iv <= 0 {
		iv = 5 * time.Minute
	}
	t := time.NewTicker(iv)
	defer t.Stop()
	for {
		w.Scan(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// FolderVideos are the video files of a folder imported by path (#109):
// for a movie the largest one, for a series every one (a season pack), by
// name. Samples (a "sample" file or
// folder), hidden files and partial downloads are left out.
func FolderVideos(dir, kind string) ([]string, error) {
	root := filepath.Clean(dir)
	type video struct {
		path string
		size int64
	}
	var list []video
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		name := d.Name()
		if partial(name) || strings.Contains(strings.ToLower(name), "sample") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !VideoExts[strings.ToLower(filepath.Ext(name))] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		list = append(list, video{path, info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("no video file in the folder")
	}
	if kind != KindSeries {
		best := list[0]
		for _, v := range list[1:] {
			if v.size > best.size {
				best = v
			}
		}
		return []string{best.path}, nil
	}
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = v.path
	}
	sort.Strings(out)
	return out, nil
}
