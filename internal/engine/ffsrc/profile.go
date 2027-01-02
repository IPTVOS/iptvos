package ffsrc

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"strconv"
	"strings"
)

// A Profile is what a channel is converted to. Every field is a number or
// one word of a short list: nothing of it reaches FFmpeg's command line as
// text, so a profile cannot name a file or an option of its own.
type Profile struct {
	Codec    string // of the picture: "h264" ("" too) or "hevc"
	Height   int    // at most; a smaller picture keeps its size. 0: the source's. With a height, interlaced pictures become progressive
	FPS      int    // frames a second; 0: the source's
	Quality  int    // the constant quality the encoder aims at, 16 (best) to 35; 0: 23
	MaxKbps  int    // the highest bit rate of the picture, kbit/s
	Keyframe int    // seconds between two keyframes; 0: 2
	// Deinterlace: interlaced pictures become progressive (others pass).
	Deinterlace bool

	AudioCodec    string // "aac" ("" too), "mp2" or "ac3"
	AudioKbps     int    // 0: 160
	AudioChannels int    // 1, 2 or 6 (5.1); 0: 2
	Normalize     bool   // the loudness is evened out

	// Hardware: "" the graphics card if the server has one that can, else the
	// processor; "card" the same, and the channel says so when it is the
	// processor; "cpu" the processor.
	Hardware string
	Logo     *Logo
}

// A Logo is a picture put on the converted one.
type Logo struct {
	PNG     []byte // with its transparency
	Corner  string // "tl", "tr", "bl" or "br"
	Size    int    // its width in percent of the picture's, 1–50
	Margin  int    // its distance from the edges in percent of the picture's width, 0–20
	Opacity int    // percent, 10–100
}

// Limits of a profile. The panel checks them first; the agent again.
const (
	MinHeight, MaxHeight   = 144, 2160
	MinFPS, MaxFPS         = 10, 60
	MinQuality, MaxQuality = 16, 35
	MinKbps, MaxKbps       = 200, 50000
	MinKeyframe, MaxKey    = 1, 10
	MinAudio, MaxAudio     = 32, 640
	MaxLogoBytes           = 1 << 20
	MaxLogoSide            = 1024
)

// Hardware words of a profile.
const (
	HardwareAuto = ""
	HardwareCard = "card"
	HardwareCPU  = "cpu"
)

// Profiles are the built-in ones, by the name the panel sends: H.264 of at
// most that height and AAC stereo.
var Profiles = map[string]Profile{
	"1080p": {Height: 1080, MaxKbps: 6000, Deinterlace: true},
	"720p":  {Height: 720, MaxKbps: 3500, Deinterlace: true},
	"480p":  {Height: 480, MaxKbps: 1500, Deinterlace: true},
}

// Check applies the limits.
func (p Profile) Check() error {
	in := func(v, lo, hi int) bool { return v == 0 || v >= lo && v <= hi }
	switch {
	case p.Codec != "" && p.Codec != "h264" && p.Codec != "hevc":
		return fmt.Errorf("codec %q: h264 or hevc", p.Codec)
	case !in(p.Height, MinHeight, MaxHeight):
		return fmt.Errorf("height %d: %d to %d", p.Height, MinHeight, MaxHeight)
	case !in(p.FPS, MinFPS, MaxFPS):
		return fmt.Errorf("fps %d: %d to %d", p.FPS, MinFPS, MaxFPS)
	case !in(p.Quality, MinQuality, MaxQuality):
		return fmt.Errorf("quality %d: %d to %d", p.Quality, MinQuality, MaxQuality)
	case p.MaxKbps < MinKbps || p.MaxKbps > MaxKbps:
		return fmt.Errorf("max_kbps %d: %d to %d", p.MaxKbps, MinKbps, MaxKbps)
	case !in(p.Keyframe, MinKeyframe, MaxKey):
		return fmt.Errorf("keyframe %d: %d to %d seconds", p.Keyframe, MinKeyframe, MaxKey)
	case p.AudioCodec != "" && p.AudioCodec != "aac" && p.AudioCodec != "mp2" && p.AudioCodec != "ac3":
		return fmt.Errorf("audio_codec %q: aac, mp2 or ac3", p.AudioCodec)
	case !in(p.AudioKbps, MinAudio, MaxAudio):
		return fmt.Errorf("audio_kbps %d: %d to %d", p.AudioKbps, MinAudio, MaxAudio)
	case p.AudioChannels != 0 && p.AudioChannels != 1 && p.AudioChannels != 2 && p.AudioChannels != 6:
		return fmt.Errorf("audio_channels %d: 1, 2 or 6", p.AudioChannels)
	case p.AudioCodec == "mp2" && p.AudioChannels == 6:
		return errors.New("audio_channels 6: MP2 carries one or two")
	case p.Hardware != HardwareAuto && p.Hardware != HardwareCard && p.Hardware != HardwareCPU:
		return fmt.Errorf("hardware %q: \"\", card or cpu", p.Hardware)
	}
	if l := p.Logo; l != nil {
		switch {
		case l.Corner != "tl" && l.Corner != "tr" && l.Corner != "bl" && l.Corner != "br":
			return fmt.Errorf("logo corner %q: tl, tr, bl or br", l.Corner)
		case l.Size < 1 || l.Size > 50:
			return fmt.Errorf("logo size %d: 1 to 50 percent", l.Size)
		case l.Margin < 0 || l.Margin > 20:
			return fmt.Errorf("logo margin %d: 0 to 20 percent", l.Margin)
		case l.Opacity < 10 || l.Opacity > 100:
			return fmt.Errorf("logo opacity %d: 10 to 100 percent", l.Opacity)
		case len(l.PNG) == 0 || len(l.PNG) > MaxLogoBytes:
			return fmt.Errorf("logo: a PNG of at most %d bytes", MaxLogoBytes)
		}
		// only the header is read here; FFmpeg decodes it, under its limits
		c, err := png.DecodeConfig(bytes.NewReader(l.PNG))
		if err != nil || c.Width < 1 || c.Height < 1 || c.Width > MaxLogoSide || c.Height > MaxLogoSide {
			return fmt.Errorf("logo: a PNG of at most %d pixels a side", MaxLogoSide)
		}
	}
	return nil
}

func (p Profile) codec() string {
	if p.Codec == "" {
		return "h264"
	}
	return p.Codec
}

func orDefault(v, d int) int {
	if v == 0 {
		return d
	}
	return v
}

// mp2Rates are the bit rates MPEG audio layer II has; FFmpeg refuses others.
var mp2Rates = []int{32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384}

// MinAudioKbps is the lowest bit rate a codec makes of so many channels:
// AC-3's encoder refuses 5.1 sound it has too few bits for.
func MinAudioKbps(codec string, channels int) int {
	if codec == "ac3" && channels == 6 {
		return 192
	}
	return MinAudio
}

// MaxAudioKbps is the highest bit rate a codec makes of so many channels.
func MaxAudioKbps(codec string, channels int) int {
	switch {
	case codec == "ac3" || channels == 6:
		return 640
	case channels == 1:
		return 192
	case codec == "mp2":
		return 384
	}
	return 320
}

// audioKbps is the sound's bit rate as the codec can make it of so many
// channels: within its limits, and for MP2 the highest of its rates that is
// not above kbps.
func audioKbps(codec string, channels, kbps int) int {
	kbps = min(max(kbps, MinAudioKbps(codec, channels)), MaxAudioKbps(codec, channels))
	if codec != "mp2" {
		return kbps
	}
	out := mp2Rates[0]
	for _, r := range mp2Rates {
		if r <= kbps {
			out = r
		}
	}
	return out
}

// Encoders: who makes the picture.
const (
	EncCPU   = "cpu"
	EncNVENC = "nvenc" // NVIDIA
	EncQSV   = "qsv"   // Intel Quick Sync
	EncVAAPI = "vaapi" // Intel and AMD through VA-API
)

// encoderName is FFmpeg's encoder of codec on enc.
func encoderName(enc, codec string) string {
	if enc == EncCPU {
		if codec == "hevc" {
			return "libx265"
		}
		return "libx264"
	}
	return codec + "_" + enc
}

// picture is what is known of the source's picture when FFmpeg starts.
type picture struct {
	w, h  int  // 0: not known
	video bool // the program has a picture at all (a radio channel has none)
}

// out is the size of the converted picture (for the logo's): the source's
// shape at the profile's height; 16:9 when the source's size is not known.
func (p Profile) out(pic picture) (w, h int) {
	if pic.w <= 0 || pic.h <= 0 {
		pic.w, pic.h = 1920, 1080
	}
	h = pic.h
	if p.Height > 0 && p.Height < h {
		h = p.Height
	}
	h &^= 1
	return (pic.w * h / pic.h) &^ 1, h
}

// videoArgs are the encoder's arguments: the same ones for the real
// conversion and for the test encode that finds out what a card can do.
func (p Profile) videoArgs(enc string) []string {
	return append(p.encoderArgs(enc), "-force_key_frames", "expr:gte(t,n_forced*"+strconv.Itoa(orDefault(p.Keyframe, 2))+")")
}

// encoderArgs are videoArgs without the place of the keyframes.
func (p Profile) encoderArgs(enc string) []string {
	q, rate := orDefault(p.Quality, 23), p.MaxKbps
	max, buf := strconv.Itoa(rate)+"k", strconv.Itoa(2*rate)+"k"
	hevc := p.codec() == "hevc"
	args := []string{"-c:v", encoderName(enc, p.codec())}
	switch enc {
	case EncNVENC:
		// constant quality under a ceiling; forced keyframes are IDR frames
		args = append(args, "-preset", "p4", "-rc", "vbr", "-cq", strconv.Itoa(q), "-b:v", "0", "-maxrate", max, "-bufsize", buf, "-forced-idr", "1")
	case EncQSV:
		// these two keep to a bit rate: what "constant quality" is differs
		// from one driver to the next
		args = append(args, "-preset", "veryfast", "-b:v", strconv.Itoa(rate*3/4)+"k", "-maxrate", max, "-bufsize", buf, "-forced_idr", "1")
		if !hevc { // only the H.264 encoder has the option
			args = append(args, "-look_ahead", "0")
		}
	case EncVAAPI:
		args = append(args, "-b:v", strconv.Itoa(rate*3/4)+"k", "-maxrate", max, "-bufsize", buf)
	default:
		// a viewer waits for the first picture: the encoder holds few frames back
		if hevc { // x265's scale lies about five above x264's for the same picture
			// forced-idr: x265 makes a forced keyframe a plain I frame otherwise, and no player can start at one
			args = append(args, "-preset", "veryfast", "-x265-params", "log-level=error:rc-lookahead=5:bframes=2", "-forced-idr", "1", "-crf", strconv.Itoa(q+5), "-maxrate", max, "-bufsize", buf)
		} else {
			args = append(args, "-threads", "6", "-preset", "veryfast", "-x264-params", "rc-lookahead=5:sync-lookahead=0:sliced-threads=1", "-profile:v", "high", "-crf", strconv.Itoa(q), "-maxrate", max, "-bufsize", buf)
		}
	}
	return args
}

// pixFmt ends the filters: what the encoder takes.
func pixFmt(enc string) string {
	switch enc {
	case EncQSV:
		return "format=nv12"
	case EncVAAPI:
		return "format=nv12,hwupload"
	}
	return "format=yuv420p"
}

// loudness evens the sound out over half a second. It holds the sound back
// by about half of that, which is less than the muxer waits for a stream
// (max_interleave_delta below): the first picture comes as soon as without.
const loudness = "dynaudnorm=f=100:g=5"

// transcodeArgs are FFmpeg's arguments. A viewer waits for the first picture:
// the input is looked at for half a second, not five. audio are the PIDs of
// the sound it takes, device the card's (VA-API), logo the logo's file ("":
// none).
func (p Profile) transcodeArgs(enc, device string, audio []uint16, pic picture, logo string) []string {
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error"}
	switch enc {
	case EncVAAPI:
		args = append(args, "-vaapi_device", device)
	case EncNVENC:
		// the card decodes too where it can; FFmpeg decodes itself what the
		// card does not take. The pictures come back to the filters below
		args = append(args, "-hwaccel", "cuda")
	}
	args = append(args, "-protocol_whitelist", "pipe", "-analyzeduration", "500000", "-threads", "4", "-f", "mpegts", "-i", "pipe:0")
	var vf []string
	// a picture that gets another size is made progressive first, whatever
	// the profile says: scaled as it is, its two fields would run into each other
	if p.Deinterlace || p.Height > 0 {
		vf = append(vf, "bwdif=mode=send_frame:deint=interlaced")
	}
	if p.FPS > 0 {
		vf = append(vf, "fps="+strconv.Itoa(p.FPS))
	}
	if p.Height > 0 {
		vf = append(vf, "scale=w=-2:h='2*trunc(min("+strconv.Itoa(p.Height)+",ih)/2)'")
	}
	if l := p.Logo; l != nil && logo != "" && pic.video { // the graph names the picture: a radio channel would not start
		w, _ := p.out(pic)
		lw, m := strconv.Itoa(max(2, w*l.Size/100)), strconv.Itoa(w*l.Margin/100)
		x, y := m, m
		if l.Corner == "tr" || l.Corner == "br" {
			x = "main_w-overlay_w-" + m
		}
		if l.Corner == "bl" || l.Corner == "br" {
			y = "main_h-overlay_h-" + m
		}
		alpha := strconv.FormatFloat(float64(l.Opacity)/100, 'f', 2, 64)
		main := "null"
		if len(vf) > 0 {
			main = strings.Join(vf, ",")
		}
		// the format is said, not guessed from what the file holds
		args = append(args, "-f", "image2", "-c:v", "png", "-i", logo, "-filter_complex",
			"[0:v:0]"+main+"[m];[1:v]format=rgba,colorchannelmixer=aa="+alpha+",scale="+lw+":-1[l];[m][l]overlay=x="+x+":y="+y+","+pixFmt(enc)+"[v]",
			"-map", "[v]")
	} else {
		args = append(args, "-map", "0:v:0?", "-vf", strings.Join(append(vf, pixFmt(enc)), ","))
	}
	for _, pid := range audio {
		args = append(args, "-map", "0:i:"+strconv.Itoa(int(pid))+"?")
	}
	args = append(args, "-dn", "-sn", "-filter_threads", "2")
	args = append(args, p.videoArgs(enc)...)
	af := "aresample=async=1000"
	if p.Normalize {
		af += "," + loudness
	}
	acodec, ch := p.AudioCodec, orDefault(p.AudioChannels, 2)
	if acodec == "" {
		acodec = "aac"
	}
	return append(args,
		"-c:a", acodec, "-b:a", strconv.Itoa(audioKbps(acodec, ch, orDefault(p.AudioKbps, 160)))+"k", "-ac", strconv.Itoa(ch), "-ar", "48000", "-af", af,
		"-max_interleave_delta", "500000", // a sound that stops does not hold up the picture
		"-max_muxing_queue_size", "4096", "-flush_packets", "1", "-f", "mpegts", "pipe:1")
}

// testArgs is the short real encode that shows whether enc can make the
// profile's codec on this server: a second of a test picture, thrown away.
func (p Profile) testArgs(enc, device string) []string {
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error"}
	if enc == EncVAAPI {
		args = append(args, "-vaapi_device", device)
	}
	args = append(args, "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25", "-frames:v", "25", "-vf", pixFmt(enc))
	return append(append(args, p.videoArgs(enc)...), "-an", "-f", "null", "-")
}
