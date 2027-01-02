// Package admission decides whether one more channel fits a server: the
// channel buffers have a budget, and a share of it (and of the machine's
// memory) is kept free (2.0 plan: a new channel is refused when the reserve
// falls under 20 %). Channels that start without a viewer (Live channels) may
// use only KeptShare of that, so that a viewer's channel still finds room.
package admission

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Budget of a server.
type Budget struct {
	MaxChannels int     // 0: no limit
	BufferBytes int64   // the channel buffers' budget
	Reserve     float64 // share of the budget and of the machine's memory kept free; default 0.2
	PerChannel  int64   // what a new channel is counted with before it has a buffer; default 6 MB
}

// Usage is what the running channels use.
type Usage struct {
	Channels    int
	BufferBytes int64
}

// KeptShare is the part of what all channels may use that a channel started
// without a viewer may fill.
const KeptShare = 0.85

const (
	settledAfter = 30 * time.Second // a channel this old has the buffer it needs
	emptyChannel = 512 << 10        // one that has no data: a source that fails
	besideBuffer = 1 << 20          // what a channel uses beside its buffer
)

// Size is what a channel that started age ago counts with: what its buffer
// holds and a margin, a young one with at least PerChannel, as its buffer
// still grows.
func (c *Controller) Size(buffer int64, age time.Duration) int64 {
	n := int64(emptyChannel)
	if buffer > 0 {
		n = buffer + buffer/4 + besideBuffer
	}
	if age < settledAfter {
		n = max(n, c.b.PerChannel)
	}
	return n
}

// DefaultBudget is the buffers' budget of a server that has none set: half of
// the machine's memory, at least 1 GB (also where the memory is not known).
func DefaultBudget() int64 {
	_, total, _ := procMemInfo()
	return defaultBudget(total)
}

func defaultBudget(total int64) int64 { return max(total/2, 1<<30) }

// Refusal explains why a channel was not admitted.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return "admission: " + r.Reason }

// Controller admits channels.
type Controller struct {
	b Budget
	// memInfo returns available and total memory; nil or ok=false skips the check.
	memInfo func() (avail, total int64, ok bool)
}

// New returns a controller for b that also checks the machine's memory.
func New(b Budget) *Controller {
	if b.Reserve <= 0 {
		b.Reserve = 0.2
	}
	if b.PerChannel <= 0 {
		b.PerChannel = 6 << 20
	}
	return &Controller{b: b, memInfo: procMemInfo}
}

// Admit returns nil when one more channel fits; kept: one that starts without
// a viewer. Callers count every running channel with Size, so a burst of new
// channels is held back.
func (c *Controller) Admit(u Usage, kept bool) error {
	reserve, most := c.b.Reserve, c.b.MaxChannels
	if kept {
		reserve = 1 - (1-reserve)*KeptShare
		most = max(int(float64(most)*KeptShare), 1)
	}
	if c.b.MaxChannels > 0 && u.Channels+1 > most {
		return &Refusal{Reason: fmt.Sprintf("channel limit %d reached", most)}
	}
	if c.b.BufferBytes > 0 {
		after := u.BufferBytes + c.b.PerChannel
		if free := 1 - float64(after)/float64(c.b.BufferBytes); free < reserve {
			return &Refusal{Reason: fmt.Sprintf("buffer budget: %.0f%% free after one more channel, %.0f%% reserved", free*100, reserve*100)}
		}
	}
	if c.memInfo != nil {
		if avail, total, ok := c.memInfo(); ok && total > 0 {
			if free := float64(avail-c.b.PerChannel) / float64(total); free < reserve {
				return &Refusal{Reason: fmt.Sprintf("memory: %.0f%% available, %.0f%% reserved", free*100, reserve*100)}
			}
		}
	}
	return nil
}

// MemoryShort reports that less of the machine's memory is available than the
// reserve: a new channel would be refused.
func (c *Controller) MemoryShort() bool {
	if c.memInfo == nil {
		return false
	}
	avail, total, ok := c.memInfo()
	return ok && total > 0 && float64(avail)/float64(total) < c.b.Reserve
}

// procMemInfo reads MemAvailable and MemTotal (Linux).
func procMemInfo() (avail, total int64, ok bool) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, found := strings.Cut(sc.Text(), ":")
		if !found {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "MemAvailable":
			avail = n * 1024
		case "MemTotal":
			total = n * 1024
		}
	}
	return avail, total, avail > 0 && total > 0
}
