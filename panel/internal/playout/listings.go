package playout

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Listing asks for the programmes of a guide key (Stream.EPGKey) between From
// and To.
type Listing struct {
	Key      string
	From, To time.Time
}

// Listings reads many channels' programmes without keeping them: first
// channel for every one that has any, then programme for each programme, both
// in the order of want. Both are called while a database connection is held:
// they must not wait for a client.
func (s *Service) Listings(ctx context.Context, want []Listing, channel func(i int) error, programme func(i int, p *store.EPGProgramme) error) error {
	type part struct { // one of want: a window of the sources, or a custom channel's own programmes
		window int // -1: own
		shift  time.Duration
		own    []Slot
		id     string
	}
	parts := make([]part, len(want))
	var windows []store.EPGWindow
	var at []int // windows' places in want
	look := s.look(ctx)
	for i, w := range want {
		id, off := SplitEPGKey(w.Key)
		p := part{window: -1, shift: time.Duration(off) * time.Minute, id: id}
		from, to := w.From.Add(-p.shift), w.To.Add(-p.shift)
		if slug, ok := strings.CutPrefix(id, EPGPrefix); ok {
			if ch, entries, err := s.Load(ctx, slug); err == nil {
				p.own = ScheduleOf(ch, entries, from, to, 0)
			}
		} else if !strings.HasPrefix(id, store.NoGuidePrefix) {
			p.window = len(windows)
			win := store.EPGWindow{ID: id, From: from, To: to}
			if len(look.kept) > 0 {
				win.Langs = look.langs(id)
			}
			windows, at = append(windows, win), append(at, i)
		}
		parts[i] = p
	}
	// fill: the placeholder of a channel the sources list nothing for
	fill := func(i int, listed []bool) []store.EPGProgramme {
		p := parts[i]
		v := look.fill(p.id)
		if v.Fill == 0 || len(p.own) > 0 || p.window >= 0 && listed[p.window] || strings.HasPrefix(p.id, EPGPrefix) {
			return nil
		}
		return placeholders(p.id, v, look.zone, want[i].From.Add(-p.shift), want[i].To.Add(-p.shift), 0)
	}
	put := func(i int, p *store.EPGProgramme) error {
		p.ChannelID = want[i].Key
		p.Start, p.Stop = p.Start.Add(parts[i].shift), p.Stop.Add(parts[i].shift)
		return programme(i, p)
	}
	return s.st.ReadGuide(ctx, func(g *store.GuideSnapshot) error {
		listed, err := g.Listed(ctx, windows)
		if err != nil {
			return err
		}
		for i, p := range parts {
			if len(p.own) > 0 || p.window >= 0 && listed[p.window] || len(fill(i, listed)) > 0 {
				if err := channel(i); err != nil {
					return err
				}
			}
		}
		for i, p := range parts {
			for _, sl := range p.own {
				pr := Programme(p.id, sl)
				if err := put(i, &pr); err != nil {
					return err
				}
			}
			for _, pr := range fill(i, listed) {
				if err := put(i, &pr); err != nil {
					return err
				}
			}
		}
		return g.Each(ctx, windows, func(n int, p *store.EPGProgramme) error { return put(at[n], p) })
	})
}

// Revision changes with everything the listings of these guide keys are made
// of: the sources' guides and the custom channels' programmes.
func (s *Service) Revision(ctx context.Context, keys []string) (string, error) {
	rev, err := s.st.EPGRevision(ctx)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(rev))
	if mark := s.look(ctx).mark(keys); len(mark) > 3 || mark[1] != "" || mark[2] != "" { // a panel without languages and placeholders: as before
		if err := json.NewEncoder(h).Encode(mark); err != nil {
			return "", err
		}
	}
	for _, k := range keys {
		id, _ := SplitEPGKey(k)
		slug, ok := strings.CutPrefix(id, EPGPrefix)
		if !ok {
			continue
		}
		ch, entries, err := s.Load(ctx, slug)
		if err != nil {
			continue // a channel without a programme list
		}
		parts := []any{slug, ch.Epoch, ch.Zone, entries}
		if l := ch.Line; l != nil { // the order, and what was on air when it changed
			pos := make([]int, len(l.List))
			for i, t := range l.List {
				pos[i] = t.Pos
			}
			parts = append(parts, pos, l.From, l.Lead, l.Past, ch.Gone)
		}
		if err := json.NewEncoder(h).Encode(parts); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
