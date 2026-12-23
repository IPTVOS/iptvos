package xtream

import (
	"context"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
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
}

const previewSamples = 12

// LibraryPreview: kind movie | series for a line with these bouquets (none = all).
func LibraryPreview(ctx context.Context, st *store.Store, vod *catalog.Catalog, bouquetIDs []int, hideAdult bool, kind string) ([]PreviewCategory, error) {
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
	byCat := map[int]*PreviewCategory{}
	for _, v := range views {
		items := v.items()
		for i := range items {
			it := &items[i]
			for _, id := range v.itemCats(it) {
				p := byCat[id]
				if p == nil {
					p = &PreviewCategory{ID: id, Samples: []PreviewTitle{}}
					byCat[id] = p
				}
				p.Titles++
				if len(p.Samples) < previewSamples {
					p.Samples = append(p.Samples, PreviewTitle{ItemID: it.ID, Title: it.Title, Year: it.Year, Poster: it.Poster})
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
