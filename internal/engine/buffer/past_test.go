package buffer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// rest reads everything r has to offer now.
func rest(t *testing.T, r *Reader) (seqs []int) {
	t.Helper()
	dst := make([]byte, 7*188)
	for {
		n, err := r.Read(context.Background(), dst, time.Millisecond)
		if errors.Is(err, ErrIdle) {
			return seqs
		}
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < n; i += 188 {
			seqs = append(seqs, seqOf(dst[i:]))
		}
	}
}

func counted(t *testing.T, got []int, from, to int) {
	t.Helper()
	if len(got) != to-from {
		t.Fatalf("%d packets, want %d to %d", len(got), from, to)
	}
	for i, s := range got {
		if s != from+i {
			t.Fatalf("packet %d is %d, want %d", i, s, from+i)
		}
	}
}

// before is a buffer with start points at 1000, 2000 and 3000 that ends at
// 3000+tail, and its history.
func before(t *testing.T, tail int) (*Buffer, *History) {
	t.Helper()
	b := New(time.Hour, 1<<20)
	b.Prebuffer(time.Hour)
	now := time.Now().Add(-9 * time.Second)
	b.now = func() time.Time { return now }
	for i := 1000; i < 3000+tail; i++ {
		if i%1000 == 0 {
			now = now.Add(2 * time.Second)
		}
		b.Append(pkt(i), i%1000 == 0)
	}
	h := b.History()
	if h == nil {
		t.Fatal("no history")
	}
	return b, h
}

func carry(t *testing.T, h *History) *Past {
	t.Helper()
	var w bytes.Buffer
	if err := h.Send(&w); err != nil {
		t.Fatal(err)
	}
	p, err := ReadPast(&w, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestPast: a buffer that goes on where another one ended serves new readers
// as that one did, whatever came first, and the ones that go on with its
// first packet do not wait.
func TestPast(t *testing.T) {
	for _, tail := range []int{1, 24, 255, 256, 700} {
		old, h := before(t, tail)
		b := New(time.Hour, 1<<20)
		b.Prebuffer(time.Hour)
		b.KeepFirst(5 * time.Second)
		b.AwaitPast()
		if _, ok := b.NewFirstReader(); ok {
			t.Fatal("a first reader without output")
		}
		end := 3000 + tail
		for i := end; i < end+50; i++ {
			b.Append(pkt(i), i == end+40)
		}
		first, ok := b.NewFirstReader()
		if !ok {
			t.Fatal("no first reader")
		}
		if _, ok := b.NewEarlyReader(); ok || b.HasStart() {
			t.Fatal("a new reader did not wait for the past")
		}
		wait := b.Wait()
		old.Close() // the history stays
		p := carry(t, h)
		h.Close()
		b.Prepend(p)
		select {
		case <-wait:
		default:
			t.Fatal("those who wait were not woken")
		}
		counted(t, rest(t, first), end, end+50)
		again, _ := b.NewFirstReader()
		counted(t, rest(t, again), end, end+50)
		newest, _ := b.NewReader()
		counted(t, rest(t, newest), end+40, end+50)
		early, _ := b.NewEarlyReader()
		counted(t, rest(t, early), 3000, end+50)
		behind, _ := b.NewReaderBehind(7 * time.Second) // the start points kept their age
		counted(t, rest(t, behind), 1000, end+50)
		b.Close()
	}
}

// TestPastHistoryOutlivesItsPages: what the buffer drops or gets meanwhile
// changes nothing in the history, and its pages go back once.
func TestPastHistoryOutlivesItsPages(t *testing.T) {
	b, h := before(t, 10)
	b.Prebuffer(0)
	b.window = 0
	if b.History() != nil {
		t.Fatal("two histories at once")
	}
	for i := 3010; i < 9000; i++ {
		b.Append(pkt(i), i%1000 == 0)
	}
	n := New(time.Hour, 1<<20)
	n.Prebuffer(time.Hour)
	n.AwaitPast()
	n.Prepend(carry(t, h))
	r, _ := n.NewReaderBehind(time.Hour)
	counted(t, rest(t, r), 1000, 3010)
	h.Close()
	h.Close()
	if b.pinned != 0 {
		t.Fatal("still pinned")
	}
	r, _ = b.NewReader()
	counted(t, rest(t, r), 8000, 9000)
	if b.History() == nil {
		t.Fatal("no second history")
	}
}

// TestPastMissing: without a past, with one that comes too late and with a
// broken one the buffer works as ever.
func TestPastMissing(t *testing.T) {
	var none *History
	if p := carry(t, none); p != nil {
		t.Fatal("a past of nothing")
	}
	b := New(0, 1<<20)
	b.AwaitPast()
	b.Append(pkt(0), true)
	b.Prepend(nil)
	r, ok := b.NewReader()
	if !ok {
		t.Fatal("still waits")
	}
	counted(t, rest(t, r), 0, 1)

	_, h := before(t, 10)
	b = New(0, 1<<20) // nothing keeps its first packets
	b.AwaitPast()
	for i := range 3000 {
		b.Append(pkt(i), i%1000 == 0)
	}
	b.Prepend(carry(t, h))
	b.Prepend(carry(t, h)) // and once more
	r, _ = b.NewEarlyReader()
	counted(t, rest(t, r), 2000, 3000)

	var w bytes.Buffer
	_ = h.Send(&w)
	all := w.Bytes()
	if _, err := ReadPast(bytes.NewReader(all[:len(all)-1]), 1<<30); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("cut off: %v", err)
	}
	if _, err := ReadPast(bytes.NewReader(all), 100<<10); err == nil {
		t.Fatal("larger than allowed")
	}
}
