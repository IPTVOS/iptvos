package vod

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Automatic categories: each library groups its titles for the players by
// TMDB genre, by year range, or both, with smart rows on top (recently
// added, top rated, 4K …) – as real categories (store.AutoRule) the admins
// order, rename, put in bouquets or mark adult. The sync keeps them in line
// with the library's setting and its titles' genres; a category it made and
// no longer wants goes (renamed ones too – the rule decides, not the name).

var autoWake = make(chan struct{}, 1)

// WakeAutoCategories asks for a sync soon (a library's setting changed).
func (s *Service) WakeAutoCategories() {
	select {
	case autoWake <- struct{}{}:
	default:
	}
}

// RunAutoCategories syncs the automatic categories every ten minutes and when woken.
func (s *Service) RunAutoCategories(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if err := s.SyncAutoCategories(ctx); err != nil {
			s.log.Warn("log.vod_autocats_failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-autoWake:
			time.Sleep(2 * time.Second) // a few changes in a row: one sync
		}
	}
}

// smartNames: the smart rows' names by the library's language (two letters).
var smartNames = map[string]map[string]string{
	"recent":      {"en": "Recently added", "de": "Neu hinzugefügt", "tr": "Yeni eklenenler", "fr": "Ajouts récents", "es": "Añadidos recientemente"},
	"this_year":   {"en": "New this year", "de": "Neu in diesem Jahr", "tr": "Bu yılın yapımları", "fr": "Nouveautés de l'année", "es": "Estrenos del año"},
	"top_rated":   {"en": "Top rated", "de": "Bestbewertet", "tr": "En çok beğenilenler", "fr": "Les mieux notés", "es": "Mejor valorados"},
	"uhd":         {"en": "4K UHD", "de": "4K UHD", "tr": "4K UHD", "fr": "4K UHD", "es": "4K UHD"},
	"family":      {"en": "Family & kids", "de": "Familie & Kinder", "tr": "Aile ve çocuk", "fr": "Famille & enfants", "es": "Familia y niños"},
	"documentary": {"en": "Documentaries", "de": "Dokumentationen", "tr": "Belgeseller", "fr": "Documentaires", "es": "Documentales"},
	"classics":    {"en": "Classics", "de": "Klassiker", "tr": "Klasikler", "fr": "Classiques", "es": "Clásicos"},
}

func smartName(row, language string) string {
	l := strings.ToLower(language)
	if len(l) > 2 {
		l = l[:2]
	}
	if n := smartNames[row][l]; n != "" {
		return n
	}
	return smartNames[row]["en"]
}

// SyncAutoCategories brings every library's automatic categories in line.
func (s *Service) SyncAutoCategories(ctx context.Context) error {
	libs, err := s.st.ListLibraries(ctx)
	if err != nil {
		return err
	}
	genreMaps := map[string]map[string]int{} // "tv|de-DE" -> genre name -> id
	changed := false
	for _, l := range libs {
		s.backfillGenreIDs(ctx, l, genreMaps)
		c, err := s.syncLibrary(ctx, l, time.Now())
		if err != nil {
			s.log.Warn("log.vod_autocats_failed", "error", l.Name+": "+err.Error())
			continue
		}
		changed = changed || c
	}
	if changed {
		s.Invalidate()
	}
	return nil
}

type wantCat struct {
	name string
	rule store.AutoRule
}

// AutoKey: the key of an automatic category.
func AutoKey(r store.AutoRule) string {
	switch r.Type {
	case "genre":
		return fmt.Sprintf("lib:%d:genre:%d", r.Library, r.Genre)
	case "years":
		return fmt.Sprintf("lib:%d:years:%d-%d", r.Library, r.From, r.To)
	case "studio":
		return fmt.Sprintf("lib:%d:studio:%s", r.Library, r.Studio)
	}
	return fmt.Sprintf("lib:%d:smart:%s", r.Library, r.Smart)
}

// wanted: the automatic categories a library should have, in their order.
func wanted(l store.Library, genres []store.LibraryGenre, now time.Time) []wantCat {
	name := func(n string) string {
		if l.CatPrefix && l.Prefix != "" {
			return l.Prefix + " | " + n
		}
		return n
	}
	var out []wantCat
	if !l.Enabled || l.CatMode == "off" {
		return nil
	}
	for _, row := range store.SmartRows { // the library's rows, in the fixed order
		if slices.Contains(l.CatSmart, row) {
			out = append(out, wantCat{name(smartName(row, l.Language)), store.AutoRule{Library: l.ID, Type: "smart", Smart: row}})
		}
	}
	if l.CatMode == "genre" || l.CatMode == "genre_years" {
		for _, g := range genres {
			if g.Name != "" && g.Count >= l.CatMin {
				out = append(out, wantCat{name(g.Name), store.AutoRule{Library: l.ID, Type: "genre", Genre: g.ID, Top: l.CatGenres}})
			}
		}
	}
	if l.CatMode == "years" || l.CatMode == "genre_years" {
		years := l.CatYears
		if len(years) == 0 {
			years = store.DefaultYears(now)
		}
		for _, y := range years {
			out = append(out, wantCat{name(y.Label), store.AutoRule{Library: l.ID, Type: "years", From: y.From, To: y.To}})
		}
	}
	return out
}

func (s *Service) syncLibrary(ctx context.Context, l store.Library, now time.Time) (bool, error) {
	genres, err := s.st.LibraryGenres(ctx, l.ID, l.CatGenres)
	if err != nil {
		return false, err
	}
	have, err := s.st.AutoCategoriesOf(ctx, l.ID)
	if err != nil {
		return false, err
	}
	typ := "vod"
	if l.Kind == "series" {
		typ = "series"
	}
	changed := false
	keep := map[string]bool{}
	want := wanted(l, genres, now)
	if l.Adult { // no TMDB genres: a category per studio ("Adult | Studio"); movies go to the catch-all
		want = nil
		if l.Enabled && l.Kind == "series" {
			studios, err := s.st.LibraryItemTitles(ctx, l.ID)
			if err != nil {
				return false, err
			}
			for _, st := range studios {
				name := st
				if l.Prefix != "" {
					name = l.Prefix + " | " + st
				}
				want = append(want, wantCat{name, store.AutoRule{Library: l.ID, Type: "studio", Studio: st}})
			}
		}
	}
	if !l.Adult && len(l.CatYears) == 0 {
		c, err := s.renewYears(ctx, l, have, now)
		if err != nil {
			return false, err
		}
		changed = c
	}
	for _, w := range want {
		key := AutoKey(w.rule)
		keep[key] = true
		if c, ok := have[key]; ok {
			if c.Rule != w.rule {
				if err := s.st.SetAutoRule(ctx, c.ID, w.rule); err != nil {
					return changed, err
				}
				changed = true
			}
			continue
		}
		if _, err := s.st.CreateAutoCategory(ctx, w.name, typ, key, w.rule, l.Name); err != nil {
			return changed, err
		}
		changed = true
	}
	if err := s.st.MarkLibraryCategoriesAdult(ctx, l.ID, l.Adult); err != nil {
		return changed, err
	}
	var drop []int
	for key, c := range have {
		if !keep[key] {
			drop = append(drop, c.ID)
		}
	}
	if len(drop) > 0 {
		if err := s.st.DeleteCategories(ctx, drop); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// renewYears: the ready-made year ranges move on with the year, so in a new
// one the categories of the last go on with the new ranges (and names, unless
// renamed) instead of being replaced: they keep their place and bouquets.
func (s *Service) renewYears(ctx context.Context, l store.Library, have map[string]store.AutoCategory, now time.Time) (bool, error) {
	last := 0 // the year they were made or renewed in: that of the open range
	for _, c := range have {
		if c.Rule.Type == "years" && c.Rule.To == 0 && c.Rule.From < now.Year() {
			last = max(last, c.Rule.From)
		}
	}
	if last == 0 {
		return false, nil
	}
	l.CatSmart = nil // the ranges only
	old, renewed := wanted(l, nil, time.Date(last, 1, 1, 0, 0, 0, 0, time.UTC)), wanted(l, nil, now)
	changed := false
	for i := range min(len(old), len(renewed)) {
		from, to := AutoKey(old[i].rule), AutoKey(renewed[i].rule)
		c, ok := have[from]
		if _, taken := have[to]; !ok || taken {
			continue
		}
		if err := s.st.RenewAutoCategory(ctx, c.ID, to, renewed[i].rule, old[i].name, renewed[i].name); err != nil {
			return changed, err
		}
		delete(have, from)
		have[to] = store.AutoCategory{ID: c.ID, Key: to, Rule: renewed[i].rule}
		changed = true
	}
	return changed, nil
}

// backfillGenreIDs gives titles from before genre ids their ids, by name in
// the library's language (TMDB's genre list).
func (s *Service) backfillGenreIDs(ctx context.Context, l store.Library, cache map[string]map[string]int) {
	items, err := s.st.ItemGenreNames(ctx, l.ID)
	if err != nil || len(items) == 0 {
		return
	}
	c := s.TMDB(ctx)
	if c == nil {
		return
	}
	tv := l.Kind == "series"
	key := fmt.Sprintf("%v|%s", tv, l.Language)
	byName := cache[key]
	if byName == nil {
		list, err := c.GenreList(ctx, tv, l.Language)
		if err != nil {
			return
		}
		byName = map[string]int{}
		for _, g := range list {
			byName[strings.ToLower(g.Name)] = g.ID
		}
		cache[key] = byName
	}
	for id, names := range items {
		ids := make([]int, 0, len(names))
		for _, n := range names {
			if g, ok := byName[strings.ToLower(n)]; ok {
				ids = append(ids, g)
			}
		}
		if len(ids) == len(names) && len(ids) > 0 { // all known: genres[i] keeps matching genre_ids[i]
			_ = s.st.SetGenreIDs(ctx, id, ids)
		}
	}
}
