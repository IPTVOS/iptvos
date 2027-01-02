package worker

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// An update of the agent installs a new worker program too. The workers that
// run go on: the source connections are theirs. They get no new session
// (place), and one without a session left ends. So the new program takes over
// channel by channel, without a second restart of the agent; the agent moves
// what still plays on an old one after a day (agent/workers.go).

// Files in a worker's directory.
const (
	programName  = "program"  // the program it was started with
	outdatedName = "outdated" // its age says since when that is an old one
)

// programs remembers what was read, as long as the file is the same.
var programs = struct {
	sync.Mutex
	known map[string]program
}{known: map[string]program{}}

type program struct {
	st  os.FileInfo
	sum string
}

// programOf names the content of the program at path; "": it cannot be read.
func programOf(path string) string {
	programs.Lock()
	defer programs.Unlock()
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if p := programs.known[path]; p.st != nil && os.SameFile(p.st, st) && p.st.ModTime().Equal(st.ModTime()) && p.st.Size() == st.Size() {
		return p.sum
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	sum := hex.EncodeToString(h.Sum(nil))
	programs.known[path] = program{st, sum}
	return sum
}

func readMark(dir, name string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	return strings.TrimSpace(string(b))
}

// look notes whether w runs the program that is installed. One that does not
// say what it runs is from before this was known.
func (p *Pool) look(w *proc, installed string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	old := installed != "" && w.program != installed
	if old == !w.outdated.IsZero() {
		return
	}
	mark := filepath.Join(w.dir, outdatedName)
	if !old {
		w.outdated = time.Time{}
		_ = os.Remove(mark)
		return
	}
	w.outdated = time.Now()
	if st, err := os.Stat(mark); err == nil { // an agent before this one saw it
		w.outdated = st.ModTime()
	} else {
		_ = os.WriteFile(mark, nil, 0o600)
	}
	p.log.Info("a worker runs an older program: it gets no new source and ends with its last one", "worker", w.id, "pid", w.pid, "sessions", w.load())
}

func (p *Pool) list() []*proc {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*proc, 0, len(p.workers))
	for _, w := range p.workers {
		out = append(out, w)
	}
	return out
}

// Outdated is what still plays on workers of an older program: the channels,
// and since when their worker is an old one.
func (p *Pool) Outdated() map[string]time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]time.Time{}
	for _, w := range p.workers {
		if w.stopping || w.outdated.IsZero() {
			continue
		}
		for _, ch := range w.sessions {
			out[ch] = w.outdated
		}
	}
	return out
}
