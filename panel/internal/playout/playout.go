// Package playout runs 24/7 channels made from VOD files.
//
// A 24/7 channel is a regular stream whose source is "playout:". Its items
// (movies, episodes) loop forever from an epoch; the position at any time is
// computed from the file durations. The stream servers play the list from the
// same epoch, and list and guide come from the same plan (store.PlayoutPlans):
// the EPG is exact and needs no import. The servers copy the files, they never
// encode them while they play; what they cannot play is left out of both, or,
// in a channel with a format, plays as a copy made beforehand.
package playout

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	SourcePrefix = "playout:" // streams.source_url of a 24/7 channel
	EPGPrefix    = "247."     // streams.epg_channel_id = "247.<slug>"

	fallbackDur = 45 * time.Minute
	cacheTTL    = 30 * time.Second
)

func IsSource(src string) bool { return strings.HasPrefix(src, SourcePrefix) }

type Service struct {
	st  *store.Store
	box *secure.Box
	log *i18n.Logger

	mu    sync.Mutex
	cache map[string]cached // by slug

	guideLangs func() []string // the languages guides are kept in (SetGuideLanguages)
	guideZone  func() *time.Location
}

type cached struct {
	ch      *store.PlayoutChannel
	entries []store.PlayoutEntry
	at      time.Time
}

func New(st *store.Store, box *secure.Box, log *i18n.Logger) *Service {
	return &Service{st: st, box: box, log: log, cache: map[string]cached{}}
}

// setsEvery is how often the channels' folders, series and categories are
// compared with what these have now.
const setsEvery = time.Minute

// Run keeps the lists of channels with a whole folder, series or category
// in step with it: new titles join, titles that are gone are dropped. The
// servers and the guide follow the list; the title on air is never cut.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(setsEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		changed, err := s.st.RefreshPlayoutSets(ctx, 0)
		if err != nil && ctx.Err() == nil && s.log != nil {
			s.log.Warn("log.playout_sets_failed", "err", err.Error())
		}
		if len(changed) > 0 {
			s.Invalidate()
		}
	}
}

// Invalidate drops cached schedules (after edits or analyses).
func (s *Service) Invalidate() {
	s.mu.Lock()
	s.cache = map[string]cached{}
	s.mu.Unlock()
}

// Load returns a channel with its checked entries.
func (s *Service) Load(ctx context.Context, slug string) (*store.PlayoutChannel, []store.PlayoutEntry, error) {
	s.mu.Lock()
	c, ok := s.cache[slug]
	s.mu.Unlock()
	if ok && time.Since(c.at) < cacheTTL {
		return c.ch, c.entries, nil
	}
	ch, err := s.st.PlayoutBySlug(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	plans, err := store.PlayoutPlans(ctx, s.st.Pool(), ch.StreamID)
	if err != nil {
		return nil, nil, err
	}
	entries, err := Entries(ctx, s.st, ch, plans[ch.StreamID])
	if err != nil {
		return nil, nil, err
	}
	if p := plans[ch.StreamID]; p == nil || !p.Moved() { // a change that is not noted yet is looked at again
		s.mu.Lock()
		s.cache[slug] = cached{ch, entries, time.Now()}
		s.mu.Unlock()
	}
	return ch, entries, nil
}

// Entries returns a channel's checked entries and fills in the channel's
// number of titles and the length of its loop.
func Entries(ctx context.Context, st *store.Store, ch *store.PlayoutChannel, plan *store.PlayoutPlan) ([]store.PlayoutEntry, error) {
	if plan == nil { // deleted a moment ago
		plan = &store.PlayoutPlan{Line: store.PlayoutLine{Epoch: ch.Epoch}}
	}
	entries, err := st.PlayoutEntries(ctx, ch.StreamID, plan)
	if err != nil {
		return nil, err
	}
	Evaluate(entries)
	line := plan.Line
	line.Known() // read once here: the cached channel is used by many requests
	ch.Line, ch.Gone = &line, nil
	ch.Epoch = line.Epoch
	if keys := plan.Line.Keys(); len(keys) > 0 { // what was on air when the list changed may not be in it
		if ch.Gone, err = st.PlayoutTitles(ctx, keys); err != nil {
			return nil, err
		}
	}
	ch.Items, ch.DurationMS = len(entries), 0
	for i := range entries {
		if playable(&entries[i]) {
			ch.DurationMS += Duration(&entries[i]).Milliseconds()
		}
	}
	return entries, nil
}

// ---- check -----------------------------------------------------------------------------

// reference is the picture size most files share; files differing from it
// still play, the size switches at the change.
func reference(entries []store.PlayoutEntry) (w, h int) {
	count := map[[2]int]int{}
	for i := range entries {
		if m := entries[i].Media; entries[i].Skip == "" && m != nil && m.Video != nil {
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

// Evaluate fills every entry's check: why a title does not play (the plan
// says so) and what to know about one that does.
func Evaluate(entries []store.PlayoutEntry) {
	rw, rh := reference(entries)
	for i := range entries {
		e := &entries[i]
		c := store.FileCheck{Status: "ok", Reasons: []string{}}
		c.Percent, c.Copy = e.Percent, e.Copy
		if len(e.Audio) > 0 && !e.Copy {
			c.AudioIndex = e.Audio[0]
		}
		if e.Skip != "" {
			c.Status, c.Reasons = "skip", append(c.Reasons, e.Skip)
		} else if m := e.Media; m != nil && m.Video != nil {
			v := m.Video
			if (v.BitDepth != 0 && v.BitDepth != 8) || (v.Chroma != "" && v.Chroma != "4:2:0") {
				c.Reasons = append(c.Reasons, "profile")
			}
			if v.Width != rw || v.Height != rh {
				c.Reasons = append(c.Reasons, "resolution")
			}
			if len(m.Audio) == 0 {
				c.AudioIndex = -1
				c.Reasons = append(c.Reasons, "no_audio")
			}
			c.Reasons = append(c.Reasons, e.Notes...) // lang: the first track plays, none is in the channel's language
			if len(c.Reasons) > 0 {
				c.Status = "warn"
			}
		}
		e.Check = c
	}
}

// ---- schedule ------------------------------------------------------------------------

// Duration is the length used for scheduling an entry. The length of the
// file is exact; without it the runtime of the title is the best guess.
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

func playable(e *store.PlayoutEntry) bool { return e.FileID != nil && e.Skip == "" }

// Schedule returns the airings overlapping [from, to), at most max (0 = 20160).
// Titles that do not play are left out. With fixed times it is the timetable
// the servers play by, in the time zone zone.
func Schedule(epoch time.Time, zone string, entries []store.PlayoutEntry, from, to time.Time, max int) []Slot {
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
		max = maxSlots
	}
	if from.Before(epoch) {
		from = epoch
	}
	if tab := table(epoch, zone, list); tab != nil {
		var out []Slot
		for t := from; t.Before(to) && len(out) < max; {
			s, ok := tab.At(t)
			if !ok {
				break
			}
			out = append(out, Slot{Entry: list[s.Title], Start: s.Start, Stop: s.End})
			t = s.End
		}
		return out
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

const maxSlots = 20160 // a week back and a week ahead of one-minute files

// ScheduleOf is Schedule for a channel whose entries Entries made: what its
// servers play (store.PlayoutLine), in their order, with what was on air when
// the list changed and before.
func ScheduleOf(ch *store.PlayoutChannel, entries []store.PlayoutEntry, from, to time.Time, max int) []Slot {
	if ch.Line == nil || !ch.Line.Known() { // a length is not known: the best guess
		return Schedule(ch.Epoch, ch.Zone, entries, from, to, max)
	}
	if max <= 0 {
		max = maxSlots
	}
	at := make(map[int]*store.PlayoutEntry, len(entries))
	for i := range entries {
		if entries[i].Pos >= 0 {
			at[entries[i].Pos] = &entries[i]
		}
	}
	var out []Slot
	for _, a := range ch.Line.Airings(from, to, max) {
		e := ch.Gone[a.Key]
		if a.Pos >= 0 {
			e = at[a.Pos]
		}
		if e != nil { // nil: deleted from the library since
			out = append(out, Slot{Entry: e, Start: a.Start, Stop: a.Stop})
		}
	}
	return out
}

// table is the timetable of list; nil: it has no fixed times.
func table(epoch time.Time, zone string, list []*store.PlayoutEntry) *timetable.Table {
	if !slices.ContainsFunc(list, func(e *store.PlayoutEntry) bool { return e.At != "" }) {
		return nil
	}
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" {
		return nil
	}
	titles := make([]timetable.Title, len(list))
	for i, e := range list {
		titles[i] = timetable.Title{Dur: Duration(e), At: e.At, Days: uint8(e.Days)}
	}
	return timetable.New(epoch, loc, titles)
}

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
		switch {
		case strings.HasPrefix(id, EPGPrefix):
			generated = append(generated, id)
		case !strings.HasPrefix(id, store.NoGuidePrefix) && !slices.Contains(imported, id):
			imported = append(imported, id)
		}
	}
	out := []store.EPGProgramme{}
	look := s.look(ctx)
	if len(imported) > 0 {
		p, err := s.st.Programmes(ctx, imported, from, to, perChannel)
		if err != nil {
			return nil, err
		}
		out = p
		if langs, any := look.langsOf(imported); any && len(out) > 0 {
			if err := s.st.TranslateProgrammes(ctx, out, imported, langs, from, to); err != nil {
				return nil, err
			}
		}
	}
	if look.viewer { // a channel without a guide: its category's placeholder
		listed := make(map[string]bool, len(imported))
		for i := range out {
			listed[out[i].ChannelID] = true
		}
		for _, id := range ids {
			if v := look.views[id]; v.Fill > 0 && !listed[id] && !strings.HasPrefix(id, EPGPrefix) {
				listed[id] = true
				out = append(out, placeholders(id, v, look.zone, from, to, perChannel)...)
			}
		}
	}
	for _, id := range generated {
		ch, entries, err := s.Load(ctx, strings.TrimPrefix(id, EPGPrefix))
		if err != nil {
			continue
		}
		for _, sl := range ScheduleOf(ch, entries, from, to, perChannel) {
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

// ---- summary -------------------------------------------------------------------------

// Summary counts the check results of evaluated entries.
type Summary struct {
	OK      int            `json:"ok"`
	Warn    int            `json:"warn"`
	Skip    int            `json:"skip"`
	Pending int            `json:"pending"` // always 0 (kept for clients of the API before 2.0.4)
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
