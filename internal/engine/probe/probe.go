// Package probe reads what a channel's MPEG-TS carries: the codecs of its
// streams, the video's size, profile and frame rate, the audio's channels,
// sample rate and language (#82: the panel's channel editor). It reads the
// bytes itself (PAT, PMT, the first headers of each stream) and never
// decodes a picture, so it costs little and needs no FFmpeg.
package probe

import (
	"sort"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Video is the video stream.
type Video struct {
	Codec   string  // FFmpeg's name: h264, hevc, mpeg2video, mpeg1video, mpeg4, …
	Width   int     // 0: not read yet
	Height  int     //
	FPS     float64 // frames per second from the timestamps (0: unknown)
	Profile string  // "High", "Main 10" … ("" unknown)
	Fields  bool    // H.264: pictures may be coded as fields (interlaced)
	Tag     string  // the codec in a playlist's CODECS (RFC 6381): "avc1.640028", "hvc1.1.6.L120.90" ("": another codec, or not read yet)
}

// Audio is an audio stream.
type Audio struct {
	Codec      string // aac, ac3, eac3, mp2, mp3, dts, …
	Language   string // ISO 639 from the PMT ("" none)
	Channels   int    // 0: unknown
	SampleRate int
}

// Tag is the codec's name in a playlist's CODECS ("": one without, or that
// players do not agree on).
func (a Audio) Tag() string {
	switch a.Codec {
	case "aac":
		return "mp4a.40.2"
	case "mp3":
		return "mp4a.40.34"
	case "ac3":
		return "ac-3"
	case "eac3":
		return "ec-3"
	}
	return ""
}

// Subtitle is a subtitle or teletext stream.
type Subtitle struct {
	Codec    string // dvb_subtitle, dvb_teletext
	Language string
}

// Result is what the bytes showed.
type Result struct {
	Video     *Video
	Audio     []Audio
	Subtitles []Subtitle
	// Complete: the PMT and every stream's header were read; else more
	// bytes would tell more.
	Complete bool
}

// maxES caps the elementary stream bytes kept per stream while looking for
// its header.
const maxES = 512 << 10

// stream is one PMT stream being read.
type stream struct {
	st     ts.Stream
	kind   byte // 'v', 'a', 's' or 0 (not reported)
	es     []byte
	header bool    // its header was read
	dts    []int64 // video: the first decoding timestamps (frame rate)
	video  Video
	audio  Audio
}

// fpsSamples is how many timestamps the frame rate is read from.
const fpsSamples = 16

// done tells whether the stream needs no more bytes.
func (s *stream) done() bool {
	return s.kind == 0 || s.kind == 's' || s.header && (s.kind != 'v' || len(s.dts) >= fpsSamples)
}

// Probe reads b (whole TS packets, from any point; the packets before the
// first PAT and PMT are skipped).
func Probe(b []byte) Result {
	var patSec, pmtSec ts.Section
	pmtPID := uint16(0)
	var streams map[uint16]*stream
	var order []uint16
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if p[0] != ts.SyncByte || p[1]&0x80 != 0 {
			continue
		}
		pid := ts.PID(p)
		switch {
		case pid == ts.PIDPAT:
			if sec, ok := patSec.Write(p); ok {
				if _, at, ok := ts.ParsePAT(sec); ok && at != pmtPID {
					pmtPID, streams, order = at, nil, nil
				}
			}
			continue
		case pid == pmtPID && pmtPID != 0:
			if streams != nil {
				continue
			}
			if sec, ok := pmtSec.Write(p); ok {
				if m, ok := ts.ParsePMT(sec); ok {
					streams = map[uint16]*stream{}
					for _, s := range m.Streams {
						streams[s.PID] = classify(s)
						order = append(order, s.PID)
					}
				}
			}
			continue
		}
		if s := streams[pid]; s != nil && !s.done() {
			s.write(p)
		}
	}
	for _, s := range streams { // the last PES packet read
		if !s.header && len(s.es) > 0 {
			s.header = s.parse()
		}
	}
	return result(streams, order)
}

func result(streams map[uint16]*stream, order []uint16) Result {
	var r Result
	if streams == nil {
		return r
	}
	r.Complete = true
	for _, pid := range order {
		s := streams[pid]
		switch s.kind {
		case 'v':
			if r.Video != nil {
				continue // the first video stream is the channel's
			}
			v := s.video
			v.FPS = fps(s.dts)
			r.Video = &v
			r.Complete = r.Complete && s.header && v.FPS > 0
		case 'a':
			r.Audio = append(r.Audio, s.audio)
			r.Complete = r.Complete && s.header
		case 's':
			r.Subtitles = append(r.Subtitles, Subtitle{Codec: subtitleCodec(s.st), Language: language(s.st.Info)})
		}
	}
	return r
}

// write adds a packet of the stream: the bytes of each PES packet are read
// for the header until it is found.
func (s *stream) write(p []byte) {
	if ts.PUSI(p) {
		if s.kind == 'v' && len(s.dts) < fpsSamples {
			if _, dts, ok := ts.PESTimes(p); ok {
				s.dts = append(s.dts, dts)
			}
		}
		if s.header {
			return
		}
		if len(s.es) > 0 && s.parse() { // the PES packet that ended here held it
			s.header, s.es = true, nil
			return
		}
		s.es = append(s.es[:0], ts.PESData(p)...)
	} else if !s.header && len(s.es) > 0 {
		s.es = append(s.es, ts.Payload(p)...)
	} else {
		return
	}
	if len(s.es) > maxES {
		s.es = s.es[len(s.es)-maxES/2:]
	}
	if s.kind == 'a' && s.parse() { // an audio frame header comes first
		s.header, s.es = true, nil
	}
}

// parse reads the header from the bytes so far.
func (s *stream) parse() bool {
	switch s.kind {
	case 'v':
		return s.parseVideo()
	case 'a':
		return s.parseAudio()
	}
	return false
}

func classify(st ts.Stream) *stream {
	s := &stream{st: st}
	switch {
	case ts.IsVideo(st.Type):
		s.kind = 'v'
		s.video.Codec = videoCodec(st.Type)
	case ts.IsAudio(st):
		s.kind = 'a'
		s.audio = Audio{Codec: audioCodec(st), Language: language(st.Info)}
	case subtitleCodec(st) != "":
		s.kind = 's'
	}
	return s
}

// AudioPIDs are the PIDs of the audio streams of m.
func AudioPIDs(m ts.PMT) []uint16 {
	var out []uint16
	for _, s := range m.Streams {
		if st := classify(s); st != nil && st.kind == 'a' {
			out = append(out, s.PID)
		}
	}
	return out
}

func videoCodec(t uint8) string {
	switch t {
	case 0x01:
		return "mpeg1video"
	case 0x02:
		return "mpeg2video"
	case 0x10:
		return "mpeg4"
	case 0x1B:
		return "h264"
	case 0x24:
		return "hevc"
	case 0x42:
		return "cavs"
	case 0xEA:
		return "vc1"
	}
	return "unknown"
}

func audioCodec(s ts.Stream) string {
	switch s.Type {
	case 0x03:
		return "mp2" // MPEG-1 audio: layer II on nearly every channel; the frame header tells (parseMPA)
	case 0x04:
		return "mp2"
	case 0x0F:
		return "aac"
	case 0x11:
		return "aac_latm"
	case 0x81:
		return "ac3"
	case 0x87:
		return "eac3"
	}
	switch {
	case descriptor(s.Info, 0x6A) != nil:
		return "ac3"
	case descriptor(s.Info, 0x7A) != nil:
		return "eac3"
	case descriptor(s.Info, 0x7B) != nil:
		return "dts"
	case descriptor(s.Info, 0x7C) != nil:
		return "aac"
	}
	return "unknown"
}

func subtitleCodec(s ts.Stream) string {
	if s.Type != 0x06 {
		return ""
	}
	switch {
	case descriptor(s.Info, 0x59) != nil:
		return "dvb_subtitle"
	case descriptor(s.Info, 0x56) != nil:
		return "dvb_teletext"
	}
	return ""
}

// descriptor returns the body of the first descriptor with tag in info.
func descriptor(info []byte, tag byte) []byte {
	for len(info) >= 2 {
		n := 2 + int(info[1])
		if n > len(info) {
			return nil
		}
		if info[0] == tag {
			return info[2:n]
		}
		info = info[n:]
	}
	return nil
}

// language reads the ISO 639 language descriptor (or the subtitle and
// teletext descriptors' own).
func language(info []byte) string {
	for _, tag := range []byte{0x0A, 0x59, 0x56} {
		if d := descriptor(info, tag); len(d) >= 3 {
			l := d[:3]
			for _, c := range l {
				if c < 'a' || c > 'z' {
					if c < 'A' || c > 'Z' {
						return ""
					}
				}
			}
			return string(l)
		}
	}
	return ""
}

// fps is the frame rate from the stream's decoding timestamps: the most
// common step between them (one frame per PES packet, as broadcasters send).
func fps(dts []int64) float64 {
	if len(dts) < 3 {
		return 0
	}
	steps := map[int64]int{}
	for i := 1; i < len(dts); i++ {
		if d := ts.Diff(dts[i], dts[i-1]); d > 0 && d < ts.ClockHz {
			steps[d]++
		}
	}
	type kv struct {
		d int64
		n int
	}
	var list []kv
	for d, n := range steps {
		list = append(list, kv{d, n})
	}
	if len(list) == 0 {
		return 0
	}
	sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n || list[i].n == list[j].n && list[i].d < list[j].d })
	f := float64(ts.ClockHz) / float64(list[0].d)
	return float64(int(f*1000+0.5)) / 1000
}
