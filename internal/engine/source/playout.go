package source

import (
	"fmt"
	"path"
	"strings"
	"time"
)

// MaxPlayoutFiles bounds a playout list.
const MaxPlayoutFiles = 5000

// Playout is the file list of a 24/7 channel: the files play in order and
// loop for ever. With an Epoch the list is a schedule: a start begins at
// the position the loop has reached since the epoch (the durations decide
// it), so the channel can start on demand and still match its guide.
type Playout struct {
	Epoch time.Time     `json:"epoch,omitzero"`
	Files []PlayoutFile `json:"files"`
	// Zone is the time zone of the files' fixed times ("": they have none).
	Zone string `json:"zone,omitempty"`
}

// PlayoutFile is one file of the list: a file of this server's VOD library
// (its id) or a path under the agent's playout root. Exactly one is set.
type PlayoutFile struct {
	VOD        string `json:"vod,omitempty"`
	Path       string `json:"path,omitempty"`        // relative to the playout root, '/'-separated
	DurationMS int64  `json:"duration_ms,omitempty"` // its length in the schedule; 0: measured when it is opened
	At         string `json:"at,omitempty"`          // its fixed time of day, and the days of the week (package timetable)
	Days       uint8  `json:"days,omitempty"`
}

// Validate checks the list: 1 to MaxPlayoutFiles files, each a library id
// (letters, digits, '-', '_') or a relative path that stays under the root.
func (p *Playout) Validate() error {
	if len(p.Files) == 0 || len(p.Files) > MaxPlayoutFiles {
		return fmt.Errorf("a playout list needs 1 to %d files", MaxPlayoutFiles)
	}
	for i, f := range p.Files {
		if err := f.validate(); err != nil {
			return fmt.Errorf("playout file %d: %w", i+1, err)
		}
	}
	return nil
}

func (f PlayoutFile) validate() error {
	switch {
	case (f.VOD == "") == (f.Path == ""):
		return fmt.Errorf("give a library file id or a path")
	case f.DurationMS < 0:
		return fmt.Errorf("negative duration")
	case f.VOD != "":
		if len(f.VOD) > 128 {
			return fmt.Errorf("library file id too long")
		}
		for _, c := range f.VOD {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return fmt.Errorf("bad library file id %q", f.VOD)
			}
		}
		return nil
	}
	if !CleanRelPath(f.Path) {
		return fmt.Errorf("path %q must be relative and stay under the playout root", f.Path)
	}
	return nil
}

// CleanRelPath tells whether p is a clean relative path that cannot leave
// the directory it is joined to: no leading '/', no '..' element, no
// backslash, no control characters, not empty.
func CleanRelPath(p string) bool {
	if p == "" || len(p) > 4096 || strings.HasPrefix(p, "/") || strings.ContainsRune(p, '\\') || !cleanValue(p) ||
		strings.ContainsRune(p, '\t') || path.Clean(p) != p {
		return false
	}
	for _, el := range strings.Split(p, "/") {
		if el == ".." || el == "." {
			return false
		}
	}
	return true
}
