package channel

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// Options are a channel's settings of the 2.0 plan §8 (#102). Zero values
// run the channel as before them; the panel sends its defaults (Generate
// PTS on, restart on an FPS drop at 85 %, probesize 512000).
type Options struct {
	// GenPTS, NativeFrames and Probesize go to FFmpeg's input (the sources
	// FFmpeg reads: RTMP, SRT, files over HTTP): -fflags +genpts, -re and
	// -probesize (0: FFmpeg's own).
	GenPTS       bool `json:"gen_pts,omitempty"`
	NativeFrames bool `json:"native_frames,omitempty"`
	Probesize    int  `json:"probesize,omitempty"`
	// LLOD is low latency on demand: "v2" starts FFmpeg's sources without
	// input buffering and with a short analysis; "v3" starts the Go
	// readers' HLS sources at their newest segment, so the first keyframe
	// a viewer gets is the live edge's. "": off.
	LLOD string `json:"llod,omitempty"`
	// DirectSource passes the first source's packets unchanged: no
	// normalizer (no PID mapping, no CC or timestamp rewriting, no joints
	// at a keyframe), no backup sources; viewers still start at a keyframe
	// (the PAT before it). MPEG-TS only: no HLS output, no recording.
	DirectSource bool `json:"direct_source,omitempty"`
	// DirectStream gives every viewer the first source's bytes through the
	// agent, untouched (the agent's own reader; no channel, no backups, no
	// buffer); sessions and the line limit apply as for any viewer.
	// MPEG-TS only.
	DirectStream bool `json:"direct_stream,omitempty"`
	// FPSRestart: the playing source is reconnected (the next one after a
	// second drop) when its frame rate stays below FPSThreshold percent of
	// its nominal rate for a whole Timing.FPSWindow (plan 3.2: 85 % over
	// 10 s). FPSThreshold 0: 85.
	FPSRestart   bool `json:"fps_restart,omitempty"`
	FPSThreshold int  `json:"fps_threshold,omitempty"`
	// AutoRestart is "HH:MM" in the server's local time: a running channel
	// is restarted then every day ("": never).
	AutoRestart string `json:"auto_restart,omitempty"`
	// RestartOnEdit: a running channel whose settings change is rebuilt at
	// once (its viewers reconnect). Off: it keeps playing with its settings
	// until it next starts; a change of its sources always applies at once.
	RestartOnEdit bool `json:"restart_on_edit,omitempty"`
	// Transcode: the source's picture and sound are converted before the
	// channel gets them, by this profile (ffsrc.Profiles; "": passed as they
	// are). Not with DirectSource and DirectStream.
	Transcode string `json:"transcode,omitempty"`
	// StartBuffer: a new viewer of the running channel begins at a keyframe
	// this many seconds behind live and gets them at once, so a player that
	// buffers before it plays shows the picture without waiting
	// (buffer.NewReaderBehind). StartAuto: AutoStartBuffer, and more or
	// nothing for the players of the agent's table. 0: as before it.
	StartBuffer int `json:"start_buffer,omitempty"`
	// Qualities are the lower qualities the channel's HLS output offers beside
	// the channel as it comes, by their profiles; QualitiesReady: they run as
	// long as the channel does, not only for viewers (agent/ladder.go).
	Qualities      []string `json:"qualities,omitempty"`
	QualitiesReady bool     `json:"qualities_ready,omitempty"`
}

// Start buffers.
const (
	StartAuto       = -1
	MaxStartBuffer  = 30 // seconds
	AutoStartBuffer = 3 * time.Second
	LongStartBuffer = 5 * time.Second // on StartAuto, for players that read five seconds before they play
)

// StartBehind is the channel's start buffer as a time.
func (o Options) StartBehind() time.Duration {
	if o.StartBuffer == StartAuto {
		return AutoStartBuffer
	}
	return time.Duration(o.StartBuffer) * time.Second
}

// StartKeep is what the channel keeps for its next viewers: the longest start
// buffer one of them gets.
func (o Options) StartKeep() time.Duration {
	if o.StartBuffer == StartAuto {
		return LongStartBuffer
	}
	return o.StartBehind()
}

// LLOD modes.
const (
	LLODv2 = "v2"
	LLODv3 = "v3"
)

// DefaultFPSThreshold is the plan's FPS threshold (percent).
const DefaultFPSThreshold = 85

// Check applies the rules of the options.
func (o Options) Check() error {
	switch {
	case o.LLOD != "" && o.LLOD != LLODv2 && o.LLOD != LLODv3:
		return fmt.Errorf("llod %q: \"\", %q or %q", o.LLOD, LLODv2, LLODv3)
	case o.FPSThreshold < 0 || o.FPSThreshold > 100:
		return fmt.Errorf("fps_threshold %d: 0 to 100", o.FPSThreshold)
	case o.Probesize < 0 || o.Probesize > source.MaxProbesize:
		return fmt.Errorf("probesize %d: 0 to %d", o.Probesize, source.MaxProbesize)
	case o.DirectSource && o.DirectStream:
		return errors.New("direct_source and direct_stream exclude each other")
	case o.StartBuffer < StartAuto || o.StartBuffer > MaxStartBuffer:
		return fmt.Errorf("start_buffer %d: %d (automatic) to %d seconds", o.StartBuffer, StartAuto, MaxStartBuffer)
	}
	if o.Transcode != "" && o.Direct() {
		return errors.New("transcode and direct_source or direct_stream exclude each other")
	}
	if o.AutoRestart != "" {
		if _, _, ok := Clock(o.AutoRestart); !ok {
			return fmt.Errorf("auto_restart %q: HH:MM", o.AutoRestart)
		}
	}
	return nil
}

// Direct tells whether the channel's output is its source's bytes
// (DirectSource or DirectStream): MPEG-TS only.
func (o Options) Direct() bool { return o.DirectSource || o.DirectStream }

// threshold is the FPS threshold as a fraction.
func (o Options) threshold() float64 {
	if o.FPSThreshold <= 0 {
		return DefaultFPSThreshold / 100.0
	}
	return float64(o.FPSThreshold) / 100
}

// Clock reads "HH:MM" (00:00–23:59).
func Clock(s string) (h, m int, ok bool) {
	hh, mm, found := strings.Cut(s, ":")
	if !found || len(hh) != 2 || len(mm) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(hh)
	m, err2 := strconv.Atoi(mm)
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

// SourceSpec is source i as the channel opens it: with the channel's
// settings for reading it (a source's own ones stay).
func (c Config) SourceSpec(i int) source.Spec {
	s := c.Sources[i]
	s.GenPTS = s.GenPTS || c.GenPTS
	s.NativeFrames = s.NativeFrames || c.NativeFrames
	if c.Probesize > 0 {
		s.Probesize = c.Probesize
	}
	s.LowLatency = s.LowLatency || c.LLOD == LLODv2
	s.LiveEdge = s.LiveEdge || c.LLOD == LLODv3
	return s
}

// Pooled tells whether the source the channel opens as spec takes its
// provider connection from Main's account pool (#119), and its provider.
func (c Config) Pooled(spec source.Spec) (int64, bool) {
	for i, s := range c.Sources {
		if s.URL == spec.URL && i < len(c.Providers) {
			return c.Providers[i], i < len(c.Pools) && c.Pools[i] && c.Providers[i] != 0
		}
	}
	return 0, false
}

// ProviderOf is the provider of the source the channel opens as spec (0:
// none or unknown). Sources are told apart by their URL.
func (c Config) ProviderOf(spec source.Spec) int64 {
	for i, s := range c.Sources {
		if s.URL == spec.URL && i < len(c.Providers) {
			return c.Providers[i]
		}
	}
	return 0
}
