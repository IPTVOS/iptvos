package worker

import (
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

func TestConnRoundTrip(t *testing.T) {
	a, b := net.Pipe()
	ca, cb := NewConn(a), NewConn(b)
	defer ca.Close()
	defer cb.Close()
	spec := &source.Spec{URL: "https://src.example/live/1.ts", Headers: map[string]string{"X-Token": "t"}}
	want := []Msg{
		{Op: OpHello, Version: Version},
		{Op: OpOpen, ID: "0123456789abcdef", Channel: "ch1", Spec: spec, StallMS: 1500},
		{Op: OpEnded, ID: "0123456789abcdef", Kind: "dead", Status: 404},
	}
	go func() {
		for _, m := range want {
			if err := ca.Send(m); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, w := range want {
		m, err := cb.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if m.Op != w.Op || m.ID != w.ID || m.Channel != w.Channel || m.StallMS != w.StallMS || m.Status != w.Status || m.Kind != w.Kind {
			t.Fatalf("got %+v, want %+v", m, w)
		}
		if w.Spec != nil && (m.Spec == nil || m.Spec.URL != w.Spec.URL || m.Spec.Headers["X-Token"] != "t") {
			t.Fatalf("spec %+v", m.Spec)
		}
	}
}

func TestConnRejectsLongAndBadLines(t *testing.T) {
	a, b := net.Pipe()
	ca, cb := NewConn(a), NewConn(b)
	defer ca.Close()
	defer cb.Close()
	if err := ca.Send(Msg{Op: OpOpen, Err: strings.Repeat("x", MaxLine)}); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("send of a long message: %v", err)
	}
	go func() {
		a.Write([]byte(strings.Repeat("y", MaxLine+10) + "\n"))
	}()
	if _, err := cb.Recv(); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("recv of a long line: %v", err)
	}
	a2, b2 := net.Pipe()
	defer a2.Close()
	go a2.Write([]byte("not json\n"))
	if _, err := NewConn(b2).Recv(); err == nil {
		t.Fatal("bad json accepted")
	}
}

func TestEndKindsSurviveTheWire(t *testing.T) {
	for _, e := range []*source.Error{
		{Kind: source.KindDead, Status: 404},
		{Kind: source.KindDead, Status: 410},
		{Kind: source.KindTransient, Status: 503},
		{Kind: source.KindTransient, Err: errors.New("connection reset")},
		{Kind: source.KindStall},
		{Kind: source.KindStopped},
	} {
		got := endError(endMsg("0123456789abcdef", e))
		if got.Kind != e.Kind || got.Status != e.Status || (e.Err != nil) != (got.Err != nil) {
			t.Errorf("%v came back as %v", e, got)
		}
	}
	if endError(Msg{Op: OpEnded, Kind: "nonsense"}).Kind != source.KindTransient {
		t.Error("an unknown kind must be transient")
	}
}

func TestSpecHashAndIDs(t *testing.T) {
	a := source.Spec{URL: "https://src.example/a.ts", Headers: map[string]string{"A": "1", "B": "2"}}
	b := source.Spec{URL: "https://src.example/a.ts", Headers: map[string]string{"B": "2", "A": "1"}}
	if SpecHash(a) != SpecHash(b) || len(SpecHash(a)) != 16 {
		t.Fatal("hash depends on map order")
	}
	if SpecHash(a) == SpecHash(source.Spec{URL: "https://src.example/b.ts"}) {
		t.Fatal("different sources, same hash")
	}
	for id, ok := range map[string]bool{"0123456789abcdef": true, "0123456789ABCDEF": false, "../../etc/passwd": false, "": false, randomID(8): true} {
		if validID(id) != ok {
			t.Errorf("validID(%q) = %v", id, !ok)
		}
	}
	if !Uses(source.Spec{URL: "https://src.example/a.ts"}) || Uses(source.Spec{URL: "http://src.example/a.ts"}) {
		t.Error("https goes to workers, http stays in the agent")
	}
}
