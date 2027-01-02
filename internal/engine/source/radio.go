package source

// Internet radio: MP3 or AAC (ADTS) frames over HTTP, as Icecast and
// Shoutcast servers and many others send them. The frames are written as an
// MPEG-TS program with one audio stream, as they are (radio.go shares the
// muxer of packed audio in HLS, hls_remux.go). What such servers do beside
// plain HTTP is dealt with here:
//
//   - the status line "ICY 200 OK" of older servers (icyDial);
//   - metadata in the middle of the audio, every icy-metaint bytes, when the
//     answer announces it (icyBody takes it out);
//   - the address of a station given as a list (.m3u, .pls) that names the
//     stream's address (stationAddress).
//
// Ogg (Vorbis, Opus) and FLAC cannot go into MPEG-TS as they are: such a
// source ends as dead with a sentence that says so.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/fmp4"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// icyDial wraps a dialer: an answer that begins "ICY " reads as HTTP/1.0.
func icyDial(dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &icyConn{Conn: c}, nil
	}
}

// icyConn looks at the first bytes a connection answers with. Whatever does
// not begin with "I" is handed on as it came, however short: the answer of a
// SOCKS proxy to the greeting is two bytes, and the proxy then waits for the
// next question. Only an answer that may still become "ICY " is read on,
// to its fourth byte at most. (Under TLS the first bytes are a record
// header, which never begins with "I". Behind a SOCKS5 or HTTPS proxy the
// first answer is the proxy's: there the connection through it is wrapped
// once more.)
type icyConn struct {
	net.Conn
	seen bool
	pend []byte
}

const icyStart = "ICY "

func (c *icyConn) Read(p []byte) (int, error) {
	if len(c.pend) > 0 {
		n := copy(p, c.pend)
		c.pend = c.pend[n:]
		return n, nil
	}
	if c.seen || len(p) == 0 {
		return c.Conn.Read(p)
	}
	c.seen = true
	n, err := c.Conn.Read(p)
	if n == 0 || p[0] != icyStart[0] {
		return n, err
	}
	head := append(make([]byte, 0, len(icyStart)), p[:min(n, len(icyStart))]...)
	rest := append([]byte(nil), p[len(head):n]...)
	for err == nil && len(head) < len(icyStart) && string(head) == icyStart[:len(head)] {
		var more int
		more, err = c.Conn.Read(head[len(head):cap(head)])
		head = head[:len(head)+more]
	}
	if string(head) == icyStart {
		head = []byte("HTTP/1.0 ")
	}
	c.pend = append(head, rest...)
	n = copy(p, c.pend)
	c.pend = c.pend[n:]
	return n, nil // an error met on the way comes with the next read
}

// icyBody takes the metadata blocks out of a stream: after every `every`
// bytes of audio comes one byte with the block's length in units of 16.
type icyBody struct {
	r     *bufio.Reader
	every int
	left  int // audio bytes before the next block
}

func (b *icyBody) Read(p []byte) (int, error) {
	if b.left == 0 {
		n, err := b.r.ReadByte()
		if err != nil {
			return 0, err
		}
		if _, err := b.r.Discard(int(n) * 16); err != nil {
			return 0, io.ErrUnexpectedEOF
		}
		b.left = b.every
	}
	if len(p) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= n
	return n, err
}

// icyInterval reads the icy-metaint header (0: no metadata in the audio).
func icyInterval(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 || n > 1<<24 {
		return 0
	}
	return n
}

// isStationList tells whether an answer may be a list that names a radio
// stream's address: by its type, or by the path's ending.
func isStationList(ct string, u *url.URL) bool {
	t, _, _ := mime.ParseMediaType(ct)
	switch strings.ToLower(t) {
	case "audio/x-scpls", "audio/scpls", "application/pls+xml":
		return true
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".pls", ".m3u":
		return true
	}
	return false
}

// stationAddress finds the first address in a .m3u or .pls list. An HLS
// playlist (it has EXT-X tags) is not such a list.
func stationAddress(body []byte, base *url.URL) (string, bool) {
	if bytes.Contains(body, []byte("#EXT-X-")) {
		return "", false
	}
	pls := bytes.Contains(bytes.ToLower(body[:min(len(body), 64)]), []byte("[playlist]"))
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if pls { // only its File1=… lines are addresses
			k, v, ok := strings.Cut(line, "=")
			if !ok || len(k) < 5 || !strings.EqualFold(k[:4], "file") {
				continue
			}
			line = strings.TrimSpace(v)
		}
		if line == "" || line[0] == '#' {
			continue
		}
		u, err := base.Parse(line)
		if err != nil || u.Host == "" {
			continue
		}
		if s := strings.ToLower(u.Scheme); s == "http" || s == "https" {
			return u.String(), true
		}
	}
	return "", false
}

// maxListHops is how many lists may lead to the next one.
const maxListHops = 2

type audioKind int

const (
	notAudio audioKind = iota
	audioFrames
	audioOther // sound that MPEG-TS cannot carry as it is
	audioAsk   // the type does not say: look at the first bytes
)

// audioType reads a Content-Type.
func audioType(ct string) audioKind {
	t, _, _ := mime.ParseMediaType(ct)
	switch t = strings.ToLower(t); t {
	case "audio/mpeg", "audio/mp3", "audio/mpeg3", "audio/x-mpeg", "audio/aac", "audio/aacp", "audio/x-aac":
		return audioFrames
	case "audio/ogg", "application/ogg", "audio/opus", "audio/vorbis", "audio/flac", "audio/x-flac", "audio/wav", "audio/x-wav", "audio/webm":
		return audioOther
	case "", "application/octet-stream", "binary/octet-stream", "text/plain":
		return audioAsk
	}
	return notAudio
}

// audioSniff is how many bytes sniffAudio looks at: two of the longest MP3
// frames.
const audioSniff = 3000

// looksTS tells whether b is MPEG-TS, from any point in a packet.
func looksTS(b []byte) bool {
	for o := 0; o < ts.PacketSize && o+2*ts.PacketSize < len(b); o++ {
		if b[o] == ts.SyncByte && b[o+ts.PacketSize] == ts.SyncByte && b[o+2*ts.PacketSize] == ts.SyncByte {
			return true
		}
	}
	return false
}

// sniffAudio reads what the first bytes of a stream are.
func sniffAudio(b []byte) audioKind {
	switch {
	case bytes.HasPrefix(b, []byte("OggS")), bytes.HasPrefix(b, []byte("fLaC")), bytes.HasPrefix(b, []byte("RIFF")):
		return audioOther
	case bytes.HasPrefix(b, []byte("ID3")):
		return audioFrames
	}
	if looksTS(b) {
		return notAudio
	}
	for o := 0; o+audioHeader <= len(b) && o < 1500; o++ {
		if f, ok := parseAudioFrame(b[o:]); ok && f.samples > 0 && o+f.size+audioHeader <= len(b) {
			if g, ok := parseAudioFrame(b[o+f.size:]); ok && g.codec == f.codec && g.rate == f.rate {
				return audioFrames
			}
		}
	}
	return notAudio
}

// errNoTS says why a sound cannot be passed on.
var errNoTS = errors.New("this radio sends Ogg, FLAC or WAV sound, which cannot be passed on as it is: only MP3 and AAC can")

const (
	audioStart = 10 * ts.ClockHz       // the first frame's time: room for the PCR before it
	audioAhead = 20 * time.Second      // sound this far ahead of the clock waits (a file, not a station)
	audioFlush = 80 * time.Millisecond // frames are handed on at least this often
)

// runAudio writes the MP3 or AAC frames of r as MPEG-TS until r ends; it
// returns r's error. touch is called whenever frames went on.
func runAudio(ctx context.Context, r *bufio.Reader, batchN int, touch func(), sink func([]byte)) error {
	m := newHLSRemux(ctx, batchN, func(b []byte) bool { sink(b); return ctx.Err() == nil })
	m.clock = audioClock{ok: true, base: audioStart}
	defer m.out.flush() // what the station sent before it ended
	began := time.Now()
	var first audioFrame
	synced := false
	junk := 0
	for {
		b, err := r.Peek(audioHeader)
		if err != nil {
			return err
		}
		if string(b[:3]) == "ID3" && !synced {
			if _, _, err := readID3(r); err != nil {
				return io.ErrUnexpectedEOF
			}
			continue
		}
		f, ok := parseAudioFrame(b)
		if ok && !synced { // a start in the middle of a frame: the next one must follow
			next, err := r.Peek(f.size + audioHeader)
			if err != nil {
				return err
			}
			g, again := parseAudioFrame(next[f.size:])
			ok = again && g.codec == f.codec && g.rate == f.rate
		}
		if !ok || f.samples == 0 {
			if junk++; junk > remuxMaxJunk {
				return transientErr(errors.New("no MP3 or AAC frames in the answer"))
			}
			synced = false
			_, _ = r.Discard(1)
			continue
		}
		data, err := r.Peek(f.size)
		if err != nil {
			return err
		}
		if m.w == nil || f.codec != first.codec || f.rate != first.rate || f.adts != first.adts {
			if err := m.packedStream(f); err != nil {
				return err
			}
			first = f
		}
		synced, junk = true, 0
		at := m.clock.next(f)
		if err := m.write(m.tracks[0], at, at, [][]byte{append([]byte(nil), data...)}); err != nil {
			return err
		}
		_, _ = r.Discard(f.size)
		m.out.flushAfter(audioFlush)
		touch()
		if m.gone {
			return context.Cause(ctx)
		}
		played := time.Duration(at-audioStart) * time.Second / ts.ClockHz
		for d := played - time.Since(began) - audioAhead; d > 0 && ctx.Err() == nil; d = played - time.Since(began) - audioAhead {
			m.out.flush()
			sleepCtx(ctx, min(d, 200*time.Millisecond))
			touch()
		}
	}
}

// audioBody prepares an answer's body: without the metadata blocks, and
// read ahead far enough to tell what it is.
func audioBody(body io.Reader, metaint int) *bufio.Reader {
	if metaint > 0 {
		body = &icyBody{r: bufio.NewReaderSize(body, 16<<10), every: metaint, left: metaint}
	}
	return bufio.NewReaderSize(body, 64<<10)
}

// touchAt makes runAudio's touch for a session's stall watchdog.
func touchAt(began time.Time, last *atomic.Int64) func() {
	return func() { last.Store(int64(time.Since(began))) }
}

// ICYDial is icyDial for others who open a station's address (the panel's
// check of a source).
func ICYDial(dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return icyDial(dial)
}

// MayBeStationList tells by an answer's type and address whether its body
// may be a station's .m3u or .pls list; StationAddress then reads it.
func MayBeStationList(contentType string, u *url.URL) bool {
	return isStationList(contentType, u) || isPlaylistType(contentType)
}

// StationAddress is the address a station's list names (false: it is none,
// or an HLS playlist).
func StationAddress(body []byte, base *url.URL) (string, bool) { return stationAddress(body, base) }

// Station tells what an answer with this type and these first bytes is:
// "mp3" or "aac" (a radio station this reader passes on as it is), "other"
// (sound that MPEG-TS cannot carry as it is) or "" (no station).
func Station(contentType string, head []byte) string {
	kind, sniffed := audioType(contentType), sniffAudio(head)
	switch {
	case sniffed == audioOther, kind == audioOther && sniffed != audioFrames:
		return "other"
	case sniffed != audioFrames && kind != audioFrames:
		return ""
	}
	if bytes.HasPrefix(head, []byte("ID3")) && len(head) >= 10 {
		head = head[min(len(head), 10+int(syncsafe(head[6:10]))):]
	}
	for o := 0; o+audioHeader <= len(head); o++ {
		if f, ok := parseAudioFrame(head[o:]); ok && f.samples > 0 {
			if f.codec == fmp4.AAC {
				return "aac"
			}
			return "mp3"
		}
	}
	if strings.Contains(strings.ToLower(contentType), "aac") {
		return "aac"
	}
	return "mp3"
}

// ErrNoTS is the sentence for sound that cannot be passed on.
var ErrNoTS = errNoTS
