package store

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// What an operator does with library titles and their sources by hand.

var (
	// ErrLastSource: the title has no other source (delete the title instead).
	ErrLastSource = errors.New("the title has no other source")
	// ErrOwnFile: a file on a stream server, not a URL.
	ErrOwnFile = errors.New("a file on a stream server")
	// ErrLibraryKind: titles go into a library of their kind (and an adult
	// one's titles only into another adult one).
	ErrLibraryKind = errors.New("the library is of another kind")
	// ErrPlaylistLink: the link was not edited, it is the playlist's.
	ErrPlaylistLink = errors.New("the link is the playlist's")
)

// SourceEdit changes a title's URL (nil = keep).
type SourceEdit struct {
	URL       *string
	UserAgent *string
	Referer   *string
}

// EditSource changes one URL of a title. A new URL counts as confirmed: the
// source is no longer missing, and the provider's playlist no longer changes
// it (playlist_url keeps the old one, see PlaylistSource; whether it is a
// playlist's shows at the next download when nothing was recorded before). On
// another host it no longer belongs to the provider.
func (s *Store) EditSource(ctx context.Context, fileID int64, in SourceEdit) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var old, playlist string
	if err := tx.QueryRow(ctx, `SELECT source_url, playlist_url FROM vod_files WHERE id = $1 AND root_id IS NULL FOR UPDATE`, fileID).Scan(&old, &playlist); err != nil {
		return mapErr(err)
	}
	if strings.HasPrefix(old, "engine://") {
		return ErrOwnFile
	}
	if in.URL != nil && *in.URL != old {
		if playlist == *in.URL {
			if err = playlistSource(ctx, tx, fileID, playlist); err == nil { // typed in: it is this title, whatever the playlist calls it
				_, err = tx.Exec(ctx, `UPDATE vod_files SET source_name = '', source_same = true WHERE id = $1`, fileID)
			}
		} else {
			if playlist == "" {
				playlist = old
			}
			_, err = tx.Exec(ctx, `UPDATE vod_files SET source_url = $2, container = $3, source_at = now(), source_missing_at = NULL,
				playlist_url = $4,
				playlist_provider_id = COALESCE(playlist_provider_id, provider_id),
				provider_id = CASE WHEN $5 THEN COALESCE(playlist_provider_id, provider_id) END,
				media = NULL, codec = '', resolution = 0 WHERE id = $1`,
				fileID, *in.URL, ContainerOf(*in.URL), playlist, urlHost(*in.URL) == urlHost(playlist))
		}
		if err != nil {
			return mapErr(err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE vod_files SET source_user_agent = COALESCE($2, source_user_agent), source_referer = COALESCE($3, source_referer) WHERE id = $1`,
		fileID, in.UserAgent, in.Referer); err != nil {
		return mapErr(err)
	}
	return tx.Commit(ctx)
}

// SameTitle is the answer to a link taken for another title's
// (source_reused): it is this one, the provider only renamed it. Without the
// old name the playlist's next one is taken as it is (source_same: not
// weighed against the title, see unnamedReused).
func (s *Store) SameTitle(ctx context.Context, fileID int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE vod_files SET source_reused = false, source_missing_at = NULL, source_name = '', source_same = true WHERE id = $1 AND root_id IS NULL`, fileID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// playlistKnown: file f's link was edited by hand and the one before is known
// to be a playlist's, and still this title's.
const playlistKnown = `(f.playlist_url <> '' AND NOT f.source_reused AND (f.playlist_provider_id IS NOT NULL OR f.source_name <> ''))`

// PlaylistSource gives an edited link back the one its playlist has: the
// playlist's changes are followed again, and it is asked for as the playlist
// says (request: of its provider and URL). ErrPlaylistLink: it was not edited.
func (s *Store) PlaylistSource(ctx context.Context, fileID int64, request func(providerID int64, url string) SourceRequest) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var playlist string
	var known bool
	var provider int64
	if err := tx.QueryRow(ctx, `SELECT playlist_url, `+playlistKnown+`, COALESCE(playlist_provider_id, 0) FROM vod_files f WHERE id = $1 AND root_id IS NULL FOR UPDATE`, fileID).Scan(&playlist, &known, &provider); err != nil {
		return mapErr(err)
	}
	if !known {
		return ErrPlaylistLink
	}
	req := request(provider, playlist)
	if _, err := tx.Exec(ctx, `UPDATE vod_files SET source_user_agent = $2, source_referer = $3 WHERE id = $1`, fileID, req.UserAgent, req.Referer); err != nil {
		return mapErr(err)
	}
	if err := playlistSource(ctx, tx, fileID, playlist); err != nil {
		return mapErr(err)
	}
	return tx.Commit(ctx)
}

// PlaylistProvider is the provider whose playlist an edited link can go back
// to (0 = none known).
func (s *Store) PlaylistProvider(ctx context.Context, fileID int64) (id int64, err error) {
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(playlist_provider_id, 0) FROM vod_files WHERE id = $1`, fileID).Scan(&id)
	return id, mapErr(err)
}

func playlistSource(ctx context.Context, tx pgx.Tx, fileID int64, playlist string) error {
	// the title has the playlist's link beside the edited one: that one stays
	var double bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vod_files f JOIN vod_files o ON o.item_id = f.item_id AND COALESCE(o.episode_id, 0) = COALESCE(f.episode_id, 0)
		AND o.root_id IS NULL AND o.source_url = $2 WHERE f.id = $1 AND o.id <> f.id)`, fileID, playlist).Scan(&double); err != nil {
		return err
	}
	if double {
		if err := keepProgrammes(ctx, tx, []int64{fileID}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM vod_files WHERE id = $1`, fileID)
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE vod_files SET source_url = playlist_url, playlist_url = '', provider_id = playlist_provider_id, playlist_provider_id = NULL,
		container = $2, source_at = now(), source_missing_at = NULL, source_reused = false, media = NULL, codec = '', resolution = 0 WHERE id = $1`, fileID, ContainerOf(playlist))
	return err
}

// DeleteSource removes one URL of a title, with the episode it was the only
// source of. The title's last one stays (ErrLastSource).
func (s *Store) DeleteSource(ctx context.Context, fileID int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var item int64
	var episode *int64
	var url string
	if err := tx.QueryRow(ctx, `SELECT f.item_id, f.episode_id, f.source_url FROM vod_files f JOIN vod_items i ON i.id = f.item_id
		WHERE f.id = $1 AND f.root_id IS NULL FOR UPDATE OF i`, fileID).Scan(&item, &episode, &url); err != nil {
		return mapErr(err)
	}
	if strings.HasPrefix(url, "engine://") {
		return ErrOwnFile
	}
	var others bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vod_files WHERE item_id = $1 AND id <> $2)`, item, fileID).Scan(&others); err != nil {
		return err
	}
	if !others {
		return ErrLastSource
	}
	if err := keepProgrammes(ctx, tx, []int64{fileID}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM vod_files WHERE id = $1`, fileID); err != nil {
		return mapErr(err)
	}
	if episode != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM vod_episodes e WHERE e.id = $1 AND NOT EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id)`, *episode); err != nil {
			return mapErr(err)
		}
	}
	return tx.Commit(ctx)
}

// MoveTitle puts a title into another library of its kind. ErrConflict: that
// library has the title already.
func (s *Store) MoveTitle(ctx context.Context, itemID int64, libraryID int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT o.kind = n.kind AND o.adult = n.adult AND n.source = 'remote'
		FROM vod_items i JOIN vod_libraries o ON o.id = i.library_id JOIN vod_libraries n ON n.id = $2 WHERE i.id = $1`, itemID, libraryID).Scan(&ok); err != nil {
		return mapErr(err)
	}
	if !ok {
		return ErrLibraryKind
	}
	if _, err := tx.Exec(ctx, `UPDATE vod_items SET library_id = $2, updated_at = now() WHERE id = $1`, itemID, libraryID); err != nil {
		return mapErr(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE engine_vod_files SET library_id = $2 WHERE item_id = $1`, itemID, libraryID); err != nil {
		return mapErr(err)
	}
	return tx.Commit(ctx)
}

// ---- one title of several languages ---------------------------------------------------

// TitleLanguage is what a title holds in one language.
type TitleLanguage struct {
	Language string   `json:"language"` // de-DE …
	Sources  int      `json:"sources"`
	Episodes int      `json:"episodes"`
	Groups   []string `json:"groups"` // the playlist groups that say so (at most 5)
	Keep     bool     `json:"keep"`   // the title keeps this one
}

// TitleLanguages tells the languages of a title's sources: those of the
// playlist groups they come from. Imports before 2.0.4 put the same series
// of two groups into one title; SplitTitle takes such a title apart.
type TitleLanguages struct {
	Languages []TitleLanguage `json:"languages"`
	// Unknown: sources whose playlist group is not known (no provider, or no
	// longer in its last playlist) or names no language: they stay.
	Unknown int `json:"unknown"`
}

type splitSource struct {
	id      int64
	episode *int64
	lang    string
	group   string
}

func short(lang string) string { return strings.ToLower(lang[:2]) }

// titleSources reads a title's URLs with the language of their playlist group.
func titleSources(ctx context.Context, tx pgx.Tx, itemID int64, key func(string) string) ([]splitSource, error) {
	rows, err := tx.Query(ctx, `SELECT id, episode_id, COALESCE(NULLIF(playlist_url, ''), source_url), COALESCE(playlist_provider_id, provider_id, 0), source_name FROM vod_files
		WHERE item_id = $1 AND root_id IS NULL AND source_url NOT LIKE 'engine://%' ORDER BY id`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type ref struct {
		provider int64
		key      string
	}
	var out []splitSource
	var refs []ref
	var names, keys []string
	for rows.Next() {
		var f splitSource
		var url, name string
		var r ref
		if err := rows.Scan(&f.id, &f.episode, &url, &r.provider, &name); err != nil {
			return nil, err
		}
		r.key = key(url)
		out, refs, names, keys = append(out, f), append(refs, r), append(names, name), append(keys, r.key)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	groups := map[ref]string{}
	if err := func() error {
		rows, err := tx.Query(ctx, `SELECT s.provider_id, e->>'k', e->>'g' FROM provider_snapshots s, jsonb_array_elements(s.entries) e
			WHERE s.provider_id IN (SELECT COALESCE(playlist_provider_id, provider_id) FROM vod_files WHERE item_id = $1) AND e->>'k' = ANY($2)`, itemID, keys)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r ref
			var g string
			if err := rows.Scan(&r.provider, &r.key, &g); err != nil {
				return err
			}
			groups[r] = g
		}
		return rows.Err()
	}(); err != nil {
		return nil, err
	}
	for i := range out {
		g := groups[refs[i]]
		out[i].group = g
		out[i].lang = vodparse.GroupLanguage(g)
		if out[i].lang == "" {
			out[i].lang = vodparse.GroupLanguage(names[i])
		}
		if out[i].lang == "" && g != "" { // the group's category was given a language
			err := tx.QueryRow(ctx, `SELECT content_language FROM categories WHERE name = $1 AND content_language <> '' LIMIT 1`, g).Scan(&out[i].lang)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
	}
	return out, nil
}

// languagesOf sums the sources up; the kept language is the title's own,
// else the one with the most sources.
func languagesOf(files []splitSource, own string) TitleLanguages {
	out := TitleLanguages{Languages: []TitleLanguage{}}
	by := map[string]*TitleLanguage{}
	eps := map[string]map[int64]bool{}
	for _, f := range files {
		if f.lang == "" {
			out.Unknown++
			continue
		}
		k := short(f.lang)
		if by[k] == nil {
			by[k], eps[k] = &TitleLanguage{Language: f.lang, Groups: []string{}}, map[int64]bool{}
		}
		l := by[k]
		l.Sources++
		if f.episode != nil {
			eps[k][*f.episode] = true
		}
		known := f.group == ""
		for _, g := range l.Groups {
			known = known || g == f.group
		}
		if !known && len(l.Groups) < 5 {
			l.Groups = append(l.Groups, f.group)
		}
	}
	for k, l := range by {
		l.Episodes = len(eps[k])
		out.Languages = append(out.Languages, *l)
	}
	sort.Slice(out.Languages, func(i, j int) bool {
		a, b := out.Languages[i], out.Languages[j]
		if ao, bo := own != "" && short(a.Language) == short(own), own != "" && short(b.Language) == short(own); ao != bo {
			return ao
		}
		if a.Sources != b.Sources {
			return a.Sources > b.Sources
		}
		return a.Language < b.Language
	})
	if len(out.Languages) > 0 {
		out.Languages[0].Keep = true
	}
	return out
}

// TitleLanguages: key is the playlist snapshots' hash of a URL (provider.EntryKey).
func (s *Store) TitleLanguages(ctx context.Context, itemID int64, key func(string) string) (*TitleLanguages, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var own string
	if err := tx.QueryRow(ctx, `SELECT language FROM vod_items WHERE id = $1`, itemID).Scan(&own); err != nil {
		return nil, mapErr(err)
	}
	files, err := titleSources(ctx, tx, itemID, key)
	if err != nil {
		return nil, err
	}
	l := languagesOf(files, own)
	return &l, nil
}

// splitOwn: the fields typed by hand that a title of another language keeps as
// the operator's own (SplitTitle); title and plot are texts of one language.
var splitOwn = []string{"year", "release_date", "genres", "actors", "director", "runtime", "rating", "country", "age", "trailer", "poster", "backdrop"}

// SplitTitle gives every language of a title but the kept one a title of its
// own, with its sources and episodes; TMDB is asked in that language. An
// episode that was only in one language keeps its player id. Returns the
// titles the sources went to; ErrInvalid: there is only one language.
func (s *Store) SplitTitle(ctx context.Context, itemID int64, key func(string) string) ([]int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var own, folder, kind string
	var lib int
	if err := tx.QueryRow(ctx, `SELECT language, folder, kind, library_id FROM vod_items WHERE id = $1 FOR UPDATE`, itemID).Scan(&own, &folder, &kind, &lib); err != nil {
		return nil, mapErr(err)
	}
	files, err := titleSources(ctx, tx, itemID, key)
	if err != nil {
		return nil, err
	}
	langs := languagesOf(files, own).Languages
	if len(langs) < 2 {
		return nil, ErrInvalid
	}
	base := folder
	if n := len(base); n > 5 && strings.HasSuffix(base, "}") && base[n-5:n-3] == " {" {
		base = base[:n-5] // "<key> {en}"
	}
	catType := "vod"
	if kind == "series" {
		catType = "series"
	}
	var made []int64
	for _, l := range langs[1:] {
		var ids []int64
		group := ""
		for _, f := range files {
			if f.lang != "" && short(f.lang) == short(l.Language) {
				ids = append(ids, f.id)
				if group == "" {
					group = f.group
				}
			}
		}
		var to int64
		// the title of that language, when a later import made it already
		// It is a version of the same film: it goes where the title is, in its work or
		// alone, as was decided for that one (titleworks.go).
		// What the operator typed and does not depend on the language (splitOwn) stays
		// the operator's in the new title, with what was found for it; a typed title or plot is in
		// the kept language and is the new title's only until its own is fetched.
		if err := tx.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, original_title, year, tmdb_id, imdb_id, tvdb_id, overview, poster, backdrop,
				genres, genre_ids, rating, runtime, release_date, language, added_at, content_at, work_id, work_hand, age, age_text, actors, director, country, trailer, own_fields, found)
			SELECT library_id, kind, $2, title, original_title, year, tmdb_id, imdb_id, tvdb_id, '', poster, backdrop, genres, genre_ids, rating, runtime, release_date,
				$3, added_at, content_at, work_id, work_hand, age, age_text, -- (the age lock holds it from the start)
				CASE WHEN 'actors' = ANY(own_fields) THEN actors ELSE '' END, CASE WHEN 'director' = ANY(own_fields) THEN director ELSE '' END,
				CASE WHEN 'country' = ANY(own_fields) THEN country ELSE '' END, CASE WHEN 'trailer' = ANY(own_fields) THEN trailer ELSE '' END,
				ARRAY(SELECT f FROM unnest(own_fields) f WHERE f = ANY($4)),
				COALESCE((SELECT jsonb_object_agg(x.key, x.value) FROM jsonb_each(found) x WHERE x.key = ANY($4) OR x.key IN ('genre_ids', 'age_text')), '{}')
			FROM vod_items WHERE id = $1
			ON CONFLICT (library_id, folder) DO UPDATE SET content_at = GREATEST(vod_items.content_at, EXCLUDED.content_at) RETURNING id`,
			itemID, base+" {"+short(l.Language)+"}", l.Language, splitOwn).Scan(&to); err != nil {
			return nil, mapErr(err)
		}
		if to == itemID { // it has that key itself: it keeps the language
			continue
		}
		made = append(made, to)
		for _, q := range []struct {
			sql  string
			args []any
		}{
			// an episode whose sources all go moves as it is (its id with it), unless the other title has it already
			// (a typed title or plot stays its text until that language's is fetched, as the title's own)
			{`UPDATE vod_episodes e SET item_id = $2, added_at = COALESCE(e.added_at, (SELECT i.added_at FROM vod_items i WHERE i.id = $1)),
					own_fields = ARRAY(SELECT f FROM unnest(e.own_fields) f WHERE f NOT IN ('title', 'overview')), found = e.found - 'title' - 'overview'
				WHERE e.item_id = $1 AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id AND f.id = ANY($3))
				AND NOT EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id AND f.id <> ALL($3))
				AND NOT EXISTS (SELECT 1 FROM vod_episodes o WHERE o.item_id = $2 AND o.season = e.season AND o.episode = e.episode)`, []any{itemID, to, ids}},
			// the others get their number in the other title
			{`INSERT INTO vod_episodes (item_id, season, episode, air_date, still, runtime, added_at, own_fields, found)
				SELECT $2, e.season, e.episode, e.air_date, e.still, e.runtime, COALESCE(e.added_at, i.added_at),
					ARRAY(SELECT f FROM unnest(e.own_fields) f WHERE f IN ('air_date', 'still')),
					COALESCE((SELECT jsonb_object_agg(x.key, x.value) FROM jsonb_each(e.found) x WHERE x.key IN ('air_date', 'still')), '{}')
				FROM vod_episodes e JOIN vod_items i ON i.id = e.item_id
				WHERE e.item_id = $1 AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id AND f.id = ANY($3)) ON CONFLICT DO NOTHING`, []any{itemID, to, ids}},
			// a source the other title has already is not doubled; a Created channel shows that one
			{`UPDATE playout_items p SET file_id = o.id FROM vod_files f JOIN vod_files o ON o.item_id = $1 AND o.source_url = f.source_url LEFT JOIN vod_episodes oe ON oe.id = o.episode_id
				WHERE p.file_id = f.id AND f.id = ANY($2) AND f.item_id = $3 AND o.id <> ALL($2)
				AND (f.episode_id IS NULL OR EXISTS (SELECT 1 FROM vod_episodes e WHERE e.id = f.episode_id AND e.season = oe.season AND e.episode = oe.episode))`,
				[]any{to, ids, itemID}},
			{`DELETE FROM vod_files f USING vod_files o LEFT JOIN vod_episodes oe ON oe.id = o.episode_id
				WHERE f.id = ANY($2) AND f.item_id = $3 AND o.item_id = $1 AND o.id <> ALL($2) AND o.source_url = f.source_url
				AND (f.episode_id IS NULL OR EXISTS (SELECT 1 FROM vod_episodes e WHERE e.id = f.episode_id AND e.season = oe.season AND e.episode = oe.episode))`,
				[]any{to, ids, itemID}},
			// old player ids of an episode or film follow the source they stood for when all of it goes
			{`UPDATE vod_files f SET item_id = $1, episode_id = CASE WHEN f.episode_id IS NULL THEN NULL ELSE
				(SELECT n.id FROM vod_episodes e JOIN vod_episodes n ON n.item_id = $1 AND n.season = e.season AND n.episode = e.episode WHERE e.id = f.episode_id) END
				WHERE f.id = ANY($2)`, []any{to, ids}},
			{`UPDATE stream_moved m SET item_id = e.item_id FROM vod_episodes e WHERE e.id = m.episode_id AND e.item_id <> m.item_id`, nil},
			{`UPDATE stream_moved m SET item_id = $2, episode_id = n.id FROM vod_episodes e JOIN vod_episodes n ON n.item_id = $2 AND n.season = e.season AND n.episode = e.episode
				WHERE m.episode_id = e.id AND e.item_id = $1 AND NOT EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id)`, []any{itemID, to}},
			{`UPDATE xui_import_map m SET local_id = n.id FROM vod_episodes e JOIN vod_episodes n ON n.item_id = $2 AND n.season = e.season AND n.episode = e.episode
				WHERE m.kind = 'episode' AND m.local_id = e.id AND e.item_id = $1 AND NOT EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id)`, []any{itemID, to}},
			{`UPDATE playout_items p SET item_id = e.item_id FROM vod_episodes e WHERE e.id = p.episode_id AND p.item_id = $1 AND e.item_id = $2`, []any{itemID, to}},
			{`INSERT INTO vod_item_categories (item_id, category_id) SELECT $1, id FROM categories WHERE name = $2 AND category_type = $3 AND auto_rule IS NULL
				AND NOT EXISTS (SELECT 1 FROM vod_item_categories h WHERE h.item_id = $1) ORDER BY sort_order, id LIMIT 1`, []any{to, group, catType}},
			// its group went to a category of another name: the original's
			{`INSERT INTO vod_item_categories (item_id, category_id, main) SELECT $1, category_id, main FROM vod_item_categories WHERE item_id = $2
				AND NOT EXISTS (SELECT 1 FROM vod_item_categories h WHERE h.item_id = $1)`, []any{to, itemID}},
			// the seasons' own details, for the seasons it got
			{`INSERT INTO vod_seasons (item_id, season, name, overview, poster) SELECT $1, s.season, s.name, s.overview, s.poster FROM vod_seasons s
				WHERE s.item_id = $2 AND EXISTS (SELECT 1 FROM vod_episodes e WHERE e.item_id = $1 AND e.season = s.season) ON CONFLICT DO NOTHING`, []any{to, itemID}},
		} {
			if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
				return nil, mapErr(err)
			}
		}
	}
	if len(made) == 0 {
		return nil, ErrInvalid
	}
	// episodes left without a source, and the title in its own language
	if _, err := tx.Exec(ctx, `DELETE FROM vod_episodes e WHERE e.item_id = $1 AND NOT EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id)
		AND NOT EXISTS (SELECT 1 FROM playout_items p WHERE p.episode_id = e.id)`, itemID); err != nil {
		return nil, mapErr(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM vod_seasons s WHERE s.item_id = $1 AND NOT EXISTS (SELECT 1 FROM vod_episodes e WHERE e.item_id = $1 AND e.season = s.season)`, itemID); err != nil {
		return nil, mapErr(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE vod_items SET language = $2, metadata_error = '', metadata_at = CASE WHEN tmdb_id > 0 THEN NULL ELSE metadata_at END
		WHERE id = $1`, itemID, langs[0].Language); err != nil {
		return nil, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return made, nil
}
