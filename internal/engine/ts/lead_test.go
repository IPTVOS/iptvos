package ts

import (
	"testing"
	"time"
)

// pcrAt is a packet with a PCR at d.
func pcrAt(pid uint16, d time.Duration) []byte {
	p := make([]byte, PacketSize)
	p[0], p[1], p[2], p[3] = SyncByte, byte(pid>>8), byte(pid), 0x20
	p[4], p[5] = 183, 0x10
	b := uint64(d*ClockHz/time.Second) & (1<<33 - 1)
	p[6], p[7], p[8], p[9], p[10] = byte(b>>25), byte(b>>17), byte(b>>9), byte(b>>1), byte(b<<7)|0x7E
	return p
}

// content is d of stream from from, a PCR every 40 ms.
func content(from, d time.Duration) (b []byte) {
	for t := from; t < from+d; t += 40 * time.Millisecond {
		b = append(b, pcrAt(256, t)...)
	}
	return b
}

func TestLead(t *testing.T) {
	near := func(what string, got, want time.Duration) {
		t.Helper()
		if d := got - want; d < -300*time.Millisecond || d > 300*time.Millisecond {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	t0 := time.Now()

	var burst Lead // 6 s every 6 s
	for i := range time.Duration(8) {
		burst.Add(content(i*6*time.Second, 6*time.Second), t0.Add(i*6*time.Second))
		near("in bursts", burst.Burst(), 6*time.Second)
	}

	var steady Lead // 5 s ahead at the start, then real time
	steady.Add(content(0, 5*time.Second), t0)
	near("after the head start", steady.Burst(), 5*time.Second)
	for i := time.Duration(0); i < 400; i++ {
		steady.Add(content(5*time.Second+i*100*time.Millisecond, 100*time.Millisecond), t0.Add((i+1)*100*time.Millisecond))
	}
	near("steady", steady.Burst(), 0)
	near("steady, ahead", steady.Ahead(), 5*time.Second)

	var fast Lead // ten times real time
	for i := time.Duration(0); i < 100; i++ {
		fast.Add(content(i*time.Second, time.Second), t0.Add(i*100*time.Millisecond))
	}
	near("fast, in 5 s and the second begun", fast.Since(5), 54*time.Second)

	var jump Lead // the clock jumps: no content
	jump.Add(content(0, time.Second), t0)
	jump.Add(content(5*time.Hour, time.Second), t0.Add(time.Second))
	near("a jump", jump.Ahead(), time.Second)
	if (&Lead{}).Burst() != 0 {
		t.Error("nothing sent, but a lead")
	}
}
