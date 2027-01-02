package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Subtitles a ready file gets later (Main sends them: uploaded in the panel or
// fetched from a subtitle service). They become files of their own beside
// vod.mp4 and renditions of its HLS; the film is not converted again.

// The limits of added subtitles, the same wherever one is taken, stored or
// sent: MaxSubtitleBytes is the largest file that is read and the largest
// WebVTT made of one (a film's subtitles are some 100 KB), MaxAdded how many
// a file can be given.
const (
	MaxSubtitleBytes = 1 << 20
	MaxAdded         = 32
)

// Added is a subtitle for a ready file, as clean WebVTT (SubtitleVTT).
type Added struct {
	Key      string // names its files: lower-case hex, of its content
	Language string // ISO 639-2, "" = unknown
	Forced   bool
	VTT      []byte
}

var addedKey = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// ErrNotReady: the file is not in the library (yet).
var ErrNotReady = errors.New("ingest: no ready file with this id")

// archives and other formats that are no subtitle text, by how they begin.
// Why SubtitleVTT refuses a file (errors.Is); every other error: no
// subtitles could be read from it.
var (
	ErrSubtitleLarge   = errors.New("larger than a subtitle file may be")
	ErrSubtitleArchive = errors.New("an archive")
	ErrSubtitleKind    = errors.New("not a subtitle file (.srt or .vtt)")
)

var notText = []struct {
	magic, what string
	is          error
}{
	{"PK\x03\x04", "a ZIP archive", ErrSubtitleArchive}, {"Rar!", "a RAR archive", ErrSubtitleArchive}, {"\x1f\x8b", "a gzip archive", ErrSubtitleArchive},
	{"7z\xbc\xaf", "a 7z archive", ErrSubtitleArchive}, {"\x1aE\xdf\xa3", "a video file", ErrSubtitleKind}, {"%PDF", "a PDF", ErrSubtitleKind},
	{"<?xml", "an XML file", ErrSubtitleKind}, {"<!DOCTYPE", "an HTML page", ErrSubtitleKind}, {"<html", "an HTML page", ErrSubtitleKind},
	{"[Script Info]", "an ASS/SSA file", ErrSubtitleKind},
}

var (
	vttTagTime  = regexp.MustCompile(`<\d{1,3}:\d{2}(?::\d{2})?\.\d{3}>`) // karaoke times inside a cue
	vttCueStart = regexp.MustCompile(`^\s*` + srtTime + `\s+-->\s+` + srtTime)
)

// SubtitleVTT turns a subtitle file (SubRip or WebVTT, in UTF-8, UTF-16 or
// the older character set of its language) into WebVTT that holds nothing but
// cues: times, text, and bold, italic and underlined as the only markup.
// Styles, notes, regions, cue settings and every other tag are left out. The
// error says why a file is refused.
func SubtitleVTT(b []byte, lang string) ([]byte, error) {
	if len(b) > MaxSubtitleBytes {
		return nil, fmt.Errorf("%w: more than %d MB", ErrSubtitleLarge, MaxSubtitleBytes>>20)
	}
	head := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\ufeff")), " \t\r\n")
	for _, n := range notText {
		if len(head) >= len(n.magic) && strings.EqualFold(string(head[:len(n.magic)]), n.magic) {
			return nil, fmt.Errorf("%s: %w", n.what, n.is)
		}
	}
	text, err := subtitleText(b, lang)
	if err != nil {
		return nil, err
	}
	if rest, ok := strings.CutPrefix(text, "WEBVTT"); ok && (rest == "" || strings.ContainsAny(rest[:1], " \t\n")) {
		text = vttCues(text)
	}
	vtt, err := srtToVTT(text)
	if err != nil {
		return nil, err
	}
	vtt = bytes.Map(func(r rune) rune { // nothing a terminal or a parser could take for more than text
		if (r < ' ' && r != '\n') || r == 0x7f || r == 0xfffd {
			return -1
		}
		return r
	}, vtt)
	if len(vtt) > MaxSubtitleBytes {
		return nil, fmt.Errorf("%w: more than %d MB", ErrSubtitleLarge, MaxSubtitleBytes>>20)
	}
	return vtt, nil
}

// vttCues writes a WebVTT file's cues as SubRip, for srtToVTT to clean: a
// block without a time line (the header, NOTE, STYLE, REGION) is no cue.
func vttCues(text string) string {
	var b strings.Builder
	n := 0
	for block := range strings.SplitSeq(text, "\n\n") {
		lines := strings.Split(strings.Trim(block, "\n"), "\n")
		at := -1
		for i, l := range lines[:min(len(lines), 2)] { // an identifier may stand before the times
			if vttCueStart.MatchString(l) {
				at = i
				break
			}
		}
		if at < 0 || at+1 >= len(lines) {
			continue
		}
		n++
		fmt.Fprintf(&b, "%d\n%s\n%s\n\n", n, vttCueStart.FindString(lines[at]), vttTagTime.ReplaceAllString(strings.Join(lines[at+1:], "\n"), ""))
	}
	return b.String()
}

// AddedName is the derivative name of an added subtitle.
func AddedName(key, lang string) string {
	if !safeLang.MatchString(lang) {
		lang = "und"
	}
	return "subs/a-" + key + "-" + strings.ToLower(lang) + ".vtt"
}

// SetAdded makes subs the subtitles Main added to ready file id, in their
// order after the file's own, and notes rev as their set (Output.SubsRev).
// What was added before and is not among them is removed.
func (p *Pipeline) SetAdded(ctx context.Context, id, rev string, subs []Added) error {
	if len(subs) > MaxAdded {
		return fmt.Errorf("more than %d subtitles", MaxAdded)
	}
	for _, s := range subs {
		if !addedKey.MatchString(s.Key) {
			return errors.New("a subtitle's key is not valid")
		}
		if !bytes.HasPrefix(s.VTT, []byte("WEBVTT")) || len(s.VTT) > MaxSubtitleBytes {
			return errors.New("a subtitle is not WebVTT")
		}
	}
	if err := p.away(); err != nil {
		return err
	}
	// one at a time per pipeline: the files of a job are written outside mu
	p.addedMu.Lock()
	defer p.addedMu.Unlock()
	p.mu.Lock()
	j := p.jobs[id]
	if j == nil || j.Stage != StageReady || j.Output == nil {
		p.mu.Unlock()
		return ErrNotReady
	}
	out := *j.Output
	dir := p.dir(j)
	p.mu.Unlock()

	var list []Subtitle
	old := map[string]bool{}
	for _, s := range out.Subtitles {
		if s.Added == "" {
			list = append(list, s)
		} else {
			old[s.File] = true
		}
	}
	if len(subs) > 0 {
		if err := os.MkdirAll(filepath.Join(dir, "subs"), 0o750); err != nil {
			return err
		}
	}
	for _, s := range subs {
		name := AddedName(s.Key, s.Language)
		if !old[name] {
			if err := writeAtomic(filepath.Join(dir, filepath.FromSlash(name)), s.VTT); err != nil {
				return err
			}
		}
		delete(old, name)
		lang := s.Language
		if !safeLang.MatchString(lang) {
			lang = "und"
		}
		list = append(list, Subtitle{File: name, Language: lang, Codec: "webvtt", Forced: s.Forced, Added: s.Key})
	}
	out.Subtitles, out.SubsRev = list, rev
	if r, ok := p.media.(interface {
		Resub(ctx context.Context, dir string, out *Output) error
	}); ok && out.HLS {
		if err := r.Resub(ctx, dir, &out); err != nil {
			return fmt.Errorf("hls subtitles: %w", err)
		}
	}
	b, err := json.MarshalIndent(Meta{ID: id, Kind: j.Kind, Output: out}, "", " ")
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(dir, "meta.json"), b); err != nil {
		return err
	}
	p.mu.Lock()
	if j = p.jobs[id]; j == nil || j.Stage != StageReady || j.Output == nil {
		p.mu.Unlock()
		return ErrNotReady // deleted meanwhile
	}
	o := *j.Output // a new one: readers hold the old (Job)
	o.Subtitles, o.SubsRev = list, rev
	j.Output = &o
	err = p.save(j)
	p.mu.Unlock()
	for name := range old { // what is no longer among them
		os.Remove(filepath.Join(dir, filepath.FromSlash(name)))
		os.Remove(filepath.Join(dir, "hls", addedHLS(name)+".vtt"))
		os.Remove(filepath.Join(dir, "hls", addedHLS(name)+".m3u8"))
	}
	return err
}

// hlsSubName is a subtitle's name among the HLS renditions: sub<n> for the
// file's own, by their place; an added one by its file, so that its name
// never stands for another text (the mirrors keep what they fetched).
func hlsSubName(s Subtitle, n int) string {
	if s.Added == "" {
		return fmt.Sprintf("sub%d", n)
	}
	return addedHLS(s.File)
}

func addedHLS(file string) string {
	return "sub-" + strings.TrimSuffix(strings.TrimPrefix(file, "subs/"), ".vtt")
}

// Resub makes the HLS renditions of out.Subtitles anew and lists them in the
// master playlist, which otherwise stays as it is.
func (m *FFmedia) Resub(ctx context.Context, dir string, out *Output) error {
	hls := filepath.Join(dir, "hls")
	master := filepath.Join(hls, "master.m3u8")
	old, err := os.ReadFile(master)
	if err != nil {
		return err
	}
	segType := "mpegts"
	if _, err := os.Stat(filepath.Join(hls, "init.mp4")); err == nil {
		segType = "fmp4"
	}
	subs, err := m.subtitleRenditions(ctx, dir, filepath.Join(dir, "vod.mp4"), segType, out)
	if err != nil {
		return err
	}
	return writeAtomic(master, relistSubs(old, subs))
}

// relistSubs is a master playlist with subs as its subtitle renditions.
func relistSubs(master []byte, subs []subRendition) []byte {
	var b strings.Builder
	for l := range strings.SplitSeq(strings.TrimRight(string(master), "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "#EXT-X-MEDIA:TYPE=SUBTITLES"):
			continue
		case strings.HasPrefix(l, "#EXT-X-STREAM-INF:"):
			l = strings.ReplaceAll(l, `,SUBTITLES="subs"`, "")
			b.WriteString(mediaLines(subs))
			if len(subs) > 0 {
				l += `,SUBTITLES="subs"`
			}
		}
		b.WriteString(l + "\n")
	}
	return []byte(b.String())
}

// subDuration is a rendition playlist's length in whole seconds.
func subDuration(d float64) int { return max(1, int(math.Ceil(d))) }
