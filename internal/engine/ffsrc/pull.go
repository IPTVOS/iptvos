package ffsrc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
)

// Uses tells whether the runner reads spec (source.ViaFFmpeg).
func Uses(spec source.Spec) bool { return source.ViaFFmpeg(spec) }

// Run reads one source session (channel.Runner): a pull source or a
// playout list. It always returns a *source.Error.
func (r *Runner) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	if err := spec.Validate(); err != nil {
		return &source.Error{Kind: source.KindDead, Err: err}
	}
	if !source.ViaFFmpeg(spec) {
		return &source.Error{Kind: source.KindDead, Err: errors.New("not a source FFmpeg reads")}
	}
	if spec.Playout != nil {
		return r.runPlayout(ctx, spec.Playout, stall, sink)
	}
	return r.runPull(ctx, spec, stall, sink)
}

// isHTTPFile: an HTTP(S) source (an MP4, MOV or FLV file): paced, as
// FFmpeg reads it faster than real time.
func isHTTPFile(u *url.URL) bool {
	return u.Scheme == "http" || u.Scheme == "https"
}

// pullArgs is FFmpeg's command line for a pull source: the input with
// only the protocols its scheme needs, every stream copied into MPEG-TS on
// stdout (the normalizer picks the streams it passes).
func pullArgs(spec source.Spec, timeout time.Duration) []string {
	return pullArgsVia(spec, spec.Proxy, timeout)
}

// pullArgsVia is pullArgs with the HTTP proxy to go through ("": none).
func pullArgsVia(spec source.Spec, proxy string, timeout time.Duration) []string {
	u, _ := url.Parse(spec.URL)
	scheme := strings.ToLower(u.Scheme)
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error",
		"-rw_timeout", strconv.FormatInt(timeout.Microseconds(), 10)}
	switch scheme {
	case "http", "https":
		ua := spec.UserAgent
		if ua == "" {
			ua = "Mozilla/5.0"
		}
		protocols := "http,https,tls,tcp"
		if proxy != "" {
			protocols += ",httpproxy" // FFmpeg's CONNECT, for https
		}
		args = append(args, "-protocol_whitelist", protocols, "-user_agent", ua)
		if proxy != "" {
			args = append(args, "-http_proxy", proxy)
		}
		var h strings.Builder
		if spec.Cookie != "" {
			h.WriteString("Cookie: " + spec.Cookie + "\r\n")
		}
		keys := make([]string, 0, len(spec.Headers))
		for k := range spec.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			h.WriteString(k + ": " + spec.Headers[k] + "\r\n")
		}
		if h.Len() > 0 {
			args = append(args, "-headers", h.String())
		}
	case "rtmp", "rtmps":
		args = append(args, "-protocol_whitelist", "rtmp,rtmps,tcp,tls")
	case "srt":
		args = append(args, "-protocol_whitelist", "srt,udp")
	}
	args = append(args, inputOptions(spec)...)
	args = append(args, "-i", spec.URL, "-map", "0:v?", "-map", "0:a?", "-dn", "-sn", "-c", "copy")
	if scheme != "http" && scheme != "https" {
		args = append(args, "-flush_packets", "1") // live: no waiting for a full output buffer
	}
	return append(args, "-f", "mpegts", "pipe:1")
}

// inputOptions are the channel's settings for FFmpeg's input (plan §8):
// Generate PTS, Native Frames, the probe size and LLOD v2 (no input
// buffering, a short analysis).
func inputOptions(spec source.Spec) []string {
	var args []string
	flags := ""
	if spec.GenPTS {
		flags += "+genpts"
	}
	if spec.LowLatency {
		flags += "+nobuffer"
	}
	if flags != "" {
		args = append(args, "-fflags", flags)
	}
	if spec.LowLatency {
		args = append(args, "-flags", "low_delay", "-analyzeduration", "500000")
	}
	if spec.Probesize > 0 {
		args = append(args, "-probesize", strconv.Itoa(max(spec.Probesize, 32)))
	}
	if spec.NativeFrames {
		args = append(args, "-re")
	}
	return args
}

// runPull runs FFmpeg on a pull source. Kinds as the native readers: HTTP
// 404/410 dead; a refused connection, another status, a crash or an ended
// input transient; no output for the stall time a stall.
func (r *Runner) runPull(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	u, _ := url.Parse(spec.URL)
	if ctx.Err() != nil {
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}
	if source.Routed(spec) {
		return r.pullRouted(ctx, spec, u, stall, sink)
	}
	return r.pull(ctx, spec, spec.Proxy, u, stall, sink)
}

// pullRouted is a pull through the route's proxies. FFmpeg speaks to HTTP
// proxies only, and does not say whose fault a failure was: that is looked
// into here (proxyFault). Never directly.
func (r *Runner) pullRouted(ctx context.Context, spec source.Spec, u *url.URL, stall func() time.Duration, sink func([]byte)) error {
	if r.Proxies == nil {
		return &source.Error{Kind: source.KindTransient, Err: srcproxy.ErrNoProxy}
	}
	route := r.Proxies.Only(*spec.Route, srcproxy.KindHTTP)
	if len(route.Proxies) == 0 {
		return &source.Error{Kind: source.KindTransient, Err: errors.New("this source is a file FFmpeg reads, which goes through HTTP proxies only: its proxy choice has none")}
	}
	d := &srcproxy.Dialer{}
	err := r.Proxies.Each(ctx, route, spec.RouteKey, spec.URL, func(via *srcproxy.Proxy, answered func()) (srcproxy.Fault, string, error) {
		pu := url.URL{Scheme: "http", Host: via.Addr}
		if via.User != "" || via.Pass != "" {
			pu.User = url.UserPassword(via.User, via.Pass)
		}
		tctx, cancel := context.WithCancel(ctx)
		defer cancel()
		var mu sync.Mutex
		told, dead := false, ""
		t := time.AfterFunc(srcproxy.SilentAfter, func() { // as a start of our own readers (srcproxy.Session)
			f, why := d.Alive(tctx, *via)
			mu.Lock()
			defer mu.Unlock()
			if f == srcproxy.FaultProxy && srcproxy.Gone(why) && !told {
				dead = why
				cancel()
			}
		})
		defer t.Stop()
		err := r.pull(tctx, spec, pu.String(), u, stall, func(b []byte) {
			if len(b) > 0 {
				mu.Lock()
				first := !told
				told = true
				mu.Unlock()
				if first {
					answered()
				}
			}
			sink(b)
		})
		mu.Lock()
		defer mu.Unlock()
		switch {
		case ctx.Err() != nil || told:
			return srcproxy.FaultNone, "", err
		case dead != "":
			return srcproxy.FaultProxy, dead, &source.Error{Kind: source.KindTransient, Err: &srcproxy.Error{Fault: srcproxy.FaultProxy, Why: dead}}
		}
		f, why := proxyFault(ctx, d, *via, u, err)
		return f, why, err
	})
	var e *source.Error
	if err != nil && !errors.As(err, &e) {
		if ctx.Err() != nil {
			return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
		}
		return &source.Error{Kind: source.KindTransient, Err: err}
	}
	return err
}

// proxyFault says whose fault it was that FFmpeg got nothing through via. To
// an https address it asks the proxy for the tunnel again. To a plain one it
// asks the proxy for a sign of life, which tells a refused login too (FFmpeg
// names no 407), and then goes by the status FFmpeg names.
func proxyFault(ctx context.Context, d *srcproxy.Dialer, via srcproxy.Proxy, u *url.URL, err error) (srcproxy.Fault, string) {
	if strings.EqualFold(u.Scheme, "https") {
		c, derr := d.Tunnel(ctx, via, srcproxy.Target(u.String()))
		if derr == nil {
			c.Close()
		}
		var pe *srcproxy.Error
		if errors.As(derr, &pe) {
			return pe.Fault, pe.Why
		}
	} else if f, why := d.Alive(ctx, via); f == srcproxy.FaultProxy {
		return f, why
	}
	var e *source.Error
	if strings.EqualFold(u.Scheme, "https") || !errors.As(err, &e) {
		return srcproxy.FaultNone, ""
	}
	switch e.Status {
	case http.StatusProxyAuthRequired:
		return srcproxy.FaultProxy, srcproxy.WhyLogin
	case 0:
		return srcproxy.FaultUnclear, srcproxy.WhySilent
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return srcproxy.FaultUnclear, srcproxy.WhyRefused
	}
	return srcproxy.FaultNone, ""
}

// pull runs FFmpeg once, through the HTTP proxy when there is one.
func (r *Runner) pull(ctx context.Context, spec source.Spec, proxy string, u *url.URL, stall func() time.Duration, sink func([]byte)) error {
	p, err := r.start(pullArgsVia(spec, proxy, r.Timeout))
	if err != nil {
		return &source.Error{Kind: source.KindTransient, Err: fmt.Errorf("ffmpeg: %w", err)}
	}
	var pace *pacer
	if isHTTPFile(u) {
		pace = &pacer{lead: r.Lead, sleep: sleepCtx}
	}
	o := pump(ctx, p, stall, r.Timeout+5*time.Second, pace, nil, sink)
	switch {
	case o.stopped:
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	case o.stalled:
		return &source.Error{Kind: source.KindStall}
	case o.exitErr == nil:
		return &source.Error{Kind: source.KindTransient, Err: io.ErrUnexpectedEOF}
	}
	return classify(o.exitErr, p.stderr.all())
}

var statusRe = regexp.MustCompile(`(?:Server returned|HTTP error) (\d{3})`)

// classify turns FFmpeg's end into a source error.
func classify(exitErr error, stderr string) *source.Error {
	var ee *exec.ExitError
	if errors.As(exitErr, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return &source.Error{Kind: source.KindTransient, Err: fmt.Errorf("ffmpeg crashed: %v", ws.Signal())}
		}
	}
	status := 0
	if m := statusRe.FindStringSubmatch(stderr); m != nil {
		status, _ = strconv.Atoi(m[1])
	} else if strings.Contains(stderr, "404 Not Found") {
		status = 404
	}
	last := strings.TrimSpace(stderr)
	if i := strings.LastIndexByte(last, '\n'); i >= 0 {
		last = last[i+1:]
	}
	last = redact(last)
	if last == "" {
		last = exitErr.Error()
	}
	if status == 404 || status == 410 {
		return &source.Error{Kind: source.KindDead, Status: status, Err: errors.New(last)}
	}
	return &source.Error{Kind: source.KindTransient, Status: status, Err: fmt.Errorf("ffmpeg: %s", last)}
}

var urlRe = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s'"]+`)

// redact keeps only scheme and host of the URLs in FFmpeg's message: the
// error goes to Main and the admin views, and a stream key, an SRT
// passphrase or a provider's credentials often sit in the path, user info
// or query.
func redact(msg string) string {
	return urlRe.ReplaceAllStringFunc(msg, func(s string) string {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return "(url)"
		}
		return u.Scheme + "://" + u.Host
	})
}
