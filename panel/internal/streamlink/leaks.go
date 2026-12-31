package streamlink

import "slices"

// MainStreams is the number of live channels whose viewers may be sent to
// Main: it is in their server list and has an address for viewers (the leak
// check, Settings › Origin protection).
func (e *Engine) MainStreams() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := e.mainID()
	if s := e.servers[id]; id == 0 || s.Status != StatusActive || s.PlayURL == "" {
		return 0
	}
	n := 0
	for _, order := range e.orders {
		if slices.Contains(order, id) {
			n++
		}
	}
	return n
}
