package ffsrc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// A push sends a channel to another platform (RTMP, RTMPS): FFmpeg reads
// the channel's MPEG-TS on its stdin and publishes it. The picture is passed
// unchanged; the sound becomes AAC stereo, the one kind every platform takes,
// which costs next to nothing.

// pushStall is how long a push may send nothing before it is started again.
const pushStall = 30 * time.Second

// CheckPush tells whether target can be pushed to.
func CheckPush(target string) error {
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || strings.ContainsAny(target, " \t\r\n") {
		return errors.New("bad push address")
	}
	switch strings.ToLower(u.Scheme) {
	case "rtmp", "rtmps":
		if strings.Trim(u.Path, "/") == "" {
			return errors.New("bad push address: no application and stream key")
		}
	default:
		return errors.New("bad push address: rtmp or rtmps")
	}
	return nil
}

// ErrPushChanged: the channel's codecs changed (another source), which the
// running FFmpeg does not follow.
var ErrPushChanged = errors.New("the channel's codecs changed")

// codecWatch follows the codecs of a channel's output in its program map
// tables.
type codecWatch struct {
	pat, pmt ts.Section
	pid      int // of the PMT; 0: not known
	codecs   string
	streams  ts.PMT // the last table
}

// changed tells whether the codecs in b (whole packets) differ from before.
func (w *codecWatch) changed(b []byte) bool {
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		switch pid := int(ts.PID(p)); {
		case p[0] != ts.SyncByte:
		case pid == ts.PIDPAT:
			if sec, ok := w.pat.Write(p); ok {
				if _, pmt, ok := ts.ParsePAT(sec); ok {
					w.pid = int(pmt)
				}
			}
		case pid == w.pid && w.pid != 0:
			sec, ok := w.pmt.Write(p)
			if !ok {
				continue
			}
			m, ok := ts.ParsePMT(sec)
			if !ok {
				continue
			}
			w.streams = m
			now := codecsOf(m)
			if w.codecs != "" && now != w.codecs {
				return true
			}
			w.codecs = now
		}
	}
	return false
}

// codecsOf names the stream types of m, and what private streams say of
// their codec (a registration, AC-3, E-AC-3, DTS, AAC, an extension).
func codecsOf(m ts.PMT) string {
	var b strings.Builder
	for _, s := range m.Streams {
		fmt.Fprintf(&b, "%d", s.Type)
		for in := s.Info; len(in) >= 2 && len(in) >= 2+int(in[1]); in = in[2+int(in[1]):] {
			switch in[0] {
			case 0x05:
				fmt.Fprintf(&b, ":%x", in[2:2+int(in[1])])
			case 0x6A, 0x7A, 0x7B, 0x7C, 0x7F:
				fmt.Fprintf(&b, ":%d", in[0])
			}
		}
		b.WriteByte(' ')
	}
	return b.String()
}

func pushArgs(target string, timeout time.Duration) []string {
	return []string{"-hide_banner", "-nostats", "-loglevel", "error", "-progress", "pipe:1", "-stats_period", "2",
		"-protocol_whitelist", "pipe", "-f", "mpegts", "-i", "pipe:0", "-map", "0:v:0?", "-map", "0:a:0?", "-dn", "-sn",
		"-c:v", "copy", "-c:a", "aac", "-b:a", "160k", "-ac", "2", "-ar", "48000", "-af", "aresample=async=1000",
		"-flvflags", "no_duration_filesize", "-rw_timeout", strconv.FormatInt(timeout.Microseconds(), 10), "-f", "flv", target}
}

// Push publishes what read gives to target until ctx ends, read fails or the
// platform ends it. sent gets the bytes sent so far, every two seconds. The
// error names the address without its stream key.
func (r *Runner) Push(ctx context.Context, target string, read func(context.Context, []byte) (int, error), sent func(int64)) error {
	if err := CheckPush(target); err != nil {
		return err
	}
	p, err := r.startIO(pushArgs(target, r.Timeout), true, 0, r.RlimitAS)
	if err != nil {
		return fmt.Errorf("ffmpeg: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var last atomic.Int64 // when it last sent something
	last.Store(time.Now().UnixNano())
	var some atomic.Bool // it got as far as sending
	go progress(p.out, func(n int64) { last.Store(time.Now().UnixNano()); some.Store(true); sent(n) })
	var readErr atomic.Pointer[error]
	go func() {
		defer p.in.Close()
		b := make([]byte, 64<<10/188*188)
		var watch codecWatch
		for {
			n, err := read(ctx, b)
			if err == nil && watch.changed(b[:n]) {
				err = ErrPushChanged
			}
			if err != nil {
				readErr.Store(&err)
				return
			}
			if _, err := p.in.Write(b[:n]); err != nil {
				return // FFmpeg is gone
			}
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-p.done:
			p.stop()
			if err := readErr.Load(); err != nil {
				return *err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return pushError(p.stderr.all(), target, some.Load())
		case <-ctx.Done():
			p.stop()
			return ctx.Err()
		case <-tick.C:
			if time.Since(time.Unix(0, last.Load())) > pushStall {
				p.stop()
				return fmt.Errorf("nothing sent for %d seconds", int(pushStall.Seconds()))
			}
		}
	}
}

// progress reads FFmpeg's -progress output: total_size is what it wrote.
func progress(out io.Reader, grown func(int64)) {
	var size int64
	s := bufio.NewScanner(out)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "total_size="); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > size {
				size = n
				grown(n)
			}
		}
	}
}

var fromRe = regexp.MustCompile(`^(\[[^\]]* @ 0x[0-9a-f]+\] )+`)

// pushNoise are messages about single frames, no reason to end.
var pushNoise = regexp.MustCompile(`(?i)header missing|submitting packet|while decoding|decode error|non-existing|no frame|timestamps? |\bdts\b|\bpts\b`)

// pushLost is the line that says how a running push lost the platform.
var pushLost = regexp.MustCompile(`(?i)broken pipe|connection (reset|refused|timed out)|timed out|input/output error|end of file`)

// pushError is why FFmpeg ended by itself. When nothing was sent yet its first
// line names the cause (the following ones only say that the output failed),
// later the one about the connection. What the address holds behind its
// application is taken out: a platform may repeat the stream key in its answer.
func pushError(stderr, target string, sending bool) error {
	var lines []string
	all := strings.Split(stderr, "\n")
	if len(stderr) >= tailSize { // its beginning is cut off, maybe within the key
		all = all[1:]
	}
	for _, line := range all {
		if line = strings.TrimSpace(fromRe.ReplaceAllString(strings.TrimSpace(line), "")); line != "" && !pushNoise.MatchString(line) {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return errors.New("the platform ended the connection")
	}
	line := lines[0]
	if sending {
		line = lines[len(lines)-1]
		if i := slices.IndexFunc(lines, pushLost.MatchString); i >= 0 {
			line = lines[i]
		}
	}
	if strings.Contains(line, "incompatible with output codec") || strings.Contains(line, "not compatible with flv") {
		return errors.New("the picture has a codec that cannot be sent over RTMP")
	}
	return errors.New(hideKey(redact(line), target))
}

// hideKey takes the parts of target behind its application out of line, as
// they are written and as they are read.
func hideKey(line, target string) string {
	_, rest, _ := strings.Cut(target, "://")
	host, path, _ := strings.Cut(rest, "/")
	_, secret, ok := strings.Cut(path, "/")
	if !ok {
		secret = path
	}
	parts := []string{secret}
	if login, _, ok := strings.Cut(host, "@"); ok {
		parts = append(parts, login)
	}
	parts = append(parts, strings.FieldsFunc(secret, func(r rune) bool { return strings.ContainsRune("/?&=#\"'<>", r) })...)
	for _, p := range slices.Clone(parts) {
		if d, err := url.PathUnescape(p); err == nil && d != p {
			parts = append(parts, d)
		}
	}
	slices.SortFunc(parts, func(a, b string) int { return len(b) - len(a) })
	for _, k := range parts {
		if len(k) > 3 {
			line = strings.ReplaceAll(line, k, "…")
		}
	}
	return line
}
