package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// One film or series in several languages (migration 0332). Every title
// stays what it is, with its id, its sources, its category and its rights;
// titles of the same film are versions of one work (vod_items.work_id).
//
// Titles with the same kind and TMDB id are grouped by themselves after their
// details were fetched (GroupWorks), across libraries. What was decided by
// hand stays (work_hand): a title joined to another one (JoinWork), a title
// taken out (SeparateTitle) and the titles of an undone run of the tool.
// Adult Content's titles are never grouped.
//
// The primary version is the one set by hand (vod_works.primary_item_id)
// while it is in the work, else the work's oldest title: a deleted or
// separated primary needs no repair.

// VODListings: how a line's players list a film that is there in several
// languages – "" the panel's setting, "each" every language its own entry,
// "work" one entry per title.
var VODListings = []string{"", "each", "work"}

func langList(s *string) []string {
	if s == nil || *s == "" {
		return []string{}
	}
	return strings.Split(*s, ",")
}

// autoWork: title i (library l) is grouped by its TMDB id.
const autoWork = `i.work_hand = '' AND i.tmdb_id > 0 AND NOT l.adult`

// GroupWorks puts the titles ids into the works of their TMDB ids, together
// with the other titles of those films that nobody decided about: one pass
// for the whole batch, by the index on tmdb_id.
func (s *Store) GroupWorks(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	return s.inTx(ctx, func(tx pgx.Tx) error { return groupWorks(ctx, tx, ids) })
}

// lockWorks lets one transaction at a time put titles into works: the
// grouping after a metadata batch, a step of the tool and a decision by hand
// all change many titles of the same films, each in its own order.
func lockWorks(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('vod_works'))`)
	return mapErr(err)
}

func groupWorks(ctx context.Context, tx pgx.Tx, ids []int64) error {
	if err := lockWorks(ctx, tx); err != nil {
		return err
	}
	// a title matched anew (Fix match) leaves the work of the film it was taken for
	if _, err := tx.Exec(ctx, `UPDATE vod_items i SET work_id = NULL, work_batch = NULL FROM vod_works w
		WHERE i.id = ANY($1) AND i.work_hand = '' AND w.id = i.work_id AND w.tmdb_id IS NOT NULL
		AND (i.tmdb_id IS NULL OR i.tmdb_id <> w.tmdb_id OR i.kind <> w.kind)`, ids); err != nil {
		return mapErr(err)
	}
	const keys = `(SELECT DISTINCT i.kind, i.tmdb_id FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id WHERE i.id = ANY($1) AND ` + autoWork + `)`
	if _, err := tx.Exec(ctx, `INSERT INTO vod_works (kind, tmdb_id) SELECT k.kind, k.tmdb_id FROM `+keys+` k ORDER BY 1, 2
		ON CONFLICT (kind, tmdb_id) WHERE tmdb_id IS NOT NULL DO NOTHING`, ids); err != nil {
		return mapErr(err)
	}
	_, err := tx.Exec(ctx, `UPDATE vod_items i SET work_id = w.id, work_batch = NULL
		FROM `+keys+` k JOIN vod_works w ON w.kind = k.kind AND w.tmdb_id = k.tmdb_id, vod_libraries l
		WHERE i.tmdb_id = k.tmdb_id AND i.kind = k.kind AND l.id = i.library_id AND `+autoWork+` AND i.work_id IS DISTINCT FROM w.id`, ids)
	return mapErr(err)
}

// dropEmptyWorks removes the works among ids that no title is in any more.
func dropEmptyWorks(ctx context.Context, tx pgx.Tx, ids ...*int64) error {
	var list []int64
	for _, id := range ids {
		if id != nil {
			list = append(list, *id)
		}
	}
	if len(list) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `DELETE FROM vod_works w WHERE w.id = ANY($1) AND NOT EXISTS (SELECT 1 FROM vod_items i WHERE i.work_id = w.id)`, list)
	return mapErr(err)
}

// JoinWork makes title id a version of the film or series title other is
// (Same title as…): a decision by hand, which no grouping changes.
// ErrLibraryKind: they are not of the same kind (or only one is Adult Content's).
func (s *Store) JoinWork(ctx context.Context, id, other int64) error {
	if id == other {
		return ErrInvalid
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		type row struct {
			kind, hand string
			adult      bool
			work       *int64
		}
		if err := lockWorks(ctx, tx); err != nil {
			return err
		}
		rows := map[int64]row{}
		for _, x := range []int64{min(id, other), max(id, other)} { // always locked in the same order
			var r row
			if err := tx.QueryRow(ctx, `SELECT i.kind, i.work_hand, l.adult, i.work_id FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
				WHERE i.id = $1 FOR UPDATE OF i`, x).Scan(&r.kind, &r.hand, &r.adult, &r.work); err != nil {
				return mapErr(err)
			}
			rows[x] = r
		}
		a, b := rows[id], rows[other]
		if a.kind != b.kind || a.adult != b.adult {
			return ErrLibraryKind
		}
		if b.work == nil { // the other title is alone: its film's work if it has one coming, else a work of their own
			if err := groupWorks(ctx, tx, []int64{other}); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT work_id FROM vod_items WHERE id = $1`, other).Scan(&b.work); err != nil {
				return mapErr(err)
			}
		}
		if b.work == nil {
			var w int64
			if err := tx.QueryRow(ctx, `INSERT INTO vod_works (kind) VALUES ($1) RETURNING id`, b.kind).Scan(&w); err != nil {
				return mapErr(err)
			}
			if _, err := tx.Exec(ctx, `UPDATE vod_items SET work_id = $2, work_hand = 'joined', work_batch = NULL WHERE id = $1`, other, w); err != nil {
				return mapErr(err)
			}
			b.work = &w
		}
		if _, err := tx.Exec(ctx, `UPDATE vod_items SET work_id = $2, work_hand = 'joined', work_batch = NULL WHERE id = $1`, id, *b.work); err != nil {
			return mapErr(err)
		}
		if a.work != nil && *a.work != *b.work {
			return dropEmptyWorks(ctx, tx, a.work)
		}
		return nil
	})
}

// SeparateTitle takes a title out of its work (Separate): it is a film of its
// own again, and stays one whatever its TMDB id says.
func (s *Store) SeparateTitle(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var work *int64
		if err := tx.QueryRow(ctx, `SELECT work_id FROM vod_items WHERE id = $1 FOR UPDATE`, id).Scan(&work); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE vod_items SET work_id = NULL, work_hand = 'separate', work_batch = NULL WHERE id = $1`, id); err != nil {
			return mapErr(err)
		}
		return dropEmptyWorks(ctx, tx, work)
	})
}

// AutoWork takes a decision by hand back (Group automatically): the title
// is grouped by its TMDB id again, like one nobody decided about. A title
// without a TMDB id is alone afterwards.
func (s *Store) AutoWork(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockWorks(ctx, tx); err != nil {
			return err
		}
		var work *int64
		if err := tx.QueryRow(ctx, `SELECT work_id FROM vod_items WHERE id = $1 FOR UPDATE`, id).Scan(&work); err != nil {
			return mapErr(err)
		}
		// out of a work made by hand or of another film; its own film's work stays
		if _, err := tx.Exec(ctx, `UPDATE vod_items i SET work_hand = '', work_batch = NULL,
				work_id = (SELECT w.id FROM vod_works w WHERE w.id = i.work_id AND w.tmdb_id = i.tmdb_id AND w.kind = i.kind)
			WHERE i.id = $1`, id); err != nil {
			return mapErr(err)
		}
		if err := groupWorks(ctx, tx, []int64{id}); err != nil {
			return err
		}
		return dropEmptyWorks(ctx, tx, work)
	})
}

// SetWorkPrimary makes a title the version its work falls back to.
// ErrInvalid: the title is in no work.
func (s *Store) SetWorkPrimary(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE vod_works w SET primary_item_id = i.id FROM vod_items i WHERE i.id = $1 AND w.id = i.work_id`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.ItemKind(ctx, id); err != nil {
			return err
		}
		return ErrInvalid
	}
	return nil
}

// TitleVersion is one title of a work as the admin shows it.
type TitleVersion struct {
	ID         int64    `json:"id"`
	Title      string   `json:"title"`
	Year       *int     `json:"year"`
	LibraryID  int      `json:"library_id"`
	Library    string   `json:"library"`
	Language   string   `json:"language"`    // the title's own, else its category's ("" = not known)
	AudioLangs []string `json:"audio_langs"` // of its best file
	SubLangs   []string `json:"sub_langs"`
	Resolution int      `json:"resolution"`
	HDR        bool     `json:"hdr"`
	Sources    int      `json:"sources"`
	Episodes   int      `json:"episodes"`
	Primary    bool     `json:"primary"`
	Hand       string   `json:"hand"` // "" | joined
}

// TitleWork is the work of a title: every version, this title included. A
// title that is alone has no work (ID 0) and no versions.
type TitleWork struct {
	ID       int64          `json:"id"`
	TMDB     *int           `json:"tmdb_id"`
	Hand     string         `json:"hand"` // the asked title's: "" | joined | separate | undone
	Versions []TitleVersion `json:"versions"`
}

// workPrimary: title i is the primary version of its work w.
const workPrimary = `(i.id = COALESCE((SELECT p.id FROM vod_items p WHERE p.id = w.primary_item_id AND p.work_id = w.id),
	(SELECT min(m.id) FROM vod_items m WHERE m.work_id = w.id)))`

// itemLanguage: title i's language – its own, else its main category's.
const itemLanguage = `COALESCE(NULLIF(i.language, ''), (SELECT c.content_language FROM vod_item_categories ic JOIN categories c ON c.id = ic.category_id WHERE ic.item_id = i.id AND ic.main), '')`

func (s *Store) TitleWork(ctx context.Context, id int64) (*TitleWork, error) {
	out := &TitleWork{Versions: []TitleVersion{}}
	var work *int64
	if err := s.pool.QueryRow(ctx, `SELECT i.work_id, i.work_hand, w.tmdb_id FROM vod_items i LEFT JOIN vod_works w ON w.id = i.work_id WHERE i.id = $1`, id).
		Scan(&work, &out.Hand, &out.TMDB); err != nil {
		return nil, mapErr(err)
	}
	if work == nil {
		return out, nil
	}
	out.ID = *work
	rows, err := s.pool.Query(ctx, `SELECT i.id, i.title, i.year, i.library_id, l.name, `+itemLanguage+`, bf.audio, bf.subs,
			COALESCE((SELECT max(f.resolution) FROM vod_files f WHERE f.item_id = i.id), 0), COALESCE(bf.hdr, false),
			(SELECT count(*) FROM vod_files f WHERE f.item_id = i.id), (SELECT count(*) FROM vod_episodes e WHERE e.item_id = i.id),
			`+workPrimary+`, i.work_hand
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id JOIN vod_works w ON w.id = i.work_id
		LEFT JOIN LATERAL (SELECT array_to_string(f.audio_langs, ',') AS audio, array_to_string(f.sub_langs, ',') AS subs, f.hdr
			FROM vod_files f WHERE f.item_id = i.id ORDER BY `+bestFirst+` LIMIT 1) bf ON true
		WHERE i.work_id = $1 ORDER BY i.id`, *work)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v TitleVersion
		var audio, subs *string
		if err := rows.Scan(&v.ID, &v.Title, &v.Year, &v.LibraryID, &v.Library, &v.Language, &audio, &subs, &v.Resolution, &v.HDR,
			&v.Sources, &v.Episodes, &v.Primary, &v.Hand); err != nil {
			return nil, err
		}
		v.AudioLangs, v.SubLangs = langList(audio), langList(subs)
		out.Versions = append(out.Versions, v)
	}
	return out, rows.Err()
}

// ---- what the players need -------------------------------------------------------------

// WorkMember is a title of a work for the player API.
type WorkMember struct {
	ID      int64
	Primary bool
}

// WorkMembers lists the titles of a work, oldest first (none for work 0).
func (s *Store) WorkMembers(ctx context.Context, work int64) ([]WorkMember, error) {
	if work == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT i.id, `+workPrimary+` FROM vod_items i JOIN vod_works w ON w.id = i.work_id WHERE i.work_id = $1 ORDER BY i.id`, work)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkMember
	for rows.Next() {
		var m WorkMember
		if err := rows.Scan(&m.ID, &m.Primary); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// WorkIndex is what the lists need of the works that have more than one
// title: their primary versions, and for each of their titles its work, its
// language and the audio languages of its best file. A library's catalog
// does not carry these, so that lists of every language cost what they did.
type WorkIndex struct {
	Primary map[int64]int64 // work → its primary title
	Title   map[int64]WorkTitle
}

// WorkTitle is a title of a work with several versions.
type WorkTitle struct {
	Work     int64
	Language string   // the title's own ("" = not known)
	Audio    []string // of its best file
}

// Several: the work has more than one version.
func (x *WorkIndex) Several(work int64) bool {
	if x == nil || work == 0 {
		return false
	}
	_, ok := x.Primary[work]
	return ok
}

// WorkIndex reads the works with several titles: one pass over the index on
// work_id, then the titles of those works.
func (s *Store) WorkIndex(ctx context.Context) (*WorkIndex, error) {
	x := &WorkIndex{Primary: map[int64]int64{}, Title: map[int64]WorkTitle{}}
	const several = `(SELECT work_id, min(id) AS first FROM vod_items WHERE work_id IS NOT NULL GROUP BY work_id HAVING count(*) > 1)`
	rows, err := s.pool.Query(ctx, `SELECT g.work_id, COALESCE((SELECT p.id FROM vod_items p WHERE p.id = w.primary_item_id AND p.work_id = w.id), g.first)
		FROM `+several+` g JOIN vod_works w ON w.id = g.work_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var w, p int64
		if err := rows.Scan(&w, &p); err != nil {
			rows.Close()
			return nil, err
		}
		x.Primary[w] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(x.Primary) == 0 {
		return x, err
	}
	rows, err = s.pool.Query(ctx, `SELECT i.id, i.work_id, i.language,
			(SELECT array_to_string(f.audio_langs, ',') FROM vod_files f WHERE f.item_id = i.id AND NOT `+reusedLink+` ORDER BY `+bestFirst+` LIMIT 1)
		FROM vod_items i JOIN `+several+` g ON g.work_id = i.work_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// a panel has few languages and few sets of tracks: each is kept once
	langs, tracks := map[string]string{}, map[string][]string{}
	for rows.Next() {
		var id int64
		var t WorkTitle
		var audio *string
		if err := rows.Scan(&id, &t.Work, &t.Language, &audio); err != nil {
			return nil, err
		}
		if l, ok := langs[t.Language]; ok {
			t.Language = l
		} else {
			langs[t.Language] = t.Language
		}
		if audio != nil && *audio != "" {
			a, ok := tracks[*audio]
			if !ok {
				a = strings.Split(*audio, ",")
				tracks[*audio] = a
			}
			t.Audio = a
		}
		x.Title[id] = t
	}
	return x, rows.Err()
}

// LineVODLanguages are the content languages of a line's bouquets that have
// one, in the line's bouquet order.
func (s *Store) LineVODLanguages(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT b.vod_language FROM line_bouquets ub JOIN bouquets b ON b.id = ub.bouquet_id
		WHERE ub.user_id = $1 AND b.vod_language <> '' ORDER BY b.sort_order, b.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetBouquetVODLanguage sets a bouquet's content language ("" = none).
func (s *Store) SetBouquetVODLanguage(ctx context.Context, id int, lang string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE bouquets SET vod_language = $2 WHERE id = $1`, id, lang)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// EpisodeTwin is the same episode (season and number) in another title.
type EpisodeTwin struct {
	ItemID    int64
	EpisodeID int64
}

// EpisodeTwins finds the episode with the season and number of episodeID in
// each of the series items that has it with a source.
func (s *Store) EpisodeTwins(ctx context.Context, episodeID int64, items []int64) ([]EpisodeTwin, error) {
	rows, err := s.pool.Query(ctx, `SELECT o.item_id, o.id FROM vod_episodes e JOIN vod_episodes o ON o.season = e.season AND o.episode = e.episode
		WHERE e.id = $1 AND o.item_id = ANY($2) AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = o.id) ORDER BY o.item_id`, episodeID, items)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EpisodeTwin
	for rows.Next() {
		var t EpisodeTwin
		if err := rows.Scan(&t.ItemID, &t.EpisodeID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---- One title per film (Tools) --------------------------------------------------------

// toolWork: title i (library l) is one the tool groups – also one of an
// undone run, never one decided about by hand.
const toolWork = `i.work_hand IN ('', 'undone') AND i.tmdb_id > 0 AND NOT l.adult`

// WorkPreview is what "One title per film" would do, before it runs.
type WorkPreview struct {
	Works        int `json:"works"`         // films and series that have more than one title
	Titles       int `json:"titles"`        // the titles of those
	Pending      int `json:"pending"`       // titles the run would still put into a work
	SameLanguage int `json:"same_language"` // works with two titles of one language (copies of another quality)
	NoTMDB       int `json:"no_tmdb"`       // titles without a TMDB id: they stay alone
	NoLanguage   int `json:"no_language"`   // titles of those works whose language is not known
}

func (s *Store) WorkPreview(ctx context.Context) (WorkPreview, error) {
	var p WorkPreview
	err := s.pool.QueryRow(ctx, `WITH t AS (
			SELECT i.id, i.kind, i.tmdb_id, i.work_id IS NULL AS open, `+itemLanguage+` AS lang,
				EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id AND cardinality(f.audio_langs) > 0) AS audio
			FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id WHERE `+toolWork+`),
		g AS (SELECT kind, tmdb_id, count(*) AS n, count(*) FILTER (WHERE lang = '' AND NOT audio) AS unknown,
				count(*) FILTER (WHERE lang <> '') > count(DISTINCT left(lang, 2)) FILTER (WHERE lang <> '') AS twice
			FROM t GROUP BY kind, tmdb_id)
		SELECT (SELECT count(*) FROM g WHERE n > 1), (SELECT COALESCE(sum(n), 0) FROM g WHERE n > 1), (SELECT count(*) FROM t WHERE open),
			(SELECT count(*) FROM g WHERE n > 1 AND twice), (SELECT COALESCE(sum(unknown), 0) FROM g WHERE n > 1),
			(SELECT count(*) FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id WHERE NOT l.adult AND COALESCE(i.tmdb_id, 0) <= 0 AND i.work_id IS NULL)`).
		Scan(&p.Works, &p.Titles, &p.Pending, &p.SameLanguage, &p.NoLanguage, &p.NoTMDB)
	return p, err
}

// WorkBatch is one run of the tool.
type WorkBatch struct {
	ID        int64      `json:"id"`
	CreatedAt time.Time  `json:"created_at"`
	CreatedBy string     `json:"created_by"`
	State     string     `json:"state"` // running | done | undoing | undone | failed
	Titles    int        `json:"titles"`
	Works     int        `json:"works"`
	Error     string     `json:"error,omitempty"`
	UndoneAt  *time.Time `json:"undone_at"`
}

func (s *Store) WorkBatches(ctx context.Context, limit int) ([]WorkBatch, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, created_at, created_by, state, titles, works, error, undone_at FROM vod_work_batches ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkBatch{}
	for rows.Next() {
		var b WorkBatch
		if err := rows.Scan(&b.ID, &b.CreatedAt, &b.CreatedBy, &b.State, &b.Titles, &b.Works, &b.Error, &b.UndoneAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// StartWorkBatch opens a run. ErrConflict: another run is applying or being undone.
func (s *Store) StartWorkBatch(ctx context.Context, by string) (int64, error) {
	var id int64
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockWorks(ctx, tx); err != nil { // two starts at once: the second one sees the first
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO vod_work_batches (created_by) SELECT $1
			WHERE NOT EXISTS (SELECT 1 FROM vod_work_batches WHERE state IN ('running', 'undoing')) RETURNING id`, by).Scan(&id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrConflict
	}
	return id, mapErr(err)
}

// StartWorkUndo marks a finished run as being undone. ErrConflict: it is not
// finished, was undone already, or another run is busy.
func (s *Store) StartWorkUndo(ctx context.Context, batch int64) error {
	var tag pgconn.CommandTag
	err := s.inTx(ctx, func(tx pgx.Tx) (err error) {
		if err := lockWorks(ctx, tx); err != nil {
			return err
		}
		tag, err = tx.Exec(ctx, `UPDATE vod_work_batches SET state = 'undoing', error = '' WHERE id = $1 AND state IN ('done', 'failed')
			AND NOT EXISTS (SELECT 1 FROM vod_work_batches WHERE state IN ('running', 'undoing'))`, batch)
		return err
	})
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		var n int
		if err := s.pool.QueryRow(ctx, `SELECT 1 FROM vod_work_batches WHERE id = $1`, batch).Scan(&n); err != nil {
			return mapErr(err)
		}
		return ErrConflict
	}
	return nil
}

// ApplyWorkBatch groups the next titles of a run (at most limit, with every
// other title of their films); it returns how many titles it placed, 0 when
// the run is complete.
func (s *Store) ApplyWorkBatch(ctx context.Context, batch int64, limit int) (int, error) {
	n := 0
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockWorks(ctx, tx); err != nil {
			return err
		}
		const next = `(SELECT DISTINCT i.kind, i.tmdb_id FROM (SELECT i.kind, i.tmdb_id FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
			WHERE i.work_id IS NULL AND ` + toolWork + ` ORDER BY i.id LIMIT $1) i)`
		tag, err := tx.Exec(ctx, `WITH k AS MATERIALIZED `+next+`,
			made AS (INSERT INTO vod_works (kind, tmdb_id) SELECT kind, tmdb_id FROM k ORDER BY 1, 2
				ON CONFLICT (kind, tmdb_id) WHERE tmdb_id IS NOT NULL DO UPDATE SET kind = EXCLUDED.kind RETURNING id, kind, tmdb_id, xmax = 0 AS new),
			counted AS (UPDATE vod_work_batches SET works = works + (SELECT count(*) FROM made WHERE new) WHERE id = $2)
			UPDATE vod_items i SET work_id = w.id, work_hand = '', work_batch = $2
			FROM made w, vod_libraries l
			WHERE i.tmdb_id = w.tmdb_id AND i.kind = w.kind AND l.id = i.library_id AND i.work_id IS NULL AND `+toolWork, limit, batch)
		if err != nil {
			return mapErr(err)
		}
		n = int(tag.RowsAffected())
		_, err = tx.Exec(ctx, `UPDATE vod_work_batches SET titles = titles + $2 WHERE id = $1`, batch, n)
		return mapErr(err)
	})
	return n, err
}

// UndoWorkBatch takes the next titles of a run out of their works again (at
// most limit); 0: none is left. What was decided by hand since stays.
func (s *Store) UndoWorkBatch(ctx context.Context, batch int64, limit int) (int, error) {
	n := 0
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockWorks(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE vod_items SET work_id = NULL, work_hand = 'undone', work_batch = NULL
			WHERE id IN (SELECT id FROM vod_items WHERE work_batch = $1 ORDER BY id LIMIT $2)`, batch, limit)
		n = int(tag.RowsAffected())
		return mapErr(err)
	})
	return n, err
}

// FinishWorkBatch closes a run (state done, undone or failed) and removes
// the works no title is in any more.
func (s *Store) FinishWorkBatch(ctx context.Context, batch int64, state, errMsg string) error {
	for {
		n, err := s.DropEmptyWorks(ctx, 5000)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}
	_, err := s.pool.Exec(ctx, `UPDATE vod_work_batches SET state = $2, error = $3, undone_at = CASE WHEN $2 = 'undone' THEN now() ELSE undone_at END WHERE id = $1`,
		batch, state, errMsg)
	return mapErr(err)
}

// DropEmptyWorks removes works no title is in any more (at most limit; how
// many it removed): deleted titles and libraries leave them behind. One pass
// over the works with a look into the index on work_id for each.
func (s *Store) DropEmptyWorks(ctx context.Context, limit int) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM vod_works WHERE id IN (SELECT w.id FROM vod_works w
		WHERE NOT EXISTS (SELECT 1 FROM vod_items i WHERE i.work_id = w.id) LIMIT $1)`, limit)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

// OpenWorkBatches are the runs a stopped panel left unfinished.
func (s *Store) OpenWorkBatches(ctx context.Context) ([]WorkBatch, error) {
	all, err := s.WorkBatches(ctx, 50)
	if err != nil {
		return nil, err
	}
	var out []WorkBatch
	for _, b := range all {
		if b.State == "running" || b.State == "undoing" {
			out = append(out, b)
		}
	}
	return out, nil
}

// ---- the languages of a file's tracks --------------------------------------------------

// FillFileLangs reads the audio and subtitle languages of the next files
// (at most limit) from their media info; how many it did.
func (s *Store) FillFileLangs(ctx context.Context, limit int) (int, error) {
	n := 0
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		// locked: a probe that writes media meanwhile waits, and its file is read again afterwards
		rows, err := tx.Query(ctx, `SELECT id, media FROM vod_files WHERE langs_at IS NULL AND media IS NOT NULL ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, limit)
		if err != nil {
			return err
		}
		var ids []int64
		var audio, subs []string
		for rows.Next() {
			var id int64
			var media []byte
			if err := rows.Scan(&id, &media); err != nil {
				rows.Close()
				return err
			}
			a, sb := MediaLangs(media)
			ids, audio, subs = append(ids, id), append(audio, strings.Join(a, ",")), append(subs, strings.Join(sb, ","))
		}
		rows.Close()
		if err := rows.Err(); err != nil || len(ids) == 0 {
			return err
		}
		n = len(ids)
		_, err = tx.Exec(ctx, `UPDATE vod_files f SET audio_langs = COALESCE(string_to_array(NULLIF(x.a, ''), ','), '{}'),
				sub_langs = COALESCE(string_to_array(NULLIF(x.s, ''), ','), '{}'), langs_at = now()
			FROM unnest($1::bigint[], $2::text[], $3::text[]) AS x(id, a, s) WHERE f.id = x.id`, ids, audio, subs)
		return mapErr(err)
	})
	return n, err
}

// MediaLangs: the languages of the audio and subtitle tracks in a file's
// media info (two letters, once each, in track order).
func MediaLangs(media []byte) (audio, subs []string) {
	var mi mediainfo.Info
	if len(media) == 0 || json.Unmarshal(media, &mi) != nil {
		return []string{}, []string{}
	}
	var a, sb []string
	for _, t := range mi.Audio {
		a = append(a, t.Lang)
	}
	for _, t := range mi.Subs {
		sb = append(sb, t.Lang)
	}
	return vodparse.ShortLanguages(a), vodparse.ShortLanguages(sb)
}
