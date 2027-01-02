package norm

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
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

// TestSessionContinues cuts a source anywhere: the second normalizer's output
// goes on with the very next packet, the same as if one had made it all.
func TestSessionContinues(t *testing.T) {
	type out struct {
		b      []byte
		starts []int
	}
	emit := func(o *out) Emit {
		return func(p []byte, start bool) {
			if start {
				o.starts = append(o.starts, len(o.b))
			}
			o.b = append(o.b, p...)
		}
	}
	for name, g := range map[string]func() *tstest.Gen{
		"picture": func() *tstest.Gen { return &tstest.Gen{GOP: 5, KeySize: 1500, PreKey: 900} },
		"sound":   func() *tstest.Gen { return &tstest.Gen{NoVideo: true} },
		"PCR PID": func() *tstest.Gen { return &tstest.Gen{GOP: 5, PCRPID: 0x1FF} },
	} {
		src := g().Frames(30)
		var want out
		n := New(Options{PSIEvery: 50}, emit(&want))
		n.NewSession()
		n.Write(bytes.Clone(src))
		continued := 0
		for cut := 0; cut < len(src); cut += ts.PacketSize {
			var got out
			n1 := New(Options{PSIEvery: 50}, emit(&got))
			n1.NewSession()
			n1.Write(bytes.Clone(src[:cut]))
			s, ok := n1.Session()
			if !ok {
				continue
			}
			tl, _ := n1.Timeline()
			b, err := json.Marshal(struct {
				T Timeline
				S Session
			}{tl, s})
			if err != nil {
				t.Fatal(err)
			}
			var back struct {
				T Timeline
				S Session
			}
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatal(err)
			}
			n2 := New(Options{PSIEvery: 50}, emit(&got))
			n2.Continue(back.T)
			n2.Within(back.S)
			n2.Write(bytes.Clone(src[cut:]))
			if !bytes.Equal(got.b, want.b) || !slices.Equal(got.starts, want.starts) {
				t.Fatalf("%s, cut after %d packets: the output differs", name, cut/ts.PacketSize)
			}
			if j := n2.Stats().Joints; j != 0 {
				t.Fatalf("%s: %d joints", name, j)
			}
			continued++
		}
		if continued < len(src)/ts.PacketSize/2 {
			t.Fatalf("%s: only %d cuts continued", name, continued)
		}
	}
}
