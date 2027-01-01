package record

import (
	"testing"
	"time"
)

func TestClockWatch(t *testing.T) {
	var c clockWatch
	mono, wall := time.Now(), int64(1_700_000_000_000)
	look := func(d, step time.Duration) bool {
		mono, wall = mono.Add(d), wall+(d+step).Milliseconds()
		return c.steady(wall, mono)
	}
	if !look(0, 0) || !look(10*time.Second, 0) || !look(10*time.Second, 2*time.Second) {
		t.Fatal("a steady clock holds the deletion")
	}
	if look(10*time.Second, 8*24*time.Hour) || look(time.Hour, 0) {
		t.Fatal("deletes by a clock that has just jumped")
	}
	if look(10*time.Second, -8*24*time.Hour) { // corrected: that is a step, too
		t.Fatal("deletes right after the correction")
	}
	if !look(clockHold, 0) {
		t.Fatal("never deletes again")
	}
}
