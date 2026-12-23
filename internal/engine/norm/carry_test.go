package norm

import (
	"encoding/json"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestTimelineContinues hands a normalizer's timeline to a new one (an agent
// upgrade): the joined output keeps continuity counters, timestamps and the
// PMT version, although the new one starts in the middle of a GOP and with a
// different source clock.
func TestTimelineContinues(t *testing.T) {
	g := &tstest.Gen{Base: 900000, PMTVersion: 3}
	var out []byte
	emit := func(p []byte, _ bool) { out = append(out, p...) }
	n1 := New(Options{}, emit)
	n1.Write(g.Frames(60)) // two GOPs and ten frames
	tl, ok := n1.Timeline()
	if !ok {
		t.Fatal("no timeline")
	}
	b, err := json.Marshal(tl) // it travels as JSON
	if err != nil {
		t.Fatal(err)
	}
	var back Timeline
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	g.Frames(7)                                  // what the new process never saw
	g2 := &tstest.Gen{Base: 50_000_000, GOP: 25} // another clock (a new source session)
	n2 := New(Options{}, emit)
	n2.Continue(back)
	n2.Write(g2.Frames(80))
	rep, err := tstest.Check(out, OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Keyframes < 5 {
		t.Fatalf("keyframes %d", rep.Keyframes)
	}
	for _, v := range rep.PMTVers {
		if v != rep.PMTVers[0] {
			t.Fatalf("PMT version changed: %v", rep.PMTVers)
		}
	}
	if st := n2.Stats(); st.Joints != 1 {
		t.Fatalf("joints %d, want 1", st.Joints)
	}
	if _, ok := New(Options{}, emit).Timeline(); ok {
		t.Fatal("timeline before any output")
	}
}
