package streamlink

import "testing"

func TestMainStreams(t *testing.T) {
	e := pickRig(t)
	e.orders = map[string][]uint32{"c1": {1, 2}, "c2": {2}, "c3": {2, 1}}
	if n := e.MainStreams(); n != 0 {
		t.Fatalf("no Main: %d", n)
	}
	s := e.servers[1]
	s.Role = RoleMain
	e.servers[1] = s
	if n := e.MainStreams(); n != 2 {
		t.Fatalf("Main in the lists of two channels: %d", n)
	}
	s.PlayURL = ""
	e.servers[1] = s
	if n := e.MainStreams(); n != 0 {
		t.Fatalf("Main without an address for viewers: %d", n)
	}
}
