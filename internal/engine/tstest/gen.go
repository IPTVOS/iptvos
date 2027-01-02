// Package tstest generates synthetic MPEG-TS for the stream engine's tests:
// a test pattern of fake H.264 access units and audio frames with real
// timestamps, PCR, PAT and PMT. No real channel or media is involved.
package tstest

import (
	"net/http"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Gen produces one program with a video and an audio stream.
type Gen struct {
	PMTPID     uint16
	VideoPID   uint16
	AudioPID   uint16
	VideoType  uint8 // 0x1B H.264 (default) or 0x24 HEVC
	FPS        int   // default 25
	GOP        int   // frames per GOP, default 25
	Base       int64 // first DTS (90 kHz)
	KeySize    int   // bytes of a keyframe, default 3000
	FrameSize  int   // bytes of other frames, default 800
	PMTVersion uint8
	AudioSkew  int64  // added to the audio timestamps (negative: audio muxed ahead)
	PreKey     int    // bytes of a filler NAL before the IDR slice (the keyframe is decided late)
	NoVideo    bool   // an audio-only program
	PCRPID     uint16 // PCR on its own PID instead of the video PID
	PTSDelay   int    // frames between decoding and showing a picture (default 1)
	ADTS       bool   // audio frames start with an AAC-LC ADTS header (48 kHz, stereo)
	Audio2PID  uint16 // a second audio stream, German ("deu"); 0: none
	MP2        bool   // the audio is MPEG-1 layer II (type 0x03, 48 kHz, 192 kbit/s, stereo)

	frame int
	cc    map[uint16]uint8
}

func (g *Gen) defaults() {
	if g.PMTPID == 0 {
		g.PMTPID = 0x0100
	}
	if g.VideoPID == 0 {
		g.VideoPID = 0x0101
	}
	if g.AudioPID == 0 {
		g.AudioPID = 0x0102
	}
	if g.VideoType == 0 {
		g.VideoType = 0x1B
	}
	if g.FPS == 0 {
		g.FPS = 25
	}
	if g.GOP == 0 {
		g.GOP = 25
	}
	if g.KeySize == 0 {
		g.KeySize = 3000
	}
	if g.FrameSize == 0 {
		g.FrameSize = 800
	}
	if g.cc == nil {
		g.cc = map[uint16]uint8{}
	}
}

// FrameTicks is the duration of one frame (90 kHz).
func (g *Gen) FrameTicks() int64 { g.defaults(); return int64(ts.ClockHz / g.FPS) }

// Frames returns the packets of the next n frames.
func (g *Gen) Frames(n int) []byte {
	var out []byte
	for i := 0; i < n; i++ {
		out = append(out, g.Next()...)
	}
	return out
}

// Next returns the packets of one frame: PAT and PMT before a keyframe, the
// video access unit (with PCR) and one audio frame.
func (g *Gen) Next() []byte {
	g.defaults()
	key := g.frame%g.GOP == 0
	dur := int64(ts.ClockHz / g.FPS)
	dts := ts.Add(g.Base, int64(g.frame)*dur)
	delay := int64(g.PTSDelay)
	if delay <= 0 {
		delay = 1
	}
	pts := ts.Add(dts, delay*dur)
	var out []byte
	if key {
		out = append(out, g.pat()...)
		out = append(out, g.pmt()...)
	}
	switch {
	case g.NoVideo:
	case g.PCRPID != 0:
		out = append(out, g.pcrPacket(dts-900)...)
		out = append(out, g.packetize(g.VideoPID, pes(0xE0, pts, dts, true, g.accessUnit(key)), -1)...)
	default:
		out = append(out, g.packetize(g.VideoPID, pes(0xE0, pts, dts, true, g.accessUnit(key)), dts-900)...)
	}
	at := ts.Add(dts, g.AudioSkew)
	pcr := int64(-1)
	if g.NoVideo {
		pcr = at - 900
	}
	out = append(out, g.packetize(g.AudioPID, pes(0xC0, at, at, false, g.audioFrame()), pcr)...)
	if g.Audio2PID != 0 {
		out = append(out, g.packetize(g.Audio2PID, pes(0xC1, at, at, false, g.audioFrame()), -1)...)
	}
	g.frame++
	return out
}

func (g *Gen) next(pid uint16) uint8 {
	c := g.cc[pid]
	g.cc[pid] = (c + 1) & 0x0F
	return c
}

func (g *Gen) pat() []byte {
	p := make([]byte, ts.PacketSize)
	ts.BuildPAT(p, 1, g.PMTPID, 0, g.next(ts.PIDPAT))
	return p
}

func (g *Gen) pcrPacket(pcr int64) []byte {
	p := make([]byte, ts.PacketSize)
	p[0], p[1], p[2], p[3] = ts.SyncByte, byte(g.PCRPID>>8)&0x1F, byte(g.PCRPID), 0x20|g.cc[g.PCRPID]
	base := pcr & ts.TimeMask
	p[4] = ts.PacketSize - 5
	copy(p[5:], []byte{0x10, byte(base >> 25), byte(base >> 17), byte(base >> 9), byte(base >> 1), byte(base<<7) | 0x7E, 0x00})
	for i := 12; i < ts.PacketSize; i++ {
		p[i] = 0xFF
	}
	return p
}

func (g *Gen) pmt() []byte {
	p := make([]byte, ts.PacketSize)
	m := ts.PMT{Program: 1, PCRPID: g.VideoPID}
	if !g.NoVideo {
		m.Streams = append(m.Streams, ts.Stream{Type: g.VideoType, PID: g.VideoPID})
	} else {
		m.PCRPID = g.AudioPID
	}
	if g.PCRPID != 0 {
		m.PCRPID = g.PCRPID
	}
	atype := uint8(0x0F)
	if g.MP2 {
		atype = 0x03
	}
	m.Streams = append(m.Streams, ts.Stream{Type: atype, PID: g.AudioPID, Info: []byte{0x0A, 0x04, 'e', 'n', 'g', 0x00}})
	if g.Audio2PID != 0 {
		m.Streams = append(m.Streams, ts.Stream{Type: atype, PID: g.Audio2PID, Info: []byte{0x0A, 0x04, 'd', 'e', 'u', 0x00}})
	}
	ts.BuildPMT(p, g.PMTPID, m, g.PMTVersion, g.next(g.PMTPID))
	return p
}

func (g *Gen) accessUnit(key bool) []byte {
	var b []byte
	if g.VideoType == 0x24 {
		b = append(b, 0, 0, 0, 1, 0x46, 0x01, 0x50) // AUD
		if key {
			b = append(b, 0, 0, 0, 1, 0x40, 0x01, 0x0C) // VPS
			b = append(b, 0, 0, 0, 1, 0x42, 0x01, 0x01) // SPS
			b = append(b, 0, 0, 0, 1, 0x44, 0x01, 0xC1) // PPS
			b = append(b, 0, 0, 0, 1, 0x26, 0x01, 0xAF) // IDR_W_RADL
			return append(b, filler(g.KeySize)...)
		}
		b = append(b, 0, 0, 0, 1, 0x02, 0x01, 0xD0) // TRAIL_R
		return append(b, filler(g.FrameSize)...)
	}
	b = append(b, 0, 0, 0, 1, 0x09, 0xF0) // AUD
	if key {
		b = append(b, 0, 0, 0, 1, 0x67, 0x64, 0x00, 0x1F) // SPS
		b = append(b, 0, 0, 0, 1, 0x68, 0xEE, 0x3C, 0x80) // PPS
		if g.PreKey > 0 {
			b = append(b, 0, 0, 0, 1, 0x0C) // filler data NAL
			b = append(b, filler(g.PreKey)...)
		}
		b = append(b, 0, 0, 0, 1, 0x65, 0x88, 0x84) // IDR slice
		return append(b, filler(g.KeySize)...)
	}
	b = append(b, 0, 0, 0, 1, 0x41, 0x9A) // non-IDR slice
	return append(b, filler(g.FrameSize)...)
}

// audioFrame is one audio frame: filler, behind a real header when ADTS or
// MP2 is set (the body is not decodable audio).
func (g *Gen) audioFrame() []byte {
	switch {
	case g.MP2:
		h := []byte{0xFF, 0xFD, 0xA4, 0x00} // MPEG-1 layer II, no CRC, 192 kbit/s, 48 kHz, stereo
		return append(h, filler(576-4)...)
	case g.ADTS:
		const n = 200
		h := []byte{0xFF, 0xF1, 0x4C, 0x80, 0, 0, 0xFC} // MPEG-4, LC, 48 kHz, 2 channels
		h[3] |= byte(n >> 11)
		h[4] = byte(n >> 3)
		h[5] = byte(n&7)<<5 | 0x1F
		return append(h, filler(n-7)...)
	}
	return filler(200)
}

// filler bytes contain no start code.
func filler(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = 0xAA
	}
	return b
}

func timeField(prefix byte, t int64) []byte {
	t &= ts.TimeMask
	return []byte{
		prefix<<4 | byte(t>>29)&0x0E | 1,
		byte(t >> 22),
		byte(t>>14) | 1,
		byte(t >> 7),
		byte(t<<1) | 1,
	}
}

func pes(sid byte, pts, dts int64, withDTS bool, es []byte) []byte {
	h := []byte{0, 0, 1, sid, 0, 0, 0x80}
	if withDTS {
		h = append(h, 0xC0, 10)
		h = append(h, timeField(3, pts)...)
		h = append(h, timeField(1, dts)...)
	} else {
		h = append(h, 0x80, 5)
		h = append(h, timeField(2, pts)...)
	}
	if sid != 0xE0 { // video PES length may be 0 (unbounded)
		l := len(h) - 6 + len(es)
		h[4], h[5] = byte(l>>8), byte(l)
	}
	return append(h, es...)
}

// packetize splits a PES into packets; pcr >= 0 puts a PCR on the first.
func (g *Gen) packetize(pid uint16, data []byte, pcr int64) []byte {
	var out []byte
	first := true
	for len(data) > 0 {
		p := make([]byte, ts.PacketSize)
		p[0] = ts.SyncByte
		p[1] = byte(pid>>8) & 0x1F
		if first {
			p[1] |= 0x40
		}
		p[2] = byte(pid)
		var af []byte
		if first && pcr >= 0 {
			base := pcr & ts.TimeMask
			af = []byte{0x10, byte(base >> 25), byte(base >> 17), byte(base >> 9), byte(base >> 1), byte(base<<7) | 0x7E, 0x00}
		}
		if first && g.frame%g.GOP == 0 && pid == g.VideoPID {
			if af == nil {
				af = []byte{0x00}
			}
			af[0] |= 0x40 // random access
		}
		room := ts.PacketSize - 4
		if af != nil {
			room -= 1 + len(af)
		}
		if len(data) < room { // stuff with an adaptation field
			need := room - len(data)
			if af == nil {
				if need == 1 {
					af = []byte{}
				} else {
					af = append([]byte{0x00}, make([]byte, need-2)...)
					for i := 1; i < len(af); i++ {
						af[i] = 0xFF
					}
				}
			} else {
				for i := 0; i < need; i++ {
					af = append(af, 0xFF)
				}
			}
			room = len(data)
		}
		at := 4
		if af != nil {
			p[3] = 0x30
			p[4] = byte(len(af))
			copy(p[5:], af)
			at = 5 + len(af)
		} else {
			p[3] = 0x10
		}
		ts.SetCC(p, g.next(pid))
		copy(p[at:], data[:room])
		data = data[room:]
		out = append(out, p...)
		first = false
	}
	return out
}

// Serve streams g over HTTP: frames frames (forever when < 0), one every
// `every`, flushing each. It stops when the client goes away.
func Serve(g *Gen, frames int, every time.Duration) http.HandlerFunc {
	var mu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		rc := http.NewResponseController(w)
		for i := 0; frames < 0 || i < frames; i++ {
			mu.Lock()
			b := g.Next()
			mu.Unlock()
			if _, err := w.Write(b); err != nil {
				return
			}
			_ = rc.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(every):
			}
		}
	}
}
