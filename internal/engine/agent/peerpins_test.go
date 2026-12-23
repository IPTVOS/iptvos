package agent

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestEnrollmentRotation(t *testing.T) {
	g := peerGate{required: true}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if g.track(a, "old") {
		t.Fatal("accepted before first configuration")
	}
	g.replace(map[uint32]string{7: "old"})
	if !g.track(a, "old") {
		t.Fatal("missing active peer")
	}
	g.replace(map[uint32]string{7: "new"})
	if g.track(a, "old") {
		t.Fatal("accepted prior enrollment")
	}
	b.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := b.Read(make([]byte, 1)); err == nil {
		t.Fatal("socket still open")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("socket not closed")
	}
}

func TestFirstPeerListRetiresLegacySockets(t *testing.T) {
	g := peerGate{required: true}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	g.configure(nil, true)
	if !g.track(a, "previous") {
		t.Fatal("legacy connection")
	}
	g.configure(map[uint32]string{8: "current"}, false)
	if g.track(a, "previous") {
		t.Fatal("retired connection")
	}
	b.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := b.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("retired peer still active: %v", err)
	}
}
