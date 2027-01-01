package ffx

import (
	"context"
	"strconv"
	"strings"
)

// A transport stream carries AAC with a header on every frame, so a recording
// may go from stereo to 5.1 where a programme starts. MP4 states the channels
// and the sample rate once: such audio copied into it does not decode from
// the change on. AACVaries finds it, and Decide encodes the audio then.

// AACVaries reads the headers of the AAC streams of a transport stream and
// marks those whose channels or sample rate change (Stream.Varies, with the
// channels most of it has). Nothing is decoded, but the file is read once per
// stream. A file that cannot be read that way is left as probed.
func (r *Runner) AACVaries(ctx context.Context, path string, p *Probe) {
	if !strings.Contains(p.Format, "mpegts") {
		return
	}
	for i := range p.Streams {
		s := &p.Streams[i]
		if s.Type != "audio" || s.Codec != "aac" {
			continue
		}
		var h adtsHeaders
		args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error"}, SourceInput(path)...)
		args = append(args, "-map", "0:"+strconv.Itoa(s.Index), "-c", "copy", "-f", "adts", "pipe:1")
		var errb tailBuffer
		if err := r.stream(ctx, r.FFmpeg, args, &h, &errb); err != nil {
			r.Log.Warn("ffx: AAC headers not read", "stream", s.Index, "err", err)
			continue
		}
		if ch, varies := h.result(); varies {
			s.Varies = true
			if ch > 0 {
				s.Channels = ch
			}
		}
	}
}

// adtsHeaders counts the configurations (sample rate index and channel
// configuration) in an ADTS stream written to it.
type adtsHeaders struct {
	buf  []byte
	skip int // bytes of the current frame still to come
	n    map[[2]byte]int
}

// adtsMin: a change shorter than this many frames (about a second) is a
// damaged header rather than another programme.
const adtsMin = 40

func (h *adtsHeaders) Write(p []byte) (int, error) {
	n := len(p)
	if h.n == nil {
		h.n = map[[2]byte]int{}
	}
	for len(p) > 0 {
		if h.skip > 0 {
			k := min(h.skip, len(p))
			h.skip -= k
			p = p[k:]
			continue
		}
		k := min(7-len(h.buf), len(p))
		h.buf, p = append(h.buf, p[:k]...), p[k:]
		if len(h.buf) < 7 {
			break
		}
		b := h.buf
		size := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5])>>5
		if b[0] != 0xff || b[1]&0xf6 != 0xf0 || size < 7 { // not a header: look one byte further
			h.buf = append(h.buf[:0], h.buf[1:]...)
			continue
		}
		h.n[[2]byte{b[2] >> 2 & 15, b[2]&1<<2 | b[3]>>6}]++
		h.skip, h.buf = size-7, h.buf[:0]
	}
	return n, nil
}

// result: the channels of most frames (0: the stream does not say), and
// whether there is more than one configuration.
func (h *adtsHeaders) result() (channels int, varies bool) {
	most, kinds := 0, 0
	for c, n := range h.n {
		if n >= adtsMin {
			kinds++
		}
		if n > most {
			most, channels = n, int(c[1])
		}
	}
	if channels == 7 {
		channels = 8 // configuration 7 is 7.1
	}
	return channels, kinds > 1
}
