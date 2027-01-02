package xtream

import (
	"context"
	"slices"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// The panel's preview of what players see: the movie or series categories
// of library titles for a line with given bouquets, worked out by the same
// code as the player API (libraryViews, itemCats, libraryCategories).

// PreviewCategory: one category as the players list it.
type PreviewCategory struct {
	ID      int            `json:"id"` // panel category id; 0 = a library's catch-all
	Name    string         `json:"name"`
	Auto    bool           `json:"auto"` // filled by a library's rule
	Adult   bool           `json:"adult"`
	Titles  int            `json:"titles"`
	Samples []PreviewTitle `json:"samples"`    // the first titles, in the list order
	Library int            `json:"library_id"` // catch-all: its library
}

type PreviewTitle struct {
	ItemID int64  `json:"item_id"`
	Title  string `json:"title"`
	Year   *int   `json:"year"`
	Poster string `json:"poster"`
	// Languages: a title that is there in several versions the line may see –
	// the languages its page offers (two letters), this entry's own first.
	Languages []string `json:"languages,omitempty"`
}

// PreviewListing is how the previewed line lists a title that is there in
// several languages (versions.go).
type PreviewListing struct {
	PerWork   bool        // every title once, in the line's language
	Languages []string    // the line's content language, then its bouquets', in the order they count
	Line      *store.User // the previewed line, nil for bouquets: what is behind its PIN is listed apart
}

const previewSamples = 12

// LibraryPreview: kind movie | series for a line with these bouquets (none = all).
func LibraryPreview(ctx context.Context, st *store.Store, vod *catalog.Catalog, bouquetIDs []int, hideAdult bool, kind string, listing PreviewListing) ([]PreviewCategory, error) {
	libs, err := st.LibrariesOfBouquets(ctx, bouquetIDs)
	if err != nil {
		return nil, err
	}
	granted := map[int]bool{}
	if len(bouquetIDs) > 0 {
		if granted, err = st.CategoryGrantsOfBouquets(ctx, bouquetIDs); err != nil {
			return nil, err
		}
	}
	lc := newLibCats(ctx, st, granted, hideAdult)
	views := libraryViews(ctx, st, vod, libs, lc, kind)
	langs := previewLanguages(ctx, vod, views, listing)
	byCat := map[int]*PreviewCategory{}
	for _, v := range views {
		items := v.items()
		for i := range items {
			it := &items[i]
			for _, id := range v.listCats(it) {
				p := byCat[id]
				if p == nil {
					p = &PreviewCategory{ID: id, Samples: []PreviewTitle{}}
					byCat[id] = p
				}
				p.Titles++
				if len(p.Samples) < previewSamples {
					p.Samples = append(p.Samples, PreviewTitle{ItemID: it.ID, Title: it.Title, Year: it.Year, Poster: it.Poster, Languages: langs[it.ID]})
				}
			}
		}
	}
	out := []PreviewCategory{}
	for _, c := range libraryCategories(views, nil) {
		id, _ := strconv.Atoi(c.CategoryID)
		p := byCat[id]
		if p == nil {
			continue
		}
		p.Name = c.CategoryName
		if pc, ok := lc.cats[id]; ok {
			p.Auto, p.Adult = pc.Auto != nil, pc.IsAdult
		} else { // a catch-all
			p.Library = (id - libCatBase) / 1000
			p.ID = 0
		}
		out = append(out, *p)
	}
	return out, nil
}

// previewLanguages lists the views as the line does (listing) and returns,
// for every title with other versions the line may see, the languages of
// them all: its own first, then those of the others, oldest first.
func previewLanguages(ctx context.Context, vod *catalog.Catalog, views []libraryView, listing PreviewListing) map[int64][]string {
	works, err := vod.Works(ctx)
	if err != nil || works == nil || len(works.Primary) == 0 {
		return nil
	}
	_, by := visibleVersions(views, works, listing.Line)
	if listing.PerWork {
		p := &versionPref{line: listing.Line, chosen: map[int64][]int64{}, works: works}
		for _, l := range listing.Languages {
			if l = vodparse.ShortLanguage(l); l != "" && !slices.Contains(p.langs, l) {
				p.langs = append(p.langs, l)
			}
		}
		onePerWork(views, p)
	}
	out := map[int64][]string{}
	for _, vs := range by {
		if len(vs) < 2 {
			continue
		}
		slices.SortFunc(vs, func(a, b version) int { return int(a.it.ID - b.it.ID) })
		for _, own := range vs {
			list, others := slices.Clone(own.langs), 0
			for _, o := range vs {
				if o.it == own.it || (o.pin && !own.pin) {
					continue // itself; behind the line's PIN: the page offers it after the PIN only
				}
				others++
				for _, l := range o.langs {
					if !slices.Contains(list, l) {
						list = append(list, l)
					}
				}
			}
			if others > 0 {
				out[own.it.ID] = list
			}
		}
	}
	return out
}
