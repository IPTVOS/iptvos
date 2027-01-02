package buffer

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// After an update of the agent a channel goes on in another process, with an
// empty buffer: a viewer who comes then would wait for the next keyframe,
// where the buffer before the update had the last ones. So the new buffer
// gets what the old one held: History on the old side, Past on the new one.
// The output does not wait for it. The new buffer begins with the first
// packet after the update, and the past is put before that one when it is
// here (AwaitPast, Prepend).

// firstPacket is the sequence number a buffer that awaits its past begins
// with: a page's first packet, with room for any past before it.
const firstPacket = 1 << 40

// pastStart is a start point of the past.
type pastStart struct {
	Packet int64         `json:"packet"` // counted from the past's first one
	Age    time.Duration `json:"age"`
	Joint  bool          `json:"joint,omitempty"`
}

type pastHead struct {
	Packets int64       `json:"packets"`
	Starts  []pastStart `json:"starts,omitempty"`
}

const maxPastHead = 1 << 20

var errPast = errors.New("buffer: not a buffer's past")

// History is what a buffer holds at one moment from its oldest start point
// on. It stays readable when the buffer goes on or is closed.
type History struct {
	b     *Buffer
	pages []*[]byte
	page  int64 // the number of pages[0]
	from  int64
	to    int64
	at    []start
}

// History returns what the buffer holds; nil: no start point, or another
// History is not closed yet. Close it: its memory is the pages' own.
func (b *Buffer) History() *History {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.pinned != 0 || len(b.starts) == 0 {
		return nil
	}
	h := &History{b: b, from: b.starts[0].seq, to: b.next, at: append([]start(nil), b.starts...)}
	h.page = h.from / PagePackets
	h.pages = append(h.pages, b.pages[h.page-b.basePage:]...)
	b.pinned = h.page + int64(len(h.pages))
	return h
}

// Close gives the memory back.
func (h *History) Close() {
	if h == nil || h.pages == nil {
		return
	}
	b := h.b
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, p := range h.pages {
		if b.closed || h.page+int64(i) < b.basePage { // the buffer let go of it meanwhile
			pagePool.Put(p)
		}
	}
	h.pages, b.pinned = nil, 0
}

// release gives a page back that the buffer no longer needs, unless a
// History does.
func (b *Buffer) release(p *[]byte, page int64) {
	if page >= b.pinned {
		pagePool.Put(p)
	}
}

// Send writes the history for ReadPast; h may be nil: there is none.
func (h *History) Send(w io.Writer) error {
	var head pastHead
	if h != nil {
		now := h.b.now()
		head.Packets = h.to - h.from
		for _, s := range h.at {
			head.Starts = append(head.Starts, pastStart{Packet: s.seq - h.from, Age: now.Sub(s.at), Joint: s.joint})
		}
	}
	js, err := json.Marshal(head)
	if err != nil {
		return err
	}
	out := net.Buffers{binary.BigEndian.AppendUint32(nil, uint32(len(js))), js}
	for seq := h.start(); head.Packets > 0 && seq < h.to; {
		page := *h.pages[seq/PagePackets-h.page]
		end := min(h.to, (seq/PagePackets+1)*PagePackets)
		out = append(out, page[seq%PagePackets*ts.PacketSize:][:(end-seq)*ts.PacketSize])
		seq = end
	}
	_, err = out.WriteTo(w)
	return err
}

func (h *History) start() int64 {
	if h == nil {
		return 0
	}
	return h.from
}

// Past is what History.Send wrote, in pages of its own.
type Past struct {
	pages []*[]byte
	head  pastHead
	at    time.Time
}

// ReadPast reads it; nil: there was none. More than maxBytes is refused.
func ReadPast(r io.Reader, maxBytes int64) (*Past, error) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > maxPastHead {
		return nil, errPast
	}
	js := make([]byte, size)
	if _, err := io.ReadFull(r, js); err != nil {
		return nil, err
	}
	p := &Past{at: time.Now()}
	if json.Unmarshal(js, &p.head) != nil || p.head.Packets < 0 || p.head.Packets > maxBytes/ts.PacketSize {
		return nil, errPast
	}
	last := int64(-1)
	for _, s := range p.head.Starts {
		if s.Packet <= last || s.Packet >= p.head.Packets {
			return nil, errPast
		}
		last = s.Packet
	}
	if p.head.Packets == 0 || last < 0 {
		return nil, nil
	}
	// its last packet is the last one of a page: the buffer begins with the next
	skip := (PagePackets - p.head.Packets%PagePackets) % PagePackets * ts.PacketSize
	for left := p.head.Packets * ts.PacketSize; left > 0; skip = 0 {
		page := pagePool.Get().(*[]byte)
		p.pages = append(p.pages, page)
		if _, err := io.ReadFull(r, (*page)[skip:]); err != nil {
			p.Drop()
			return nil, err
		}
		left -= pageBytes - skip
	}
	return p, nil
}

// Drop gives up a past that no buffer takes (p may be nil).
func (p *Past) Drop() {
	if p == nil {
		return
	}
	for _, page := range p.pages {
		pagePool.Put(page)
	}
	p.pages = nil
}

// AwaitPast tells the buffer that its past is on its way: until Prepend a new
// viewer waits for it, and only those who go on with the first packet
// (NewFirstReader) do not. Call it before the first Append, with KeepFirst.
func (b *Buffer) AwaitPast() {
	b.mu.Lock()
	b.base, b.first, b.next, b.woken = firstPacket, firstPacket, firstPacket, firstPacket
	b.basePage = firstPacket / PagePackets
	b.awaits = true
	b.mu.Unlock()
}

// Prepend puts p before the buffer's first packet; nil: there is none. The
// buffer owns p from then on. A buffer whose first packet is gone already
// goes on without it.
func (b *Buffer) Prepend(p *Past) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.awaits {
		p.Drop()
		return
	}
	b.awaits = false
	if p == nil || b.closed || b.first != b.base {
		p.Drop()
		if !b.closed {
			b.wake()
		}
		return
	}
	first := b.base - p.head.Packets
	starts := make([]start, 0, len(p.head.Starts)+len(b.starts)+1)
	for _, s := range p.head.Starts {
		starts = append(starts, start{seq: first + s.Packet, at: p.at.Add(-s.Age), joint: s.Joint})
	}
	b.starts = append(starts, b.starts...)
	b.pages = append(p.pages, b.pages...)
	b.basePage -= int64(len(p.pages))
	b.first, p.pages = first, nil
	b.evict()
	b.wake()
}
