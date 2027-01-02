package ffx

import (
	"context"
	"sync"
)

// Class is the kind of FFmpeg work that waits for a slot.
type Class int

// Classes, in the order they are served: a variant (a device waits for it)
// goes ahead of every import, and a prepared copy of a 24/7 channel (nobody
// waits for it) comes after both, one at a time.
const (
	Variant Class = iota
	Import
	Prepare
	nClasses
)

func (c Class) String() string {
	switch c {
	case Variant:
		return "variant"
	case Prepare:
		return "prepare"
	}
	return "import"
}

// Slots bounds the FFmpeg runs of a node. A free slot goes to the oldest
// waiting variant first, then to the oldest waiting import. Each class can
// have its own cap below the total (variants are limited per node).
type Slots struct {
	mu      sync.Mutex
	total   int
	caps    [nClasses]int
	running [nClasses]int
	waiting [nClasses][]*waiter
}

type waiter struct {
	ready   chan struct{}
	granted bool
}

// NewSlots returns slots for total runs at once; variantCap limits the
// variants among them (0: total).
func NewSlots(total, variantCap int) *Slots {
	if total <= 0 {
		total = 1
	}
	if variantCap <= 0 || variantCap > total {
		variantCap = total
	}
	s := &Slots{total: total}
	s.caps[Variant], s.caps[Import], s.caps[Prepare] = variantCap, total, 1
	return s
}

// Acquire waits for a slot of class c; release gives it back.
func (s *Slots) Acquire(ctx context.Context, c Class) (release func(), err error) {
	s.mu.Lock()
	w := &waiter{ready: make(chan struct{})}
	s.waiting[c] = append(s.waiting[c], w)
	s.grant()
	s.mu.Unlock()
	select {
	case <-w.ready:
	case <-ctx.Done():
		s.mu.Lock()
		if w.granted { // granted while giving up: hand it on
			s.running[c]--
			s.grant()
		} else {
			q := s.waiting[c]
			for i, x := range q {
				if x == w {
					s.waiting[c] = append(q[:i:i], q[i+1:]...)
					break
				}
			}
		}
		s.mu.Unlock()
		return nil, ctx.Err()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.running[c]--
			s.grant()
			s.mu.Unlock()
		})
	}, nil
}

// grant hands free slots to waiters, variants first. Called with mu held.
func (s *Slots) grant() {
	for {
		busy := 0
		for _, n := range s.running {
			busy += n
		}
		if busy >= s.total {
			return
		}
		given := false
		for c := Class(0); c < nClasses; c++ {
			if len(s.waiting[c]) == 0 || s.running[c] >= s.caps[c] {
				continue
			}
			w := s.waiting[c][0]
			s.waiting[c] = s.waiting[c][1:]
			s.running[c]++
			w.granted = true
			close(w.ready)
			given = true
			break
		}
		if !given {
			return
		}
	}
}

// Usage is what runs and waits now, per class.
type Usage struct {
	Running map[string]int `json:"running"`
	Waiting map[string]int `json:"waiting"`
	Total   int            `json:"total"`
}

// Usage returns the current use of the slots.
func (s *Slots) Usage() Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := Usage{Running: map[string]int{}, Waiting: map[string]int{}, Total: s.total}
	for c := Class(0); c < nClasses; c++ {
		u.Running[c.String()] = s.running[c]
		u.Waiting[c.String()] = len(s.waiting[c])
	}
	return u
}
