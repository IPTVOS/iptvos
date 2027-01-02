package card

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// A channel whose picture no variant can be made of (Unfit) can show a card
// before it begins, where the operator allows that: a Clip, some seconds of
// the card on a dark picture with silence, in the channel's own format. It is
// made once per channel and card and sent to a viewer that starts the channel
// in front of the channel's first keyframe, with timestamps that end where the
// channel's begin: for the player it is one stream.

// Clip is a card as a short film in the format of one channel.
type Clip struct {
	pkts         []byte // the picture's and the sound's packets, in the order they are sent
	vpid, apid   uint16 // their PIDs in pkts
	width, heigh int
	codec        string
	streams      []ts.Stream // of the channel
	first, end   int64       // DTS of the first picture, and where the one after the last would be
	lead         int64       // how far its clock is before its pictures
}

// ClipSeconds is how long a clip is.
const ClipSeconds = 7

// clipEncoders: the encoder's arguments by the codecs a clip can be made in.
var (
	clipVideo = map[string][]string{
		"h264":       {"libx264", "-preset", "veryfast", "-tune", "stillimage"},
		"hevc":       {"libx265", "-preset", "ultrafast", "-x265-params", "log-level=error:repeat-headers=1:pools=2"},
		"mpeg2video": {"mpeg2video", "-qscale:v", "3"},
	}
	clipAudio  = map[string]string{"aac": "aac", "mp2": "mp2", "ac3": "ac3", "eac3": "eac3"}
	clipLayout = map[int]string{1: "mono", 2: "stereo", 6: "5.1"}
)

// ClipArgs are FFmpeg's arguments for a clip for a channel with picture v and
// sound a (nil: none) from the PNG file png (pw×ph pixels). An error: no clip
// can be made in the channel's format.
func ClipArgs(v *probe.Video, a *probe.Audio, png string, pw, ph int) ([]string, error) {
	if strings.ContainsAny(png, "'\\:,;[]=\n\r") || png == "" {
		return nil, errors.New("card: unusable picture path")
	}
	if pw < 16 || ph < 16 || pw > MaxSide || ph > MaxSide {
		return nil, errors.New("card: picture size")
	}
	if v == nil || clipVideo[v.Codec] == nil || v.Width < 320 || v.Height < 180 || v.Width > 4096 || v.Height > 2304 {
		return nil, errors.New("card: no clip in this picture's format")
	}
	if a != nil && (clipAudio[a.Codec] == "" || clipLayout[a.Channels] == "" || a.SampleRate < 8000 || a.SampleRate > 96000) {
		return nil, errors.New("card: no clip in this sound's format")
	}
	n := strconv.Itoa
	fps := v.FPS
	if fps < 10 || fps > 60 {
		fps = 25
	}
	pix := "yuv420p"
	if strings.Contains(v.Profile, "10") {
		pix = "yuv420p10le"
	}
	cw, ch, x, y := Place(v.Width, v.Height, pw, ph, "center")
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error", "-threads", "2",
		"-f", "lavfi", "-i", "color=c=0x0c0e14:s=" + n(v.Width) + "x" + n(v.Height) + ":r=" + strconv.FormatFloat(fps, 'f', 3, 64),
		"-protocol_whitelist", "file", "-f", "image2", "-i", png}
	if a != nil {
		args = append(args, "-f", "lavfi", "-i", "anullsrc=r="+n(a.SampleRate)+":cl="+clipLayout[a.Channels])
	}
	args = append(args, "-filter_complex_threads", "1", "-filter_complex",
		"[1:v]scale="+n(cw)+":"+n(ch)+":flags=bilinear[c];[0:v][c]overlay=x="+n(x)+":y="+n(y)+":eof_action=repeat,format="+pix+"[v]", "-map", "[v]")
	if a != nil {
		args = append(args, "-map", "2:a", "-c:a", clipAudio[a.Codec], "-b:a", "128k")
	}
	args = append(args, "-t", n(ClipSeconds), "-g", "50", "-bf", "0", "-threads", "2", "-c:v")
	args = append(args, clipVideo[v.Codec]...)
	return append(args, "-maxrate", "3000k", "-bufsize", "3000k", "-muxdelay", "0", "-muxpreload", "0",
		"-pes_payload_size", "0", // every frame of the sound by itself: Before ends it at the frame
		"-f", "mpegts", "pipe:1"), nil
}

// tables reads the streams of an MPEG-TS and the PID of its clock.
func tables(b []byte) (streams []ts.Stream, pcr uint16, ok bool) {
	var pat, pmt ts.Section
	pmtPID := uint16(0)
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		switch pid := ts.PID(p); {
		case pid == 0:
			if sec, ok := pat.Write(p); ok {
				_, pmtPID, _ = ts.ParsePAT(sec)
			}
		case pmtPID != 0 && pid == pmtPID:
			if sec, ok := pmt.Write(p); ok {
				if t, ok := ts.ParsePMT(sec); ok {
					return t.Streams, t.PCRPID, true
				}
			}
		}
	}
	return nil, 0, false
}

// firstOf are the PIDs of the first picture and the first sound (0: none).
func firstOf(streams []ts.Stream) (v, a uint16) {
	for _, s := range streams {
		if v == 0 && ts.IsVideo(s.Type) {
			v = s.PID
		}
		if a == 0 && ts.IsAudio(s) {
			a = s.PID
		}
	}
	return v, a
}

// NewClip reads what FFmpeg made with ClipArgs for the channel whose output
// (from a start point) is head.
func NewClip(raw, head []byte) (*Clip, error) {
	own, _, ok := tables(raw)
	their, _, ok2 := tables(head)
	pr := probe.Probe(head)
	if !ok || !ok2 || pr.Video == nil {
		return nil, errors.New("card: the clip or the channel cannot be read")
	}
	c := &Clip{width: pr.Video.Width, heigh: pr.Video.Height, codec: pr.Video.Codec, streams: clone(their)}
	c.vpid, c.apid = firstOf(own)
	tv, ta := firstOf(their)
	if c.vpid == 0 || tv == 0 || (c.apid == 0) != (ta == 0) {
		return nil, errors.New("card: the clip's streams are not the channel's")
	}
	typeOf := func(list []ts.Stream, pid uint16) uint8 {
		return list[slices.IndexFunc(list, func(s ts.Stream) bool { return s.PID == pid })].Type
	}
	if typeOf(own, c.vpid) != typeOf(their, tv) || ta != 0 && typeOf(own, c.apid) != typeOf(their, ta) {
		return nil, errors.New("card: the clip's streams are not the channel's")
	}
	pictures, last, pcr := 0, int64(0), int64(-1)
	for b := raw; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if pid := ts.PID(p); pid != c.vpid && (pid != c.apid || c.apid == 0) {
			continue
		}
		if t, ok := ts.PCR(p); ok && pcr < 0 {
			pcr = t
		}
		if ts.PID(p) == c.vpid && ts.PUSI(p) {
			if _, dts, ok := ts.PESTimes(p); ok {
				if pictures++; pictures == 1 {
					c.first = dts
				}
				last = dts
			}
		}
		c.pkts = append(c.pkts, p...)
	}
	if pictures < 2 || pcr < 0 {
		return nil, errors.New("card: the clip has no pictures")
	}
	span := ts.Diff(last, c.first)
	c.end = ts.Add(last, span/int64(pictures-1))
	c.lead = ts.Diff(c.first, pcr)
	c.pkts = append(c.pkts, sequenceEnd(c.vpid, c.codec)...)
	return c, nil
}

// sequenceEnd is a packet that ends the clip's last picture with the codec's
// "end of sequence": pictures of the channel that come after its keyframe and
// refer to one before it (an open GOP) are then left out by the decoder, as at
// any start, and not made from the clip's.
func sequenceEnd(pid uint16, codec string) []byte {
	nal := map[string][]byte{"h264": {0, 0, 1, 0x0A}, "hevc": {0, 0, 1, 0x48, 0x01}, "mpeg2video": {0, 0, 1, 0xB7}}[codec]
	if nal == nil {
		return nil
	}
	p := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
	p[0], p[1], p[2], p[3] = ts.SyncByte, byte(pid>>8), byte(pid), 0x30
	p[4], p[5] = byte(ts.PacketSize-5-len(nal)), 0
	copy(p[ts.PacketSize-len(nal):], nal)
	return p
}

// soundBefore reads the end of what the channel sent before its start point:
// the counter of the next packet of the sound (-1: none seen) and the PTS its
// next frames begin with (-1: not known).
func soundBefore(past []byte, pid uint16) (cc int, pts int64) {
	cc, pts = -1, -1
	last := int64(-1)
	for b := past; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if ts.PID(p) != pid || !ts.HasPayload(p) {
			continue
		}
		cc = int(ts.CC(p)+1) & 15
		if t, _, ok := ts.PESTimes(p); ok && ts.PUSI(p) {
			if pts = -1; last >= 0 {
				pts = ts.Add(t, ts.Diff(t, last))
			}
			last = t
		}
	}
	return cc, pts
}

func clone(list []ts.Stream) []ts.Stream {
	out := slices.Clone(list)
	for i := range out {
		out[i].Info = slices.Clone(out[i].Info)
	}
	return out
}

// Size is the memory the clip takes.
func (c *Clip) Size() int { return len(c.pkts) }

// Before returns the clip as the stream that leads to head, a channel's
// output from a start point on; past is what the channel sent just before it
// (the sound often begins later in head than the picture). nil when the
// channel's format is no longer the one the clip was made for, or the two do
// not tell.
func (c *Clip) Before(past, head []byte) []byte {
	streams, pcrPID, ok := tables(head)
	if !ok || !slices.EqualFunc(streams, c.streams, func(a, b ts.Stream) bool { return a.PID == b.PID && a.Type == b.Type }) {
		return nil
	}
	if v := probe.Probe(head).Video; v == nil || v.Codec != c.codec || v.Width != c.width || v.Height != c.heigh {
		return nil
	}
	vpid, apid := firstOf(streams)
	var (
		out       []byte
		key       = int64(-1) // the DTS of the channel's keyframe
		pcr       = int64(-1)
		next      = map[uint16]int{} // the first counter of a PID in the channel
		heard     = int64(-1)        // the PTS of the first sound in head
		firstKept = false
	)
	for b := head; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		pid := ts.PID(p)
		if _, seen := next[pid]; !seen && ts.HasPayload(p) {
			next[pid] = int(ts.CC(p))
		}
		if !firstKept && pid != vpid && pid != apid && pid != 0x1FFF && ts.HasPayload(p) { // PAT and PMT
			out = append(out, p...)
			ts.SetCC(out[len(out)-ts.PacketSize:], ts.CC(p)-1)
		}
		if t, ok := ts.PCR(p); ok && pcr < 0 {
			pcr = t
		}
		if pid == apid && heard < 0 && ts.PUSI(p) {
			if t, _, ok := ts.PESTimes(p); ok {
				heard = t
			}
		}
		if pid == vpid {
			firstKept = true
			if key < 0 && ts.PUSI(p) {
				if _, dts, ok := ts.PESTimes(p); ok {
					key = dts
				}
			}
		}
	}
	if key < 0 || !firstKept {
		return nil
	}
	sound := int64(-1) // the PTS the channel's sound begins with
	if apid != 0 {
		cc, pts := soundBefore(past, apid)
		if _, seen := next[apid]; !seen {
			if cc < 0 {
				return nil
			}
			next[apid] = cc
		}
		if sound = pts; heard >= 0 {
			sound = heard
		}
	}
	lead := int64(ts.ClockHz / 2)
	if l := ts.Diff(key, pcr); pcr >= 0 && l > 0 && l < 5*ts.ClockHz {
		lead = l
	}
	shift := ts.Diff(key, c.end)
	clock := shift + c.lead - lead // the clip's clock is as far before its pictures as the channel's
	pkts := c.until(sound, shift)
	count := map[uint16]int{}
	for b := pkts; len(b) > 0; b = b[ts.PacketSize:] {
		if ts.HasPayload(b[:ts.PacketSize]) {
			count[ts.PID(b)]++
		}
	}
	cc := map[uint16]uint8{}
	for from, to := range map[uint16]uint16{c.vpid: vpid, c.apid: apid} {
		if to != 0 {
			cc[to] = uint8(next[to] - count[from] - 1) //nolint:gosec // only the lowest four bits count
		}
	}
	for b := pkts; len(b) > 0; b = b[ts.PacketSize:] {
		var q [ts.PacketSize]byte
		copy(q[:], b)
		to := vpid
		if ts.PID(q[:]) == c.apid && c.apid != 0 {
			to = apid
		}
		ts.SetPID(q[:], to)
		ts.ShiftPCR(q[:], clock)
		if _, has := ts.PCR(q[:]); has && to != pcrPID {
			k := q
			PCROnly(k[:])
			ts.SetPID(k[:], pcrPID)
			ts.SetCC(k[:], cc[pcrPID])
			out = append(out, k[:]...)
			dropPCR(q[:])
		}
		if ts.PUSI(q[:]) {
			ts.ShiftPES(q[:], shift)
		}
		if ts.HasPayload(q[:]) {
			cc[to]++
		}
		ts.SetCC(q[:], cc[to])
		out = append(out, q[:]...)
	}
	return out
}

// until returns the clip's packets without the frames of its sound that would
// last beyond the channel's (at sound, once the clip is moved by shift; -1:
// not known, all of them stay).
func (c *Clip) until(sound, shift int64) []byte {
	if sound < 0 || c.apid == 0 {
		return c.pkts
	}
	out := make([]byte, 0, len(c.pkts))
	last, frame, over := int64(-1), int64(0), false
	for b := c.pkts; len(b) > 0; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if ts.PID(p) == c.apid {
			if t, _, ok := ts.PESTimes(p); ok && ts.PUSI(p) {
				if last >= 0 {
					frame = ts.Diff(t, last)
				}
				last = t
				over = over || ts.Diff(ts.Add(t, frame+shift), sound) > 90 // a millisecond of rounding
			}
			if over {
				continue
			}
		}
		out = append(out, p...)
	}
	return out
}
