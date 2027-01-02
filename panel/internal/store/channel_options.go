package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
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
	Transcode       string `json:"transcode"`         // converted by a profile: "" off, a built-in one ("1080p", "720p", "480p": H.264 and AAC of at most this height) or an own one ("p<id>", transcode_profiles.go)
	// KeepRunning: the channel runs without a viewer, so the first one gets a
	// picture at once; it holds one connection of its provider meanwhile.
	// KeepFrom and KeepTo ("HH:MM", the panel's time zone; both or none):
	// only between them, over midnight when KeepTo is the earlier one.
	KeepRunning bool   `json:"keep_running"`
	KeepFrom    string `json:"keep_from"`
	KeepTo      string `json:"keep_to"`
	// StartBuffer: the seconds a new viewer of the running channel gets at
	// once, so a player that buffers before it plays shows the picture
	// without waiting: one of StartBuffers, or "" for the panel's setting
	// (Settings › Streaming).
	StartBuffer string `json:"start_buffer"`
	// Qualities are the lower qualities an HLS player can go down to on a weak
	// line, beside the channel as it comes: keys of transcoding profiles, at
	// most MaxQualities. They run while somebody watches over HLS;
	// QualitiesReady: as long as the channel does.
	Qualities      []string `json:"qualities"`
	QualitiesReady bool     `json:"qualities_ready"`
}

// MaxQualities is how many lower qualities a channel may have.
const MaxQualities = 3

// StartBuffers are the start buffers to choose from: automatic (the stream
// server's value, and none for players that need none), off (a new viewer
// begins at the newest keyframe) or seconds.
var StartBuffers = []string{"auto", "off", "2", "3", "5", "8"}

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
		Probesize: DefaultProbesize, AutoRestartTime: DefaultRestartTime, Qualities: []string{}}
}

// UnmarshalJSON starts from the defaults, so a missing field keeps its default.
func (o *ChannelOptions) UnmarshalJSON(b []byte) error {
	type plain ChannelOptions
	p := plain(DefaultChannelOptions())
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*o = ChannelOptions(p)
	if o.Qualities == nil {
		o.Qualities = []string{}
	}
	return nil
}

// Equal tells whether two channels' options are the same.
func (o ChannelOptions) Equal(x ChannelOptions) bool {
	same := slices.Equal(o.Qualities, x.Qualities)
	o.Qualities, x.Qualities = nil, nil
	return same && reflect.DeepEqual(o, x)
}

func hasTwice(keys []string) bool {
	for i, k := range keys {
		if slices.Contains(keys[:i], k) {
			return true
		}
	}
	return false
}

var clockRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Direct tells whether the channel's output is its source's bytes.
func (o ChannelOptions) Direct() bool { return o.DirectSource || o.DirectStream }

// Recorded tells whether the channel may be recorded (catch-up, Minute
// Delay): Allow Recording on, and not a direct source or stream.
func (o ChannelOptions) Recorded() bool { return o.AllowRecording && !o.Direct() }

// KeepsAt tells whether the channel is to run without a viewer at t, which
// is in the panel's time zone. The times are those of the clock: on the day
// the clocks go forward an hour that does not exist is left out, on the day
// they go back the hour that comes twice counts twice.
func (o ChannelOptions) KeepsAt(t time.Time) bool {
	if !o.KeepRunning || o.DirectStream {
		return false
	}
	if o.KeepFrom == "" || o.KeepTo == "" {
		return true
	}
	minute := func(s string) int { return (int(s[0]-'0')*10+int(s[1]-'0'))*60 + int(s[3]-'0')*10 + int(s[4]-'0') }
	if !clockRe.MatchString(o.KeepFrom) || !clockRe.MatchString(o.KeepTo) {
		return false
	}
	now, from, to := t.Hour()*60+t.Minute(), minute(o.KeepFrom), minute(o.KeepTo)
	if from < to {
		return now >= from && now < to
	}
	return now >= from || now < to // over midnight
}

// Clean checks the options and tidies the custom SID.
func (o *ChannelOptions) Clean() error {
	o.CustomSID = strings.TrimSpace(o.CustomSID)
	if !o.FPSRestart && (o.FPSThreshold < 50 || o.FPSThreshold > 100) { // hidden while off: never a reason to refuse
		o.FPSThreshold = DefaultFPSThreshold
	}
	if o.Direct() { // the source's bytes pass as they are
		o.Transcode, o.Qualities = "", nil
	}
	if len(o.Qualities) == 0 { // hidden while there is none: never a reason to refuse
		o.Qualities, o.QualitiesReady = []string{}, false
	}
	if o.DirectStream { // every viewer reads the source: there is no channel to keep running
		o.KeepRunning = false
	}
	if !o.KeepRunning { // hidden while off: never a reason to refuse
		o.KeepFrom, o.KeepTo = "", ""
	}
	switch {
	case (o.KeepFrom == "") != (o.KeepTo == "") || o.KeepFrom != "" && (!clockRe.MatchString(o.KeepFrom) || !clockRe.MatchString(o.KeepTo) || o.KeepFrom == o.KeepTo):
		return errors.New("engine_options.keep_from, keep_to: both HH:MM and not the same, or both empty (all day)")
	case o.Transcode != "" && !BuiltinTranscode(o.Transcode) && !profileKeyRe.MatchString(o.Transcode):
		return errors.New("engine_options.transcode: \"\", \"1080p\", \"720p\", \"480p\" or an own profile's key")
	case len(o.Qualities) > MaxQualities || slices.ContainsFunc(o.Qualities, func(k string) bool { return !BuiltinTranscode(k) && !profileKeyRe.MatchString(k) }):
		return errors.New("engine_options.qualities: at most 3 of \"1080p\", \"720p\", \"480p\" and own profiles' keys")
	case hasTwice(o.Qualities):
		return errors.New("engine_options.qualities: a profile is named twice")
	case o.StartBuffer != "" && !slices.Contains(StartBuffers, o.StartBuffer):
		return errors.New("engine_options.start_buffer: \"\" (the panel's setting), \"auto\", \"off\", \"2\", \"3\", \"5\" or \"8\"")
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

// ChannelSettings is what the mass edit of the advanced options reads of a
// channel.
type ChannelSettings struct {
	ID          int64
	Name        string
	StreamType  string
	SourceURL   string
	Options     ChannelOptions
	ArchiveDays int
	MinuteDelay int    // 0: none
	Fallback    string // "live" or "stop"
}

// ChannelSettingsOf reads them for ids, in the order of the channel list.
func (s *Store) ChannelSettingsOf(ctx context.Context, ids []int64) ([]ChannelSettings, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name, s.stream_type, s.source_url, s.engine_options, s.archive_days,
			COALESCE(d.minute_delay, 0), COALESCE(d.delay_fallback, 'live')
		FROM streams s LEFT JOIN engine_channel_delay d ON d.stream_id = s.id WHERE s.id = ANY($1) ORDER BY s.sort_order, s.id`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ChannelSettings])
}
