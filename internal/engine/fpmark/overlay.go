package fpmark

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Overlay is a visible fingerprint: a text in the picture of one line's
// copy of a channel (the 1.x options: size, how long it shows and how
// often, plus a fixed position and an opacity).
type Overlay struct {
	Text    string
	Size    string // small, medium, large
	Pos     string // moving, top-left, top-right, bottom-left, bottom-right, center
	Opacity int    // percent 20–100
	Period  int    // seconds 10–600
	Visible int    // seconds 3–7 in each period
}

// MaxText is the longest overlay text (characters).
const MaxText = 60

// ErrNoText is an overlay without a printable character.
var ErrNoText = errors.New("fingerprint: overlay text is empty")

// Clean returns the overlay with its defaults applied and its text made
// safe: control and format characters removed, at most MaxText
// characters. The text only ever reaches FFmpeg through a file with
// drawtext's expansion off, so nothing in it is interpreted; Clean keeps
// the picture readable.
func (o Overlay) Clean() (Overlay, error) {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(o.Text) {
		if unicode.IsSpace(r) {
			r = ' '
		}
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n == MaxText {
			break
		}
		b.WriteRune(r)
		n++
	}
	o.Text = strings.TrimSpace(b.String())
	if o.Text == "" {
		return o, ErrNoText
	}
	switch o.Size {
	case "small", "medium", "large":
	default:
		o.Size = "medium"
	}
	switch o.Pos {
	case "moving", "top-left", "top-right", "bottom-left", "bottom-right", "center":
	default:
		o.Pos = "moving"
	}
	if o.Opacity == 0 {
		o.Opacity = 80
	}
	o.Opacity = min(max(o.Opacity, 20), 100)
	if o.Period == 0 {
		o.Period = 12
	}
	o.Period = min(max(o.Period, 10), 600)
	if o.Visible == 0 {
		o.Visible = 5
	}
	o.Visible = min(max(o.Visible, 3), 7)
	return o, nil
}

// FilterArgs is the FFmpeg command line of an overlay's encode: MPEG-TS
// from stdin, the first video stream encoded with the text drawn by
// drawtext (read from textFile, expansion off), every audio stream copied,
// MPEG-TS to stdout. fontFile may be "" (FFmpeg's default font). The paths
// are the agent's own temporary files; one with a character the filter
// syntax would read (quote, backslash, colon) is refused. o must be Clean.
func FilterArgs(o Overlay, textFile, fontFile string) ([]string, error) {
	for _, p := range []string{textFile, fontFile} {
		if strings.ContainsAny(p, "'\\:,;[]=\n\r") {
			return nil, errors.New("fingerprint: unusable temporary path")
		}
	}
	if textFile == "" {
		return nil, errors.New("fingerprint: no text file")
	}
	size := map[string]string{"small": "h/24", "medium": "h/16", "large": "h/11"}[o.Size]
	m := "(h/30)" // margin
	var x, y string
	switch o.Pos {
	case "top-left":
		x, y = m, m
	case "top-right":
		x, y = "w-tw-"+m, m
	case "bottom-left":
		x, y = m, "h-th-"+m
	case "bottom-right":
		x, y = "w-tw-"+m, "h-th-"+m
	case "center":
		x, y = "(w-tw)/2", "(h-th)/2"
	default: // moving: another corner (or the middle) every period
		k := "mod(floor(t/" + strconv.Itoa(o.Period) + "),5)"
		x = "if(eq(" + k + ",0)+eq(" + k + ",3)," + m + ",if(eq(" + k + ",4),(w-tw)/2,w-tw-" + m + "))"
		y = "if(eq(" + k + ",0)+eq(" + k + ",1)," + m + ",if(eq(" + k + ",4),(h-th)/2,h-th-" + m + "))"
	}
	op := strconv.FormatFloat(float64(o.Opacity)/100, 'f', 2, 64)
	box := strconv.FormatFloat(float64(o.Opacity)/100*0.6, 'f', 2, 64)
	dt := "drawtext=textfile=" + textFile + ":expansion=none:fontcolor=white@" + op +
		":fontsize='" + size + "':box=1:boxcolor=black@" + box + ":boxborderw=8" +
		":x='" + x + "':y='" + y + "'"
	if fontFile != "" {
		dt += ":fontfile=" + fontFile
	}
	if o.Visible < o.Period {
		dt += ":enable='lt(mod(t," + strconv.Itoa(o.Period) + ")," + strconv.Itoa(o.Visible) + ")'"
	}
	return []string{"-hide_banner", "-nostdin", "-loglevel", "error",
		"-f", "mpegts", "-i", "pipe:0",
		"-map", "0:v:0", "-map", "0:a?", "-dn", "-sn",
		"-vf", dt,
		"-c:v", "libx264", "-preset", "veryfast", "-tune", "zerolatency", "-pix_fmt", "yuv420p",
		"-crf", "21", "-maxrate", "8M", "-bufsize", "16M", "-g", "50", "-keyint_min", "25",
		"-c:a", "copy",
		"-f", "mpegts", "pipe:1"}, nil
}
