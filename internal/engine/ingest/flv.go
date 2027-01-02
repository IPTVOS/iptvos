package ingest

import (
	"bytes"
	"encoding/binary"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// RTMP's audio and video messages (FLV tags) written as MPEG-TS without
// encoding anything: H.264 with AAC, and H.265 when the sender uses the
// enhanced form (a FourCC in place of the codec number). Other codecs are
// left out.
//
// The output starts at the first keyframe, with the parameter sets before
// every keyframe. While nobody needs the stream nothing is written at all;
// writing begins again at a keyframe.

// flvBase moves the timestamps up by 10 s, so the DTS (before the PTS with B
// frames) and the PCR (100 ms before the DTS) start positive.
const flvBase = 10 * ts.ClockHz

// flvAudioWait is how long the first picture waits for the sound's settings,
// and a stream without pictures for its first picture.
const flvAudioWait = 2 * time.Second

// flvNALUs is the most NAL units of one picture.
const flvNALUs = 512

type flvMux struct {
	p *publisher

	w      *mpegts.Writer
	vTrack *mpegts.Track
	aTrack *mpegts.Track

	hevc          bool
	nalLen        int // bytes of a NAL unit's length
	vps, sps, pps []byte
	aac           *mpeg4audio.AudioSpecificConfig
	sawVideo      bool
	since         time.Time // the first media message
	started       bool      // a keyframe went out: the other pictures and the sound follow

	last uint32 // the last message's timestamp
	wide int64  // the timestamps without RTMP's wrap after 49 days
}

// Write takes the muxer's packets.
func (m *flvMux) Write(b []byte) (int, error) {
	m.p.writeTS(b)
	return len(b), nil
}

// time90 is a message's timestamp at 90 kHz.
func (m *flvMux) time90(t uint32) int64 {
	m.wide += int64(int32(t - m.last))
	m.last = t
	return m.wide*90 + flvBase
}

// idle tells whether the message can be left unread: nobody needs it.
func (m *flvMux) idle(n int) bool {
	if m.since.IsZero() {
		m.since = time.Now()
	}
	if m.p.wanted() {
		return false
	}
	m.p.count(n)
	m.started = false
	return true
}

func (m *flvMux) video(t uint32, b []byte) {
	if len(b) < 5 {
		return
	}
	var kind uint8 // 0 the parameter sets, 1 a picture
	cts := int64(0)
	hevc := false
	if b[0]&0x80 != 0 { // the enhanced form
		if string(b[1:5]) != "hvc1" {
			return
		}
		hevc = true
		switch b[0] & 0x0F {
		case 0:
			b = b[5:]
		case 1:
			if len(b) < 8 {
				return
			}
			kind, cts, b = 1, cts24(b[5:8]), b[8:]
		case 3: // pictures in decoding order: no composition time
			kind, b = 1, b[5:]
		default:
			return
		}
	} else {
		if b[0]&0x0F != 7 || b[1] > 1 {
			return
		}
		kind, cts, b = b[1], cts24(b[2:5]), b[5:]
	}
	m.sawVideo = true
	if kind == 0 {
		m.config(hevc, b)
		return
	}
	dts := m.time90(t)
	if m.idle(len(b)) || m.nalLen == 0 || hevc != m.hevc {
		return
	}
	au := make([][]byte, 0, 8)
	for len(b) >= m.nalLen && len(au) < flvNALUs {
		n := 0
		for _, c := range b[:m.nalLen] {
			n = n<<8 | int(c)
		}
		b = b[m.nalLen:]
		if n <= 0 || n > len(b) {
			break
		}
		nal := b[:n]
		b = b[n:]
		if m.param(nal) {
			continue
		}
		au = append(au, nal)
	}
	if len(au) == 0 {
		return
	}
	key := !m.hevc && h264.IsRandomAccess(au) || m.hevc && h265.IsRandomAccess(au)
	if key {
		if m.sps == nil || m.pps == nil || m.hevc && m.vps == nil {
			return
		}
		if !m.started && m.aac == nil && time.Since(m.since) < flvAudioWait {
			return // the sound's settings may still come
		}
		if m.hevc {
			au = append([][]byte{m.vps, m.sps, m.pps}, au...)
		} else {
			au = append([][]byte{m.sps, m.pps}, au...)
		}
	} else if !m.started {
		return
	}
	if !m.open() {
		return
	}
	var err error
	if m.hevc {
		err = m.w.WriteH265(m.vTrack, dts+cts*90, dts, au)
	} else {
		err = m.w.WriteH264(m.vTrack, dts+cts*90, dts, au)
	}
	if err == nil {
		m.started = true
	}
	m.p.flush()
}

func cts24(b []byte) int64 {
	return int64(int32(uint32(b[0])<<24|uint32(b[1])<<16|uint32(b[2])<<8) >> 8)
}

// param keeps a parameter set that comes among the pictures; true: it was one.
func (m *flvMux) param(nal []byte) bool {
	if m.hevc {
		switch h265.NALUType((nal[0] >> 1) & 0x3F) {
		case h265.NALUType_VPS_NUT:
			m.vps = keep(m.vps, nal)
		case h265.NALUType_SPS_NUT:
			m.sps = keep(m.sps, nal)
		case h265.NALUType_PPS_NUT:
			m.pps = keep(m.pps, nal)
		case h265.NALUType_AUD_NUT:
		default:
			return false
		}
		return true
	}
	switch h264.NALUType(nal[0] & 0x1F) {
	case h264.NALUTypeSPS:
		m.sps = keep(m.sps, nal)
	case h264.NALUTypePPS:
		m.pps = keep(m.pps, nal)
	case h264.NALUTypeAccessUnitDelimiter:
	default:
		return false
	}
	return true
}

func keep(old, n []byte) []byte {
	if bytes.Equal(old, n) {
		return old
	}
	return bytes.Clone(n)
}

// config reads the decoder configuration record: the size of the lengths
// and the parameter sets.
func (m *flvMux) config(hevc bool, b []byte) {
	if m.w != nil && hevc != m.hevc {
		return // another codec needs another connection
	}
	var vps, sps, pps []byte
	nalLen := 0
	if hevc {
		if len(b) < 23 {
			return
		}
		nalLen = int(b[21]&3) + 1
		arrays := int(b[22])
		b = b[23:]
		for range arrays {
			if len(b) < 3 {
				return
			}
			typ, n := h265.NALUType(b[0]&0x3F), int(binary.BigEndian.Uint16(b[1:]))
			b = b[3:]
			for range n {
				if len(b) < 2 || len(b) < 2+int(binary.BigEndian.Uint16(b)) {
					return
				}
				nal := b[2 : 2+int(binary.BigEndian.Uint16(b))]
				b = b[2+len(nal):]
				switch typ {
				case h265.NALUType_VPS_NUT:
					vps = nal
				case h265.NALUType_SPS_NUT:
					sps = nal
				case h265.NALUType_PPS_NUT:
					pps = nal
				}
			}
		}
		if len(vps) == 0 {
			return
		}
	} else {
		if len(b) < 6 {
			return
		}
		nalLen = int(b[4]&3) + 1
		n := int(b[5] & 0x1F)
		b = b[6:]
		set := func() []byte {
			if len(b) < 2 || len(b) < 2+int(binary.BigEndian.Uint16(b)) {
				b = nil
				return nil
			}
			nal := b[2 : 2+int(binary.BigEndian.Uint16(b))]
			b = b[2+len(nal):]
			return nal
		}
		for range n {
			sps = set()
		}
		if len(b) < 1 {
			return
		}
		n = int(b[0])
		b = b[1:]
		for range n {
			pps = set()
		}
	}
	if len(sps) == 0 || len(pps) == 0 {
		return
	}
	m.hevc, m.nalLen = hevc, nalLen
	m.vps, m.sps, m.pps = keep(m.vps, vps), keep(m.sps, sps), keep(m.pps, pps)
}

func (m *flvMux) audio(t uint32, b []byte) {
	if len(b) < 2 || b[0]>>4 != 10 { // AAC only
		return
	}
	if b[1] == 0 {
		var c mpeg4audio.AudioSpecificConfig
		if c.Unmarshal(b[2:]) == nil && m.aTrack == nil {
			m.aac = &c
		}
		return
	}
	pts := m.time90(t)
	if m.idle(len(b)) || m.aac == nil || len(b) == 2 {
		return
	}
	if !m.started {
		if m.sawVideo || time.Since(m.since) < flvAudioWait {
			return // after the first keyframe; a stream without pictures starts by itself
		}
	}
	if !m.open() || m.aTrack == nil {
		return
	}
	if m.w.WriteMPEG4Audio(m.aTrack, pts, [][]byte{b[2:]}) == nil && m.vTrack == nil {
		m.started = true
	}
	if m.vTrack == nil {
		m.p.flush()
	}
}

// open makes the writer with the streams that are known now: the picture
// first, so that it carries the clock.
func (m *flvMux) open() bool {
	if m.w != nil {
		return true
	}
	var tracks []*mpegts.Track
	if m.sps != nil {
		if m.hevc {
			m.vTrack = &mpegts.Track{Codec: &tscodecs.H265{}}
		} else {
			m.vTrack = &mpegts.Track{Codec: &tscodecs.H264{}}
		}
		tracks = append(tracks, m.vTrack)
	}
	if m.aac != nil {
		m.aTrack = &mpegts.Track{Codec: &tscodecs.MPEG4Audio{Config: *m.aac}}
		tracks = append(tracks, m.aTrack)
	}
	if len(tracks) == 0 {
		return false
	}
	w := &mpegts.Writer{W: m, Tracks: tracks}
	if w.Initialize() != nil {
		m.vTrack, m.aTrack = nil, nil
		return false
	}
	m.w = w
	return true
}
