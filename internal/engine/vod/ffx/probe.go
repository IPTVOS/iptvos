package ffx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Stream is one stream of a probed file.
type Stream struct {
	Index      int     `json:"index"`
	Type       string  `json:"type"`  // video, audio, subtitle, data, attachment
	Codec      string  `json:"codec"` // FFmpeg's codec name: h264, hevc, aac, subrip …
	Profile    string  `json:"profile,omitempty"`
	PixFmt     string  `json:"pix_fmt,omitempty"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	Channels   int     `json:"channels,omitempty"`
	SampleRate int     `json:"sample_rate,omitempty"`
	Language   string  `json:"language,omitempty"`
	Default    bool    `json:"default,omitempty"`
	Forced     bool    `json:"forced,omitempty"`  // a subtitle file next to the source that says so
	Picture    bool    `json:"picture,omitempty"` // an attached picture (cover art), not a video
	BitRate    int64   `json:"bit_rate,omitempty"`
	FrameRate  float64 `json:"frame_rate,omitempty"`
	// Varies: its channels or sample rate change inside the file (aac.go)
	Varies bool `json:"varies,omitempty"`
	// Transfer is a picture's transfer function (FFmpeg's name: bt709,
	// smpte2084 …), FieldOrder "progressive" or how its fields come; "": not stated
	Transfer   string `json:"transfer,omitempty"`
	FieldOrder string `json:"field_order,omitempty"`
	// Duration in seconds, 0: the file does not state it per stream
	Duration float64 `json:"duration,omitempty"`
}

// HDR tells that the picture is made for a high dynamic range (PQ or HLG).
func (s Stream) HDR() bool { return s.Transfer == "smpte2084" || s.Transfer == "arib-std-b67" }

// Probe is what FFprobe found in a file.
type Probe struct {
	Format   string   `json:"format"` // e.g. "matroska,webm", "mov,mp4,m4a,3gp,3g2,mj2"
	Duration float64  `json:"duration"`
	Size     int64    `json:"size"`
	BitRate  int64    `json:"bit_rate,omitempty"`
	Streams  []Stream `json:"streams"`
}

// Video returns the main video stream (the default one, else the first;
// never an attached picture).
func (p Probe) Video() (Stream, bool) {
	var first *Stream
	for i := range p.Streams {
		s := &p.Streams[i]
		if s.Type != "video" || s.Picture {
			continue
		}
		if s.Default {
			return *s, true
		}
		if first == nil {
			first = s
		}
	}
	if first == nil {
		return Stream{}, false
	}
	return *first, true
}

// Of returns the streams of one type, in file order.
func (p Probe) Of(typ string) []Stream {
	var out []Stream
	for _, s := range p.Streams {
		if s.Type == typ && !(typ == "video" && s.Picture) {
			out = append(out, s)
		}
	}
	return out
}

// ffprobe's JSON (-print_format json -show_format -show_streams).
type rawProbe struct {
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		Size       string `json:"size"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
	Streams []struct {
		Index       int               `json:"index"`
		CodecType   string            `json:"codec_type"`
		CodecName   string            `json:"codec_name"`
		Profile     string            `json:"profile"`
		PixFmt      string            `json:"pix_fmt"`
		Width       int               `json:"width"`
		Height      int               `json:"height"`
		Channels    int               `json:"channels"`
		SampleRate  string            `json:"sample_rate"`
		BitRate     string            `json:"bit_rate"`
		AvgFrame    string            `json:"avg_frame_rate"`
		Transfer    string            `json:"color_transfer"`
		FieldOrder  string            `json:"field_order"`
		Duration    string            `json:"duration"`
		Tags        map[string]string `json:"tags"`
		Disposition map[string]int    `json:"disposition"`
	} `json:"streams"`
}

// ErrNoMedia is a file FFprobe read but that holds no video or audio.
var ErrNoMedia = errors.New("ffx: no video or audio stream")

// ParseProbe reads FFprobe's JSON.
func ParseProbe(b []byte) (Probe, error) {
	var r rawProbe
	if err := json.Unmarshal(b, &r); err != nil {
		return Probe{}, err
	}
	p := Probe{Format: r.Format.FormatName}
	p.Duration, _ = strconv.ParseFloat(r.Format.Duration, 64)
	p.Size, _ = strconv.ParseInt(r.Format.Size, 10, 64)
	p.BitRate, _ = strconv.ParseInt(r.Format.BitRate, 10, 64)
	media := false
	for _, s := range r.Streams {
		st := Stream{Index: s.Index, Type: s.CodecType, Codec: s.CodecName, Profile: s.Profile, PixFmt: s.PixFmt,
			Width: s.Width, Height: s.Height, Channels: s.Channels, Language: s.Tags["language"],
			Default: s.Disposition["default"] == 1, Picture: s.Disposition["attached_pic"] == 1}
		st.SampleRate, _ = strconv.Atoi(s.SampleRate)
		st.BitRate, _ = strconv.ParseInt(s.BitRate, 10, 64)
		st.FrameRate = rate(s.AvgFrame)
		if s.Transfer != "unknown" {
			st.Transfer = s.Transfer
		}
		if s.FieldOrder != "unknown" {
			st.FieldOrder = s.FieldOrder
		}
		if st.Duration, _ = strconv.ParseFloat(s.Duration, 64); st.Duration <= 0 {
			for k, v := range s.Tags { // Matroska: DURATION, or DURATION-eng
				if strings.HasPrefix(strings.ToUpper(k), "DURATION") {
					st.Duration = clock(v)
				}
			}
		}
		if (st.Type == "video" && !st.Picture) || st.Type == "audio" {
			media = true
		}
		p.Streams = append(p.Streams, st)
	}
	if !media {
		return p, ErrNoMedia
	}
	return p, nil
}

// clock reads "01:52:03.250000000".
func clock(s string) float64 {
	f := strings.Split(s, ":")
	if len(f) != 3 {
		return 0
	}
	h, err1 := strconv.Atoi(f[0])
	m, err2 := strconv.Atoi(f[1])
	sec, err3 := strconv.ParseFloat(f[2], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0
	}
	return float64(h*3600+m*60) + sec
}

// Length is how long picture and sound last: the longest of their streams.
// The file's own duration counts its subtitles too, and those may end long
// after the film. 0: with subtitles in it the file does not tell.
func (p Probe) Length() float64 {
	longest := 0.0
	for _, s := range p.Streams {
		if s.Type == "audio" || s.Type == "video" && !s.Picture {
			longest = max(longest, s.Duration)
		}
	}
	if longest == 0 && len(p.Of("subtitle")) == 0 {
		return p.Duration
	}
	if p.Duration > 0 { // a tag may be from before the file was cut
		longest = min(longest, p.Duration)
	}
	return longest
}

func rate(s string) float64 {
	n, d, ok := cut(s, '/')
	if !ok {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	a, _ := strconv.ParseFloat(n, 64)
	b, _ := strconv.ParseFloat(d, 64)
	if b == 0 {
		return 0
	}
	return a / b
}

func cut(s string, sep byte) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == sep {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

// ProbeFile runs FFprobe on path.
func (r *Runner) ProbeFile(ctx context.Context, path string) (Probe, error) {
	out, err := r.Probe(ctx, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", "-protocol_whitelist", "file", FileArg(path))
	if err != nil {
		return Probe{}, err
	}
	return ParseProbe(out)
}

// SourceFormats are the demuxers an imported source is read with
// (-format_whitelist): video containers that never open another file. A
// source is opened anew by every stage, so its content may change after
// the probe (a folder another user writes to, #128): the list,
// not only CheckFormat, keeps a playlist (HLS, concat) from making FFmpeg
// read other files.
const SourceFormats = "matroska,webm,mov,mp4,m4a,3gp,3g2,mj2,mpegts,avi,flv,asf,mpeg,mpegvideo"

// ProbeSource is ProbeFile of an imported source: only SourceFormats.
func (r *Runner) ProbeSource(ctx context.Context, path string) (Probe, error) {
	out, err := r.Probe(ctx, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", "-protocol_whitelist", "file",
		"-format_whitelist", SourceFormats, FileArg(path))
	if err != nil {
		return Probe{}, err
	}
	return ParseProbe(out)
}

// SourceInput is Input of an imported source: only SourceFormats.
func SourceInput(path string) []string {
	return []string{"-protocol_whitelist", "file", "-format_whitelist", SourceFormats, "-i", FileArg(path)}
}

// Input is the arguments that open a local file as FFmpeg's next input:
// only the file protocol, so a file whose content is a playlist (HLS,
// concat) cannot make FFmpeg open other files or URLs.
func Input(path string) []string {
	return []string{"-protocol_whitelist", "file", "-i", FileArg(path)}
}

// refusedFormats are demuxers that read other files or devices than the
// one given: a file FFprobe sees as one of them is not imported.
var refusedFormats = map[string]bool{"hls": true, "applehttp": true, "concat": true, "ffconcat": true, "image2": true,
	"image2pipe": true, "dash": true, "lavfi": true, "sdp": true, "rtsp": true, "tee": true, "data": true, "mpjpeg": true}

// ErrFormat is a file in a format that is not imported.
var ErrFormat = errors.New("ffx: format not imported")

// CheckFormat refuses formats that read anything but the file itself.
func (p Probe) CheckFormat() error {
	for _, f := range strings.Split(p.Format, ",") {
		if refusedFormats[strings.TrimSpace(f)] || strings.HasSuffix(f, "_pipe") {
			return fmt.Errorf("%w: %s", ErrFormat, p.Format)
		}
	}
	return nil
}

// FileArg names a local file for FFmpeg: the file: protocol, so a name
// that starts with "-" or looks like a URL is never read as one.
func FileArg(path string) string { return "file:" + path }
