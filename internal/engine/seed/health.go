package seed

import "sync"

// HopHealth counts failures per hop. A hop breaks after Threshold failures
// in a row (default 3); one success heals it. Main feeds it from the LBs'
// reports and passes Broken to Compute, which rebuilds the subtree under a
// broken hop. It is safe for concurrent use.
type HopHealth struct {
	Threshold int

	mu    sync.Mutex
	fails map[Hop]int
}

func (h *HopHealth) threshold() int {
	if h.Threshold <= 0 {
		return 3
	}
	return h.Threshold
}

// Record counts one attempt on hop; it reports whether the hop broke with
// this failure.
func (h *HopHealth) Record(hop Hop, ok bool) (brokeNow bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fails == nil {
		h.fails = map[Hop]int{}
	}
	if ok {
		delete(h.fails, hop)
		return false
	}
	h.fails[hop]++
	return h.fails[hop] == h.threshold()
}

// Failures returns the hop's failures in a row.
func (h *HopHealth) Failures(hop Hop) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fails[hop]
}

// Broken returns the broken hops (a new map).
func (h *HopHealth) Broken() map[Hop]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[Hop]bool{}
	for hop, n := range h.fails {
		if n >= h.threshold() {
			out[hop] = true
		}
	}
	return out
}

// Forget drops every hop of a server (it left the pool or was removed).
func (h *HopHealth) Forget(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for hop := range h.fails {
		if hop.Child == id || hop.Parent == id {
			delete(h.fails, hop)
		}
	}
}
