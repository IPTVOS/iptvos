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
)

// A push sends a channel to another platform (RTMP, RTMPS, SRT): FFmpeg reads
// the channel's MPEG-TS on its stdin and publishes it. The picture is passed
// unchanged. For RTMP the sound becomes AAC stereo, the one kind every platform
// takes, which costs next to nothing.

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
	case "srt":
		if u.Port() == "" {
			return errors.New("bad push address: no port")
		}
	default:
		return errors.New("bad push address: rtmp, rtmps or srt")
	}
	return nil
}

func pushArgs(target string, timeout time.Duration) []string {
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error", "-progress", "pipe:1", "-stats_period", "2",
		"-protocol_whitelist", "pipe", "-f", "mpegts", "-i", "pipe:0", "-map", "0:v:0?", "-dn", "-sn", "-c:v", "copy"}
	if strings.HasPrefix(strings.ToLower(target), "srt:") {
		return append(args, "-map", "0:a?", "-c:a", "copy", "-f", "mpegts", target)
	}
	return append(args, "-map", "0:a:0?", "-c:a", "aac", "-b:a", "160k", "-ac", "2", "-ar", "48000", "-af", "aresample=async=1000",
		"-flvflags", "no_duration_filesize", "-rw_timeout", strconv.FormatInt(timeout.Microseconds(), 10), "-f", "flv", target)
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
	go progress(p.out, func(n int64) { last.Store(time.Now().UnixNano()); sent(n) })
	var readErr atomic.Pointer[error]
	go func() {
		defer p.in.Close()
		b := make([]byte, 64<<10/188*188)
		for {
			n, err := read(ctx, b)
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
			return pushError(p.stderr.all(), target)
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

// pushError is why FFmpeg ended by itself: its first line names the cause
// (the following ones only say that the output failed). What the address holds
// behind the host is taken out: a platform may repeat the stream key in its
// answer.
func pushError(stderr, target string) error {
	for _, line := range strings.Split(stderr, "\n") {
		line = redact(strings.TrimSpace(fromRe.ReplaceAllString(strings.TrimSpace(line), "")))
		if line == "" {
			continue
		}
		if u, err := url.Parse(target); err == nil {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			parts = append(parts[min(1, len(parts)):], u.RawQuery) // the first is the application ("live")
			for _, v := range u.Query() {
				parts = append(parts, v...)
			}
			if pw, ok := u.User.Password(); ok {
				parts = append(parts, pw)
			}
			slices.SortFunc(parts, func(a, b string) int { return len(b) - len(a) })
			for _, k := range parts {
				if len(k) > 3 {
					line = strings.ReplaceAll(line, k, "…")
				}
			}
		}
		return errors.New(line)
	}
	return errors.New("the platform ended the connection")
}
