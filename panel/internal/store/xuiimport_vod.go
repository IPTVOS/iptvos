package store

import (
	"context"
	"strconv"
)

// Movies and series of an XUI import go to two remote libraries ("XUI Movies",
// "XUI Series"): their files are the XUI source URLs. A title keeps the first
// of its XUI categories here (the import takes one); bouquets take the
// categories of their titles, so a line sees what it saw in XUI.

func (w *xuiWriter) movies(ctx context.Context) error {
	return w.titles(ctx, "movies", XUIKindMovie, XUILibraryMovies, "XUI Movies", "movie", "vod", w.c.Movies)
}

func (w *xuiWriter) series(ctx context.Context) error {
	return w.titles(ctx, "series", XUIKindSeries, XUILibrarySeries, "XUI Series", "series", "series", w.c.Series)
}

// titles writes the movies (kind movie) or series (kind series) of the import.
func (w *xuiWriter) titles(ctx context.Context, sec, mapKind string, libXID int64, libName, kind, catType string, list []XUITitle) error {
	// the category of every title of the backup, for the bouquets (also of titles an earlier run wrote)
	types := map[int]string{}
	for _, c := range w.c.Categories {
		types[c.XUIID] = c.Type
	}
	cats := map[int64]int64{}
	for _, t := range list {
		if c, ok := w.titleCategory(t, catType, types); ok {
			cats[t.XUIID] = c
		}
	}
	w.titleCat[mapKind] = cats

	var todo []RemoteTitle
	var todoIdx []int // index in list
	for i, t := range list {
		item, mapped := w.local(mapKind, t.XUIID)
		rt := t.Title
		rt.Item = item // where it is now, also when it was moved to another library
		rt.Key = "xui:" + kind + ":" + strconv.FormatInt(t.XUIID, 10)
		if kind == "movie" {
			if mapped {
				w.res.add(sec, "already", 1)
				continue
			}
		} else {
			// a series an earlier run wrote gets the episodes it did not have yet
			rt.Episodes = nil
			for j, e := range t.Title.Episodes {
				if j >= len(t.EpisodeIDs) {
					break
				}
				if _, ok := w.local(XUIKindEpisode, t.EpisodeIDs[j]); ok {
					continue
				}
				e.Key = strconv.FormatInt(t.EpisodeIDs[j], 10)
				rt.Episodes = append(rt.Episodes, e)
			}
			if mapped && len(rt.Episodes) == 0 {
				w.res.add(sec, "already", 1)
				continue
			}
		}
		todo = append(todo, rt)
		todoIdx = append(todoIdx, i)
	}
	if len(todo) == 0 {
		return nil
	}
	lib, err := w.library(ctx, sec, libXID, libName, kind)
	if err != nil {
		return err
	}
	rr, err := upsertRemoteTitles(ctx, w.tx, lib, kind, todo)
	if err != nil {
		return err
	}
	w.res.NewTitles = true
	var xids, lids, catItems, catIDs []int64
	var exids, elids []int64
	updated := 0
	for n, rt := range todo {
		t := list[todoIdx[n]]
		item, ok := rr.ItemIDs[rt.Key]
		if !ok {
			continue
		}
		if _, mapped := w.local(mapKind, t.XUIID); mapped {
			updated++
		}
		xids, lids = append(xids, t.XUIID), append(lids, item)
		if c, ok := cats[t.XUIID]; ok {
			catItems, catIDs = append(catItems, item), append(catIDs, c)
			if len(t.Categories) > 1 {
				w.res.add(sec, "extra_categories", 1)
			}
		} else {
			w.res.add(sec, "no_category", 1)
		}
		for _, e := range rt.Episodes {
			if ep, ok := rr.EpisodeIDs[e.Key]; ok {
				x, _ := strconv.ParseInt(e.Key, 10, 64)
				exids, elids = append(exids, x), append(elids, ep)
			}
		}
	}
	// new to the library, or there already under the same key (a map row was lost)
	w.res.add(sec, "created", rr.Created)
	w.res.add(sec, "updated", updated)
	w.res.add(sec, "in_library", max(0, len(xids)-rr.Created-updated))
	eps := map[int64]bool{} // two XUI episodes with one season and number share an episode
	for _, e := range elids {
		eps[e] = true
	}
	w.res.add(sec, "episodes", len(eps))
	if len(catItems) > 0 {
		// the operator's own choice for a title stays
		if _, err := w.tx.Exec(ctx, `
			INSERT INTO vod_item_categories (item_id, category_id)
			SELECT i, c FROM unnest($1::bigint[], $2::bigint[]) AS u(i, c)
			WHERE NOT EXISTS (SELECT 1 FROM vod_item_categories h WHERE h.item_id = u.i) ON CONFLICT DO NOTHING`, catItems, catIDs); err != nil {
			return mapErr(err)
		}
	}
	if err := w.keep(ctx, mapKind, xids, lids); err != nil {
		return err
	}
	return w.keep(ctx, XUIKindEpisode, exids, elids)
}

// titleCategory is the local category of a title: its first XUI category of the right type.
func (w *xuiWriter) titleCategory(t XUITitle, catType string, types map[int]string) (int64, bool) {
	for _, x := range t.Categories {
		if types[x] != catType {
			continue
		}
		if id, ok := w.local(XUIKindCategory, int64(x)); ok {
			return id, true
		}
		return 0, false // the first one counts; not imported
	}
	return 0, false
}

// library is the remote library of this source for kind, created on first use.
func (w *xuiWriter) library(ctx context.Context, sec string, xid int64, name, kind string) (int, error) {
	if id, ok := w.local(XUIKindLibrary, xid); ok {
		return int(id), nil
	}
	taken, err := w.names(ctx, `SELECT name FROM vod_libraries`)
	if err != nil {
		return 0, err
	}
	name, _ = freeName(taken, name)
	mode := "direct"
	if w.c.VODMode == "relay" {
		mode = "relay"
	}
	var id int
	if err := w.tx.QueryRow(ctx, `
		INSERT INTO vod_libraries (name, kind, language, enabled, sort_order, convert, scan_every, scan_hour, source, remote_mode)
		VALUES ($1, $2, COALESCE((SELECT language FROM vod_libraries GROUP BY language ORDER BY count(*) DESC, language LIMIT 1), 'de-DE'),
			true, (SELECT COALESCE(max(sort_order), 0) + 1 FROM vod_libraries), 'off', 0, -1, 'remote', $3)
		RETURNING id`, name, kind, mode).Scan(&id); err != nil {
		return 0, mapErr(err)
	}
	w.res.add(sec, "library_created", 1)
	return id, w.keep(ctx, XUIKindLibrary, []int64{xid}, []int64{int64(id)})
}
