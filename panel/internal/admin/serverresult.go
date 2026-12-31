package admin

import (
	"time"
)

// serverError is a stream server that failed an action (restart, start).
type serverError struct {
	Server int    `json:"server"`
	Name   string `json:"name"`
	Error  string `json:"error"`
}

// serverKick is where a restart read a channel's sources again.
type serverKick struct {
	Server  int    `json:"server"`
	Name    string `json:"name"`
	Session string `json:"session"`
}

// The channel editor's Streams card: a channel's tracks as a stream server
// probed its output.
type trackVideo struct {
	Codec    string `json:"codec"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	FPS      string `json:"fps,omitempty"`
	Encoded  bool   `json:"encoded,omitempty"`
	NoMPEGTS bool   `json:"no_mpegts,omitempty"`
}

type trackAudio struct {
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"` // ISO 639-2, as the source tags it
	Channels string `json:"channels,omitempty"`
	Copied   bool   `json:"copied"`
}

type trackSubtitle struct {
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
}

type trackReport struct {
	Server    int             `json:"server"`
	Video     *trackVideo     `json:"video,omitempty"`
	Audio     []trackAudio    `json:"audio"`
	Subtitles []trackSubtitle `json:"subtitles"`
	At        time.Time       `json:"at"`
}

// liveInfo is a channel's live state in the channel editor.
type liveInfo struct {
	Online  bool      `json:"online"`
	Since   *string   `json:"since"`
	InKbps  int       `json:"in_kbps"`  // the source's rate
	OutKbps int       `json:"out_kbps"` // sent to viewers
	Video   string    `json:"video,omitempty"`
	Width   int       `json:"width,omitempty"`
	Height  int       `json:"height,omitempty"`
	FPS     float64   `json:"fps,omitempty"`
	Profile string    `json:"profile,omitempty"`
	Audio   []string  `json:"audio"`
	Tracks  []string  `json:"tracks"`
	BytesIn int64     `json:"bytes_in"`
	Viewers int       `json:"viewers"`
	Readers int       `json:"readers"`
	Sampled time.Time `json:"sampled_at"`
}
