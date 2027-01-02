package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// Remote titles (migration 0124): a library with source 'remote' holds
// movies and series whose files are URLs – what an Xtream UI / XUI One
// panel calls movie and series streams. They are vod_items / vod_episodes
// like scanned ones, so categories, bouquets, metadata and every player API
// treat them alike; only the file row has a source_url instead of a root,
// and it plays through the stream servers it is assigned to, or the panel.

// RemoteTitle is a movie (URL) or a series (Episodes) to add to a remote library.
type RemoteTitle struct {
	Key           string          `json:"key"` // identifies the title in its library (vod_items.folder), e.g. "xui:series:123"; "" = the title and year
	Title         string          `json:"title"`
	OriginalTitle string          `json:"original_title"`
	Year          int             `json:"year"`
	TMDB          int             `json:"tmdb_id"`
	IMDB          string          `json:"imdb_id"`
	TVDB          int             `json:"tvdb_id"` // a series' TVDB id ("{tvdb-…}" in a file's name): looked up at TMDB
	Overview      string          `json:"overview"`
	Poster        string          `json:"poster"`
	Backdrop      string          `json:"backdrop"`
	Genres        []string        `json:"genres"`
	Rating        float32         `json:"rating"`
	Runtime       int             `json:"runtime"` // minutes
	ReleaseDate   *time.Time      `json:"release_date"`
	Actors        string          `json:"actors"`
	Director      string          `json:"director"`
	Trailer       string          `json:"trailer"` // YouTube key
	URL           string          `json:"url"`     // a movie's source
	Container     string          `json:"container"`
	Episodes      []RemoteEpisode `json:"episodes"` // a series' episodes
	// ServerIDs: the servers its files play through (#523; 0 = the main
	// server, none = leave them as they are, new files: the main server).
	ServerIDs []int `json:"server_ids,omitempty"`
	// Request: how a movie's URL is asked for (empty fields keep what is stored).
	Request SourceRequest `json:"-"`
	// Language (a content language, "de-DE") of the group it was imported from
	// ("" = not known): a series or film that is in the library in another
	// language is a title of its own (series: languageKey).
	Language string `json:"-"`
	// ProviderID: whose playlist its files come from (nil = keep / none).
	ProviderID *int64 `json:"-"`
	// SourceName: a movie's name in the playlist ("" = keep).
	SourceName string `json:"-"`
	// Item: the title it is already, also in another library (FindSeries; 0 = by its key).
	Item int64 `json:"-"`
}

// Ref names the title in RemoteResult.ItemIDs: its Key in its Language.
func (t *RemoteTitle) Ref() string { return t.Language + t.Key }

// TitleServers is a title's servers as stored: a stream's or an import's
// servers, the main server as 0 (every title has its servers, #523).
func TitleServers(ids []int) []int {
	if len(ids) == 0 {
		return []int{0}
	}
	return ids
}

// RemoteEpisode is one episode of a remote series.
type RemoteEpisode struct {
	Season    int        `json:"season"`
	Episode   int        `json:"episode"`
	Title     string     `json:"title"`
	Overview  string     `json:"overview"`
	AirDate   *time.Time `json:"air_date"`
	Still     string     `json:"still"`
	Runtime   int        `json:"runtime"` // minutes
	URL       string     `json:"url"`
	Container string     `json:"container"`
	// Key identifies the episode in RemoteResult.EpisodeIDs ("" = not reported).
	Key string `json:"-"`
	// Request: how its URL is asked for (empty fields keep what is stored).
	Request SourceRequest `json:"-"`
	// SourceName: its name in the playlist ("" = keep).
	SourceName string `json:"-"`
}

// RemoteResult says what UpsertRemoteTitles did.
type RemoteResult struct {
	Titles   int `json:"titles"`   // titles seen
	Created  int `json:"created"`  // titles new to the library
	Episodes int `json:"episodes"` // episode files written (series)
	// ItemIDs: the item of each title by its Ref (titles with a Key only).
	ItemIDs map[string]int64 `json:"-"`
	// EpisodeIDs: the episode of each RemoteEpisode by its Key (episodes with a Key only).
	EpisodeIDs map[string]int64 `json:"-"`
}

// EpisodesIn makes the library episodes of one file: a file of several
// ("S01E01E02") plays for each of them. e holds what they share; its title
// and its Key go to the first.
func EpisodesIn(ep vodparse.Episode, e RemoteEpisode) []RemoteEpisode {
	e.Season = ep.Season
	var out []RemoteEpisode
	for _, n := range ep.Numbers() {
		e.Episode = n
		out = append(out, e)
		e.Title, e.Key = "", ""
	}
	return out
}

// ErrNotRemote: the library holds scanned files, not URLs.
var ErrNotRemote = errors.New("the library is not a remote one")

// RemoteKey is the item key for a title without an external id.
func RemoteKey(title string, year int) string {
	k := strings.ToLower(strings.TrimSpace(title))
	if year > 0 {
		k += fmt.Sprintf(" (%d)", year)
	}
	return k
}

// UpsertRemoteTitles adds titles to a remote library, or refreshes ones
// already there (same key): the given details overwrite empty fields and
// the files are added; files and episodes not mentioned stay. TMDB metadata
// is fetched afterwards as for scanned titles (metadata_at stays empty).
func (s *Store) UpsertRemoteTitles(ctx context.Context, libraryID int, titles []RemoteTitle) (*RemoteResult, error) {
	var kind, source string
	if err := s.pool.QueryRow(ctx, `SELECT kind, source FROM vod_libraries WHERE id = $1`, libraryID).Scan(&kind, &source); err != nil {
		return nil, mapErr(err)
	}
	if source != "remote" {
		return nil, ErrNotRemote
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	res, err := upsertRemoteTitles(ctx, tx, libraryID, kind, titles)
	if err != nil {
		return nil, err
	}
	return res, tx.Commit(ctx)
}

// upsertRemoteTitles writes titles to a remote library of the given kind in tx.
func upsertRemoteTitles(ctx context.Context, tx pgx.Tx, libraryID int, kind string, titles []RemoteTitle) (*RemoteResult, error) {
	res := &RemoteResult{ItemIDs: map[string]int64{}, EpisodeIDs: map[string]int64{}}
	for _, t := range titles {
		key := t.Key
		if key == "" {
			key = RemoteKey(t.Title, t.Year)
		}
		if key == "" || strings.TrimSpace(t.Title) == "" {
			continue
		}
		lib := libraryID
		if t.Item > 0 {
			if err := tx.QueryRow(ctx, `SELECT library_id, folder FROM vod_items WHERE id = $1`, t.Item).Scan(&lib, &key); err != nil {
				return nil, mapErr(err)
			}
		} else if t.Language != "" && kind == "series" {
			var err error
			if key, err = languageKey(ctx, tx, libraryID, key, t.Language); err != nil {
				return nil, err
			}
		}
		genres := t.Genres
		if genres == nil {
			genres = []string{}
		}
		var itemID int64
		var inserted bool
		// COALESCE / NULLIF: the given details fill empty fields, never blank filled ones
		if err := tx.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, original_title, year, tmdb_id, imdb_id, overview, poster, backdrop, genres, rating, runtime, release_date, actors, director, trailer, language, tvdb_id)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, 0), NULLIF($7, 0), $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, NULLIF($20, 0))
			ON CONFLICT (library_id, folder) DO UPDATE SET updated_at = now(),
				title = `+own("vod_items", "title", `CASE WHEN vod_items.metadata_at IS NULL AND cardinality(vod_items.genre_ids) = 0 THEN EXCLUDED.title ELSE vod_items.title END`)+`,
				original_title = COALESCE(NULLIF(vod_items.original_title, ''), EXCLUDED.original_title),
				year = `+own("vod_items", "year", `COALESCE(vod_items.year, EXCLUDED.year)`)+`, tmdb_id = COALESCE(vod_items.tmdb_id, EXCLUDED.tmdb_id),
				imdb_id = COALESCE(NULLIF(vod_items.imdb_id, ''), EXCLUDED.imdb_id), tvdb_id = COALESCE(vod_items.tvdb_id, EXCLUDED.tvdb_id), overview = `+own("vod_items", "overview", `COALESCE(NULLIF(vod_items.overview, ''), EXCLUDED.overview)`)+`,
				poster = `+own("vod_items", "poster", `COALESCE(NULLIF(vod_items.poster, ''), EXCLUDED.poster)`)+`,
				backdrop = `+own("vod_items", "backdrop", `COALESCE(NULLIF(vod_items.backdrop, ''), EXCLUDED.backdrop)`)+`,
				genres = `+own("vod_items", "genres", `CASE WHEN cardinality(vod_items.genres) = 0 THEN EXCLUDED.genres ELSE vod_items.genres END`)+`,
				rating = `+own("vod_items", "rating", `CASE WHEN vod_items.rating = 0 THEN EXCLUDED.rating ELSE vod_items.rating END`)+`,
				runtime = `+own("vod_items", "runtime", `CASE WHEN vod_items.runtime = 0 THEN EXCLUDED.runtime ELSE vod_items.runtime END`)+`,
				release_date = `+own("vod_items", "release_date", `COALESCE(vod_items.release_date, EXCLUDED.release_date)`)+`,
				actors = `+own("vod_items", "actors", `COALESCE(NULLIF(vod_items.actors, ''), EXCLUDED.actors)`)+`,
				director = `+own("vod_items", "director", `COALESCE(NULLIF(vod_items.director, ''), EXCLUDED.director)`)+`,
				trailer = `+own("vod_items", "trailer", `COALESCE(NULLIF(vod_items.trailer, ''), EXCLUDED.trailer)`)+`,
				language = COALESCE(NULLIF(vod_items.language, ''), EXCLUDED.language)
			RETURNING id, (xmax = 0)`,
			lib, kind, key, strings.TrimSpace(t.Title), t.OriginalTitle, t.Year, t.TMDB, t.IMDB, t.Overview, t.Poster, t.Backdrop, genres, t.Rating, t.Runtime, t.ReleaseDate, t.Actors, t.Director, t.Trailer, t.Language, t.TVDB).
			Scan(&itemID, &inserted); err != nil {
			return nil, mapErr(err)
		}
		res.Titles++
		if t.Key != "" {
			res.ItemIDs[t.Ref()] = itemID
		}
		if inserted {
			res.Created++
		}
		if kind == "movie" {
			if t.URL != "" {
				if err := upsertRemoteFile(ctx, tx, remoteFile{item: itemID, url: t.URL, name: t.SourceName, container: t.Container, runtimeMin: t.Runtime, servers: t.ServerIDs, provider: t.ProviderID, req: t.Request}); err != nil {
					return nil, err
				}
			}
			continue
		}
		added := false // an episode the series did not have
		for _, e := range t.Episodes {
			if e.URL == "" || e.Season < 0 || e.Episode < 0 {
				continue
			}
			var epID int64
			var newEp bool
			if err := tx.QueryRow(ctx, `INSERT INTO vod_episodes (item_id, season, episode, title, overview, air_date, still, runtime)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
				ON CONFLICT (item_id, season, episode) DO UPDATE SET
					title = `+own("vod_episodes", "title", `COALESCE(NULLIF(vod_episodes.title, ''), EXCLUDED.title)`)+`,
					overview = `+own("vod_episodes", "overview", `COALESCE(NULLIF(vod_episodes.overview, ''), EXCLUDED.overview)`)+`,
					air_date = `+own("vod_episodes", "air_date", `COALESCE(vod_episodes.air_date, EXCLUDED.air_date)`)+`,
					still = `+own("vod_episodes", "still", `COALESCE(NULLIF(vod_episodes.still, ''), EXCLUDED.still)`)+`,
					runtime = CASE WHEN vod_episodes.runtime = 0 THEN EXCLUDED.runtime ELSE vod_episodes.runtime END
				RETURNING id, (xmax = 0)`, itemID, e.Season, e.Episode, e.Title, e.Overview, e.AirDate, e.Still, e.Runtime).Scan(&epID, &newEp); err != nil {
				return nil, mapErr(err)
			}
			if err := upsertRemoteFile(ctx, tx, remoteFile{item: itemID, episode: epID, url: e.URL, name: e.SourceName, container: e.Container, runtimeMin: e.Runtime, servers: t.ServerIDs, provider: t.ProviderID, req: e.Request}); err != nil {
				return nil, err
			}
			if e.Key != "" {
				res.EpisodeIDs[e.Key] = epID
			}
			res.Episodes++
			added = added || newEp
		}
		if added && !inserted {
			// the series is updated; one matched before asks TMDB again: its new episodes have no title, text and date yet
			if _, err := tx.Exec(ctx, `UPDATE vod_items SET content_at = now(),
				metadata_at = CASE WHEN tmdb_id > 0 AND metadata_error = '' THEN NULL ELSE metadata_at END WHERE id = $1`, itemID); err != nil {
				return nil, err
			}
		}
	}
	return res, nil
}

// FindSeries sets Item of the series that are in a library of URLs already,
// whichever it is: an operator may have moved them. A series is the same one
// by its title (key or name) in the same language, and by an episode's URL or
// – when libraryID, where it would go, has none of that key – its provider.
// A series stored without a language goes to one language only: the one with
// the most of its URLs.
func (s *Store) FindSeries(ctx context.Context, libraryID int, titles []RemoteTitle) error {
	var urls, keys []string
	byURL, byKey := map[string][]int{}, map[string][]int{}
	for i := range titles {
		t := &titles[i]
		byKey[t.Key] = append(byKey[t.Key], i)
		keys = append(keys, t.Key)
		if t.Language != "" {
			keys = append(keys, t.Key+" {"+short(t.Language)+"}")
		}
		for _, e := range t.Episodes {
			byURL[e.URL] = append(byURL[e.URL], i)
			urls = append(urls, e.URL)
		}
	}
	rows, err := s.pool.Query(ctx, `WITH hits AS (
			SELECT f.item_id, u FROM vod_files f, unnest(ARRAY[f.source_url, f.playlist_url]) u
			WHERE f.root_id IS NULL AND f.episode_id IS NOT NULL AND u <> '' AND u = ANY($1)),
		of AS (SELECT item_id, array_agg(u) AS urls FROM hits GROUP BY item_id)
		SELECT i.id, i.library_id, i.folder, i.title, i.original_title, COALESCE(i.year, 0), i.language, COALESCE(of.urls, '{}'),
			COALESCE((SELECT array_agg(DISTINCT COALESCE(f.playlist_provider_id, f.provider_id)) FROM vod_files f WHERE f.item_id = i.id), '{}')
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id AND l.source = 'remote' LEFT JOIN of ON of.item_id = i.id
		WHERE i.kind = 'series' AND (i.folder = ANY($2) OR of.item_id IS NOT NULL) ORDER BY i.id`, urls, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	type found struct { // a title and a series it may be
		title, hits int
		item        int64
		exact       bool // the series says its language
	}
	var addressed, provided []found
	here := make([]bool, len(titles))
	for rows.Next() {
		var id int64
		var lib, year int
		var folder, title, original, lang string
		var links []string
		var providers []*int64
		if err := rows.Scan(&id, &lib, &folder, &title, &original, &year, &lang, &links, &providers); err != nil {
			return err
		}
		base := folder
		if n := len(base); n > 5 && strings.HasSuffix(base, "}") && base[n-5:n-3] == " {" {
			base = base[:n-5]
		}
		same := func(t *RemoteTitle) bool {
			if lang != "" && t.Language != "" && short(lang) != short(t.Language) {
				return false
			}
			m := matchTitle(t.Title)
			if t.Year == 0 && year > 0 && m == matchTitle(title+" "+strconv.Itoa(year)) {
				return true // "Harbour 2049", once read as a title of that year
			}
			return base == t.Key || m != "" && (matchTitle(title) == m || matchTitle(original) == m)
		}
		hits := map[int]int{}
		for _, u := range links {
			for _, i := range byURL[u] {
				hits[i]++
			}
		}
		for i, n := range hits {
			if same(&titles[i]) {
				addressed = append(addressed, found{i, n, id, lang != ""})
			}
		}
		for _, i := range byKey[base] {
			if t := &titles[i]; same(t) {
				here[i] = here[i] || lib == libraryID
				for _, p := range providers {
					if p != nil && t.ProviderID != nil && *p == *t.ProviderID {
						provided = append(provided, found{title: i, item: id, exact: lang != ""})
					}
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range titles {
		titles[i].Item = 0
	}
	claimed := map[int64]string{} // series without a language: the one it gets
	claim := func(list []found) {
		slices.SortStableFunc(list, func(a, b found) int {
			if a.hits != b.hits {
				return b.hits - a.hits
			}
			if a.exact != b.exact {
				return map[bool]int{true: -1, false: 1}[a.exact]
			}
			return cmp.Compare(a.item, b.item)
		})
		for _, f := range list {
			t := &titles[f.title]
			if t.Item != 0 {
				continue
			}
			if !f.exact && t.Language != "" {
				if l := claimed[f.item]; l != "" && l != short(t.Language) {
					continue
				}
				claimed[f.item] = short(t.Language)
			}
			t.Item = f.item
		}
	}
	claim(addressed)
	provided = slices.DeleteFunc(provided, func(f found) bool { return here[f.title] })
	claim(provided)
	return nil
}

// languageKey is the item key of a title in a language: its plain key while
// no title of another language has it, else "<key> {en}". A title stored
// before languages were (language "") counts as the same one.
func languageKey(ctx context.Context, tx pgx.Tx, libraryID int, key, language string) (string, error) {
	own := key + " {" + strings.ToLower(language[:2]) + "}"
	rows, err := tx.Query(ctx, `SELECT folder, language FROM vod_items WHERE library_id = $1 AND folder IN ($2, $3)`, libraryID, key, own)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	out := key
	for rows.Next() {
		var folder, l string
		if err := rows.Scan(&folder, &l); err != nil {
			return "", err
		}
		if folder == own {
			out = own
		} else if l != "" && !strings.EqualFold(l[:2], language[:2]) {
			out = own
		}
	}
	return out, rows.Err()
}

// remoteFile is one source of a remote title (upsertRemoteFile).
type remoteFile struct {
	item, episode int64 // episode 0 = a film
	url, name     string
	container     string
	runtimeMin    int
	servers       []int // nil = keep; new files: the main server
	provider      *int64
	req           SourceRequest
}

func upsertRemoteFile(ctx context.Context, tx pgx.Tx, f remoteFile) error {
	if f.container == "" {
		f.container = ContainerOf(f.url)
	}
	var ids []int32 // nil: keep (NULL)
	if len(f.servers) > 0 {
		ids = make([]int32, len(f.servers))
		for i, n := range f.servers {
			ids[i] = int32(n)
		}
	}
	headers := f.req.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	// a link edited by hand (its playlist_url is this one): the playlist's does not come back beside it
	_, err := tx.Exec(ctx, `WITH edited AS (UPDATE vod_files SET server_ids = COALESCE($6::int[], server_ids), playlist_provider_id = COALESCE($10::bigint, playlist_provider_id),
				source_name = COALESCE(NULLIF($11::text, ''), source_name), source_reused = false
			WHERE item_id = $1 AND COALESCE(episode_id, 0) = $2 AND root_id IS NULL AND playlist_url = $4 AND $4 <> '' RETURNING 1)
		INSERT INTO vod_files (root_id, rel_path, size, mtime, item_id, episode_id, container, source_url, duration_ms, server_ids,
			source_user_agent, source_referer, source_headers, provider_id, source_name)
		SELECT NULL, '', 0, 0, $1::bigint, NULLIF($2::bigint, 0), $3::text, $4::text, $5::bigint, COALESCE($6::int[], '{}'), $7::text, $8::text, $9::jsonb, $10::bigint, $11::text
		WHERE NOT EXISTS (SELECT 1 FROM edited)
		ON CONFLICT (item_id, COALESCE(episode_id, 0), source_url) WHERE root_id IS NULL
		DO UPDATE SET container = EXCLUDED.container, duration_ms = CASE WHEN vod_files.duration_ms > 0 THEN vod_files.duration_ms ELSE EXCLUDED.duration_ms END,
			server_ids = COALESCE($6::int[], vod_files.server_ids),
			source_user_agent = COALESCE(NULLIF(EXCLUDED.source_user_agent, ''), vod_files.source_user_agent),
			source_referer = COALESCE(NULLIF(EXCLUDED.source_referer, ''), vod_files.source_referer),
			source_headers = CASE WHEN EXCLUDED.source_headers = '{}' THEN vod_files.source_headers ELSE EXCLUDED.source_headers END,
			provider_id = COALESCE(EXCLUDED.provider_id, vod_files.provider_id),
			source_name = COALESCE(NULLIF(EXCLUDED.source_name, ''), vod_files.source_name), source_reused = false`,
		f.item, f.episode, strings.ToLower(f.container), f.url, int64(f.runtimeMin)*60_000, ids, f.req.UserAgent, f.req.Referer, headers, f.provider, f.name)
	return mapErr(err)
}

// SetTitleServers sets the servers of titles' URLs (#523; none or 0 = the
// main server): the films and episodes play through them. Their own files
// stay where they are. How many titles.
func (s *Store) SetTitleServers(ctx context.Context, itemIDs []int64, servers []int) (int64, error) {
	ids := make([]int32, 0, len(servers))
	for _, n := range TitleServers(servers) {
		ids = append(ids, int32(n))
	}
	var n int64
	err := s.pool.QueryRow(ctx, `WITH u AS (UPDATE vod_files SET server_ids = $2 WHERE item_id = ANY($1) AND root_id IS NULL AND source_url NOT LIKE 'engine://%' RETURNING item_id)
		SELECT count(DISTINCT item_id) FROM u`, itemIDs, ids).Scan(&n)
	return n, err
}

// ContainerOf guesses the container from a URL's extension (mp4, mkv, …; "" unknown).
func ContainerOf(u string) string {
	p := u
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	i := strings.LastIndex(p, ".")
	if i < 0 || len(p)-i > 6 {
		return ""
	}
	ext := strings.ToLower(p[i+1:])
	switch ext {
	case "mp4", "mkv", "avi", "m4v", "mov", "ts", "m3u8", "webm", "flv", "wmv", "mpg", "mpeg":
		return ext
	}
	return ""
}

// DeleteRemoteTitle removes a remote title with its episodes and files.
func (s *Store) DeleteRemoteTitle(ctx context.Context, itemID int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM vod_items i USING vod_libraries l WHERE i.id = $1 AND l.id = i.library_id AND l.source = 'remote'`, itemID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
