// Package mediainfo holds what the panel stores of a media file's tracks:
// duration, container, the video track and every audio and subtitle track.
package mediainfo

import "time"

type Info struct {
	DurationMS int64   `json:"duration_ms"`
	Container  string  `json:"container"` // mkv | mp4
	Video      *Video  `json:"video,omitempty"`
	Audio      []Audio `json:"audio"`
	Subs       []Sub   `json:"subs,omitempty"` // embedded subtitles
}

// Sub is an embedded subtitle track.
type Sub struct {
	Codec  string `json:"codec"` // srt | ass | pgs | vobsub | webvtt | tx3g | other
	Lang   string `json:"lang"`  // ISO 639-2 or ""
	Forced bool   `json:"forced,omitempty"`
}

type Video struct {
	Codec    string `json:"codec"`             // h264 | hevc | av1 | vp9 | mpeg2 | mpeg4 | vc1 | other
	Profile  string `json:"profile,omitempty"` // "High", "Main 10" …
	BitDepth int    `json:"bit_depth,omitempty"`
	Chroma   string `json:"chroma,omitempty"` // 4:2:0 | 4:2:2 | 4:4:4
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

type Audio struct {
	Codec    string `json:"codec"` // aac | ac3 | eac3 | dts | truehd | opus | vorbis | mp3 | flac | pcm | other
	Lang     string `json:"lang"`  // ISO 639-2 (ger, eng …) or ""
	Channels int    `json:"channels,omitempty"`
	Default  bool   `json:"default,omitempty"`
}

func (i *Info) Duration() time.Duration { return time.Duration(i.DurationMS) * time.Millisecond }
