package admission

import (
	"errors"
	"testing"
	"time"
)

func TestAdmit(t *testing.T) {
	c := New(Budget{MaxChannels: 3, BufferBytes: 100 << 20})
	c.memInfo = func() (int64, int64, bool) { return 8 << 30, 16 << 30, true }
	if err := c.Admit(Usage{Channels: 2, BufferBytes: 40 << 20}, false); err != nil {
		t.Fatalf("fits: %v", err)
	}
	var r *Refusal
	if err := c.Admit(Usage{Channels: 3}, false); !errors.As(err, &r) {
		t.Fatalf("channel limit: %v", err)
	}
	// 76 MB used + 6 MB = 82 MB of 100: 18 % free, under the 20 % reserve
	if err := c.Admit(Usage{Channels: 1, BufferBytes: 76 << 20}, false); !errors.As(err, &r) {
		t.Fatalf("buffer reserve: %v", err)
	}
	c.memInfo = func() (int64, int64, bool) { return 3 << 30, 16 << 30, true }
	if err := c.Admit(Usage{}, false); !errors.As(err, &r) {
		t.Fatalf("machine memory reserve: %v", err)
	}
	c.memInfo = func() (int64, int64, bool) { return 0, 0, false }
	if err := c.Admit(Usage{}, false); err != nil {
		t.Fatalf("no meminfo must not refuse: %v", err)
	}
}

func TestBurstOfNewChannelsCounted(t *testing.T) {
	c := New(Budget{BufferBytes: 60 << 20})
	c.memInfo = nil
	// eight channels that just started have no buffer yet: they still count 6 MB each
	if err := c.Admit(Usage{Channels: 8, BufferBytes: 8 * c.Size(0, 0)}, false); err == nil {
		t.Fatal("a burst of new channels was not held back")
	}
	if err := c.Admit(Usage{Channels: 6, BufferBytes: 6 * c.Size(0, 0)}, false); err != nil {
		t.Fatalf("six channels and one more fit 60 MB with 20 %% reserve: %v", err)
	}
}

// TestRoomForViewers: channels without a viewer leave room for one with a
// viewer, and settled channels count with what they use.
func TestRoomForViewers(t *testing.T) {
	c := New(Budget{BufferBytes: 1 << 30})
	c.memInfo = nil
	fill := func(age time.Duration, buffer int64, kept bool) (n int) {
		for u := (Usage{}); c.Admit(u, kept) == nil; n++ {
			u.Channels++
			u.BufferBytes += c.Size(buffer, age)
		}
		return n
	}
	if n := fill(0, 0, false); n != 136 {
		t.Errorf("%d new channels at once", n)
	}
	viewers, kept := fill(time.Minute, 128<<10, false), fill(time.Minute, 128<<10, true)
	if kept < 550 || viewers < kept+80 {
		t.Errorf("settled channels: %d without a viewer, %d in all", kept, viewers)
	}
	if n := fill(time.Minute, 0, true); n < 1300 {
		t.Errorf("channels whose source fails: %d", n)
	}
	if n := fill(time.Minute, 10<<20, true); n > 55 {
		t.Errorf("channels with 10 MB each: %d", n)
	}
	m := New(Budget{MaxChannels: 1})
	m.memInfo = nil
	if m.Admit(Usage{}, true) != nil || m.Admit(Usage{Channels: 1}, true) == nil {
		t.Error("a limit of one channel")
	}
	m = New(Budget{})
	m.memInfo = func() (int64, int64, bool) { return 5 << 30, 20 << 30, true }
	if m.Admit(Usage{}, false) != nil || m.Admit(Usage{}, true) == nil {
		t.Error("a quarter of the memory is for viewers' channels only")
	}
	if defaultBudget(0) != 1<<30 || defaultBudget(1<<30) != 1<<30 || defaultBudget(8<<30) != 4<<30 {
		t.Error("the default budget")
	}
}
