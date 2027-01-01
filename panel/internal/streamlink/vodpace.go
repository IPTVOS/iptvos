package streamlink

import (
	"context"
	"slices"
	"strconv"
)

// Films at about watching speed (internal/engine/pace, Settings › Streaming).
// The stream servers get the multiple and the lines that are never paced in
// the `policy` message; the panel paces the titles it passes on itself by the
// same setting (VODPace).
//
// A panel that has lines when it first starts with this setting keeps
// sending films as fast as they are read: its viewers' players, and programs
// that fetch films for later, go on as they did, and the operator switches
// the pace on. A new panel starts with DefaultVODPace.

// DefaultVODPace is the multiple of a film's bitrate a new panel starts with.
const DefaultVODPace = 5

// The multiples the setting takes, besides 0 (off). Below 3 a film with
// scenes far over its average bitrate could stall, and the check for lines
// that copy the library (package restream) counts on a paced copy being at
// least twice as fast as watching.
const (
	minVODPace = 3
	maxVODPace = 10
)

func validVODPace(n int) bool { return n == 0 || (n >= minVODPace && n <= maxVODPace) }

// vodPace reads the setting; the first time it decides what this panel
// starts with and keeps it.
func (d db) vodPace(ctx context.Context) (int, error) {
	s, err := d.setting(ctx, settingPace, "")
	if err != nil {
		return 0, err
	}
	if n, err := strconv.Atoi(s); err == nil && validVODPace(n) {
		return n, nil
	}
	var lines bool
	if err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&lines); err != nil {
		return 0, err
	}
	n := firstVODPace(lines)
	return n, d.setSetting(ctx, settingPace, strconv.Itoa(n))
}

// firstVODPace is what a panel starts with: one that has lines already
// stays as it was.
func firstVODPace(lines bool) int {
	if lines {
		return 0
	}
	return DefaultVODPace
}

// VODPace is the multiple of a film's bitrate titles go out at (0: as fast
// as they are read).
func (e *Engine) VODPace() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.vodPace
}

// vodFreeLines notes the lines that are never paced: restream lines, which
// are sold to fetch films for their own servers. Build calls it.
func (e *Engine) vodFreeLines(lines []line) {
	var free []uint64
	for _, l := range lines {
		if l.Kind == "restream" {
			free = append(free, uint64(l.ID))
		}
	}
	slices.Sort(free)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !slices.Equal(free, e.vodFree) {
		e.vodFree = free
		e.policyChanged = true
	}
}
