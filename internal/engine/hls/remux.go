package hls

import (
	"bytes"
	"errors"
	"io"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Picture is one encoded picture of a lower quality: an access unit of H.264
// with its timestamps on the channel's own timeline.
type Picture struct {
	PTS, DTS int64
	Key      bool
	Data     []byte
}

// Remuxer writes the segments of a lower quality: the channel's own segment
// with its pictures replaced. Everything else, the sound above all, is the
// same packets with the same timestamps, so a player that changes between the
// qualities hears the same sound go on.
type Remuxer struct {
	m *muxer // for the picture's PID; its counter goes on from segment to segment
}

// NewRemuxer returns a remuxer for one lower quality.
func NewRemuxer() *Remuxer { return &Remuxer{m: newMuxer()} }

var errNoPicture = errors.New("hls: the segment has no picture stream")

// Tables writes a program table with the picture stream pid of type typ alone:
// what a conversion of the picture needs to be told.
func Tables(pid uint16, typ uint8) []byte {
	b := make([]byte, 2*ts.PacketSize)
	ts.BuildPAT(b, 1, tablesPID, 0, 0)
	ts.BuildPMT(b[ts.PacketSize:], tablesPID, ts.PMT{Program: 1, PCRPID: ts.PIDNull, Streams: []ts.Stream{{Type: typ, PID: pid}}}, 0, 0)
	return b
}

const tablesPID = 0x1000

// h264Type is H.264's stream type in a PMT.
const h264Type = 0x1B

// Segment writes to w the channel's segment seg with pics, in decoding order,
// in the place of its pictures.
func (x *Remuxer) Segment(w io.Writer, seg []byte, pics []Picture) error {
	var (
		pmtPID uint16
		patSec ts.Section
		pmtSec ts.Section
		vid    uint16
		known  bool
		out    = bytes.NewBuffer(make([]byte, 0, len(seg)/2))
		drop   = map[uint16]bool{} // further picture streams
	)
	x.m.w, x.m.err = out, nil
	due := func(dts int64, all bool) {
		for len(pics) > 0 && (all || ts.Diff(pics[0].DTS, dts) <= 0) {
			p := pics[0]
			pics = pics[1:]
			x.m.pes(vid, 0xE0, p.PTS, p.DTS, -1, p.Key, p.Data)
		}
	}
	for ; len(seg) >= ts.PacketSize; seg = seg[ts.PacketSize:] {
		p := seg[:ts.PacketSize]
		pid := ts.PID(p)
		switch {
		case pid == ts.PIDPAT:
			if sec, ok := patSec.Write(p); ok {
				if _, n, ok := ts.ParsePAT(sec); ok {
					pmtPID = n
				}
			}
			out.Write(p)
		case pmtPID != 0 && pid == pmtPID:
			sec, ok := pmtSec.Write(p)
			if !ok {
				continue
			}
			m, ok := ts.ParsePMT(sec)
			if !ok {
				continue
			}
			streams := m.Streams[:0]
			known = false
			for _, s := range m.Streams {
				if ts.IsVideo(s.Type) {
					if known {
						drop[s.PID] = true
						continue
					}
					// its descriptors are those of the channel's own picture
					vid, known, s.Type, s.Info = s.PID, true, h264Type, nil
				}
				streams = append(streams, s)
			}
			if !known {
				return errNoPicture
			}
			m.Streams = streams
			var q [ts.PacketSize]byte
			if !ts.BuildPMT(q[:], pmtPID, m, sec[5]>>1&0x1F, ts.CC(p)) {
				return errors.New("hls: the program table does not fit")
			}
			out.Write(q[:])
		case !known:
			return errNoPicture // the tables come first in every segment
		case pid == vid:
			if ts.PUSI(p) {
				if _, dts, ok := ts.PESTimes(p); ok {
					due(dts, false)
				}
			}
			if pcr, ok := ts.PCR(p); ok {
				x.m.pcrOnly(vid, pcr)
			}
		case drop[pid]:
		default:
			out.Write(p)
		}
	}
	if !known {
		return errNoPicture
	}
	due(0, true)
	if x.m.err != nil {
		return x.m.err
	}
	_, err := w.Write(out.Bytes())
	return err
}
