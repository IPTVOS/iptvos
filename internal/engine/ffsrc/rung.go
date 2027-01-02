package ffsrc

import (
	"strconv"
	"strings"
	"time"
)

// A Rung is the conversion of a running channel's picture to one of its lower
// qualities (internal/engine/ladder). It counts against the server's limits
// as any other conversion and gives way to the channels' own ones. Only the
// picture goes through FFmpeg, and every picture keeps its timestamp and every
// keyframe its place.
type Rung struct {
	r *Runner
	j *conv
	p Profile
}

// Rung asks for room for the lower quality name of a channel. State tells
// whether there is any. Leave gives it back.
func (r *Runner) Rung(name string, p Profile) *Rung {
	if p.Hardware != HardwareCPU {
		r.Detect()
	}
	p.Codec, p.Logo, p.FPS, p.Keyframe = "", nil, 0, 0
	j := &conv{channel: name, extra: true}
	r.admit(j, p)
	return &Rung{r: r, j: j, p: p}
}

// State is what the report says about it: no encoder means it does not run.
func (g *Rung) State() JobState {
	h := &g.r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	return JobState{Encoder: g.j.enc, Note: g.j.note, Detail: g.j.detail, CPU: g.j.cpu}
}

// Start starts FFmpeg: it reads the channel's picture as MPEG-TS and writes
// the converted one.
func (g *Rung) Start() (*Filter, error) {
	enc, device, onCard := g.r.how(g.j)
	as := g.r.transcodeAS()
	if onCard { // a card's driver maps far more address space than it uses
		as = 0
	}
	g.r.hw.mu.Lock()
	profile := g.p
	g.r.hw.mu.Unlock()
	p, err := g.r.startIO(profile.rungArgs(enc, device), true, transcodeNice, as)
	if err != nil {
		return nil, err
	}
	p.hard = true // what it still holds when it is stopped is of no use
	g.r.runs(g.j, p.cmd.Process.Pid, p.stop)
	return &Filter{p: p}, nil
}

// Limit sets the highest bit rate (kbit/s) of the next Start.
func (g *Rung) Limit(kbps int) {
	g.r.hw.mu.Lock()
	g.p.MaxKbps = kbps
	g.r.hw.mu.Unlock()
}

// Ended says that FFmpeg is gone as it should be.
func (g *Rung) Ended() { g.r.runs(g.j, 0, nil) }

// Failed says that FFmpeg failed with why after it ran for ran: State tells
// whether it may be started again, on the processor after a card.
func (g *Rung) Failed(why string, ran time.Duration) {
	g.r.runs(g.j, 0, nil)
	if enc, _, _ := g.r.how(g.j); enc == "" { // the server's limit ended it
		return
	}
	if why == "" {
		why = "it ended"
	}
	g.r.hw.mu.Lock()
	profile := g.p
	g.r.hw.mu.Unlock()
	g.r.failed(g.j, profile, short(redact(why)), ran)
}

// Leave gives the room back.
func (g *Rung) Leave() { g.r.leave(g.j) }

// rungArgs are FFmpeg's arguments for a lower quality.
func (p Profile) rungArgs(enc, device string) []string {
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error"}
	switch enc {
	case EncVAAPI:
		args = append(args, "-vaapi_device", device)
	case EncNVENC:
		args = append(args, "-hwaccel", "cuda")
	}
	args = append(args, "-copyts", "-protocol_whitelist", "pipe", "-analyzeduration", "500000", "-threads", "4", "-f", "mpegts", "-i", "pipe:0",
		"-map", "0:v:0", "-vf", strings.Join([]string{"bwdif=mode=send_frame:deint=interlaced",
			"scale=w=-2:h='2*trunc(min(" + strconv.Itoa(p.Height) + ",ih)/2)'", pixFmt(enc)}, ","),
		"-an", "-dn", "-sn", "-filter_threads", "2",
		// no picture is repeated, left out or moved
		"-fps_mode", "passthrough", "-enc_time_base", "1:90000")
	args = append(args, p.encoderArgs(enc)...)
	return append(args, "-force_key_frames", "source",
		"-avoid_negative_ts", "disabled", "-muxdelay", "0", "-muxpreload", "0",
		"-flush_packets", "1", "-f", "mpegts", "pipe:1")
}
