package agent

import "testing"

// A channel is too slow while one of its sessions is: the end of the one
// beside it does not take that back.
func TestTranscodeSlowCounts(t *testing.T) {
	var c counts
	c.add("a", 1)
	c.add("a", 1)
	c.add("a", -1)
	if !c.has("a") || c.has("b") {
		t.Error("one session is still slow")
	}
	if c.add("a", -1); c.has("a") {
		t.Error("none is slow")
	}
}
