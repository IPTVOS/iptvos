package store

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// PlayoutSet is a part of a 24/7 channel's list that fills itself: the
// titles of a Watch Folder (or of a directory in it), a whole series, a
// whole category. New titles join by themselves, titles that go are dropped.
// When what it names is deleted, its titles stay as if picked by hand.
type PlayoutSet struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"` // folder | series | category
	WatchFolder int64  `json:"watch_folder,omitempty"`
	Dir         string `json:"dir"`       // of a folder: only this directory in it ("kids/"; "": all of it)
	Recursive   bool   `json:"recursive"` // and the directories below
	ItemID      int64  `json:"item_id,omitempty"`
	Season      int    `json:"season,omitempty"` // of a series: only this season
	CategoryID  int    `json:"category_id,omitempty"`
	Sort        string `json:"sort"`     // name | random | newest
	Label       string `json:"label"`    // what it is called in the editor
	Titles      int    `json:"titles"`   // how many titles it has now
	LeftOut     int    `json:"left_out"` // titles that did not fit into the list
	// AdultOut: adult titles, left out as the channel is in no adult category.
	AdultOut int    `json:"adult_out"`
	Position int    `json:"position"` // where its titles begin in the list
	At       string `json:"at"`
	Days     int    `json:"days"`
}

// PlayoutSets lists a channel's sets in the list's order.
func (s *Store) PlayoutSets(ctx context.Context, streamID int64) ([]PlayoutSet, error) {
	rows, err := s.pool.Query(ctx, playoutSetCols+` WHERE p.stream_id = $1 ORDER BY p.position, p.id`, streamID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanPlayoutSet)
}

const playoutSetCols = `SELECT p.id, p.kind, COALESCE(p.watch_folder, 0), p.dir, p.recursive, COALESCE(p.item_id, 0), p.season, COALESCE(p.category_id, 0),
		p.sort, p.position, p.at_time, p.days, p.left_out, p.adult_out,
		COALESCE((SELECT e.name || ': ' || w.path FROM engine_watch_folders w JOIN engine_servers e ON e.id = w.server_id WHERE w.id = p.watch_folder),
			(SELECT v.title FROM vod_items v WHERE v.id = p.item_id), (SELECT c.name FROM categories c WHERE c.id = p.category_id), ''),
		(SELECT count(*) FROM playout_items i WHERE i.set_id = p.id)
	FROM playout_sets p`

func scanPlayoutSet(row pgx.CollectableRow) (PlayoutSet, error) {
	var p PlayoutSet
	err := row.Scan(&p.ID, &p.Kind, &p.WatchFolder, &p.Dir, &p.Recursive, &p.ItemID, &p.Season, &p.CategoryID, &p.Sort, &p.Position, &p.At, &p.Days,
		&p.LeftOut, &p.AdultOut, &p.Label, &p.Titles)
	return p, err
}

// ValidPlayoutSet checks a set the editor sends and tidies it: the kind
// with the one thing it names, a known order, a clean directory.
func (s *Store) ValidPlayoutSet(ctx context.Context, p *PlayoutSet) bool {
	if p.Sort == "" {
		p.Sort = "name"
	}
	if !slices.Contains([]string{"name", "random", "newest"}, p.Sort) || p.Season < 0 {
		return false
	}
	var ok bool
	switch p.Kind {
	case "folder":
		p.ItemID, p.CategoryID, p.Season = 0, 0, 0
		if p.Dir != "" {
			d, clean := cleanDir(p.Dir)
			if !clean {
				return false
			}
			p.Dir = d
		}
		_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM engine_watch_folders WHERE id = $1)`, p.WatchFolder).Scan(&ok)
	case "series":
		p.WatchFolder, p.CategoryID, p.Dir, p.Recursive = 0, 0, "", true
		_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vod_items WHERE id = $1 AND kind = 'series')`, p.ItemID).Scan(&ok)
	case "category":
		p.WatchFolder, p.ItemID, p.Season, p.Dir, p.Recursive = 0, 0, 0, "", true
		_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM categories WHERE id = $1 AND category_type IN ('vod', 'series'))`, p.CategoryID).Scan(&ok)
	}
	return ok
}

// cleanDir makes "kids//old" the directory "kids/old/"; false: it names
// something outside the folder.
func cleanDir(d string) (string, bool) {
	var parts []string
	for _, el := range splitPath(d) {
		if el == "." || el == ".." || len(el) > 255 {
			return "", false
		}
		parts = append(parts, el)
	}
	if len(parts) == 0 || len(parts) > 32 {
		return "", len(parts) == 0
	}
	out := ""
	for _, el := range parts {
		out += el + "/"
	}
	return out, true
}

func splitPath(p string) []string {
	var out []string
	cur := ""
	for _, c := range p {
		if c == '/' || c == '\\' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		if c < 0x20 {
			return []string{".."}
		}
		cur += string(c)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// setTitle is one title of a set.
type setTitle struct {
	item    int64
	episode *int64
}

func (t setTitle) key() string { return titleKey(&t.item, t.episode, 0) }

// rank orders the titles of a set at random: the same order every time for
// the same channel and set, and a title that joins leaves the others' order
// as it is.
func rank(seed int64, set string, key string) uint64 {
	h := fnv.New64a()
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(seed))
	h.Write(b[:])
	h.Write([]byte(set))
	h.Write([]byte{0})
	h.Write([]byte(key))
	return h.Sum64()
}

// adultTitles are the adult ones of these library titles (notAdult).
func adultTitles(ctx context.Context, q querier, list []setTitle) (map[int64]bool, error) {
	ids := make([]int64, 0, len(list))
	for _, t := range list {
		ids = append(ids, t.item)
	}
	rows, err := q.Query(ctx, `SELECT v.id FROM vod_items v WHERE v.id = ANY($1) AND NOT `+notAdult("0", "v.id"), ids)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	out := make(map[int64]bool, len(found))
	for _, id := range found {
		out[id] = true
	}
	return out, err
}

// PlayoutAdult tells whether a channel is in an adult category: only then
// its sets bring titles of adult categories.
func PlayoutAdult(ctx context.Context, q querier, streamID int64) (bool, error) {
	rows, err := q.Query(ctx, `SELECT EXISTS (SELECT 1 FROM stream_categories x JOIN categories c ON c.id = x.category_id WHERE x.stream_id = $1 AND c.is_adult)`, streamID)
	if err != nil {
		return false, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowTo[bool])
}

// AdultCategories tells which of these categories are marked adult.
func (s *Store) AdultCategories(ctx context.Context, ids []int) ([]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM categories WHERE is_adult AND id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

// setTitles finds the titles a set has now, in its order. out: how many more
// it has that are in an adult category, when adult is not wanted.
func setTitles(ctx context.Context, q querier, p PlayoutSet, seed int64, adult bool) (list []setTitle, out int, err error) {
	if list, err = allSetTitles(ctx, q, p, seed); err != nil || adult || len(list) == 0 {
		return list, 0, err
	}
	no, err := adultTitles(ctx, q, list)
	if err != nil || len(no) == 0 {
		return list, 0, err
	}
	n := len(list)
	list = slices.DeleteFunc(list, func(t setTitle) bool { return no[t.item] })
	return list, n - len(list), nil
}

func allSetTitles(ctx context.Context, q querier, p PlayoutSet, seed int64) ([]setTitle, error) {
	type row struct {
		t       setTitle
		name    string
		at      time.Time
		season  int
		episode int
	}
	var list []row
	var r row
	var ep *int64
	add := func() error {
		r.t.episode = nil
		if ep != nil {
			id := *ep
			r.t.episode = &id
		}
		list = append(list, r)
		return nil
	}
	switch p.Kind {
	case "folder":
		rows, err := q.Query(ctx, `SELECT f.item_id, f.episode_id, f.watch_dir, f.name, COALESCE(f.ready_at, f.created_at)
			FROM engine_vod_files f WHERE f.watch_folder = $1 AND f.state = 'ready' AND f.item_id IS NOT NULL
				AND (f.kind = 'movie' OR f.episode_id IS NOT NULL)`, p.WatchFolder)
		if err != nil {
			return nil, err
		}
		var dir, name string
		if _, err := pgx.ForEachRow(rows, []any{&r.t.item, &ep, &dir, &name, &r.at}, func() error {
			if dir != "" {
				dir += "/"
			}
			if p.Recursive && len(dir) >= len(p.Dir) && dir[:len(p.Dir)] == p.Dir || dir == p.Dir {
				r.name = dir + name
				return add()
			}
			return nil
		}); err != nil {
			return nil, err
		}
	case "series":
		rows, err := q.Query(ctx, `SELECT e.item_id, e.id, e.season, e.episode FROM vod_episodes e
			WHERE e.item_id = $1 AND ($2 = 0 OR e.season = $2) AND e.season > 0
				AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id)`, p.ItemID, p.Season)
		if err != nil {
			return nil, err
		}
		if _, err := pgx.ForEachRow(rows, []any{&r.t.item, &ep, &r.season, &r.episode}, add); err != nil {
			return nil, err
		}
	case "category":
		rows, err := q.Query(ctx, `SELECT v.id, e.id, v.title, v.added_at, COALESCE(e.season, 0), COALESCE(e.episode, 0)
			FROM vod_item_categories c JOIN vod_items v ON v.id = c.item_id
			LEFT JOIN vod_episodes e ON v.kind = 'series' AND e.item_id = v.id AND e.season > 0
				AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id)
			WHERE c.category_id = $1 AND (e.id IS NOT NULL OR v.kind = 'movie' AND EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = v.id))`, p.CategoryID)
		if err != nil {
			return nil, err
		}
		if _, err := pgx.ForEachRow(rows, []any{&r.t.item, &ep, &r.name, &r.at, &r.season, &r.episode}, add); err != nil {
			return nil, err
		}
	}
	// a series stays together and in its order, whatever the order of the titles
	name := p.Kind + ":" + strconv.FormatInt(p.WatchFolder+p.ItemID+int64(p.CategoryID), 10) + ":" + p.Dir
	byTitle := func(a, b row) bool { // the titles' order
		switch {
		case p.Sort == "random":
			ka, kb := a.t.key(), b.t.key()
			if p.Kind == "category" {
				ka, kb = strconv.FormatInt(a.t.item, 10), strconv.FormatInt(b.t.item, 10)
			}
			if ra, rb := rank(seed, name, ka), rank(seed, name, kb); ra != rb {
				return ra < rb
			}
		case p.Sort == "newest" && p.Kind == "series":
			if a.season != b.season {
				return a.season > b.season
			}
			if a.episode != b.episode {
				return a.episode > b.episode
			}
		case p.Sort == "newest":
			if !a.at.Equal(b.at) {
				return a.at.After(b.at)
			}
		case p.Kind != "series":
			if a.name != b.name {
				return naturalLess(a.name, b.name)
			}
		}
		if a.t.item != b.t.item {
			return a.t.item < b.t.item
		}
		if a.season != b.season {
			return a.season < b.season
		}
		return a.episode < b.episode
	}
	sort.SliceStable(list, func(i, j int) bool { return byTitle(list[i], list[j]) })
	out := make([]setTitle, 0, len(list))
	seen := map[string]bool{}
	for _, x := range list {
		if k := x.t.key(); !seen[k] { // a title found twice in a folder is one title
			seen[k] = true
			out = append(out, x.t)
		}
	}
	return out, nil
}

// MaxPlayoutItems is the most entries a channel's list holds.
const MaxPlayoutItems = 5000

// RefreshPlayoutSets brings the lists of the channels with sets in step with
// what their sets have now (streamID 0: all of them) and tells which lists
// changed. The guide follows by itself (AnchorPlayout keeps the title on air).
func (s *Store) RefreshPlayoutSets(ctx context.Context, streamID int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT stream_id FROM playout_sets WHERE $1 = 0 OR stream_id = $1`, streamID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	var changed []int64
	for _, id := range ids {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return changed, err
		}
		did, err := refreshPlayoutSets(ctx, tx, id)
		if err == nil {
			err = tx.Commit(ctx)
		}
		_ = tx.Rollback(ctx)
		if err != nil {
			return changed, err
		}
		if did {
			changed = append(changed, id)
		}
	}
	return changed, nil
}

// refreshPlayoutSets rewrites one channel's list when a set of it has other
// titles than the list. The titles picked by hand keep their places between
// the sets.
func refreshPlayoutSets(ctx context.Context, tx pgx.Tx, streamID int64) (bool, error) {
	var seed int64
	if err := tx.QueryRow(ctx, `SELECT seed FROM playout_channels WHERE stream_id = $1 FOR UPDATE`, streamID).Scan(&seed); err != nil {
		return false, mapErr(err)
	}
	rows, err := tx.Query(ctx, playoutSetCols+` WHERE p.stream_id = $1 ORDER BY p.position, p.id`, streamID)
	if err != nil {
		return false, err
	}
	sets, err := pgx.CollectRows(rows, scanPlayoutSet)
	if err != nil || len(sets) == 0 {
		return false, err
	}
	type item struct {
		pos    int
		set    *int64
		it     PlayoutItem
		folder struct {
			root   *int32
			prefix *string
			rec    bool
		}
	}
	rows, err = tx.Query(ctx, `SELECT position, set_id, COALESCE(item_id, 0), episode_id, file_id, folder_root_id, folder_prefix, folder_recursive, at_time, days
		FROM playout_items WHERE stream_id = $1 ORDER BY position`, streamID)
	if err != nil {
		return false, err
	}
	var hand []item
	has := map[int64][]string{} // each set's titles in the list now
	var it item
	if _, err := pgx.ForEachRow(rows, []any{&it.pos, &it.set, &it.it.ItemID, &it.it.EpisodeID, &it.it.FileID, &it.folder.root, &it.folder.prefix,
		&it.folder.rec, &it.it.At, &it.it.Days}, func() error {
		if it.set != nil {
			has[*it.set] = append(has[*it.set], setTitle{it.it.ItemID, it.it.EpisodeID}.key())
			return nil
		}
		hand = append(hand, it)
		return nil
	}); err != nil {
		return false, err
	}
	room := MaxPlayoutItems - len(hand)
	titles := make([][]setTitle, len(sets))
	left, adultOut := make([]int, len(sets)), make([]int, len(sets))
	same := true
	adult, err := PlayoutAdult(ctx, tx, streamID)
	if err != nil {
		return false, err
	}
	for i, p := range sets {
		list, no, err := setTitles(ctx, tx, p, seed, adult)
		if err != nil {
			return false, err
		}
		adultOut[i] = no
		if len(list) > room { // the list is full: what does not fit is counted, never dropped without a word
			left[i], list = len(list)-max(room, 0), list[:max(room, 0)]
		}
		room -= len(list)
		titles[i] = list
		keys := make([]string, len(list))
		for k, t := range list {
			keys[k] = t.key()
		}
		same = same && slices.Equal(keys, has[p.ID]) && left[i] == p.LeftOut && no == p.AdultOut
	}
	if same {
		return false, nil
	}
	// the list anew: every set before the hand-picked title at its place
	if _, err := tx.Exec(ctx, `DELETE FROM playout_items WHERE stream_id = $1`, streamID); err != nil {
		return false, err
	}
	var pos []int32
	var ids, eps, files, setIDs []*int64
	var roots []*int32
	var prefixes []*string
	var recs []bool
	var ats []string
	var days []int16
	put := func(x item, set *int64) {
		var id *int64
		if x.it.ItemID != 0 {
			v := x.it.ItemID
			id = &v
		}
		pos, ids, eps, files, setIDs = append(pos, int32(len(pos))), append(ids, id), append(eps, x.it.EpisodeID), append(files, x.it.FileID), append(setIDs, set)
		roots, prefixes, recs = append(roots, x.folder.root), append(prefixes, x.folder.prefix), append(recs, x.folder.rec)
		ats, days = append(ats, x.it.At), append(days, int16(x.it.Days))
	}
	at := make([]int, len(sets))
	k := 0
	flush := func(before int) {
		for ; k < len(sets) && sets[k].Position <= before; k++ {
			at[k] = len(pos)
			id := sets[k].ID
			for _, t := range titles[k] {
				x := item{it: PlayoutItem{ItemID: t.item, EpisodeID: t.episode, At: sets[k].At, Days: sets[k].Days}}
				x.folder.rec = true
				put(x, &id)
			}
		}
	}
	for _, x := range hand {
		flush(x.pos)
		put(x, nil)
	}
	flush(int(^uint(0) >> 1))
	if _, err := tx.Exec(ctx, `INSERT INTO playout_items (stream_id, position, item_id, episode_id, file_id, folder_root_id, folder_prefix, folder_recursive, at_time, days, set_id)
		SELECT $1, p, i, e, f, r, x, rc, a, d, s FROM unnest($2::int[], $3::bigint[], $4::bigint[], $5::bigint[], $6::int[], $7::text[], $8::bool[], $9::text[], $10::smallint[], $11::bigint[])
			AS t(p, i, e, f, r, x, rc, a, d, s)`,
		streamID, pos, ids, eps, files, roots, prefixes, recs, ats, days, setIDs); err != nil {
		return false, mapErr(err)
	}
	for i, p := range sets {
		if _, err := tx.Exec(ctx, `UPDATE playout_sets SET position = $2, left_out = $3, adult_out = $4 WHERE id = $1`, p.ID, at[i], left[i], adultOut[i]); err != nil {
			return false, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE playout_channels SET updated_at = now() WHERE stream_id = $1`, streamID)
	return true, err
}

// PlayoutSetItems are the titles a set has now, as items of a list (what a
// list with this set would play, before it is saved), and how many more it
// has that are left out as they are in an adult category and the channel is not.
func (s *Store) PlayoutSetItems(ctx context.Context, p PlayoutSet, seed int64, adult bool) ([]PlayoutItem, int, error) {
	list, no, err := setTitles(ctx, s.pool, p, seed, adult)
	if err != nil {
		return nil, 0, err
	}
	out := make([]PlayoutItem, len(list))
	for i, t := range list {
		out[i] = PlayoutItem{ItemID: t.item, EpisodeID: t.episode}
	}
	return out, no, nil
}
