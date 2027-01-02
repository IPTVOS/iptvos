package streamlink

import (
	"context"
	"slices"
	"strconv"
)

// Films at about watching speed (internal/engine/pace, Settings › Streaming).
// The stream servers get the multiple and the lines that are never paced in
// the `policy` message; the panel paces the titles it passes on itself by the
// same setting (VODPace). Off until the operator turns it on.

// The multiples the setting takes, besides 0 (off). Below 3 a film with
// scenes far over its average bitrate could stall, and the check for lines
// that copy the library (package restream) counts on a paced copy being at
// least twice as fast as watching.
const (
	minVODPace = 3
	maxVODPace = 10
)

func validVODPace(n int) bool { return n == 0 || (n >= minVODPace && n <= maxVODPace) }

// vodPace reads the setting.
func (d db) vodPace(ctx context.Context) (int, error) {
	s, err := d.setting(ctx, settingPace, "0")
	if err != nil {
		return 0, err
	}
	if n, err := strconv.Atoi(s); err == nil && validVODPace(n) {
		return n, nil
	}
	return 0, nil
}

// VODPace is the multiple of a film's bitrate titles go out at (0: as fast
// as they are read). It is asked with every piece of a title the panel
// passes on, so it takes no lock.
func (e *Engine) VODPace() int { return int(e.vodPace.Load()) }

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
