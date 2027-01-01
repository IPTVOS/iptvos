package xtream

import "github.com/IPTVOS/iptvos/panel/internal/store"

// ChannelNumbers are the numbers the apps show channels with, by channel id,
// for a line that gets exactly streams in the order ord; a channel in
// several categories has the first of its numbers.
func ChannelNumbers(streams []store.Stream, cats []store.Category, ord *store.Ordering) map[int64]int {
	out := make(map[int64]int, len(streams))
	for _, p := range place(streams, cats, ord) {
		if _, ok := out[p.s.ID]; !ok {
			out[p.s.ID] = p.num
		}
	}
	return out
}
