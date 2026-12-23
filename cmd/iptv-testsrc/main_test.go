package main

import "testing"

func TestEventLogRing(t *testing.T) {
	l := newEventLog(3)
	for i := 0; i < 5; i++ {
		l.add(i, "ch", "connect", "peer")
	}
	ev, next := l.since(0)
	if next != 5 || len(ev) != 3 || ev[0].Ch != 2 || ev[2].Ch != 4 {
		t.Fatalf("since(0) = %v, %d", ev, next)
	}
	ev, next = l.since(4)
	if next != 5 || len(ev) != 1 || ev[0].Seq != 4 {
		t.Fatalf("since(4) = %v, %d", ev, next)
	}
	if ev, _ = l.since(9); len(ev) != 0 {
		t.Fatalf("since(9) = %v", ev)
	}
}
