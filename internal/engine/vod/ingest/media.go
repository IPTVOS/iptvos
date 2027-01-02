package ingest

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// Derivatives says which derivatives are made besides vod.mp4.
type Derivatives struct {
	HLS       bool `json:"hls"`       // hls/master.m3u8, hls/index.m3u8 (EXT-X-PLAYLIST-TYPE:VOD), segments
	Trickplay bool `json:"trickplay"` // hls/trick/ sprites, their image playlist and trick.vtt
	Poster    bool `json:"poster"`    // poster.jpg
	Subtitles bool `json:"subtitles"` // subs/<n>-<lang>.vtt from the source's text subtitles
	// TrickInterval is the time between two thumbnails in seconds
	// (default 10); TrickWidth their width (default 240).
	TrickInterval int `json:"trick_interval,omitempty"`
	TrickWidth    int `json:"trick_width,omitempty"`
}

// FFmedia does the import's media work with FFmpeg.
type FFmedia struct {
	R    *ffx.Runner
	Make Derivatives
}

// Probe runs FFprobe.
func (m *FFmedia) Probe(ctx context.Context, path string) (ffx.Probe, error) {
	p, err := m.R.ProbeSource(ctx, path)
	if err == nil {
		m.R.AACVaries(ctx, path, &p)
	}
	return p, err
}

// Conform remuxes or encodes src into dst (MP4, faststart).
func (m *FFmedia) Conform(ctx context.Context, src string, plan ffx.Plan, prof ffx.Profile, dst string) error {
	return m.R.FFmpegRun(ctx, plan.Args(src, dst, prof)...)
}

var textSubs = map[string]bool{"subrip": true, "srt": true, "ass": true, "ssa": true, "webvtt": true, "mov_text": true, "text": true}

var safeLang = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})?$`)

// Derive makes the configured derivatives in dir. A derivative that
// cannot be made is noted in out.Skipped, except for a failing FFmpeg run,
// which fails the job (it is retried as a whole).
func (m *FFmedia) Derive(ctx context.Context, j Job, mp4, dir string, out *Output) error {
	pr, err := m.R.ProbeFile(ctx, mp4)
	if err != nil {
		return fmt.Errorf("probe of vod.mp4: %w", err)
	}
	out.Probe = &pr
	if pr.Duration > 0 {
		out.Duration = pr.Duration
	}
	v, hasVideo := pr.Video()
	for _, sub := range []string{"hls", "subs"} { // a derive cut off by a restart starts over
		if err := os.RemoveAll(filepath.Join(dir, sub)); err != nil {
			return err
		}
	}
	os.Remove(filepath.Join(dir, "poster.jpg"))
	os.Remove(filepath.Join(dir, "trick.vtt"))

	if m.Make.Subtitles {
		n := 0
		var inside []ffx.Stream
		if j.Probe != nil {
			inside = j.Probe.Of("subtitle")
		}
		for _, s := range inside {
			if !textSubs[s.Codec] {
				out.Skipped = append(out.Skipped, fmt.Sprintf("subtitle %d: %s is a picture format", s.Index, s.Codec))
				continue
			}
			if n == 0 {
				if err := os.MkdirAll(filepath.Join(dir, "subs"), 0o750); err != nil {
					return err
				}
			}
			lang := s.Language
			if !safeLang.MatchString(lang) {
				lang = "und"
			}
			name := "subs/" + strconv.Itoa(n) + "-" + strings.ToLower(lang) + ".vtt"
			if err := m.R.FFmpegRun(ctx, append(ffx.SourceInput(j.Source), "-map", "0:"+strconv.Itoa(s.Index), "-c:s", "webvtt",
				"-f", "webvtt", filepath.Join(dir, name))...); err != nil {
				return fmt.Errorf("subtitle %d: %w", s.Index, err)
			}
			out.Subtitles = append(out.Subtitles, Subtitle{File: name, Language: lang, Codec: s.Codec})
			n++
		}
		add := func(b []byte, s Subtitle) error {
			if n == 0 {
				if err := os.MkdirAll(filepath.Join(dir, "subs"), 0o750); err != nil {
					return err
				}
			}
			if !safeLang.MatchString(s.Language) {
				s.Language = "und"
			}
			s.File = "subs/" + strconv.Itoa(n) + "-" + strings.ToLower(s.Language) + ".vtt"
			if err := writeAtomic(filepath.Join(dir, s.File), b); err != nil {
				return err
			}
			if s.Codec == "" {
				s.Codec = "webvtt"
			}
			out.Subtitles = append(out.Subtitles, s)
			n++
			return nil
		}
		for _, s := range j.Subs { // WebVTT files that came with the source (a copy from another server)
			b, err := os.ReadFile(s.File)
			if err != nil {
				return fmt.Errorf("subtitle %s: %w", filepath.Base(s.File), err)
			}
			if !strings.HasPrefix(strings.TrimPrefix(string(b), "\ufeff"), "WEBVTT") {
				out.Skipped = append(out.Skipped, fmt.Sprintf("subtitle %s: not WebVTT", filepath.Base(s.File)))
				continue
			}
			if err := add(b, s); err != nil {
				return err
			}
		}
		for _, s := range j.Sidecars { // files next to the source: one that cannot be read does not stop the import
			if s.Err != nil {
				out.Skipped = append(out.Skipped, fmt.Sprintf("subtitle %s: %v", s.Name, s.Err))
				continue
			}
			if err := add(s.VTT, Subtitle{Language: s.Language, Codec: s.Codec, Forced: s.Forced}); err != nil {
				return err
			}
		}
	}
	if m.Make.Poster {
		if !hasVideo {
			out.Skipped = append(out.Skipped, "poster: no video")
		} else {
			at := math.Min(out.Duration*0.1, 300)
			if err := m.R.FFmpegRun(ctx, "-ss", strconv.FormatFloat(at, 'f', 3, 64), "-protocol_whitelist", "file", "-i", mp4, "-map", "0:v:0",
				"-frames:v", "1", "-vf", "scale=-2:'min(720,ih)'", "-q:v", "3", filepath.Join(dir, "poster.jpg")); err != nil {
				return fmt.Errorf("poster: %w", err)
			}
			out.Poster = true
		}
	}
	if !m.Make.HLS {
		return nil
	}
	hls := filepath.Join(dir, "hls")
	if err := os.MkdirAll(hls, 0o750); err != nil {
		return err
	}
	// HEVC goes into fMP4 segments (what HLS players take for HEVC); the
	// rest into MPEG-TS, which old set-top boxes play
	segType, segName := "mpegts", "seg%05d.ts"
	if hasVideo && v.Codec == "hevc" {
		segType, segName = "fmp4", "seg%05d.m4s"
	}
	args := []string{"-protocol_whitelist", "file", "-i", mp4, "-map", "0:v:0?", "-map", "0:a:0?", "-c", "copy"}
	if segType == "fmp4" {
		args = append(args, "-tag:v", "hvc1", "-hls_fmp4_init_filename", "init.mp4")
	}
	args = append(args, "-f", "hls", "-hls_time", "6", "-hls_playlist_type", "vod", "-hls_flags", "independent_segments",
		"-hls_segment_type", segType, "-hls_segment_filename", filepath.Join(hls, segName), filepath.Join(hls, "index.m3u8"))
	if err := m.R.FFmpegRun(ctx, args...); err != nil {
		return fmt.Errorf("hls: %w", err)
	}
	out.HLS = true
	subs, err := m.subtitleRenditions(ctx, dir, mp4, segType, out)
	if err != nil {
		return fmt.Errorf("hls subtitles: %w", err)
	}
	var trick *trickInfo
	if m.Make.Trickplay {
		if !hasVideo || v.Width == 0 || v.Height == 0 || out.Duration <= 0 {
			out.Skipped = append(out.Skipped, "trickplay: no video")
		} else {
			ti, err := m.trickplay(ctx, mp4, dir, v, out.Duration)
			if err != nil {
				return fmt.Errorf("trickplay: %w", err)
			}
			trick, out.Trickplay = &ti, true
		}
	}
	return writeMaster(filepath.Join(hls, "master.m3u8"), out, v, hasVideo, trick, subs)
}

// subRendition is a subtitle as an HLS rendition: hls/sub<n>.m3u8.
type subRendition struct {
	playlist, lang string
	n              int
	forced         bool
}

// subtitleRenditions makes the subtitles (subs/*.vtt, made once above)
// HLS renditions: for each a copy with the X-TIMESTAMP-MAP header
// (hls/sub<n>.vtt: its cues on the segments' clock, which FFmpeg's HLS
// output starts later than vod.mp4) and a playlist of that one segment
// (hls/sub<n>.m3u8). The master lists them as SUBTITLES.
func (m *FFmedia) subtitleRenditions(ctx context.Context, dir, mp4, segType string, out *Output) ([]subRendition, error) {
	if len(out.Subtitles) == 0 {
		return nil, nil
	}
	hls := filepath.Join(dir, "hls")
	first := filepath.Join(hls, "seg00000.ts")
	if segType == "fmp4" { // a segment alone is no file: its init section first
		first = filepath.Join(hls, "first.mp4")
		if err := catFiles(first, filepath.Join(hls, "init.mp4"), filepath.Join(hls, "seg00000.m4s")); err != nil {
			return nil, err
		}
		defer os.Remove(first)
	}
	segStart, err := m.startTime(ctx, first)
	if err != nil {
		return nil, err
	}
	mp4Start, err := m.startTime(ctx, mp4)
	if err != nil {
		return nil, err
	}
	// LOCAL 0 (the cues' clock: the source's start, as vod.mp4's) is where
	// vod.mp4's start is on the segments' 90 kHz clock
	mpegts := int64(math.Round((segStart - mp4Start) * 90000))
	if mpegts < 0 {
		mpegts = 0
	}
	dur := subDuration(out.Duration)
	var list []subRendition
	for i, sub := range out.Subtitles {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(sub.File)))
		if err != nil {
			return nil, err
		}
		vtt := withTimestampMap(b, mpegts)
		name := hlsSubName(sub, i)
		if err := writeAtomic(filepath.Join(hls, name+".vtt"), vtt); err != nil {
			return nil, err
		}
		pl := fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:%.3f,\n%s.vtt\n#EXT-X-ENDLIST\n",
			dur, math.Max(out.Duration, 0.001), name)
		if err := writeAtomic(filepath.Join(hls, name+".m3u8"), []byte(pl)); err != nil {
			return nil, err
		}
		list = append(list, subRendition{playlist: name + ".m3u8", lang: sub.Language, n: i, forced: sub.Forced})
	}
	return list, nil
}

// withTimestampMap puts X-TIMESTAMP-MAP into a WebVTT file's header (after
// the WEBVTT line; one already there is replaced).
func withTimestampMap(b []byte, mpegts int64) []byte {
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines)+1)
	header := true
	for i, l := range lines {
		if header && strings.HasPrefix(l, "X-TIMESTAMP-MAP=") {
			continue
		}
		out = append(out, l)
		if i == 0 {
			out = append(out, fmt.Sprintf("X-TIMESTAMP-MAP=MPEGTS:%d,LOCAL:00:00:00.000", mpegts))
		}
		if l == "" {
			header = false
		}
	}
	return []byte(strings.Join(out, "\n"))
}

// startTime is a file's start (FFprobe's format start_time) in seconds.
func (m *FFmedia) startTime(ctx context.Context, path string) (float64, error) {
	b, err := m.R.Probe(ctx, "-v", "error", "-show_entries", "format=start_time", "-of", "default=nw=1:nk=1",
		"-protocol_whitelist", "file", ffx.FileArg(path))
	if err != nil {
		return 0, err
	}
	s := strings.TrimSpace(string(b))
	if s == "" || s == "N/A" {
		return 0, nil
	}
	return strconv.ParseFloat(s, 64)
}

// catFiles writes the files one after the other to dst.
func catFiles(dst string, srcs ...string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	for _, src := range srcs {
		in, err := os.Open(src)
		if err != nil {
			f.Close()
			return err
		}
		_, err = io.Copy(f, in)
		in.Close()
		if err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

type trickInfo struct {
	w, h, sprites int
	bandwidth     int64 // of the sprites, bits per second
}

const tileCols, tileRows = 10, 10

// trickplay makes sprite sheets of thumbnails (10×10 per JPEG), an image
// playlist (EXT-X-IMAGES-ONLY, EXT-X-TILES) and a WebVTT index (#xywh).
func (m *FFmedia) trickplay(ctx context.Context, mp4, dir string, v ffx.Stream, dur float64) (trickInfo, error) {
	iv, w := m.Make.TrickInterval, m.Make.TrickWidth
	if iv <= 0 {
		iv = 10
	}
	if w <= 0 {
		w = 240
	}
	h := int(math.Round(float64(w)*float64(v.Height)/float64(v.Width)/2)) * 2
	if h < 2 {
		h = 2
	}
	tdir := filepath.Join(dir, "hls", "trick")
	if err := os.MkdirAll(tdir, 0o750); err != nil {
		return trickInfo{}, err
	}
	if err := m.R.FFmpegRun(ctx, "-protocol_whitelist", "file", "-i", mp4, "-map", "0:v:0", "-an", "-sn",
		"-vf", fmt.Sprintf("fps=1/%d,scale=%d:%d,tile=%dx%d", iv, w, h, tileCols, tileRows),
		"-q:v", "5", "-f", "image2", filepath.Join(tdir, "sprite%03d.jpg")); err != nil {
		return trickInfo{}, err
	}
	// a tail of under 0.1 s (container rounding) gets no thumbnail of its own
	thumbs := max(1, int(math.Ceil((dur-0.1)/float64(iv))))
	per := tileCols * tileRows
	sprites := (thumbs + per - 1) / per
	var total int64
	for i := 1; i <= sprites; i++ {
		st, err := os.Stat(filepath.Join(tdir, fmt.Sprintf("sprite%03d.jpg", i)))
		if err != nil {
			return trickInfo{}, fmt.Errorf("sprite %d missing: %w", i, err)
		}
		total += st.Size()
	}
	var pl, vtt strings.Builder
	fmt.Fprintf(&pl, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-IMAGES-ONLY\n", per*iv)
	vtt.WriteString("WEBVTT\n\n")
	for s := 0; s < sprites; s++ {
		n := min(per, thumbs-s*per)
		fmt.Fprintf(&pl, "#EXTINF:%.3f,\n#EXT-X-TILES:RESOLUTION=%dx%d,LAYOUT=%dx%d,DURATION=%d\nsprite%03d.jpg\n",
			math.Min(float64(n*iv), dur-float64(s*per*iv)), w, h, tileCols, tileRows, iv, s+1)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	for i := 0; i < thumbs; i++ {
		start, end := float64(i*iv), math.Min(float64((i+1)*iv), dur)
		pos := i % per
		fmt.Fprintf(&vtt, "%s --> %s\nhls/trick/sprite%03d.jpg#xywh=%d,%d,%d,%d\n\n", vttTime(start), vttTime(end),
			i/per+1, (pos%tileCols)*w, (pos/tileCols)*h, w, h)
	}
	if err := writeAtomic(filepath.Join(tdir, "index.m3u8"), []byte(pl.String())); err != nil {
		return trickInfo{}, err
	}
	if err := writeAtomic(filepath.Join(dir, "trick.vtt"), []byte(vtt.String())); err != nil {
		return trickInfo{}, err
	}
	return trickInfo{w: w, h: h, sprites: sprites, bandwidth: int64(float64(total)*8/dur) + 1}, nil
}

func vttTime(s float64) string {
	ms := int64(math.Round(s * 1000))
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// mediaLines lists subtitle renditions in a master playlist.
func mediaLines(subs []subRendition) string {
	var b strings.Builder
	used := map[string]int{}  // a player tells them apart by their names
	auto := map[string]bool{} // and picks by itself among those of a language: one of them, the first
	for _, s := range subs {
		name, lang := s.lang, ""
		if s.lang != "" && s.lang != "und" {
			lang = fmt.Sprintf(",LANGUAGE=%q", s.lang)
		} else {
			name = fmt.Sprintf("Subtitles %d", s.n+1)
		}
		if s.forced {
			name, lang = name+" (forced)", lang+",FORCED=YES"
		}
		if used[name]++; used[name] > 1 {
			name = fmt.Sprintf("%s %d", name, used[name])
		}
		pick := "YES"
		if k := fmt.Sprintf("%s %t", s.lang, s.forced); auto[k] {
			pick = "NO" // a second one of the language (in the file and added): chosen by hand
		} else {
			auto[k] = true
		}
		fmt.Fprintf(&b, "#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=%q%s,DEFAULT=NO,AUTOSELECT=%s,URI=%q\n", name, lang, pick, s.playlist)
	}
	return b.String()
}

// writeMaster writes the master playlist: the one variant with its
// subtitle renditions and, with trickplay, the image stream.
func writeMaster(path string, out *Output, v ffx.Stream, hasVideo bool, trick *trickInfo, subs []subRendition) error {
	st, err := os.Stat(filepath.Join(filepath.Dir(path), "..", "vod.mp4"))
	if err != nil {
		return err
	}
	bw := int64(2_000_000)
	if out.Duration > 0 {
		bw = int64(float64(st.Size())*8/out.Duration*1.2) + 1
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	b.WriteString(mediaLines(subs))
	fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d", bw)
	if hasVideo && v.Width > 0 {
		fmt.Fprintf(&b, ",RESOLUTION=%dx%d", v.Width, v.Height)
	}
	if len(subs) > 0 {
		b.WriteString(`,SUBTITLES="subs"`)
	}
	b.WriteString("\nindex.m3u8\n")
	if trick != nil {
		fmt.Fprintf(&b, "#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d,CODECS=\"jpeg\",URI=\"trick/index.m3u8\"\n",
			trick.bandwidth, trick.w, trick.h)
	}
	return writeAtomic(path, []byte(b.String()))
}
