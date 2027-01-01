// Package picture makes a small still picture of a running channel from its
// own output: the newest complete keyframe is cut out of the channel's
// buffer (Cutter), one FFmpeg decodes that single frame and writes a JPEG
// (Args). Nothing is read from a provider and no viewer waits for it. The
// agent's scheduler is internal/engine/agent/pictures.go.
package picture

import (
	"bytes"
	"errors"
	"fmt"
	"image/jpeg"
	"strconv"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Limits. Agent and panel both keep to them.
const (
	Width     = 320         // a 16:9 picture is Width × Height; another shape fits into it
	Height    = 180         //
	MaxBytes  = 64 << 10    // the largest JPEG taken
	MaxFrame  = 6 << 20     // the largest keyframe decoded (as MPEG-TS)
	MaxPixels = 8192 * 4320 // the largest picture decoded
	maxHead   = 64 << 10    // a picture's first bytes that must tell whether it is a keyframe
	maxScan   = 12 << 20    // how much output is looked through for one keyframe
)

// Errors of a Cutter.
var (
	// ErrScrambled: the channel's video is encrypted; there is nothing to decode.
	ErrScrambled = errors.New("the video is scrambled")
	// ErrNoVideo: the channel has no video stream a picture is made of.
	ErrNoVideo = errors.New("no video stream")
	// ErrTooLarge: no complete keyframe within the limits.
	ErrTooLarge = errors.New("no keyframe within the size limit")
)

// Cutter cuts the first complete keyframe out of MPEG-TS packets that begin
// at a start point (PAT, PMT, then the keyframe or a few frames before it).
// The zero value is ready.
type Cutter struct {
	pat, pmt ts.Section
	pmtPID   uint16
	prog     uint16
	video    ts.Stream
	have     bool // the video stream is known

	frame    []byte // the access unit's packets
	head     []byte // its first elementary bytes, until key is decided
	in       bool   // inside an access unit that is, or may be, a keyframe
	decided  bool
	scanned  int
	complete bool

	// Fields: the access unit after the keyframe's start belongs to it too
	// (interlaced video that sends each field on its own).
	Fields bool
	second bool
}

// Write takes whole packets; done: Frame has the keyframe (the rest of b was
// not looked at).
func (c *Cutter) Write(b []byte) (done bool, err error) {
	for ; len(b) >= ts.PacketSize && !c.complete; b = b[ts.PacketSize:] {
		if c.scanned += ts.PacketSize; c.scanned > maxScan {
			return false, ErrTooLarge
		}
		if err := c.packet(b[:ts.PacketSize]); err != nil {
			return false, err
		}
	}
	return c.complete, nil
}

func (c *Cutter) packet(p []byte) error {
	if p[0] != ts.SyncByte {
		return nil
	}
	switch pid := ts.PID(p); {
	case pid == ts.PIDPAT:
		if sec, ok := c.pat.Write(p); ok && !c.have {
			if prog, pmt, ok := ts.ParsePAT(sec); ok && pmt != c.pmtPID {
				c.prog, c.pmtPID, c.pmt = prog, pmt, ts.Section{}
			}
		}
		return nil
	case c.pmtPID != 0 && pid == c.pmtPID && !c.have:
		sec, ok := c.pmt.Write(p)
		if !ok {
			return nil
		}
		m, ok := ts.ParsePMT(sec)
		if !ok {
			return nil
		}
		for _, s := range m.Streams {
			if ts.IsVideo(s.Type) {
				c.video, c.have = s, true
				return nil
			}
		}
		return ErrNoVideo
	case !c.have || pid != c.video.PID || !ts.HasPayload(p):
		return nil
	}
	if p[3]&0xC0 != 0 { // transport scrambling control
		return ErrScrambled
	}
	if ts.PUSI(p) {
		if c.in && c.decided && c.Fields && !c.second {
			c.second = true
			c.frame = append(c.frame, p...)
			return nil
		}
		if c.in && c.decided { // the next access unit: the keyframe is whole
			c.complete = true
			return nil
		}
		c.in, c.decided, c.frame, c.head = true, false, c.frame[:0], c.head[:0]
		if !ts.KnownKey(c.video.Type) { // only its random access indicator can tell
			c.in = ts.RAI(p)
			c.decided = c.in
		} else {
			c.head = append(c.head, ts.PESData(p)...)
		}
	} else if c.in && !c.decided {
		c.head = append(c.head, ts.Payload(p)...)
	}
	if !c.in {
		return nil
	}
	if !c.decided {
		decided, key := ts.KeyStart(c.video.Type, c.head)
		switch {
		case decided && key:
			c.decided = true
		case decided || len(c.head) > maxHead:
			c.in = false
			return nil
		}
	}
	if len(c.frame)+ts.PacketSize > MaxFrame {
		return ErrTooLarge
	}
	c.frame = append(c.frame, p...)
	return nil
}

// Frame is the keyframe as MPEG-TS with tables that name the video alone.
func (c *Cutter) Frame() []byte {
	out := make([]byte, 2*ts.PacketSize, 2*ts.PacketSize+len(c.frame))
	prog, pmtPID := max(c.prog, 1), c.pmtPID
	ts.BuildPAT(out[:ts.PacketSize], prog, pmtPID, 0, 0)
	m := ts.PMT{Program: prog, PCRPID: c.video.PID, Streams: []ts.Stream{c.video}}
	if !ts.BuildPMT(out[ts.PacketSize:2*ts.PacketSize], pmtPID, m, 0, 0) {
		m.Streams[0].Info = nil
		ts.BuildPMT(out[ts.PacketSize:2*ts.PacketSize], pmtPID, m, 0, 0)
	}
	return append(out, c.frame...)
}

// Args are FFmpeg's arguments: one frame from MPEG-TS on stdin to a JPEG on
// stdout, in its display shape within Width × Height, on one thread.
func Args() []string {
	w, h := strconv.Itoa(Width), strconv.Itoa(Height)
	wide := "gte(dar," + w + "/" + h + ")"
	return []string{"-hide_banner", "-nostdin", "-loglevel", "error",
		"-threads", "1", "-flags", "+output_corrupt", "-protocol_whitelist", "pipe",
		"-max_pixels", strconv.Itoa(MaxPixels),
		"-f", "mpegts", "-i", "pipe:0",
		"-map", "0:v:0", "-frames:v", "1", "-filter_threads", "1",
		"-vf", "scale=w='if(" + wide + "," + w + ",max(2,trunc(" + h + "*dar/2)*2))':h='if(" + wide + ",max(2,trunc(" + w + "/dar/2)*2)," + h + ")':flags=area,setsar=1",
		"-pix_fmt", "yuvj420p", "-c:v", "mjpeg", "-threads", "1", "-q:v", "5",
		"-f", "mjpeg", "pipe:1"}
}

// Check tells whether b is a picture as Args makes it: a whole JPEG of at
// most MaxBytes, no larger than Width × Height.
func Check(b []byte) error {
	if len(b) > MaxBytes {
		return fmt.Errorf("picture of %d bytes: at most %d", len(b), MaxBytes)
	}
	if !bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}) || !bytes.HasSuffix(b, []byte{0xFF, 0xD9}) {
		return errors.New("not a JPEG")
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("not a JPEG: %w", err)
	}
	if c.Width < 1 || c.Height < 1 || c.Width > Width || c.Height > Height {
		return fmt.Errorf("picture of %d×%d: at most %d×%d", c.Width, c.Height, Width, Height)
	}
	return nil
}
