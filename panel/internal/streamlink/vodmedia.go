package streamlink

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
)

// What is in the files on the stream servers: the home node reports it for
// every file the catalog asks about (VODFile.WantMedia, protocol 26), once.

// mediaOf turns a server's probe into what the panel stores of a file (nil:
// nothing to see or hear in it).
func mediaOf(p *ffx.Probe) *mediainfo.Info {
	if p == nil {
		return nil
	}
	m := &mediainfo.Info{DurationMS: int64(p.Duration * 1000), Container: "mp4", Audio: []mediainfo.Audio{}}
	if strings.Contains(p.Format, "matroska") {
		m.Container = "mkv"
	}
	if v, ok := p.Video(); ok {
		m.Video = &mediainfo.Video{Codec: videoCodec(v.Codec), Profile: clip(v.Profile), Width: v.Width, Height: v.Height,
			BitDepth: bitDepth(v.PixFmt), Chroma: chroma(v.PixFmt)}
	}
	for _, a := range p.Of("audio") {
		m.Audio = append(m.Audio, mediainfo.Audio{Codec: audioCodec(a.Codec), Lang: lang(a.Language), Channels: a.Channels, Default: a.Default})
	}
	for _, s := range p.Of("subtitle") {
		m.Subs = append(m.Subs, mediainfo.Sub{Codec: subCodec(s.Codec), Lang: lang(s.Language), Forced: s.Forced})
	}
	if m.Video == nil && len(m.Audio) == 0 {
		return nil
	}
	const most = 128 // tracks: more is no film
	m.Audio, m.Subs = m.Audio[:min(len(m.Audio), most)], m.Subs[:min(len(m.Subs), most)]
	return m
}

func clip(s string) string {
	if len(s) > 32 {
		return ""
	}
	return s
}

func oneOf(codec, list string) string {
	for _, c := range strings.Fields(list) {
		if c == codec {
			return codec
		}
	}
	return "other"
}

func videoCodec(c string) string {
	if c == "mpeg2video" {
		return "mpeg2"
	}
	return oneOf(c, "h264 hevc av1 vp9 mpeg4 vc1")
}

func audioCodec(c string) string {
	if strings.HasPrefix(c, "pcm_") {
		return "pcm"
	}
	return oneOf(c, "aac ac3 eac3 dts truehd opus vorbis mp3 flac")
}

func subCodec(c string) string {
	switch c {
	case "subrip":
		return "srt"
	case "ssa":
		return "ass"
	case "hdmv_pgs_subtitle":
		return "pgs"
	case "dvd_subtitle":
		return "vobsub"
	case "mov_text":
		return "tx3g"
	}
	return oneOf(c, "srt ass webvtt")
}

// lang: an ISO 639-2 code, "" for "und" and anything else.
func lang(l string) string {
	l = strings.ToLower(l)
	if len(l) < 2 || len(l) > 3 || l == "und" || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz") != "" {
		return ""
	}
	return l
}

func bitDepth(pix string) int {
	switch {
	case pix == "":
		return 0
	case strings.Contains(pix, "p10"):
		return 10
	case strings.Contains(pix, "p12"):
		return 12
	}
	return 8
}

func chroma(pix string) string {
	switch {
	case strings.Contains(pix, "422"):
		return "4:2:2"
	case strings.Contains(pix, "444"):
		return "4:4:4"
	case strings.Contains(pix, "420"), strings.HasPrefix(pix, "p010"), pix == "nv12":
		return "4:2:0"
	}
	return ""
}

// resolutionOf is the picture's class (2160, 1080, 720 …): a wide film
// (1920×800) is 1080 as a full picture is.
func resolutionOf(v *mediainfo.Video) int {
	if v == nil || v.Height <= 0 {
		return 0
	}
	h := max(v.Height, v.Width*9/16)
	for _, c := range []int{2160, 1440, 1080, 720, 576, 480} {
		if h >= c*9/10 {
			return c
		}
	}
	return v.Height
}

// saveVODTitleFile keeps the library's row of a ready file (engine://<id>)
// as the file is: size, length, picture and tracks.
func (d db) saveVODTitleFile(ctx context.Context, f VODFile) error {
	if f.ItemID == nil {
		return nil
	}
	var media []byte
	var codec string
	var res int
	if f.Media != nil {
		media, _ = json.Marshal(f.Media)
		if f.Media.Video != nil {
			codec, res = f.Media.Video.Codec, resolutionOf(f.Media.Video)
		}
	}
	_, err := d.pool.Exec(ctx, `UPDATE vod_files SET size = $3, duration_ms = CASE WHEN $4 > 0 THEN $4 ELSE duration_ms END,
			media = COALESCE($5, media), codec = CASE WHEN $5::jsonb IS NULL THEN codec ELSE $6 END,
			resolution = CASE WHEN $5::jsonb IS NULL THEN resolution ELSE $7 END
		WHERE item_id = $1 AND source_url = $2 AND root_id IS NULL`, *f.ItemID, vodSourceURL(f.ID), f.Size, int64(f.Duration*1000), media, codec, res)
	return err
}
