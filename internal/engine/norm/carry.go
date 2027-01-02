package norm

import (
	"maps"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Timeline is the part of a normalizer's state that keeps its output
// continuous: the last output timestamps, continuity counters and the PMT
// with its version. An agent upgrade hands it to the new process, whose
// first session is then joined to it like any later session (timestamps
// and continuity counters go on, the PMT version stays).
type Timeline struct {
	PMT        ts.PMT           `json:"pmt"`
	PMTVersion uint8            `json:"pmt_version"`
	CC         map[uint16]uint8 `json:"cc"`
	PIDLast    map[uint16]int64 `json:"pid_last"`
	LastDTS    int64            `json:"last_dts"`
	LastPTS    int64            `json:"last_pts"`
	HavePTS    bool             `json:"have_pts"`
	LastPCR    int64            `json:"last_pcr"`
	HavePCR    bool             `json:"have_pcr"`
	LastStart  int64            `json:"last_start"`
	HaveStart  bool             `json:"have_start"`
}

// Timeline returns the output timeline; ok is false before anything was
// output.
func (n *Normalizer) Timeline() (t Timeline, ok bool) {
	if !n.haveOut || !n.haveDTS {
		return Timeline{}, false
	}
	t = Timeline{PMT: n.pmt, PMTVersion: n.pmtVersion, CC: map[uint16]uint8{}, PIDLast: map[uint16]int64{},
		LastDTS: n.lastDTS, LastPTS: n.lastPTS, HavePTS: n.havePTS, LastPCR: n.lastPCR, HavePCR: n.havePCR,
		LastStart: n.lastStart, HaveStart: n.haveStart}
	for k, v := range n.cc {
		t.CC[k] = v
	}
	for k, v := range n.pidLast {
		t.PIDLast[k] = v
	}
	return t, true
}

// Continue makes a new normalizer go on from t: call it before the first
// Write. Its first session counts as a joint.
func (n *Normalizer) Continue(t Timeline) {
	var pkt [ts.PacketSize]byte
	if !ts.BuildPMT(pkt[:], OutPMTPID, t.PMT, 0, 0) {
		return // not a PMT this normalizer made
	}
	n.outPMT, n.pmt, n.pmtVersion, n.haveOut = append([]byte(nil), pkt[:]...), t.PMT, t.PMTVersion&0x1F, true
	for k, v := range t.CC {
		n.cc[k] = v & 0x0F
	}
	for k, v := range t.PIDLast {
		n.pidLast[k] = v
	}
	n.lastDTS, n.haveDTS = t.LastDTS, true
	n.lastPTS, n.havePTS = t.LastPTS, t.HavePTS
	n.lastPCR, n.havePCR = t.LastPCR, t.HavePCR
	n.lastStart, n.haveStart = t.LastStart, t.HaveStart
}

// Session is where a normalizer stands inside a source session: with it and
// the Timeline a new normalizer goes on with the session's very next packet,
// without a joint and without waiting for a keyframe. A section of the
// program tables that was cut in two is not part of it: the next one comes
// soon, and until then the tables in force stay.
type Session struct {
	PMTPID    uint16            `json:"pmt_pid"`
	PMT       ts.PMT            `json:"pmt"` // the source's
	PIDMap    map[uint16]uint16 `json:"pid_map"`
	KeyPID    uint16            `json:"key_pid"`
	KeyType   uint8             `json:"key_type"`
	Deciding  bool              `json:"deciding,omitempty"`
	Held      []byte            `json:"held,omitempty"`
	ES        []byte            `json:"es,omitempty"`
	LastPCRIn int64             `json:"last_pcr_in"`
	HavePCRIn bool              `json:"have_pcr_in"`
	Offset    int64             `json:"offset"`
	PIDStep   map[uint16]int64  `json:"pid_step,omitempty"`
	Skipping  map[uint16]bool   `json:"skipping,omitempty"`
	Passed    map[uint16]bool   `json:"passed,omitempty"`
	JoinedAt  int64             `json:"joined_at"`
	Joined    bool              `json:"joined"`
	RawLast   int64             `json:"raw_last"`
	HaveRaw   bool              `json:"have_raw"`
	SincePSI  int               `json:"since_psi"`
}

// Session returns where the normalizer stands; ok is false while the session
// has no output yet (the next process then joins it as usual).
func (n *Normalizer) Session() (s Session, ok bool) {
	if _, out := n.Timeline(); !out || !n.started || !n.havePMT {
		return Session{}, false
	}
	s = Session{PMTPID: n.pmtPID, PMT: n.srcPMT, PIDMap: maps.Clone(n.pidMap), KeyPID: n.keyPID, KeyType: n.keyType,
		Deciding: n.deciding, LastPCRIn: n.lastPCRIn, HavePCRIn: n.havePCRIn, Offset: n.offset,
		PIDStep: maps.Clone(n.pidStep), Skipping: maps.Clone(n.skipping), Passed: maps.Clone(n.passed),
		JoinedAt: n.joinedAt, Joined: n.joined, RawLast: n.rawLast, HaveRaw: n.haveRaw, SincePSI: n.sincePSI}
	for i := range n.nheld {
		s.Held = append(s.Held, n.held[i][:]...)
	}
	if n.deciding {
		s.ES = append(s.ES, n.es...)
	}
	return s, true
}

// Within makes a normalizer that was given the Timeline (Continue) go on
// inside session s: call it instead of NewSession.
func (n *Normalizer) Within(s Session) {
	n.pmtPID, n.srcPMT, n.havePMT = s.PMTPID, s.PMT, true
	n.pidMap = s.PIDMap
	n.keyPID, n.keyType = s.KeyPID, s.KeyType
	n.started, n.deciding = true, s.Deciding
	n.nheld = 0
	for b := s.Held; len(b) >= ts.PacketSize && n.nheld < len(n.held)-1; b = b[ts.PacketSize:] {
		n.nheld += min(1, copy(n.held[n.nheld][:], b))
	}
	n.es = append(n.es[:0], s.ES...)
	n.lastPCRIn, n.havePCRIn, n.offset = s.LastPCRIn, s.HavePCRIn, s.Offset
	copyInto(n.pidStep, s.PIDStep)
	copyInto(n.skipping, s.Skipping)
	copyInto(n.passed, s.Passed)
	n.joinedAt, n.joined, n.rawLast, n.haveRaw = s.JoinedAt, s.Joined, s.RawLast, s.HaveRaw
	n.sincePSI = s.SincePSI
	n.stats.Sessions++
}

func copyInto[V any](to, from map[uint16]V) {
	for k, v := range from {
		to[k] = v
	}
}
