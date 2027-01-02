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
// The output starts at a keyframe, with the parameter sets before every
// keyframe. While nobody needs the stream nothing is written; the messages
// since the last keyframe are kept (flvGOPMax at most), so that a reader
// that comes gets a picture at once and not after the encoder's next
// keyframe, which may be ten seconds away.
//
// A stream that joins later (the picture after the sound, the sound after
// the picture) or sound with new settings gets a new writer, at a keyframe.

// flvBase moves the timestamps up by 10 s, so the DTS (before the PTS with B
// frames) and the PCR (100 ms before the DTS) start positive.
const flvBase = 10 * ts.ClockHz

// flvAudioWait is how long the first picture waits for the sound's settings,
// and a stream without pictures for its first picture.
const flvAudioWait = 2 * time.Second

// flvNALUs is the most NAL units of one picture.
const flvNALUs = 512

// What is kept since the last keyframe: at most so many bytes and messages.
// A longer run between keyframes is not kept, and a reader waits for the
// next keyframe.
const (
	flvGOPMax  = 4 << 20
	flvGOPMsgs = 4096
)

// The streams' places in the output: the same whichever came first.
const (
	flvVideoPID = 256
	flvAudioPID = 257
)

type gopMsg struct {
	typ    uint8 // 8 sound, 9 picture
	t      uint32
	off, n int
}

type flvMux struct {
	p *publisher

	w      *mpegts.Writer
	vTrack *mpegts.Track
	aTrack *mpegts.Track

	hevc          bool
	nalLen        int // bytes of a NAL unit's length
	vps, sps, pps []byte
	aac           *mpeg4audio.AudioSpecificConfig
	aacRaw        []byte // its bytes as they came
	aacOpen       []byte // those the writer was made with
	sawVideo      bool
	since         time.Time // the first media message
	started       bool      // the output runs
	vOK           bool      // a keyframe went out on this writer: the other pictures follow
	fresh         bool      // a reader came: it starts at the last keyframe
	reader        *reader   // the reader of the last message
	deferred      bool      // a keyframe waited for the sound's settings

	gop    []byte // the messages since the last keyframe, one after another
	gopIdx []gopMsg
	gopOK  bool

	last uint32 // the last message's timestamp
	wide int64  // the timestamps without RTMP's wrap after 49 days
}

// Write takes the muxer's packets.
func (m *flvMux) Write(b []byte) (int, error) {
	m.p.mux = m
	m.p.writeTS(b)
	return len(b), nil
}

// time90 is a message's timestamp at 90 kHz.
func (m *flvMux) time90(t uint32) int64 {
	m.wide += int64(int32(t - m.last))
	m.last = t
	return m.wide*90 + flvBase
}

func (m *flvMux) video(t uint32, b []byte) { m.media(9, t, b) }
func (m *flvMux) audio(t uint32, b []byte) { m.media(8, t, b) }

// media takes an audio (8) or video (9) message. Settings are always read;
// pictures and sound are kept since the last keyframe and written while
// somebody needs them.
func (m *flvMux) media(typ uint8, t uint32, b []byte) {
	if m.since.IsZero() {
		m.since = time.Now()
	}
	m.p.data.Store(time.Now().UnixNano()) // the encoder sends: not a stall, whatever is written
	if len(b) < 2 {
		return
	}
	if typ == 8 && b[1] == 0 || typ == 9 && (b[0]&0x80 == 0 && b[1] == 0 || b[0]&0x8F == 0x80) {
		m.put(typ, t, b)
		return
	}
	m.remember(typ, t, b, typ == 9 && b[0]>>4&7 == 1)
	if r := m.p.reader.Load(); r != m.reader {
		if m.reader = r; r != nil { // whatever went out before was not for it
			m.started, m.vOK, m.fresh = false, false, true
		}
	}
	if !m.p.wanted() {
		m.p.count(len(b))
		m.started, m.vOK = false, false
		return
	}
	// a start in the middle: from the last keyframe on
	if !m.started && m.gopOK && len(m.gopIdx) > 1 &&
		(m.fresh || m.deferred && (m.aac != nil || time.Since(m.since) >= flvAudioWait)) {
		m.fresh, m.deferred = false, false
		for _, g := range m.gopIdx {
			m.put(g.typ, g.t, m.gop[g.off:g.off+g.n])
		}
		return
	}
	m.fresh = false
	m.put(typ, t, b)
}

// remember keeps a message for a reader that comes later.
func (m *flvMux) remember(typ uint8, t uint32, b []byte, key bool) {
	if key {
		m.gop, m.gopIdx, m.gopOK = m.gop[:0], m.gopIdx[:0], true
	}
	if !m.gopOK {
		return
	}
	if len(m.gop)+len(b) > flvGOPMax || len(m.gopIdx) >= flvGOPMsgs {
		m.gop, m.gopIdx, m.gopOK = nil, nil, false
		return
	}
	m.gopIdx = append(m.gopIdx, gopMsg{typ, t, len(m.gop), len(b)})
	m.gop = append(m.gop, b...)
}

func (m *flvMux) put(typ uint8, t uint32, b []byte) {
	if typ == 8 {
		m.putAudio(t, b)
	} else {
		m.putVideo(t, b)
	}
}

func (m *flvMux) putVideo(t uint32, b []byte) {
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
	if m.nalLen == 0 || hevc != m.hevc {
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
			m.deferred = true
			return // the sound's settings may still come
		}
		if !m.open(true) {
			return
		}
		if m.hevc {
			au = append([][]byte{m.vps, m.sps, m.pps}, au...)
		} else {
			au = append([][]byte{m.sps, m.pps}, au...)
		}
	} else if !m.vOK {
		return
	}
	var err error
	if m.hevc {
		err = m.w.WriteH265(m.vTrack, dts+cts*90, dts, au)
	} else {
		err = m.w.WriteH264(m.vTrack, dts+cts*90, dts, au)
	}
	if err == nil {
		m.started, m.vOK = true, true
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
	if m.vTrack != nil && hevc != m.hevc {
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

func (m *flvMux) putAudio(t uint32, b []byte) {
	if len(b) < 2 || b[0]>>4 != 10 { // AAC only
		return
	}
	if b[1] == 0 {
		var c mpeg4audio.AudioSpecificConfig
		if c.Unmarshal(b[2:]) == nil {
			m.aac, m.aacRaw = &c, keep(m.aacRaw, b[2:])
		}
		return
	}
	pts := m.time90(t)
	if m.aac == nil || len(b) == 2 {
		return
	}
	switch {
	case m.vTrack != nil && m.vOK:
		// beside the picture; sound that joined or changed waits for the
		// next keyframe's writer
		if m.aTrack == nil || !bytes.Equal(m.aacRaw, m.aacOpen) {
			return
		}
	case m.sawVideo:
		if m.vTrack != nil || !m.started {
			return // after the keyframe
		}
		// sound alone ran before the first picture: until its keyframe
		if !bytes.Equal(m.aacRaw, m.aacOpen) && !m.open(false) {
			return
		}
	default: // a stream without pictures starts by itself
		if !m.started && time.Since(m.since) < flvAudioWait || !m.open(false) {
			return
		}
	}
	if m.w.WriteMPEG4Audio(m.aTrack, pts, [][]byte{b[2:]}) == nil && m.vTrack == nil {
		m.started = true
	}
	if m.vTrack == nil {
		m.p.flush()
	}
}

// open makes the writer for the streams that are known now, or keeps the
// one there is when it has just these: the picture (video: a keyframe is
// about to be written) and the sound with its settings. A new writer starts
// the pictures anew at that keyframe; whoever read the old one is sent away
// to come again, since the streams it was told of are no longer the ones.
func (m *flvMux) open(video bool) bool {
	if m.w != nil && video == (m.vTrack != nil) && (m.aac != nil) == (m.aTrack != nil) && bytes.Equal(m.aacRaw, m.aacOpen) {
		return true
	}
	if m.w != nil {
		m.p.retune()
		m.reader = nil
	}
	m.w, m.vTrack, m.aTrack, m.vOK = nil, nil, nil, false
	var tracks []*mpegts.Track
	if video {
		if m.hevc {
			m.vTrack = &mpegts.Track{PID: flvVideoPID, Codec: &tscodecs.H265{}}
		} else {
			m.vTrack = &mpegts.Track{PID: flvVideoPID, Codec: &tscodecs.H264{}}
		}
		tracks = append(tracks, m.vTrack)
	}
	if m.aac != nil {
		m.aTrack = &mpegts.Track{PID: flvAudioPID, Codec: &tscodecs.MPEG4Audio{Config: *m.aac}}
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
	m.w, m.aacOpen = w, m.aacRaw
	return true
}
