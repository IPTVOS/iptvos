package tstest

import (
	"bufio"
	"io"
	"os"
	"strconv"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// EncoderEnv makes a test's own binary stand for an FFmpeg that converts a
// picture to H.264 (Encoder): a script sets it and runs the binary. Its value
// is how many keyframes the "FFmpeg" makes before it leaves one out; 0: all.
const EncoderEnv = "IPTVOS_TEST_ENCODER"

// Encoder is called first thing by a test binary that is to be such a program.
// It does not return if it is run as one.
func Encoder() {
	v, on := os.LookupEnv(EncoderEnv)
	if !on {
		return
	}
	n, _ := strconv.Atoi(v)
	encode(os.Stdin, os.Stdout, n)
	os.Exit(0)
}

// encode writes an H.264 picture for each one of the first program's picture
// stream, at the same time and a keyframe where it has one.
func encode(r io.Reader, w io.Writer, leaveOut int) {
	var (
		in       = bufio.NewReaderSize(r, 64*ts.PacketSize)
		pat, pmt ts.Section
		pmtPID   uint16
		vid      uint16
		typ      uint8
		out      = &Gen{FrameSize: 300, KeySize: 1000}
		pts, dts int64
		es       []byte
		keys     int
		p        = make([]byte, ts.PacketSize)
	)
	out.defaults()
	picture := func() {
		if es == nil {
			return
		}
		_, key := ts.KeyStart(typ, es)
		if key {
			if keys++; leaveOut > 0 && keys%(leaveOut+1) == 0 {
				key = false
			}
		}
		_, _ = w.Write(out.packetize(0x100, pes(0xE0, pts, dts, true, out.accessUnit(key)), -1))
		es = nil
	}
	for {
		if _, err := io.ReadFull(in, p); err != nil {
			picture()
			return
		}
		switch pid := ts.PID(p); {
		case pid == ts.PIDPAT:
			if sec, ok := pat.Write(p); ok {
				if _, n, ok := ts.ParsePAT(sec); ok {
					pmtPID = n
				}
			}
		case pmtPID != 0 && pid == pmtPID:
			if sec, ok := pmt.Write(p); ok {
				if m, ok := ts.ParsePMT(sec); ok && len(m.Streams) > 0 {
					vid, typ = m.Streams[0].PID, m.Streams[0].Type
				}
			}
		case vid != 0 && pid == vid:
			if ts.PUSI(p) {
				picture()
				if a, b, ok := ts.PESTimes(p); ok {
					pts, dts, es = a, b, append([]byte{}, ts.PESData(p)...)
				}
			} else if es != nil {
				es = append(es, ts.Payload(p)...)
			}
		}
	}
}
