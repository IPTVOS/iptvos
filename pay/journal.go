package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
)

// journal is a small durable key-value store: every change is one JSON line,
// written and synced before the call returns. It keeps the service free of a
// database of its own; Bitcart holds the payments themselves.
type journal struct {
	mu   sync.RWMutex
	f    *os.File
	lock *os.File
	m    map[string]json.RawMessage
}

type entry struct {
	// Optional secondary index in the same durable journal line.
	Index string          `json:"index,omitempty"`
	ID    string          `json:"id,omitempty"`
	K     string          `json:"k"`
	V     json.RawMessage `json:"v"` // null = removed
}

func lockJournal(path string) (*journal, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("%s is in use by another process", path)
	}
	return &journal{m: map[string]json.RawMessage{}, lock: lock}, nil
}

func openJournal(path string) (*journal, error) {
	j, err := lockJournal(path)
	if err != nil {
		return nil, err
	}
	lock := j.lock
	if err := j.load(path); err != nil {
		lock.Close()
		return nil, err
	}
	// Start from a compact copy; the old file stays until the new one is safe.
	tmp, err := os.OpenFile(path+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		lock.Close()
		return nil, err
	}
	w := bufio.NewWriter(tmp)
	for _, k := range j.keys("") {
		b, _ := json.Marshal(entry{K: k, V: j.m[k]})
		w.Write(append(b, '\n'))
	}
	err = finishJournalCopy(w, tmp, path)
	if err == nil {
		j.f, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	return j, nil
}

func syncDir(d string) error {
	f, err := os.Open(d)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (j *journal) load(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return j.replay(f, false)
}

func (j *journal) replay(f *os.File, strict bool) error {
	r := bufio.NewReader(f)
	for n := 1; ; n++ {
		line, err := r.ReadBytes('\n')
		if err == io.EOF {
			if strict && len(line) != 0 {
				return errors.New("incomplete journal line")
			}
			return nil // a line without its end was never confirmed to anyone
		}
		if err != nil {
			return err
		}
		var e entry
		if err := json.Unmarshal(line, &e); err != nil || strict && (e.K == "" || len(e.V) == 0 || (e.Index == "") != (e.ID == "")) {
			return fmt.Errorf("%s line %d is damaged: restore a backup", f.Name(), n)
		}
		j.apply(e)
	}
}

func (j *journal) apply(e entry) {
	if len(e.V) == 0 || string(e.V) == "null" {
		delete(j.m, e.K)
		return
	}
	j.m[e.K] = e.V
	if e.Index != "" {
		j.m[e.Index], _ = json.Marshal(e.ID)
	}
}

// put stores v under k (nil removes it).
func (j *journal) put(k string, v any) error {
	return j.putIndexed(k, v, "", "")
}
func (j *journal) putIndexed(k string, v any, index, id string) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	e := entry{K: k, V: raw, Index: index, ID: id}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	st, err := j.f.Stat()
	if err != nil {
		return err
	}
	if _, err = j.f.Write(append(b, '\n')); err == nil {
		err = j.f.Sync()
	}
	if err != nil {
		_ = j.f.Truncate(st.Size()) // no half line before the next one
		return err
	}
	j.apply(e)
	return nil
}

func (j *journal) get(k string, out any) bool {
	j.mu.RLock()
	raw, ok := j.m[k]
	j.mu.RUnlock()
	return ok && json.Unmarshal(raw, out) == nil
}

func (j *journal) list(prefix string) []string {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.keys(prefix)
}

func (j *journal) keys(prefix string) []string {
	var out []string
	for k := range j.m {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (j *journal) close() error { return errors.Join(j.f.Close(), j.lock.Close()) }

// A failed write must leave the original journal in place.
func finishJournalCopy(w *bufio.Writer, tmp *os.File, path string) error {
	if err := errors.Join(w.Flush(), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}
