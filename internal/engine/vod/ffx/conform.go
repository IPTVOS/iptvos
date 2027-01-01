package ffx

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Profile is what a delivered MP4 may carry. Resolution changes only when
// a profile says so (MaxHeight): without one a 4K file stays 4K, also when
// it has to be encoded.
type Profile struct {
	Name             string   `json:"name"`
	AllowHEVC        bool     `json:"allow_hevc"`             // HEVC (Main, Main 10) is copied, not encoded
	MaxHeight        int      `json:"max_height,omitempty"`   // 0: the resolution is never changed
	AudioCodecs      []string `json:"audio_codecs,omitempty"` // copied as they are; default aac, mp3, ac3, eac3
	MaxAudioChannels int      `json:"max_audio_channels,omitempty"`
	CRF              int      `json:"crf,omitempty"`    // x264 quality when encoding; default 20
	Preset           string   `json:"preset,omitempty"` // x264 preset; default medium
}

// DefaultProfile is the import's: H.264 and HEVC are copied, the
// resolution is kept.
var DefaultProfile = Profile{Name: "default", AllowHEVC: true}

// CompatProfile is the variant for old set-top boxes (old MAG): H.264 High
// up to 1080p, stereo AAC, MP3 or AC-3. It is an explicit profile, so it may
// bring 4K down to 1080p.
var CompatProfile = Profile{Name: "compat", MaxHeight: 1080, AudioCodecs: []string{"aac", "mp3", "ac3"}, MaxAudioChannels: 2}

// Action is what the conformance step does with a file.
type Action string

// Actions.
const (
	Remux  Action = "remux"  // every stream fits: copied into MP4 (faststart)
	Encode Action = "encode" // at least one stream is encoded, once
)

// StreamPlan is what happens to one input stream.
type StreamPlan struct {
	Index    int    `json:"index"` // input stream index
	Copy     bool   `json:"copy"`
	Codec    string `json:"codec"`              // input codec
	To       string `json:"to,omitempty"`       // output encoder when not copied
	Height   int    `json:"height,omitempty"`   // scaled to this height (0: unchanged)
	Channels int    `json:"channels,omitempty"` // down-mixed to this many channels (0: unchanged)
	Reason   string `json:"reason,omitempty"`
}

// Plan is the conformance decision for one file.
type Plan struct {
	Action  Action       `json:"action"`
	Profile string       `json:"profile"`
	Video   *StreamPlan  `json:"video,omitempty"`
	Audio   []StreamPlan `json:"audio,omitempty"`
}

// Decide chooses remux or encode for a probed file under a profile.
func Decide(p Probe, prof Profile) (Plan, error) {
	pl := Plan{Action: Remux, Profile: prof.Name}
	v, hasVideo := p.Video()
	audio := p.Of("audio")
	if !hasVideo && len(audio) == 0 {
		return pl, ErrNoMedia
	}
	if hasVideo {
		sp := StreamPlan{Index: v.Index, Codec: v.Codec, Copy: true}
		if why := videoMisfit(v, prof); why != "" {
			sp.Copy, sp.To, sp.Reason = false, "libx264", why
		}
		if prof.MaxHeight > 0 && v.Height > prof.MaxHeight {
			sp.Copy, sp.To, sp.Height = false, "libx264", prof.MaxHeight
			sp.Reason = strings.TrimPrefix(sp.Reason+"; ", "; ") + fmt.Sprintf("height %d over the profile's %d", v.Height, prof.MaxHeight)
		}
		pl.Video = &sp
	}
	codecs := prof.AudioCodecs
	if len(codecs) == 0 {
		codecs = []string{"aac", "mp3", "ac3", "eac3"}
	}
	for _, a := range audio {
		sp := StreamPlan{Index: a.Index, Codec: a.Codec, Copy: true}
		if !slices.Contains(codecs, a.Codec) {
			sp.Copy, sp.To, sp.Reason = false, "aac", "audio codec "+orUnknown(a.Codec)
		}
		if sp.Copy && a.Varies { // MP4 states them once, for the whole file
			sp.Copy, sp.To, sp.Channels, sp.Reason = false, "aac", min(a.Channels, 6), "channels or sample rate change"
		}
		max := prof.MaxAudioChannels
		if max == 0 && !sp.Copy {
			max = 6 // AAC in MP4: at most 5.1 for players
		}
		if max > 0 && a.Channels > max {
			sp.Copy, sp.To, sp.Channels = false, "aac", max
			if sp.Reason == "" {
				sp.Reason = fmt.Sprintf("%d channels over %d", a.Channels, max)
			}
		}
		pl.Audio = append(pl.Audio, sp)
	}
	if pl.Video != nil && !pl.Video.Copy {
		pl.Action = Encode
	}
	for _, a := range pl.Audio {
		if !a.Copy {
			pl.Action = Encode
		}
	}
	return pl, nil
}

// videoMisfit says why a video stream cannot be copied ("" when it fits).
func videoMisfit(v Stream, prof Profile) string {
	eightBit420 := v.PixFmt == "yuv420p" || v.PixFmt == "yuvj420p"
	switch v.Codec {
	case "h264":
		if !eightBit420 {
			return "H.264 " + orUnknown(v.PixFmt)
		}
		switch v.Profile {
		case "High 10", "High 4:2:2", "High 4:4:4 Predictive", "High 10 Intra", "High 4:2:2 Intra", "High 4:4:4 Intra":
			return "H.264 profile " + v.Profile
		}
		return ""
	case "hevc":
		if !prof.AllowHEVC {
			return "HEVC not allowed by the profile"
		}
		if !eightBit420 && v.PixFmt != "yuv420p10le" {
			return "HEVC " + orUnknown(v.PixFmt)
		}
		if v.Profile != "" && v.Profile != "Main" && v.Profile != "Main 10" {
			return "HEVC profile " + v.Profile
		}
		return ""
	}
	return "video codec " + orUnknown(v.Codec)
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// Args are the FFmpeg arguments that carry out the plan: src to an MP4 at
// dst with the index at the front (faststart). Subtitles and data streams
// stay out of the MP4 (subtitles become WebVTT files of their own).
func (pl Plan) Args(src, dst string, prof Profile) []string {
	args := SourceInput(src)
	if pl.Video != nil {
		args = append(args, "-map", "0:"+strconv.Itoa(pl.Video.Index))
	}
	for _, a := range pl.Audio {
		args = append(args, "-map", "0:"+strconv.Itoa(a.Index))
	}
	args = append(args, "-map_metadata", "0", "-map_chapters", "0", "-sn", "-dn")
	if v := pl.Video; v != nil {
		if v.Copy {
			args = append(args, "-c:v:0", "copy")
			if v.Codec == "hevc" {
				args = append(args, "-tag:v:0", "hvc1") // what Apple players expect in MP4
			}
		} else {
			crf, preset := prof.CRF, prof.Preset
			if crf == 0 {
				crf = 20
			}
			if preset == "" {
				preset = "medium"
			}
			args = append(args, "-c:v:0", "libx264", "-preset", preset, "-crf", strconv.Itoa(crf),
				"-pix_fmt", "yuv420p", "-profile:v:0", "high")
			if prof.MaxHeight > 0 && prof.MaxHeight <= 1080 {
				args = append(args, "-level:v:0", "4.1")
			}
			if v.Height > 0 {
				args = append(args, "-filter:v:0", "scale=-2:"+strconv.Itoa(v.Height))
			}
		}
	}
	for i, a := range pl.Audio {
		n := strconv.Itoa(i)
		if a.Copy {
			args = append(args, "-c:a:"+n, "copy")
			continue
		}
		args = append(args, "-c:a:"+n, "aac", "-b:a:"+n, "192k")
		if a.Channels > 0 {
			args = append(args, "-ac:a:"+n, strconv.Itoa(a.Channels))
		}
	}
	return append(args, "-max_muxing_queue_size", "4096", "-movflags", "+faststart", "-f", "mp4", FileArg(dst))
}
