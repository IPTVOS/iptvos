package store

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// ChannelOptions are a live channel's settings of the 2.0 plan §8 (#102),
// in streams.engine_options. The 2.0 stream servers apply them (uplink
// protocol 10); Custom SID and Allow Recording are the panel's own. A
// stored object without a field takes the default (DefaultChannelOptions):
// the empty object of every existing channel means "the defaults".
type ChannelOptions struct {
	GenPTS          bool   `json:"gen_pts"`           // FFmpeg sources: generate missing timestamps
	NativeFrames    bool   `json:"native_frames"`     // FFmpeg sources: read at the native frame rate
	AllStreams      bool   `json:"all_streams"`       // every audio and subtitle track (off: the first video and audio)
	AllowRecording  bool   `json:"allow_recording"`   // off: never recorded (no catch-up, no Minute Delay)
	DirectSource    bool   `json:"direct_source"`     // the source's packets unchanged: no backups, MPEG-TS only, no recording
	DirectStream    bool   `json:"direct_stream"`     // each viewer reads the source through the server: no backups, MPEG-TS only, no recording
	FPSRestart      bool   `json:"fps_restart"`       // reconnect a source whose frame rate drops
	FPSThreshold    int    `json:"fps_threshold"`     // percent of the nominal frame rate (50–100)
	CustomSID       string `json:"custom_sid"`        // the service id players (Enigma2) link the guide by; the Xtream API's custom_sid
	Probesize       int    `json:"probesize"`         // FFmpeg sources: bytes probed before the start
	AutoRestart     bool   `json:"auto_restart"`      // restart daily at AutoRestartTime
	AutoRestartTime string `json:"auto_restart_time"` // "HH:MM", the stream server's local time
	LLOD            string `json:"llod"`              // low latency on demand: "" off, "v2" FFmpeg sources, "v3" the Go readers
	RestartOnEdit   bool   `json:"restart_on_edit"`   // a running channel restarts at once when its settings change
	Transcode       string `json:"transcode"`         // H.264 and AAC of at most this height: "" off, "1080p", "720p", "480p"
}

// Defaults of the plan's table (§8).
const (
	DefaultFPSThreshold = 85
	DefaultProbesize    = 512000
	DefaultRestartTime  = "06:00"
	MinProbesize        = 32
	MaxProbesize        = 50 << 20
)

// DefaultChannelOptions are the plan's defaults.
func DefaultChannelOptions() ChannelOptions {
	return ChannelOptions{GenPTS: true, AllowRecording: true, FPSRestart: true, FPSThreshold: DefaultFPSThreshold,
		Probesize: DefaultProbesize, AutoRestartTime: DefaultRestartTime}
}

// UnmarshalJSON starts from the defaults, so a missing field keeps its default.
func (o *ChannelOptions) UnmarshalJSON(b []byte) error {
	type plain ChannelOptions
	p := plain(DefaultChannelOptions())
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*o = ChannelOptions(p)
	return nil
}

var clockRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Direct tells whether the channel's output is its source's bytes.
func (o ChannelOptions) Direct() bool { return o.DirectSource || o.DirectStream }

// Recorded tells whether the channel may be recorded (catch-up, Minute
// Delay): Allow Recording on, and not a direct source or stream.
func (o ChannelOptions) Recorded() bool { return o.AllowRecording && !o.Direct() }

// Clean checks the options and tidies the custom SID.
func (o *ChannelOptions) Clean() error {
	o.CustomSID = strings.TrimSpace(o.CustomSID)
	if !o.FPSRestart && (o.FPSThreshold < 50 || o.FPSThreshold > 100) { // hidden while off: never a reason to refuse
		o.FPSThreshold = DefaultFPSThreshold
	}
	if o.Direct() { // the source's bytes pass as they are
		o.Transcode = ""
	}
	switch {
	case !slices.Contains([]string{"", "1080p", "720p", "480p"}, o.Transcode):
		return errors.New("engine_options.transcode: \"\", \"1080p\", \"720p\" or \"480p\"")
	case o.LLOD != "" && o.LLOD != "v2" && o.LLOD != "v3":
		return errors.New("engine_options.llod: \"\", \"v2\" or \"v3\"")
	case o.FPSThreshold < 50 || o.FPSThreshold > 100:
		return errors.New("engine_options.fps_threshold: 50 to 100")
	case o.Probesize < MinProbesize || o.Probesize > MaxProbesize:
		return errors.New("engine_options.probesize: 32 to 52428800 bytes")
	case !clockRe.MatchString(o.AutoRestartTime):
		return errors.New("engine_options.auto_restart_time: HH:MM")
	case o.DirectSource && o.DirectStream:
		return errors.New("engine_options: direct_source and direct_stream exclude each other")
	case len(o.CustomSID) > 64 || strings.IndexFunc(o.CustomSID, func(r rune) bool { return unicode.IsControl(r) }) >= 0:
		return errors.New("engine_options.custom_sid: at most 64 characters, no control characters")
	}
	return nil
}
