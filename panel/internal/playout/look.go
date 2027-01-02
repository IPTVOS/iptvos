package playout

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// How a guide is shown, besides what the sources list:
//
//   - in a language. A guide that gives a programme in several languages is
//     kept in those the operator ticked (SetGuideLanguages). A channel says
//     which one its guide is shown in, its category being the default; for a
//     line's player the line's own content language comes first, where a
//     programme has it: the channel's language is the operator's choice for
//     everybody, the line's is what is known about this viewer. A programme
//     that has none of them keeps its first title, as a panel that ticks no
//     language always does.
//   - with a placeholder. A channel without a guide, in a category that asks
//     for it, gets a programme made of blocks of a few hours with the
//     channel's name. Only for a line's player (Viewer), made when it is
//     asked for and never stored: the panel's own work (recordings, the
//     preview in the channel editor) sees the guide as it is.

type viewerKey struct{}

// Viewer marks ctx as the request of a line's player: lang is the line's
// content language (two letters, "" = none).
func Viewer(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, viewerKey{}, lang)
}

// SetGuideLanguages tells which languages guides are kept in (settings).
func (s *Service) SetGuideLanguages(kept func() []string) { s.guideLangs = kept }

// SetGuideZone tells the panel's time zone: the blocks of a placeholder
// programme begin at its midnight.
func (s *Service) SetGuideZone(zone func() *time.Location) { s.guideZone = zone }

// look is how the guide ids of one request are shown.
type look struct {
	viewer bool
	line   string                     // the line's language, when it is one of kept
	kept   []string                   // the languages guides are kept in
	views  map[string]store.GuideView // by guide id: what its channel says (nil: nothing anywhere)
	zone   *time.Location             // the panel's
}

func (s *Service) look(ctx context.Context) look {
	var l look
	line, viewer := ctx.Value(viewerKey{}).(string)
	l.viewer, l.zone = viewer, time.UTC
	if s.guideZone != nil {
		l.zone = s.guideZone()
	}
	if s.guideLangs != nil {
		l.kept = s.guideLangs()
	}
	if slices.Contains(l.kept, line) {
		l.line = line
	}
	if views, err := s.st.GuideViews(ctx); err == nil { // without them: the guide as the sources list it
		l.views = views
	}
	return l
}

// langs are the languages the texts of a guide id are wanted in, the first
// that a programme has ("de,en"; "" = its first title).
func (l look) langs(id string) string {
	ch := l.views[id].Language
	switch {
	case !slices.Contains(l.kept, ch) || ch == l.line:
		return l.line
	case l.line == "":
		return ch
	}
	return l.line + "," + ch
}

func (l look) langsOf(ids []string) (langs []string, any bool) {
	if len(l.kept) == 0 {
		return nil, false
	}
	langs = make([]string, len(ids))
	for i, id := range ids {
		langs[i] = l.langs(id)
		any = any || langs[i] != ""
	}
	return langs, any
}

// fill is the placeholder of a guide id for this request (Fill 0: none).
func (l look) fill(id string) store.GuideView {
	if !l.viewer {
		return store.GuideView{}
	}
	return l.views[id]
}

// mark is what of the look goes into an answer made of these guide keys: it
// changes when one of them would be shown differently.
func (l look) mark(keys []string) []any {
	out := []any{l.viewer, l.line, strings.Join(l.kept, ",")}
	for _, k := range keys {
		id, _ := SplitEPGKey(k)
		if v, ok := l.views[id]; ok {
			out = append(out, id, v)
		}
	}
	if len(out) > 3 {
		out = append(out, l.zone.String()) // where the blocks of a placeholder begin
	}
	return out
}

// fillAhead: how far ahead of now a placeholder programme goes. Players show
// today and tomorrow of it; every hour more is a line in each guide sent.
var fillAhead = 48 * time.Hour

// placeholders are the blocks of a placeholder programme between from and to
// (limit 0: all of them), none that begins fillAhead from now or later. Each
// day has the same blocks: they begin at midnight in zone, also where that
// is not a full hour of UTC, and the last of a day ends at the next midnight
// (a day with a clock change is an hour shorter or longer). So two answers
// never disagree, whatever is asked.
func placeholders(id string, v store.GuideView, zone *time.Location, from, to time.Time, limit int) []store.EPGProgramme {
	if end := time.Now().Truncate(time.Hour).Add(fillAhead); to.After(end) {
		to = end
	}
	step := time.Duration(v.Fill) * time.Hour
	var out []store.EPGProgramme
	y, m, d := from.In(zone).Date()
	for day := time.Date(y, m, d, 0, 0, 0, 0, zone); day.Before(to); {
		next := time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, zone)
		for at := day; at.Before(next) && at.Before(to); at = at.Add(step) {
			stop := at.Add(step)
			if stop.After(next) {
				stop = next
			}
			if !stop.After(from) {
				continue
			}
			if limit > 0 && len(out) == limit {
				return out
			}
			out = append(out, store.EPGProgramme{ChannelID: id, Start: at.UTC(), Stop: stop.UTC(), Title: v.Title()})
		}
		day = next
	}
	return out
}
