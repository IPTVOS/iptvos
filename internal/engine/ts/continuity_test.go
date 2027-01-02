package ts

import (
	"bytes"
	"testing"
)

// A test program: a picture whose PES packets have no length, a sound whose
// PES packets have one, a data stream the program map names and a PID it
// does not name. 25 frames make a second.
const (
	tPMT   = 0x1000
	tVideo = 0x100
	tAudio = 0x101
	tData  = 0x102
	tOther = 0x103
)

type tmux struct {
	out   []byte
	cc    map[uint16]uint8
	pids  map[uint16]uint16 // a joint may move the streams to other PIDs
	frame int
	// quirks
	stuck   map[uint16]bool // the PID's counter never moves
	skipPES map[uint16]bool // it skips one at every PES start
	skipIn  map[uint16]bool // it skips one inside every PES
	afCount bool            // packets without payload count on (the picture's)
	// real damage: what to leave out of the frame being written
	lose func(pid uint16, start bool, k int) bool
}

func newMux() *tmux {
	return &tmux{cc: map[uint16]uint8{}, pids: map[uint16]uint16{}, stuck: map[uint16]bool{}, skipPES: map[uint16]bool{}, skipIn: map[uint16]bool{}}
}

func (m *tmux) pid(p uint16) uint16 {
	if q, ok := m.pids[p]; ok {
		return q
	}
	return p
}

// pkt writes one packet of a stream; payload nil: without payload.
func (m *tmux) pkt(pid uint16, start bool, payload []byte, flags byte, k int) {
	p := make([]byte, PacketSize)
	real := m.pid(pid)
	p[0], p[1], p[2] = SyncByte, byte(real>>8)&0x1F, byte(real)
	if start {
		p[1] |= 0x40
	}
	cc := m.cc[pid]
	switch {
	case payload == nil:
		if m.afCount && pid == tVideo {
			cc = (cc + 1) & 0x0F
			m.cc[pid] = cc
		}
		p[3] = 0x20 | cc
		p[4] = PacketSize - 5
		p[5] = flags
		for i := 6; i < PacketSize; i++ {
			p[i] = 0xFF
		}
	default:
		if !m.stuck[pid] {
			cc = (cc + 1) & 0x0F
		}
		m.cc[pid] = cc
		stuff := PacketSize - 4 - len(payload)
		switch {
		case stuff == 0 && flags == 0:
			p[3] = 0x10 | cc
			copy(p[4:], payload)
		default:
			if stuff < 2 {
				panic("payload leaves no room for the adaptation field")
			}
			p[3] = 0x30 | cc
			p[4] = byte(stuff - 1)
			p[5] = flags
			for i := 6; i < 4+stuff; i++ {
				p[i] = 0xFF
			}
			copy(p[4+stuff:], payload)
		}
	}
	if m.lose != nil && m.lose(pid, start, k) {
		return
	}
	m.out = append(m.out, p...)
}

// pes writes a PES packet of n payload bytes over as many packets as it
// takes.
func (m *tmux) pes(pid uint16, sid byte, n int, withLen bool, flags byte) {
	b := make([]byte, 9+n)
	b[2], b[3], b[6] = 1, sid, 0x80
	if withLen {
		b[4], b[5] = byte((3+n)>>8), byte(3+n)
	}
	for i := 9; i < len(b); i++ {
		b[i] = byte(i%0x40) + 1
	}
	if m.skipPES[pid] {
		m.cc[pid]++
	}
	for k := 0; len(b) > 0; k++ {
		n := min(len(b), PacketSize-4)
		f := byte(0)
		if k == 0 {
			f = flags
			if f != 0 {
				n = min(n, PacketSize-6)
			}
		}
		if n < PacketSize-4 && n > PacketSize-6 {
			n = PacketSize - 6
		}
		if k == 1 && m.skipIn[pid] {
			m.cc[pid]++
		}
		m.pkt(pid, k == 0, b[:n], f, k)
		b = b[n:]
	}
}

func (m *tmux) tables() {
	p := make([]byte, 2*PacketSize)
	m.cc[PIDPAT] = (m.cc[PIDPAT] + 1) & 0x0F
	m.cc[tPMT] = (m.cc[tPMT] + 1) & 0x0F
	BuildPAT(p, 1, tPMT, 0, m.cc[PIDPAT])
	BuildPMT(p[PacketSize:], tPMT, PMT{Program: 1, PCRPID: m.pid(tVideo), Streams: []Stream{
		{Type: 0x1B, PID: m.pid(tVideo)}, {Type: 0x0F, PID: m.pid(tAudio)}, {Type: 0x06, PID: m.pid(tData), Info: []byte{0x56, 0}},
	}}, 0, m.cc[tPMT])
	m.out = append(m.out, p...)
}

// frames writes n frames: tables every tenth, a picture (a key frame every
// 25th), two sound packets, data, and the PID nobody named.
func (m *tmux) frames(n int) {
	for range n {
		if m.frame%10 == 0 {
			m.tables()
		}
		flags := byte(0)
		if m.frame%25 == 0 {
			flags = 0x40
		}
		m.pes(tVideo, 0xE0, 3000, false, flags)
		m.pkt(tVideo, false, nil, 0, -1)
		m.pes(tAudio, 0xC0, 400, true, 0)
		m.pes(tAudio, 0xC0, 400, true, 0)
		m.pes(tData, 0xBD, 150, true, 0)
		m.pkt(tOther, false, bytes.Repeat([]byte{1}, PacketSize-4), 0, 0)
		m.frame++
	}
}

func faultsOf(t *testing.T, in []byte) Faults {
	t.Helper()
	var a Aligner
	if got := feed(&a, in, 64<<10, 64<<10); !bytes.Equal(got, in) {
		t.Fatalf("%d bytes out, want all %d", len(got), len(in))
	}
	return a.Faults
}

// Counters that are wrong and harm nobody are no damage, whatever the rule
// they follow.
func TestContinuityQuirksAreNoDamage(t *testing.T) {
	const minute = 60 * 25
	for name, quirk := range map[string]func(m *tmux){
		"a clean stream":                           func(*tmux) {},
		"a data PID whose counter never moves":     func(m *tmux) { m.stuck[tData] = true },
		"an unnamed PID whose counter never moves": func(m *tmux) { m.stuck[tOther] = true },
		"a data PID that skips":                    func(m *tmux) { m.skipPES[tData], m.skipIn[tData] = true, true },
		"a picture whose counter never moves":      func(m *tmux) { m.stuck[tVideo] = true },
		"a sound whose counter never moves":        func(m *tmux) { m.stuck[tAudio] = true },
		"packets without payload that count on":    func(m *tmux) { m.afCount = true },
		"a picture that skips at every PES":        func(m *tmux) { m.skipPES[tVideo] = true },
		"a picture that skips inside every PES":    func(m *tmux) { m.skipIn[tVideo] = true },
		"a sound that skips at every PES":          func(m *tmux) { m.skipPES[tAudio] = true },
		"a sound that skips inside every PES":      func(m *tmux) { m.skipIn[tAudio] = true },
		"every counter wrong at once":              func(m *tmux) { m.skipIn[tVideo], m.skipPES[tAudio], m.stuck[tData], m.afCount = true, true, true, true },
	} {
		m := newMux()
		quirk(m)
		m.frames(minute)
		if f := faultsOf(t, m.out); f != (Faults{}) {
			t.Errorf("%s: %+v", name, f)
		}
	}
	// every packet three times
	m := newMux()
	m.frames(minute / 4)
	var thrice []byte
	for i := 0; i < len(m.out); i += PacketSize {
		for range 3 {
			thrice = append(thrice, m.out[i:i+PacketSize]...)
		}
	}
	if f := faultsOf(t, thrice); f != (Faults{}) {
		t.Errorf("every packet three times: %+v", f)
	}
}

// A stream that is put together anew every ten seconds: the counters begin
// again, on the same PIDs or on others, announced or not.
func TestContinuityRestartsAreNoDamage(t *testing.T) {
	for name, joint := range map[string]func(m *tmux, i int){
		"the same PIDs, not announced": func(m *tmux, i int) {
			for pid := range m.cc {
				m.cc[pid] = uint8(7 * i)
			}
			m.cc[PIDPAT] += 5 // (never the counter that would have come anyway)
		},
		"other PIDs": func(m *tmux, i int) {
			for _, pid := range []uint16{tVideo, tAudio, tData} {
				m.pids[pid] = pid + uint16(0x10*i)
				m.cc[pid] = 0
			}
		},
		"announced": func(m *tmux, i int) {
			for _, pid := range []uint16{tVideo, tAudio, tData} {
				m.cc[pid] += 9
				m.pkt(pid, false, nil, 0x80, -1)
			}
		},
	} {
		m := newMux()
		for i := range 12 {
			if i > 0 {
				joint(m, i)
				m.frame = 0 // the tables come first
			}
			m.frames(250)
		}
		if f := faultsOf(t, m.out); f != (Faults{}) {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

// What is really missing is counted: in a sound's PES by its length, which
// is the proof; in a picture by the counter, once its PID has shown that its
// counter can be believed.
func TestContinuityCountsRealLoss(t *testing.T) {
	// one packet of the picture every ten seconds, for two minutes
	m := newMux()
	m.lose = func(pid uint16, _ bool, k int) bool { return pid == tVideo && k == 7 && m.frame%250 == 125 }
	m.frames(120 * 25)
	if f := faultsOf(t, m.out); f != (Faults{Lost: 12}) {
		t.Errorf("a packet of the picture every ten seconds: %+v, want 12 gaps and nothing proven", f)
	}
	// the middle of a sound's PES
	m = newMux()
	m.lose = func(pid uint16, _ bool, k int) bool { return pid == tAudio && k == 1 && m.frame%250 == 125 }
	m.frames(60 * 25)
	if f := faultsOf(t, m.out); f != (Faults{Lost: 12, Broken: 12}) {
		t.Errorf("the middle of a sound's PES (two a frame): %+v, want 12 gaps, each proven", f)
	}
	// the start of a sound's PES
	m = newMux()
	m.lose = func(pid uint16, start bool, _ int) bool { return pid == tAudio && start && m.frame%250 == 125 }
	m.frames(60 * 25)
	if f := faultsOf(t, m.out); f.Lost < 6 || f.Broken < 6 {
		t.Errorf("the start of a sound's PES: %+v, want at least 6 gaps, proven", f)
	}
	// a burst over everything: half a second every ten. (One that happens
	// to take whole PES packets only cannot be proven.)
	m = newMux()
	m.lose = func(pid uint16, _ bool, k int) bool {
		f := m.frame % 250
		return f >= 125 && f < 137 || f == 124 && pid == tAudio && k > 0 // (it begins inside a PES)
	}
	m.frames(60 * 25)
	if f := faultsOf(t, m.out); f.Lost < 6 || f.Broken == 0 {
		t.Errorf("bursts: %+v", f)
	}
	// a source marks a packet broken; an announced jump and a repeat are none
	m = newMux()
	m.frames(30)
	at := len(m.out)
	m.frames(30)
	m.out[at+3*PacketSize+1] |= 0x80
	if f := faultsOf(t, m.out); f.Flagged != 1 {
		t.Errorf("a packet marked broken: %+v", f)
	}
}

// Without a program map nothing is known about the PIDs, and nothing is
// counted by their counters.
func TestContinuityNeedsTheProgramMap(t *testing.T) {
	in := stream(300)
	in = append(in[:100*PacketSize], in[101*PacketSize:]...)
	if f := faultsOf(t, in); f != (Faults{}) {
		t.Fatalf("%+v", f)
	}
}

// A new stream (an HLS segment) starts its counters again; what was found
// out about a PID stays.
func TestContinuityAcrossReset(t *testing.T) {
	var a Aligner
	for i := range 40 {
		m := newMux()
		for pid := range map[uint16]bool{tVideo: true, tAudio: true} {
			m.cc[pid] = uint8(3 * i)
		}
		m.skipPES[tVideo] = true
		m.frames(50)
		a.Reset()
		feed(&a, m.out, 64<<10, 64<<10)
	}
	if a.Faults != (Faults{}) {
		t.Fatalf("%+v", a.Faults)
	}
}
