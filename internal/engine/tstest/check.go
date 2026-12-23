package tstest

import (
	"fmt"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Report is what Check found in an output stream.
type Report struct {
	Packets   int
	PIDs      map[uint16]int
	Keyframes int // PES starts on the video PID whose access unit is a keyframe
	FirstDTS  int64
	LastDTS   int64
	DTS       []int64 // video DTS in order
	PCR       []int64
	PMTVers   []uint8
}

// Check walks an output stream and returns an error at the first broken
// rule: sync bytes, continuity counters, video DTS and PCR going back.
func Check(b []byte, videoPID uint16, videoType uint8) (Report, error) {
	r := Report{PIDs: map[uint16]int{}, FirstDTS: -1}
	cc := map[uint16]int{}
	last := map[uint16]int64{}
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		p := b[i : i+ts.PacketSize]
		if p[0] != ts.SyncByte {
			return r, fmt.Errorf("packet %d: no sync byte", r.Packets)
		}
		pid := ts.PID(p)
		r.PIDs[pid]++
		if ts.HasPayload(p) {
			if last, ok := cc[pid]; ok && int(ts.CC(p)) != (last+1)&0x0F {
				return r, fmt.Errorf("packet %d pid %#x: cc %d after %d", r.Packets, pid, ts.CC(p), last)
			}
			cc[pid] = int(ts.CC(p))
		}
		if pid == 0x1000 && ts.PUSI(p) {
			pay := ts.Payload(p)
			r.PMTVers = append(r.PMTVers, pay[1+int(pay[0])+5]>>1&0x1F)
		}
		if pcr, ok := ts.PCR(p); ok {
			if n := len(r.PCR); n > 0 && ts.Diff(pcr, r.PCR[n-1]) < 0 {
				return r, fmt.Errorf("packet %d: PCR %d after %d", r.Packets, pcr, r.PCR[n-1])
			}
			r.PCR = append(r.PCR, pcr)
		}
		if ts.PUSI(p) && pid != ts.PIDPAT && pid != 0x1000 {
			if _, dts, ok := ts.PESTimes(p); ok {
				if l, seen := last[pid]; seen && ts.Diff(dts, l) <= 0 {
					return r, fmt.Errorf("packet %d pid %#x: DTS %d after %d", r.Packets, pid, dts, l)
				}
				last[pid] = dts
			}
		}
		if pid == videoPID && ts.PUSI(p) {
			if _, dts, ok := ts.PESTimes(p); ok {
				if n := len(r.DTS); n > 0 && ts.Diff(dts, r.DTS[n-1]) <= 0 {
					return r, fmt.Errorf("packet %d: DTS %d after %d", r.Packets, dts, r.DTS[n-1])
				}
				if r.FirstDTS < 0 {
					r.FirstDTS = dts
				}
				r.LastDTS = dts
				r.DTS = append(r.DTS, dts)
			}
			if _, key := ts.KeyStart(videoType, ts.PESData(p)); key {
				r.Keyframes++
			}
		}
		r.Packets++
	}
	return r, nil
}
