// Package card puts a card (an announcement, a renewal reminder) over the
// picture of a live channel for the viewers it is meant for, without
// converting the channel for anybody else and without one conversion per
// viewer.
//
// While a card shows, one FFmpeg encodes the channel's picture with the card
// drawn in: the variant. It keeps the channel's codec, size, frame rate and
// timestamps and makes a keyframe wherever the channel has one, so the
// variant's picture can take the place of the channel's from any keyframe on
// and give it back at any later one. Merger builds that stream once per
// channel and card: the channel's own packets (sound, subtitles, tables,
// clock) with the variant's picture in place of the channel's. Every viewer
// who is to see the card reads it from a keyframe on and goes back to the
// channel at a later keyframe; nothing is repeated and nothing is left out.
//
// The card itself is a PNG the panel draws. Nothing of what an operator or a
// reseller typed reaches FFmpeg as an argument, a filter or a file name:
// Args builds every argument from numbers and from short lists of words.
package card

import (
	"errors"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
)

// Limits of a card. The panel keeps to them; the agent checks them again.
const (
	MaxPNG     = 256 << 10 // bytes of the picture
	MaxSide    = 1280      // its pixels a side
	MinSeconds = 5
	MaxSeconds = 30
	// WidthPct is the card's width on the picture, in percent of the picture's.
	WidthPct = 62
	// weakCores: a server with fewer cores makes no H.265 variant.
	weakCores = 8
)

// Why a channel cannot have a variant (Unfit).
const (
	UnfitRadio = "radio"  // no picture
	UnfitCodec = "codec"  // a codec the variant cannot be made in
	UnfitWeak  = "weak"   // H.265 on a server with few cores
	UnfitSize  = "size"   // the picture's size is not known or too small
	UnfitTool  = "ffmpeg" // this server's FFmpeg is missing
)

// Positions of a card on the picture.
var Positions = []string{"bottom", "top", "center", "top-left", "top-right", "bottom-left", "bottom-right"}

// Unfit tells why a channel with picture v (nil: none) gets no variant on a
// server with that many cores; "" when it can have one.
func Unfit(v *probe.Video, cores int) string {
	switch {
	case v == nil:
		return UnfitRadio
	case v.Codec != "h264" && v.Codec != "hevc":
		return UnfitCodec
	case v.Width < 320 || v.Height < 180 || v.Width > 4096 || v.Height > 2304:
		return UnfitSize
	case v.Codec == "hevc" && cores < weakCores:
		return UnfitWeak
	}
	return ""
}

// Place is where a card of pw×ph pixels goes on a picture of w×h: its size
// there (even numbers) and its top left corner.
func Place(w, h, pw, ph int, pos string) (cw, ch, x, y int) {
	cw = w * WidthPct / 100 &^ 1
	ch = cw * ph / pw &^ 1
	if max := h * 45 / 100 &^ 1; ch > max { // a tall card on a wide picture
		ch = max
		cw = ch * pw / ph &^ 1
	}
	m := h * 5 / 100
	switch {
	case strings.HasSuffix(pos, "left"):
		x = m
	case strings.HasSuffix(pos, "right"):
		x = w - cw - m
	default:
		x = (w - cw) / 2
	}
	switch {
	case strings.HasPrefix(pos, "top"):
		y = m
	case pos == "center":
		y = (h - ch) / 2
	default:
		y = h - ch - m
	}
	return cw, ch, max(x, 0), max(y, 0)
}

// Args are FFmpeg's arguments for a variant of a channel with picture v:
// MPEG-TS from stdin, the PNG file png (pw×ph pixels; the agent's own file)
// over its first video stream at pos, that stream alone as MPEG-TS to stdout.
// The timestamps stay the channel's, a keyframe is made where the channel has
// one, and no frame is held back (no B-frames, no lookahead): what comes out
// is the channel's picture a fraction of a second later.
func Args(v probe.Video, png string, pw, ph int, pos string) ([]string, error) {
	if strings.ContainsAny(png, "'\\:,;[]=\n\r") || png == "" {
		return nil, errors.New("card: unusable picture path")
	}
	if pw < 16 || ph < 16 || pw > MaxSide || ph > MaxSide {
		return nil, errors.New("card: picture size")
	}
	known := false
	for _, p := range Positions {
		known = known || p == pos
	}
	if !known {
		return nil, errors.New("card: position")
	}
	cw, ch, x, y := Place(v.Width, v.Height, pw, ph, pos)
	n := strconv.Itoa
	graph := "[1:v]scale=" + n(cw) + ":" + n(ch) + ":flags=bilinear[c];[0:v:0][c]overlay=x=" + n(x) + ":y=" + n(y) + ":format=auto:eof_action=repeat[v]"
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error",
		"-protocol_whitelist", "pipe", "-analyzeduration", "400000", "-probesize", "1000000", "-fflags", "+nobuffer",
		"-threads", "2", "-copyts", "-f", "mpegts", "-i", "pipe:0",
		"-protocol_whitelist", "file", "-f", "image2", "-i", png,
		"-filter_complex_threads", "1", "-filter_complex", graph, "-map", "[v]", "-an", "-sn", "-dn",
		"-fps_mode", "passthrough", "-enc_time_base", "demux", "-force_key_frames", "source", "-bf", "0", "-g", "100000"}
	switch v.Codec {
	case "h264":
		x264 := "scenecut=0:rc-lookahead=0:sync-lookahead=0:sliced-threads=1:force-cfr=0"
		args = append(args, "-c:v", "libx264", "-threads", "4", "-preset", "veryfast", "-tune", "zerolatency", "-crf", "21")
		if v.Fields { // fields stay fields: a player goes on deinterlacing
			args = append(args, "-flags", "+ilme+ildct")
		}
		args = append(args, "-x264-params", x264)
	case "hevc":
		args = append(args, "-c:v", "libx265", "-preset", "ultrafast", "-tune", "zerolatency", "-crf", "24",
			"-x265-params", "log-level=error:scenecut=0:bframes=0:rc-lookahead=0:repeat-headers=1:pools=4")
	default:
		return nil, errors.New("card: codec")
	}
	// the highest bit rate follows the size: a variant never weighs more than a good stream of that size
	kbps := max(1200, v.Width*v.Height/260)
	return append(args, "-maxrate", n(kbps)+"k", "-bufsize", n(kbps)+"k",
		"-mpegts_copyts", "1", "-muxdelay", "0", "-muxpreload", "0", "-flush_packets", "1", "-f", "mpegts", "pipe:1"), nil
}
