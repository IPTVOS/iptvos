package seed

import "time"

// RegionHintEvery is how often the panel may suggest another region for
// one channel at most.
const RegionHintEvery = 7 * 24 * time.Hour

// SuggestRegion reports whether the panel should suggest assigning a
// server in another region to a channel: the hint is enabled, the
// channel's viewers come from at least two regions (viewerRegions: one
// entry per viewer or per region; empty entries are unknown and do not
// count), and the last hint for the channel (zero: never) is at least
// RegionHintEvery ago. It only advises; the planner never uses regions.
func SuggestRegion(enabled bool, viewerRegions []string, last, now time.Time) bool {
	if !enabled || (!last.IsZero() && now.Sub(last) < RegionHintEvery) {
		return false
	}
	first := ""
	for _, r := range viewerRegions {
		switch {
		case r == "":
		case first == "":
			first = r
		case r != first:
			return true
		}
	}
	return false
}
