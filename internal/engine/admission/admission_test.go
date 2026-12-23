package admission

import (
	"errors"
	"testing"
)

func TestAdmit(t *testing.T) {
	c := New(Budget{MaxChannels: 3, BufferBytes: 100 << 20})
	c.memInfo = func() (int64, int64, bool) { return 8 << 30, 16 << 30, true }
	if err := c.Admit(Usage{Channels: 2, BufferBytes: 40 << 20}); err != nil {
		t.Fatalf("fits: %v", err)
	}
	var r *Refusal
	if err := c.Admit(Usage{Channels: 3}); !errors.As(err, &r) {
		t.Fatalf("channel limit: %v", err)
	}
	// 76 MB used + 6 MB = 82 MB of 100: 18 % free, under the 20 % reserve
	if err := c.Admit(Usage{Channels: 1, BufferBytes: 76 << 20}); !errors.As(err, &r) {
		t.Fatalf("buffer reserve: %v", err)
	}
	c.memInfo = func() (int64, int64, bool) { return 3 << 30, 16 << 30, true }
	if err := c.Admit(Usage{}); !errors.As(err, &r) {
		t.Fatalf("machine memory reserve: %v", err)
	}
	c.memInfo = func() (int64, int64, bool) { return 0, 0, false }
	if err := c.Admit(Usage{}); err != nil {
		t.Fatalf("no meminfo must not refuse: %v", err)
	}
}

func TestBurstOfNewChannelsCounted(t *testing.T) {
	c := New(Budget{BufferBytes: 60 << 20})
	c.memInfo = nil
	// eight channels that just started have no buffer yet: they still count 6 MB each
	if err := c.Admit(Usage{Channels: 8, BufferBytes: 0}); err == nil {
		t.Fatal("a burst of new channels was not held back")
	}
	if err := c.Admit(Usage{Channels: 6, BufferBytes: 0}); err != nil {
		t.Fatalf("six channels and one more fit 60 MB with 20 %% reserve: %v", err)
	}
}
