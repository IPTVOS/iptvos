package store

import (
	"context"
	"strconv"
	"time"
)

// Titles: the movies (or series) of every library of a kind in one list.
// Movies also hold the VOD streams (M3U, provider or
// added by hand): players get them as movies too, so the operator finds every
// movie here, each with its source (#450).

// Title sources (Title.Source, TitleQuery.Source). Nothing is moved between
// them: the list only tells where each title comes from (#450).
const (
	SourceFiles    = "files"    // VOD OS: files on the servers' disks
	SourceRemote   = "remote"   // a remote library's URL (series of a playlist import, or added by hand)
	SourceXUI      = "xui"      // brought by the XUI importer (a remote title or a VOD stream)
	SourceProvider = "provider" // a VOD stream of a provider line (Streams › Providers)
	SourceM3U      = "m3u"      // a VOD stream of a one-off playlist import, or added by hand
	// SourceStream filters every VOD stream (provider, M3U and XUI ones).
	SourceStream = "stream"
	// SourceExternal filters everything played from a URL elsewhere (remote,
	// XUI, provider and M3U): the "M3U" badge of the list (#516).
	SourceExternal = "external"
)

// Title is one row of the list.
type Title struct {
	Key         string  `json:"key"` // "<library>:<tmdb>", "item:<id>" or "stream:<id>"
	LibraryID   int     `json:"library_id"`
	LibraryName string  `json:"library_name"`
	Kind        string  `json:"kind"`
	TMDB        int     `json:"tmdb_id"`
	Title       string  `json:"title"`
	Year        *int    `json:"year"`
	Poster      string  `json:"poster"`
	Rating      float64 `json:"rating"`
	ItemID      *int64  `json:"item_id"`
	StreamID    *int64  `json:"stream_id"`          // a VOD stream (source "stream")
	Source      string  `json:"source"`             // files | remote | xui | provider | m3u
	Provider    string  `json:"provider,omitempty"` // a provider's VOD stream: the provider's name
	// Servers it plays from (#523): the servers holding its files, a remote
	// title's or a VOD stream's servers; 0 = the main server
	Servers  []int     `json:"servers"`
	NoMatch  bool      `json:"no_match"` // TMDB found nothing for the folder
	Files    int       `json:"files"`
	Bytes    int64     `json:"bytes"`
	MaxRes   int       `json:"max_resolution"`
	Episodes int       `json:"episodes"` // series: episodes with a file
	Requests int       `json:"requests"` // open requests
	Viewers  int       `json:"viewers"`  // lines watching it now (admin.fillViewers)
	AddedAt  time.Time `json:"added_at"`
	// library titles (admin.placeTitles): the best file and where players find it
	Stream     *TitleStream `json:"stream,omitempty"`
	Categories []TitlePlace `json:"categories,omitempty"`
	Bouquets   []TitlePlace `json:"bouquets,omitempty"`
}

// TitleQuery filters the list. State: all | library | nomatch | empty.
// Res: ” | 2160 | 1080 | 720 | sd (the best file).
type TitleQuery struct {
	Kind      string
	LibraryID int
	Q         string
	State     string
	Res       string
	NodeID    int    // titles with files on this server (0 = any)
	Source    string // "" = any, else one of the Source… values
	Sort      string // added | title | year | rating | size
	Limit     int
	Offset    int
}

// titlesBase: the library items, each with its files (count, bytes, best
// resolution, episodes with a file), and the VOD streams.
const titlesBase = `
WITH it AS (
	SELECT i.id, i.library_id, i.tmdb_id, i.title, i.year, i.poster, i.rating, i.added_at, (i.metadata_error <> '' AND i.metadata_at IS NOT NULL) AS no_match, -- a temporary TMDB error is tried again, not a failed match
		
		COALESCE(f.n, 0) AS files, COALESCE(f.bytes, 0) AS bytes, COALESCE(f.res, 0) AS res, COALESCE(f.eps, 0) AS eps, f.nodes,
		CASE WHEN l.source <> 'remote' THEN 'files'
			WHEN EXISTS (SELECT 1 FROM xui_import_map m WHERE m.kind = $1 AND m.local_id = i.id) THEN 'xui'
			WHEN EXISTS (SELECT 1 FROM vod_files pf WHERE pf.item_id = i.id AND pf.provider_id IS NOT NULL) THEN 'provider'
			WHEN EXISTS (SELECT 1 FROM stream_moved sm WHERE sm.item_id = i.id) THEN 'm3u' -- a moved VOD stream (#516)
			ELSE 'remote' END AS source
	FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
	LEFT JOIN LATERAL (SELECT count(*) AS n, sum(vf.size)::bigint AS bytes, max(vf.resolution) AS res, count(DISTINCT vf.episode_id) AS eps,
		-- the servers: those holding its files, and those a remote title plays through (#516)
		ARRAY(SELECT DISTINCT x FROM unnest(array_remove(array_agg(r.node_id), NULL) ||
			COALESCE((SELECT array_agg(sv) FROM vod_files vs, unnest(vs.server_ids) sv WHERE vs.item_id = i.id), '{}')) x) AS nodes
		FROM vod_files vf LEFT JOIN vod_roots r ON r.id = vf.root_id WHERE vf.item_id = i.id) f ON true
	WHERE l.kind = $1
), t AS (
	SELECT it.library_id, COALESCE(it.tmdb_id, 0) AS tmdb_id, it.title, it.year, COALESCE(it.poster, '') AS poster, COALESCE(it.rating, 0) AS rating,
		it.id AS item_id, it.no_match, it.added_at, it.files, it.bytes, it.res, it.eps, COALESCE(it.nodes, '{}') AS nodes,
		it.source, NULL::bigint AS stream_id
	FROM it
	UNION ALL
	-- the VOD streams (movies only; adult ones stay with the adult area)
	SELECT 0, 0, s.name, NULL::int, s.logo_url, 0, NULL::bigint, false, s.created_at,
		1, 0::bigint, 0, 0, '{0}'::int[], -- a VOD stream plays from its source (the main server's filter)
		CASE WHEN EXISTS (SELECT 1 FROM xui_import_map m WHERE m.kind = 'stream' AND m.local_id = s.id) THEN 'xui'
			WHEN s.provider_id IS NOT NULL THEN 'provider' ELSE 'm3u' END, s.id
	FROM streams s
	WHERE $1 = 'movie' AND s.stream_type = 'vod'
		AND NOT EXISTS (SELECT 1 FROM stream_categories sc JOIN categories c ON c.id = sc.category_id WHERE sc.stream_id = s.id AND c.is_adult)
)`

// the common filter on $2 (library), $3 (search), $4 (server)
const titleScope = ` WHERE ($2 = 0 OR t.library_id = $2) AND ($2 <> 0 OR t.library_id NOT IN (SELECT id FROM vod_libraries WHERE adult)) AND ($3 = '' OR t.title ILIKE '%' || $3 || '%') AND ($4 = 0 OR $4 = ANY(t.nodes))`

// sourceWhere: the source filter (a fixed value, never the request's text).
func sourceWhere(q TitleQuery) string {
	switch q.Source {
	case SourceFiles, SourceRemote, SourceXUI, SourceProvider, SourceM3U:
		return ` AND t.source = '` + q.Source + `'`
	case SourceStream:
		return ` AND t.stream_id IS NOT NULL`
	case SourceExternal:
		return ` AND t.source <> 'files'`
	}
	return ""
}

func titleWhere(q TitleQuery) string {
	where := titleScope + sourceWhere(q)
	switch q.State {
	case "library":
		where += ` AND (t.item_id IS NOT NULL OR t.stream_id IS NOT NULL)`
	case "nomatch":
		where += ` AND t.no_match`
	case "empty":
		where += ` AND t.files = 0`
	}
	switch q.Res {
	case "2160":
		where += ` AND t.res >= 2160`
	case "1080":
		where += ` AND t.res >= 1080 AND t.res < 2160`
	case "720":
		where += ` AND t.res >= 720 AND t.res < 1080`
	case "sd":
		where += ` AND t.files > 0 AND t.res < 720 AND t.source = 'files'` // a URL's quality is not known
	}
	return where
}

// TitleCounts: how many titles each state filter holds (the filter chips),
// and each source ("source:<name>", counted without the source filter).
func (s *Store) TitleCounts(ctx context.Context, q TitleQuery) (map[string]int, error) {
	out := map[string]int{}
	var sf, sr, sx, sp, sm, ss, se int
	if err := s.pool.QueryRow(ctx, titlesBase+`SELECT count(*) FILTER (WHERE t.source = 'files'), count(*) FILTER (WHERE t.source = 'remote'),
		count(*) FILTER (WHERE t.source = 'xui'), count(*) FILTER (WHERE t.source = 'provider'), count(*) FILTER (WHERE t.source = 'm3u'),
		count(*) FILTER (WHERE t.stream_id IS NOT NULL), count(*) FILTER (WHERE t.source <> 'files')
		FROM t`+titleScope, q.Kind, q.LibraryID, q.Q, q.NodeID).Scan(&sf, &sr, &sx, &sp, &sm, &ss, &se); err != nil {
		return nil, err
	}
	out["source:"+SourceFiles], out["source:"+SourceRemote], out["source:"+SourceXUI] = sf, sr, sx
	out["source:"+SourceProvider], out["source:"+SourceM3U], out["source:"+SourceStream] = sp, sm, ss
	out["source:"+SourceExternal] = se
	var all, lib, nomatch, empty int
	err := s.pool.QueryRow(ctx, titlesBase+`SELECT count(*), count(*) FILTER (WHERE t.item_id IS NOT NULL OR t.stream_id IS NOT NULL),
		count(*) FILTER (WHERE t.no_match), count(*) FILTER (WHERE t.files = 0)
		FROM t`+titleScope+sourceWhere(q), q.Kind, q.LibraryID, q.Q, q.NodeID).
		Scan(&all, &lib, &nomatch, &empty)
	out["all"], out["library"], out["nomatch"], out["empty"] = all, lib, nomatch, empty
	return out, err
}

// TitleStats: the numbers above the list (Radarr / Sonarr style).
type TitleStats struct {
	Titles    int            `json:"titles"`
	InLibrary int            `json:"in_library"` // playable: library titles and VOD streams – the count shown everywhere
	Files     int            `json:"files"`
	Bytes     int64          `json:"bytes"`
	Episodes  int            `json:"episodes"` // series: episodes with a file
	Res       map[string]int `json:"res"`      // titles by their best file
	Servers   []TitleServer  `json:"servers"`
}

// TitleServer: what a kind takes on one server.
type TitleServer struct {
	NodeID int    `json:"node_id"`
	Name   string `json:"name"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
}

func (s *Store) TitleStats(ctx context.Context, q TitleQuery) (*TitleStats, error) {
	st := &TitleStats{Res: map[string]int{}, Servers: []TitleServer{}}
	var r4, r10, r7, rsd int
	if err := s.pool.QueryRow(ctx, titlesBase+`SELECT count(*), count(*) FILTER (WHERE t.item_id IS NOT NULL OR t.stream_id IS NOT NULL),
		COALESCE(sum(t.files) FILTER (WHERE t.stream_id IS NULL), 0), COALESCE(sum(t.bytes), 0)::bigint, COALESCE(sum(t.eps), 0),
		count(*) FILTER (WHERE t.res >= 2160), count(*) FILTER (WHERE t.res >= 1080 AND t.res < 2160), count(*) FILTER (WHERE t.res >= 720 AND t.res < 1080),
		count(*) FILTER (WHERE t.files > 0 AND t.res < 720 AND t.source = 'files')
		FROM t`+titleScope, q.Kind, q.LibraryID, q.Q, q.NodeID).Scan(&st.Titles, &st.InLibrary, &st.Files, &st.Bytes, &st.Episodes,
		&r4, &r10, &r7, &rsd); err != nil {
		return nil, err
	}
	st.Res["2160"], st.Res["1080"], st.Res["720"], st.Res["sd"] = r4, r10, r7, rsd
	rows, err := s.pool.Query(ctx, `SELECT r.node_id, n.name, count(*), COALESCE(sum(f.size), 0)::bigint FROM vod_files f JOIN vod_roots r ON r.id = f.root_id
		JOIN nodes n ON n.id = r.node_id JOIN vod_libraries l ON l.id = r.library_id WHERE l.kind = $1 AND ($2 = 0 OR l.id = $2) AND ($2 <> 0 OR NOT l.adult) GROUP BY r.node_id, n.name ORDER BY n.name`, q.Kind, q.LibraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x TitleServer
		if err := rows.Scan(&x.NodeID, &x.Name, &x.Files, &x.Bytes); err != nil {
			return nil, err
		}
		st.Servers = append(st.Servers, x)
	}
	return st, rows.Err()
}

func titleOrder(sort, a string) string {
	switch sort {
	case "title":
		return ` ORDER BY lower(` + a + `.title), ` + a + `.year`
	case "year":
		return ` ORDER BY ` + a + `.year DESC NULLS LAST, lower(` + a + `.title)`
	case "rating":
		return ` ORDER BY ` + a + `.rating DESC, lower(` + a + `.title)`
	case "size":
		return ` ORDER BY ` + a + `.bytes DESC, lower(` + a + `.title)`
	}
	return ` ORDER BY ` + a + `.added_at DESC NULLS LAST, ` + a + `.title`
}

// Titles pages through the list.
func (s *Store) Titles(ctx context.Context, q TitleQuery) ([]Title, int, error) {
	where := titleWhere(q)
	var total int
	if err := s.pool.QueryRow(ctx, titlesBase+`SELECT count(*) FROM t`+where, q.Kind, q.LibraryID, q.Q, q.NodeID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, titlesBase+`, page AS (SELECT * FROM t`+where+titleOrder(q.Sort, "t")+` LIMIT $5 OFFSET $6)
		SELECT p.library_id, COALESCE(l.name, ''), p.tmdb_id, p.title, p.year, p.poster, p.rating, p.item_id, p.stream_id, p.source, p.no_match, p.added_at,
			p.files, p.bytes, p.res, p.eps,
			COALESCE((SELECT count(*) FROM requests r WHERE r.kind = $1 AND p.tmdb_id > 0 AND r.tmdb_id = p.tmdb_id AND r.status = 'pending'), 0),
			COALESCE((SELECT pr.name FROM streams s JOIN providers pr ON pr.id = s.provider_id WHERE s.id = p.stream_id),
				(SELECT pr.name FROM vod_files pf JOIN providers pr ON pr.id = pf.provider_id WHERE pf.item_id = p.item_id LIMIT 1), ''),
			p.nodes
		FROM page p LEFT JOIN vod_libraries l ON l.id = p.library_id`+titleOrder(q.Sort, "p"), q.Kind, q.LibraryID, q.Q, q.NodeID, q.Limit, q.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Title{}
	for rows.Next() {
		var t Title
		var added *time.Time
		var servers []int32
		if err := rows.Scan(&t.LibraryID, &t.LibraryName, &t.TMDB, &t.Title, &t.Year, &t.Poster, &t.Rating, &t.ItemID, &t.StreamID, &t.Source, &t.NoMatch, &added,
			&t.Files, &t.Bytes, &t.MaxRes, &t.Episodes, &t.Requests, &t.Provider, &servers); err != nil {
			return nil, 0, err
		}
		t.Kind = q.Kind
		t.Servers = make([]int, len(servers))
		for i, n := range servers {
			t.Servers[i] = int(n)
		}
		if added != nil {
			t.AddedAt = *added
		}
		switch {
		case t.StreamID != nil:
			t.Key = "stream:" + itoa64(*t.StreamID)
		case t.TMDB > 0:
			t.Key = itoa(t.LibraryID) + ":" + itoa(t.TMDB)
		case t.ItemID != nil:
			t.Key = "item:" + itoa64(*t.ItemID)
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func itoa(n int) string     { return strconv.Itoa(n) }
func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

// ItemIDFor: the library item of a title (0 = none).
func (s *Store) ItemIDFor(ctx context.Context, libraryID, tmdbID int) int64 {
	var id int64
	_ = s.pool.QueryRow(ctx, `SELECT id FROM vod_items WHERE library_id = $1 AND tmdb_id = $2 ORDER BY id LIMIT 1`, libraryID, tmdbID).Scan(&id)
	return id
}

// ItemFile: a file of a library item with where it is.
type ItemFile struct {
	ID        int64
	RootID    int
	Root      string
	NodeID    int
	LibraryID int
	RelPath   string
	Size      int64
}

// FilesOfItems: every file of the items (for deleting them).
func (s *Store) FilesOfItems(ctx context.Context, itemIDs []int64) ([]ItemFile, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.id, f.root_id, r.root, r.node_id, r.library_id, f.rel_path, f.size FROM vod_files f JOIN vod_roots r ON r.id = f.root_id
		WHERE f.item_id = ANY($1)`, itemIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ItemFile
	for rows.Next() {
		var f ItemFile
		if err := rows.Scan(&f.ID, &f.RootID, &f.Root, &f.NodeID, &f.LibraryID, &f.RelPath, &f.Size); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// NoMatch: what needs a hand, outside the adult libraries – titles TMDB found
// nothing for (movies, series; matched by hand on the title) and files a
// library scan could not put into a title (Libraries). The
// sidebar shows them as counters.
type NoMatch struct {
	Movies int `json:"nomatch_movies"`
	Series int `json:"nomatch_series"`
	Files  int `json:"nomatch_files"`
}

func (s *Store) NoMatchCounts(ctx context.Context) (NoMatch, error) {
	var n NoMatch
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id WHERE NOT l.adult AND l.kind = 'movie' AND i.metadata_error <> '' AND i.metadata_at IS NOT NULL),
		(SELECT count(*) FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id WHERE NOT l.adult AND l.kind = 'series' AND i.metadata_error <> '' AND i.metadata_at IS NOT NULL),
		(SELECT count(*) FROM vod_files f JOIN vod_roots r ON r.id = f.root_id JOIN vod_libraries l ON l.id = r.library_id
			WHERE NOT l.adult AND (f.item_id IS NULL OR (l.kind = 'series' AND f.episode_id IS NULL)))`).Scan(&n.Movies, &n.Series, &n.Files)
	return n, err
}
