// Package playout runs 24/7 channels made from VOD files.
//
// A 24/7 channel is a regular stream whose source is "playout:". Its items
// (movies, episodes) loop forever from an epoch; the position at any time is
// computed from the file durations, so
//   - the EPG is exact and needs no import,
//   - the stream servers play the list from the same epoch (a playout
//     list of the 2.0 VOD library's files, streamlink/sources.go).
//
// The pre-check decides per file, from its media info, whether it can be
// played without transcoding; incompatible files are skipped (also in the
// EPG).
package playout

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	SourcePrefix = "playout:" // streams.source_url of a 24/7 channel
	EPGPrefix    = "247."     // streams.epg_channel_id = "247.<slug>"

	fallbackDur = 45 * time.Minute
	cacheTTL    = 30 * time.Second
)

var ErrEmpty = errors.New("no playable items")

func IsSource(src string) bool { return strings.HasPrefix(src, SourcePrefix) }

type Service struct {
	st  *store.Store
	box *secure.Box
	log *i18n.Logger

	mu    sync.Mutex
	cache map[string]cached // by slug
}

type cached struct {
	ch      *store.PlayoutChannel
	entries []store.PlayoutEntry
	enc     string
	at      time.Time
}

func New(st *store.Store, box *secure.Box, log *i18n.Logger) *Service {
	return &Service{st: st, box: box, log: log, cache: map[string]cached{}}
}

// Invalidate drops cached schedules (after edits or analyses).
func (s *Service) Invalidate() {
	s.mu.Lock()
	s.cache = map[string]cached{}
	s.mu.Unlock()
}

// Load returns a channel with its checked entries and the encoding in effect.
func (s *Service) Load(ctx context.Context, slug string) (*store.PlayoutChannel, []store.PlayoutEntry, string, error) {
	s.mu.Lock()
	c, ok := s.cache[slug]
	s.mu.Unlock()
	if ok && time.Since(c.at) < cacheTTL {
		return c.ch, c.entries, c.enc, nil
	}
	ch, err := s.st.PlayoutBySlug(ctx, slug)
	if err != nil {
		return nil, nil, "", err
	}
	entries, err := s.st.PlayoutEntries(ctx, ch.StreamID)
	if err != nil {
		return nil, nil, "", err
	}
	enc := Evaluate(ch, entries)
	s.mu.Lock()
	s.cache[slug] = cached{ch, entries, enc, time.Now()}
	s.mu.Unlock()
	return ch, entries, enc, nil
}

// ---- pre-check -------------------------------------------------------------------------

// reference is the H.264 resolution most files share; files differing from it
// still play when copying, the picture size switches at the change.
func reference(entries []store.PlayoutEntry) (w, h int) {
	count := map[[2]int]int{}
	for i := range entries {
		if m := entries[i].Media; m != nil && m.Video != nil && m.Video.Codec == "h264" {
			count[[2]int{m.Video.Width, m.Video.Height}]++
		}
	}
	best := 0
	for k, n := range count {
		if n > best || (n == best && k[1] > h) {
			best, w, h = n, k[0], k[1]
		}
	}
	return w, h
}

// copyable reports whether browsers and set-top boxes decode the video as is.
func copyable(v *mediainfo.Video) (bool, string) {
	if v.Codec != "h264" {
		return false, "codec"
	}
	if (v.BitDepth != 0 && v.BitDepth != 8) || (v.Chroma != "" && v.Chroma != "4:2:0") {
		return false, "profile"
	}
	return true, ""
}

// audioTrack picks the track in the preferred language (first track otherwise).
func audioTrack(m *mediainfo.Info, lang string) (idx int, missing bool) {
	if len(m.Audio) == 0 {
		return -1, false
	}
	if lang == "" {
		return 0, false
	}
	for i, a := range m.Audio {
		if a.Lang == lang {
			return i, false
		}
	}
	return 0, true
}

var rank = map[string]int{"ok": 0, "warn": 1, "pending": 2, "skip": 3}

// Evaluate fills every entry's check and returns the encoding in effect:
// "copy" or "transcode:<height>". Auto copies unless a file could only be
// played by transcoding; in copy mode such files are skipped.
func Evaluate(ch *store.PlayoutChannel, entries []store.PlayoutEntry) string {
	rw, rh := reference(entries)
	needsTranscode := make([]bool, len(entries))
	any := false
	for i := range entries {
		e := &entries[i]
		c := store.FileCheck{Status: "ok", Reasons: []string{}}
		add := func(status, reason string) {
			c.Reasons = append(c.Reasons, reason)
			if rank[status] > rank[c.Status] {
				c.Status = status
			}
		}
		switch {
		case e.FileID == nil:
			add("skip", "no_file")
		case e.Media == nil && e.DurationMS != -1:
			add("pending", "pending")
		case e.Media == nil:
			add("skip", "unreadable")
		case e.Media.Video == nil:
			add("skip", "no_video")
		default:
			if ok, why := copyable(e.Media.Video); !ok {
				c.Reasons = append(c.Reasons, why) // status decided below
				needsTranscode[i], any = true, true
			} else if rh > 0 && (e.Media.Video.Width != rw || e.Media.Video.Height != rh) {
				add("warn", "resolution")
			}
			idx, missing := audioTrack(e.Media, ch.AudioLang)
			c.AudioIndex = idx
			if idx < 0 {
				add("warn", "no_audio")
			} else if missing {
				add("warn", "lang_missing")
			}
		}
		e.Check = c
	}
	enc := "copy"
	if ch.Mode == "transcode" || (ch.Mode == "auto" && any) {
		enc = fmt.Sprintf("transcode:%d", ch.Height)
	}
	for i := range entries {
		if !needsTranscode[i] {
			continue
		}
		c := &entries[i].Check
		status := "warn" // transcoding plays it
		if enc == "copy" {
			status = "skip"
		}
		if rank[status] > rank[c.Status] {
			c.Status = status
		}
	}
	return enc
}

// ---- schedule ------------------------------------------------------------------------

// Duration is the length used for scheduling an entry.
func Duration(e *store.PlayoutEntry) time.Duration {
	switch {
	case e.DurationMS > 0:
		return time.Duration(e.DurationMS) * time.Millisecond
	case e.RuntimeMin > 0:
		return time.Duration(e.RuntimeMin) * time.Minute
	}
	return fallbackDur
}

// Slot is one scheduled airing of an entry.
type Slot struct {
	Entry *store.PlayoutEntry `json:"entry"`
	Start time.Time           `json:"start"`
	Stop  time.Time           `json:"stop"`
}

func playable(e *store.PlayoutEntry) bool { return e.FileID != nil && e.Check.Status != "skip" }

// Schedule returns the airings overlapping [from, to), at most max (0 = 5000).
// Entries must have been evaluated; skipped ones are left out.
func Schedule(epoch time.Time, entries []store.PlayoutEntry, from, to time.Time, max int) []Slot {
	var list []*store.PlayoutEntry
	var cycle time.Duration
	for i := range entries {
		if playable(&entries[i]) {
			list = append(list, &entries[i])
			cycle += Duration(&entries[i])
		}
	}
	if len(list) == 0 || cycle <= 0 || !to.After(from) {
		return nil
	}
	if max <= 0 {
		max = 5000
	}
	if from.Before(epoch) {
		from = epoch
	}
	t := epoch.Add(from.Sub(epoch) / cycle * cycle) // start of the loop containing from
	var out []Slot
	for i := 0; t.Before(to) && len(out) < max; i = (i + 1) % len(list) {
		d := Duration(list[i])
		if stop := t.Add(d); stop.After(from) {
			out = append(out, Slot{Entry: list[i], Start: t, Stop: stop})
		}
		t = t.Add(d)
	}
	return out
}

// ---- ingest --------------------------------------------------------------------------

// ---- EPG -----------------------------------------------------------------------------

// Programmes returns guide entries for guide keys (Stream.EPGKey): an EPG id,
// optionally with a time offset ("id@+60"), whose listings are shifted and
// returned under the key.
func (s *Service) Programmes(ctx context.Context, keys []string, from, to time.Time, perChannel int) ([]store.EPGProgramme, error) {
	byOffset := map[int][]string{}
	for _, k := range keys {
		id, off := SplitEPGKey(k)
		byOffset[off] = append(byOffset[off], id)
	}
	var out []store.EPGProgramme
	for off, ids := range byOffset {
		shift := time.Duration(off) * time.Minute
		list, err := s.programmes(ctx, ids, from.Add(-shift), to.Add(-shift), perChannel)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			if off != 0 {
				p.ChannelID += "@" + fmt.Sprintf("%+d", off)
				p.Start, p.Stop = p.Start.Add(shift), p.Stop.Add(shift)
			}
			out = append(out, p)
		}
	}
	if out == nil {
		out = []store.EPGProgramme{}
	}
	return out, nil
}

// SplitEPGKey splits "id@+60" into the EPG id and the offset in minutes.
func SplitEPGKey(key string) (string, int) {
	i := strings.LastIndex(key, "@")
	if i <= 0 {
		return key, 0
	}
	off, err := strconv.Atoi(key[i+1:])
	if err != nil || off == 0 || off < -1440 || off > 1440 {
		return key, 0
	}
	return key[:i], off
}

// programmes reads the listings of plain EPG ids.
func (s *Service) programmes(ctx context.Context, ids []string, from, to time.Time, perChannel int) ([]store.EPGProgramme, error) {
	var imported, generated []string
	for _, id := range ids {
		if strings.HasPrefix(id, EPGPrefix) {
			generated = append(generated, id)
		} else {
			imported = append(imported, id)
		}
	}
	out := []store.EPGProgramme{}
	if len(imported) > 0 {
		p, err := s.st.Programmes(ctx, imported, from, to, perChannel)
		if err != nil {
			return nil, err
		}
		out = p
	}
	for _, id := range generated {
		ch, entries, _, err := s.Load(ctx, strings.TrimPrefix(id, EPGPrefix))
		if err != nil {
			continue
		}
		for _, sl := range Schedule(ch.Epoch, entries, from, to, perChannel) {
			out = append(out, Programme(id, sl))
		}
	}
	return out, nil
}

// Programme turns an airing into a guide entry.
func Programme(channelID string, sl Slot) store.EPGProgramme {
	e := sl.Entry
	p := store.EPGProgramme{ChannelID: channelID, Start: sl.Start, Stop: sl.Stop, Title: e.Title, Description: e.Overview}
	if e.EpisodeID != nil {
		p.SubTitle = fmt.Sprintf("S%02dE%02d", e.Season, e.Episode)
		if e.EpisodeTitle != "" {
			p.SubTitle += " · " + e.EpisodeTitle
		}
	} else if e.Year != nil {
		p.Title = fmt.Sprintf("%s (%d)", e.Title, *e.Year)
	}
	if len(e.Genres) > 0 {
		p.Category = e.Genres[0]
	}
	return p
}

// ---- analysis ------------------------------------------------------------------------

// ---- summary -------------------------------------------------------------------------

// Summary counts the check results of evaluated entries.
type Summary struct {
	OK      int            `json:"ok"`
	Warn    int            `json:"warn"`
	Skip    int            `json:"skip"`
	Pending int            `json:"pending"`
	Reasons map[string]int `json:"reasons"`
	Formats []Format       `json:"formats"` // video formats in the loop, most common first
}

type Format struct {
	Label string `json:"label"` // "H.264 High 1920×1080"
	Count int    `json:"count"`
}

func Summarize(entries []store.PlayoutEntry) Summary {
	sum := Summary{Reasons: map[string]int{}, Formats: []Format{}}
	formats := map[string]int{}
	for i := range entries {
		c := entries[i].Check
		switch c.Status {
		case "ok":
			sum.OK++
		case "warn":
			sum.Warn++
		case "skip":
			sum.Skip++
		case "pending":
			sum.Pending++
		}
		for _, r := range c.Reasons {
			sum.Reasons[r]++
		}
		if m := entries[i].Media; m != nil && m.Video != nil {
			v := m.Video
			label := map[string]string{"h264": "H.264", "hevc": "HEVC", "av1": "AV1", "vp9": "VP9", "mpeg2": "MPEG-2", "mpeg4": "MPEG-4"}[v.Codec]
			if label == "" {
				label = v.Codec
			}
			if v.Profile != "" {
				label += " " + v.Profile
			}
			formats[fmt.Sprintf("%s %d×%d", label, v.Width, v.Height)]++
		}
	}
	for l, n := range formats {
		sum.Formats = append(sum.Formats, Format{l, n})
	}
	sort.Slice(sum.Formats, func(i, j int) bool { return sum.Formats[i].Count > sum.Formats[j].Count })
	return sum
}
