package norm

import "github.com/IPTVOS/iptvos/internal/engine/ts"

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
