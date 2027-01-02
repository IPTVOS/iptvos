package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- nodes (load balancers / storage servers) ------------------------------------

type Node struct {
	ID         int             `json:"id"`
	Name       string          `json:"name"`
	APIURL     string          `json:"api_url"`
	PublicURL  string          `json:"public_url"`
	SecretEnc  string          `json:"-"`
	Enabled    bool            `json:"enabled"`
	LastSeenAt *time.Time      `json:"last_seen_at"`
	Info       json.RawMessage `json:"info"`
	LastError  string          `json:"last_error"`
	CreatedAt  time.Time       `json:"created_at"`
	// Set up and managed by the panel over SSH.
	Managed     bool   `json:"managed"`
	SSHHost     string `json:"ssh_host"`
	SSHPort     int    `json:"ssh_port"`
	SSHUser     string `json:"ssh_user"`
	SSHHostKey  string `json:"-"`
	Roots       string `json:"roots"` // "id=/path;…"
	SetupStatus string `json:"setup_status"`
	SetupLog    string `json:"setup_log"`
	// StreamURL overrides where players reach the server's live channels
	// ("" = the public URL with HTTPS, else port 8888 of its host).
	StreamURL string `json:"stream_url"`
	// Load balancing: preferred viewer countries (empty = everyone) and limits (0 = none).
	Countries  []string `json:"countries"`
	MaxViewers int      `json:"max_viewers"`
	MaxMbps    int      `json:"max_mbps"`
	// VOD: library folders run on this server (else live only).
	VOD bool `json:"vod"`
	// TSPassthrough: live TS without RTSP – the ingest writes MPEG-TS to the
	// delivery's socket too, every stream copied (IPT-286).
	TSPassthrough bool `json:"ts_passthrough"`
}

// nodeCols reads a server with its status (node_status: what its agent reported).
const nodeCols = `SELECT id, name, api_url, public_url, secret_enc, enabled, last_seen_at, COALESCE(info, '{}'), COALESCE(last_error, ''), created_at,
	managed, ssh_host, ssh_port, ssh_user, ssh_host_key, roots, setup_status, setup_log, stream_url, countries, max_viewers, max_mbps, vod, ts_passthrough
	FROM nodes LEFT JOIN node_status ON node_status.node_id = nodes.id`

func scanNode(row pgx.Row) (*Node, error) {
	var n Node
	if err := row.Scan(&n.ID, &n.Name, &n.APIURL, &n.PublicURL, &n.SecretEnc, &n.Enabled, &n.LastSeenAt, &n.Info, &n.LastError, &n.CreatedAt,
		&n.Managed, &n.SSHHost, &n.SSHPort, &n.SSHUser, &n.SSHHostKey, &n.Roots, &n.SetupStatus, &n.SetupLog, &n.StreamURL, &n.Countries, &n.MaxViewers, &n.MaxMbps, &n.VOD, &n.TSPassthrough); err != nil {
		return nil, mapErr(err)
	}
	return &n, nil
}

func (s *Store) NodeByID(ctx context.Context, id int) (*Node, error) {
	return scanNode(s.pool.QueryRow(ctx, nodeCols+` WHERE id = $1`, id))
}

type NodeInput struct {
	Name       *string
	APIURL     *string
	PublicURL  *string
	SecretEnc  *string
	Enabled    *bool
	StreamURL  *string
	Countries  *[]string
	MaxViewers *int
	MaxMbps    *int
	// TSPassthrough: see Node.
	TSPassthrough *bool
}

func (s *Store) CreateNode(ctx context.Context, in NodeInput) (*Node, error) {
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	var id int
	if err := s.pool.QueryRow(ctx, `INSERT INTO nodes (name, api_url, public_url, secret_enc, enabled, stream_url) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		deref(in.Name), deref(in.APIURL), deref(in.PublicURL), deref(in.SecretEnc), enabled, deref(in.StreamURL)).Scan(&id); err != nil {
		return nil, mapErr(err)
	}
	return s.NodeByID(ctx, id)
}

func (s *Store) UpdateNode(ctx context.Context, id int, in NodeInput) (*Node, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE nodes SET name = COALESCE($2, name), api_url = COALESCE($3, api_url),
		public_url = COALESCE($4, public_url), secret_enc = COALESCE($5, secret_enc), enabled = COALESCE($6, enabled),
		stream_url = COALESCE($7, stream_url), countries = COALESCE($8, countries), max_viewers = COALESCE($9, max_viewers),
		max_mbps = COALESCE($10, max_mbps), ts_passthrough = COALESCE($11, ts_passthrough) WHERE id = $1`,
		id, in.Name, in.APIURL, in.PublicURL, in.SecretEnc, in.Enabled, in.StreamURL, in.Countries, in.MaxViewers, in.MaxMbps, in.TSPassthrough)
	if err != nil {
		return nil, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.NodeByID(ctx, id)
}

func (s *Store) DeleteNode(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM nodes WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// NodeChecked stores the result of a health check (info on success).
func (s *Store) NodeChecked(ctx context.Context, id int, info []byte, errMsg string) error {
	if errMsg != "" {
		_, err := s.pool.Exec(ctx, `INSERT INTO node_status (node_id, last_error) VALUES ($1, $2)
			ON CONFLICT (node_id) DO UPDATE SET last_error = EXCLUDED.last_error`, id, errMsg)
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO node_status (node_id, info, last_error, last_seen_at) VALUES ($1, $2, '', now())
		ON CONFLICT (node_id) DO UPDATE SET info = EXCLUDED.info, last_error = '', last_seen_at = now()`, id, info)
	return err
}

// ---- libraries and roots ---------------------------------------------------------------

type Library struct {
	ID         int       `json:"id"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	Source     string    `json:"source"`      // files (scanned folders on servers) | remote (URLs; migration 0124)
	RemoteMode string    `json:"remote_mode"` // remote: direct (the player fetches the URL) | relay (through the panel; migration 0125)
	Language   string    `json:"language"`
	Prefix     string    `json:"prefix"`
	Enabled    bool      `json:"enabled"`
	SortOrder  int       `json:"sort_order"`
	CreatedAt  time.Time `json:"created_at"`
	Items      int       `json:"items"`
	Files      int       `json:"files"`
	Bytes      int64     `json:"bytes"`
	Pending    int       `json:"pending_metadata"`
	Unmatched  int       `json:"unmatched_files"`
	BouquetIDs []int     `json:"bouquet_ids"`
	Convert    string    `json:"convert"`    // off | keep | replace: files to MP4 on the load balancer
	ScanEvery  int       `json:"scan_every"` // hours between folder scans; 0 = by hand and after downloads only
	ScanHour   int       `json:"scan_hour"`  // with scan_every 24: the hour of the day (server time); -1 = any
	// how its titles are grouped for the players (automatic categories, migration 0110)
	CatMode   string      `json:"cat_mode"`   // genre | years | genre_years | off
	CatSmart  []string    `json:"cat_smart"`  // smart rows (store.SmartRows)
	CatYears  []YearRange `json:"cat_years"`  // year ranges; empty = DefaultYears
	CatPrefix bool        `json:"cat_prefix"` // category names start with the library prefix
	CatGenres int         `json:"cat_genres"` // genre categories per title (its first ones); 0 = all
	CatMin    int         `json:"cat_min"`    // titles a genre needs for a category
	Adult     bool        `json:"adult"`      // XXX content: adult for every line, no TMDB, no requests
}

// The counters come from one pass over the items and one over the files per
// library (the list is polled every 10 s; five separate scans added up).
const libraryCols = `SELECT l.id, l.name, l.kind, l.source, l.remote_mode, l.language, l.prefix, l.enabled, l.sort_order, l.created_at,
	COALESCE(it.n, 0), COALESCE(fl.n, 0), COALESCE(fl.bytes, 0), COALESCE(it.pending, 0), COALESCE(fl.unmatched, 0),
	COALESCE((SELECT array_agg(bl.bouquet_id ORDER BY bl.bouquet_id) FROM bouquet_libraries bl WHERE bl.library_id = l.id), '{}'),
	l.convert, l.scan_every, l.scan_hour, l.cat_mode, l.cat_smart, l.cat_years, l.cat_prefix, l.cat_genres, l.cat_min, l.adult
	FROM vod_libraries l
	LEFT JOIN LATERAL (SELECT count(*) AS n, count(*) FILTER (WHERE i.metadata_at IS NULL) AS pending
		FROM vod_items i WHERE i.library_id = l.id) it ON true
	LEFT JOIN LATERAL (SELECT count(*) AS n, COALESCE(sum(f.size), 0)::bigint AS bytes, count(*) FILTER (WHERE f.item_id IS NULL OR (l.kind = 'series' AND f.episode_id IS NULL)) AS unmatched
		FROM vod_files f LEFT JOIN vod_roots r ON r.id = f.root_id LEFT JOIN vod_items fi ON fi.id = f.item_id
		WHERE COALESCE(r.library_id, fi.library_id) = l.id) fl ON true`

// libraryHead is libraryCols without the counters: what the player API needs
// of a library on every request.
const libraryHead = `SELECT l.id, l.name, l.kind, l.source, l.remote_mode, l.language, l.prefix, l.enabled, l.sort_order, l.created_at,
	0, 0, 0::bigint, 0, 0, '{}'::int[],
	l.convert, l.scan_every, l.scan_hour, l.cat_mode, l.cat_smart, l.cat_years, l.cat_prefix, l.cat_genres, l.cat_min, l.adult
	FROM vod_libraries l`

func scanLibrary(row pgx.Row) (*Library, error) {
	var l Library
	var bq []int32
	var years []byte
	if err := row.Scan(&l.ID, &l.Name, &l.Kind, &l.Source, &l.RemoteMode, &l.Language, &l.Prefix, &l.Enabled, &l.SortOrder, &l.CreatedAt,
		&l.Items, &l.Files, &l.Bytes, &l.Pending, &l.Unmatched, &bq, &l.Convert, &l.ScanEvery, &l.ScanHour, &l.CatMode, &l.CatSmart, &years, &l.CatPrefix, &l.CatGenres, &l.CatMin, &l.Adult); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(years, &l.CatYears)
	if l.CatSmart == nil {
		l.CatSmart = []string{}
	}
	if l.CatYears == nil {
		l.CatYears = []YearRange{}
	}
	l.BouquetIDs = make([]int, len(bq))
	for i, b := range bq {
		l.BouquetIDs[i] = int(b)
	}
	return &l, nil
}

func (s *Store) ListLibraries(ctx context.Context) ([]Library, error) {
	return s.listLibraries(ctx, libraryCols)
}

// LibraryHeads are the libraries without their counters, which read every title and file.
func (s *Store) LibraryHeads(ctx context.Context) ([]Library, error) {
	return s.listLibraries(ctx, libraryHead)
}

func (s *Store) listLibraries(ctx context.Context, cols string) ([]Library, error) {
	rows, err := s.pool.Query(ctx, cols+` ORDER BY l.sort_order, l.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Library{}
	for rows.Next() {
		l, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// LibraryLanguage is the metadata language of the first enabled library of a kind ("" without one).
func (s *Store) LibraryLanguage(ctx context.Context, kind string) (string, error) {
	var lang string
	err := s.pool.QueryRow(ctx, `SELECT language FROM vod_libraries WHERE kind = $1 AND enabled ORDER BY sort_order, id LIMIT 1`, kind).Scan(&lang)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return lang, err
}

func (s *Store) LibraryByID(ctx context.Context, id int) (*Library, error) {
	return scanLibrary(s.pool.QueryRow(ctx, libraryCols+` WHERE l.id = $1`, id))
}

type LibraryInput struct {
	Name       *string
	Kind       *string
	Source     *string // on creation: files (default) | remote
	RemoteMode *string // remote libraries: direct | relay | servers
	Language   *string
	Prefix     *string
	Enabled    *bool
	SortOrder  *int
	BouquetIDs *[]int
	Convert    *string
	ScanEvery  *int
	ScanHour   *int
	CatMode    *string
	CatSmart   *[]string
	CatYears   *[]YearRange
	CatPrefix  *bool
	CatGenres  *int
	CatMin     *int
	Adult      *bool
}

func (s *Store) SaveLibrary(ctx context.Context, id int, in LibraryInput) (*Library, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if id == 0 {
		enabled, sort := true, 0
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		if in.SortOrder != nil {
			sort = *in.SortOrder
		}
		lang := "de-DE"
		if in.Language != nil {
			lang = *in.Language
		}
		conv := "off"
		if in.Convert != nil {
			conv = *in.Convert
		}
		every, hour := 12, -1
		if deref(in.Kind) == "series" {
			every = 6
		}
		if in.ScanEvery != nil {
			every = *in.ScanEvery
		}
		if in.ScanHour != nil {
			hour = *in.ScanHour
		}
		source := "files"
		if in.Source != nil && *in.Source != "" {
			source = *in.Source
		}
		if source == "remote" { // nothing to scan or convert
			every, conv = 0, "off"
		}
		mode := "direct"
		if in.RemoteMode != nil && *in.RemoteMode != "" {
			mode = *in.RemoteMode
		}
		if err := tx.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind, language, prefix, enabled, sort_order, convert, scan_every, scan_hour, source, remote_mode)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`, deref(in.Name), deref(in.Kind), lang, deref(in.Prefix), enabled, sort, conv, every, hour, source, mode).Scan(&id); err != nil {
			return nil, mapErr(err)
		}
	} else {
		tag, err := tx.Exec(ctx, `UPDATE vod_libraries SET name = COALESCE($2, name), language = COALESCE($3, language),
			prefix = COALESCE($4, prefix), enabled = COALESCE($5, enabled), sort_order = COALESCE($6, sort_order),
			convert = COALESCE($7, convert),
			scan_every = COALESCE($8, scan_every), scan_hour = COALESCE($9, scan_hour),
			remote_mode = COALESCE($10, remote_mode)
			WHERE id = $1`,
			id, in.Name, in.Language, in.Prefix, in.Enabled, in.SortOrder, in.Convert, in.ScanEvery, in.ScanHour, in.RemoteMode)
		if err != nil {
			return nil, mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return nil, ErrNotFound
		}
	}
	// the categories in the apps: chosen with a new library too
	if _, err := tx.Exec(ctx, `UPDATE vod_libraries SET cat_mode = COALESCE($2, cat_mode), cat_smart = COALESCE($3, cat_smart), cat_years = COALESCE($4, cat_years),
		cat_prefix = COALESCE($5, cat_prefix), cat_genres = COALESCE($6, cat_genres), cat_min = COALESCE($7, cat_min) WHERE id = $1`,
		id, in.CatMode, in.CatSmart, yearsJSON(in.CatYears), in.CatPrefix, in.CatGenres, in.CatMin); err != nil {
		return nil, mapErr(err)
	}
	if in.Adult != nil {
		if _, err := tx.Exec(ctx, `UPDATE vod_libraries SET adult = $2 WHERE id = $1`, id, *in.Adult); err != nil {
			return nil, mapErr(err)
		}
	}
	if in.BouquetIDs != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM bouquet_libraries WHERE library_id = $1`, id); err != nil {
			return nil, err
		}
		ids := make([]int32, len(*in.BouquetIDs))
		for i, b := range *in.BouquetIDs {
			ids[i] = int32(b)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO bouquet_libraries (bouquet_id, library_id) SELECT unnest($2::int[]), $1 ON CONFLICT DO NOTHING`, id, ids); err != nil {
			return nil, mapErr(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.LibraryByID(ctx, id)
}

func yearsJSON(y *[]YearRange) *string {
	if y == nil {
		return nil
	}
	b, _ := json.Marshal(*y)
	v := string(b)
	return &v
}

func (s *Store) DeleteLibrary(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

type VODRoot struct {
	ID         int             `json:"id"`
	LibraryID  int             `json:"library_id"`
	NodeID     int             `json:"node_id"`
	NodeName   string          `json:"node_name"`
	Root       string          `json:"root"`
	LastScanAt *time.Time      `json:"last_scan_at"`
	ScanMS     int             `json:"scan_ms"`
	FileCount  int             `json:"file_count"`
	TotalBytes int64           `json:"total_bytes"`
	ScanError  string          `json:"scan_error"`
	Kind       string          `json:"kind"`      // of the library
	LastScan   json.RawMessage `json:"last_scan"` // the last scan's report (vod.ScanStatus)
}

const rootCols = `SELECT r.id, r.library_id, r.node_id, n.name, r.root, r.last_scan_at, r.scan_ms, r.file_count, r.total_bytes, r.scan_error, l.kind, r.last_scan
	FROM vod_roots r JOIN nodes n ON n.id = r.node_id JOIN vod_libraries l ON l.id = r.library_id`

func (s *Store) queryRoots(ctx context.Context, where string, args ...any) ([]VODRoot, error) {
	rows, err := s.pool.Query(ctx, rootCols+where+` ORDER BY n.name, r.root`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VODRoot{}
	for rows.Next() {
		var r VODRoot
		if err := rows.Scan(&r.ID, &r.LibraryID, &r.NodeID, &r.NodeName, &r.Root, &r.LastScanAt, &r.ScanMS, &r.FileCount, &r.TotalBytes, &r.ScanError, &r.Kind, &r.LastScan); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) RootByID(ctx context.Context, id int) (*VODRoot, error) {
	list, err := s.queryRoots(ctx, ` WHERE r.id = $1`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

func (s *Store) AddRoot(ctx context.Context, libraryID, nodeID int, root string) (*VODRoot, error) {
	var id int
	if err := s.pool.QueryRow(ctx, `INSERT INTO vod_roots (library_id, node_id, root) VALUES ($1, $2, $3) RETURNING id`,
		libraryID, nodeID, root).Scan(&id); err != nil {
		return nil, mapErr(err)
	}
	return s.RootByID(ctx, id)
}

func (s *Store) DeleteRoot(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM vod_roots WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveScanReport keeps the report of a folder's last scan (only the last one).
func (s *Store) SaveScanReport(ctx context.Context, id int, report []byte) error {
	_, err := s.pool.Exec(ctx, `UPDATE vod_roots SET last_scan = $2 WHERE id = $1`, id, report)
	return err
}

// RootUnmatched counts a folder's files that could not be put under a title.
func (s *Store) RootUnmatched(ctx context.Context, id int) int {
	var n int
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM vod_files f JOIN vod_roots r ON r.id = f.root_id JOIN vod_libraries l ON l.id = r.library_id
		WHERE f.root_id = $1 AND (f.item_id IS NULL OR (l.kind = 'series' AND f.episode_id IS NULL))`, id).Scan(&n)
	return n
}

func (s *Store) RootScanned(ctx context.Context, id int, ms, files int, bytes int64, errMsg string) error {
	if errMsg != "" {
		_, err := s.pool.Exec(ctx, `UPDATE vod_roots SET scan_error = $2, last_scan_at = now() WHERE id = $1`, id, errMsg)
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE vod_roots SET last_scan_at = now(), scan_ms = $2, file_count = $3, total_bytes = $4, scan_error = '' WHERE id = $1`,
		id, ms, files, bytes)
	return err
}

// ---- scanning -------------------------------------------------------------------------

type KnownFile struct {
	ID    int64
	Size  int64
	MTime int64
}

// RootFiles returns what the database knows about a root (rel path -> file).
func (s *Store) RootFiles(ctx context.Context, rootID int) (map[string]KnownFile, error) {
	rows, err := s.pool.Query(ctx, `SELECT rel_path, id, size, mtime FROM vod_files WHERE root_id = $1`, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]KnownFile{}
	for rows.Next() {
		var p string
		var k KnownFile
		if err := rows.Scan(&p, &k.ID, &k.Size, &k.MTime); err != nil {
			return nil, err
		}
		out[p] = k
	}
	return out, rows.Err()
}

// ScannedFile is a new or changed file with its parsed name.
type ScannedFile struct {
	RelPath    string
	Size       int64
	MTime      int64
	Folder     string // "" = could not be grouped (unmatched)
	Title      string
	Year       int
	TMDB       int
	IMDB       string
	TVDB       int
	Season     int // -1 = not an episode
	Episode    int
	EpTitle    string // XXX scenes: the name and the date, from the file (no TMDB)
	EpDate     *time.Time
	Resolution int
	Quality    string
	Codec      string
	HDR        bool
	Group      string
	Container  string
}

// DisableAdultLibraries switches off the libraries Adult Content made: the
// module is no longer part of the panel, their files and titles stay.
func (s *Store) DisableAdultLibraries(ctx context.Context) error {
	tag, err := s.pool.Exec(ctx, `UPDATE vod_libraries SET enabled = false WHERE adult AND enabled`)
	if err == nil && tag.RowsAffected() > 0 {
		s.lists.invalidate()
	}
	return err
}

// LibraryItemTitles: the titles of a library in name order (Adult Scenes: its studios).
func (s *Store) LibraryItemTitles(ctx context.Context, libraryID int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT title FROM vod_items WHERE library_id = $1 AND title <> '' ORDER BY title`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ItemsNeedNoMetadata: titles that get none (Adult Content without a TMDB id: from the file names).
func (s *Store) ItemsNeedNoMetadata(ctx context.Context, libraryID int) error {
	_, err := s.pool.Exec(ctx, `UPDATE vod_items SET metadata_at = now() WHERE library_id = $1 AND metadata_at IS NULL AND COALESCE(tmdb_id, 0) <= 0`, libraryID)
	return err
}

// DeleteFiles removes files that disappeared from disk.
func (s *Store) DeleteFiles(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM vod_files WHERE id = ANY($1)`, ids)
	return err
}

// UpsertScanned writes a batch of new / changed files of one root, creating
// movies, series and episodes as needed. Returns how many items were new.
func (s *Store) UpsertScanned(ctx context.Context, root *VODRoot, files []ScannedFile) (int, error) {
	if len(files) == 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	// 1) items (one per folder)
	type item struct {
		title, imdb    string
		year, tmdb, tv int
	}
	byFolder := map[string]item{}
	for _, f := range files {
		if f.Folder != "" {
			if _, ok := byFolder[f.Folder]; !ok {
				byFolder[f.Folder] = item{f.Title, f.IMDB, f.Year, f.TMDB, f.TVDB}
			}
		}
	}
	folders := make([]string, 0, len(byFolder))
	titles, imdbs := []string{}, []string{}
	years, tmdbs, tvdbs := []int32{}, []int32{}, []int32{}
	for k, v := range byFolder {
		folders = append(folders, k)
		titles = append(titles, v.title)
		imdbs = append(imdbs, v.imdb)
		years = append(years, int32(v.year))
		tmdbs = append(tmdbs, int32(v.tmdb))
		tvdbs = append(tvdbs, int32(v.tv))
	}
	itemIDs := map[string]int64{}
	created := 0
	if len(folders) > 0 {
		rows, err := tx.Query(ctx, `
			INSERT INTO vod_items (library_id, kind, folder, title, year, tmdb_id, imdb_id, tvdb_id)
			SELECT $1, $2, f, t, NULLIF(y, 0), NULLIF(tm, 0), im, NULLIF(tv, 0)
			FROM unnest($3::text[], $4::text[], $5::int[], $6::int[], $7::text[], $8::int[]) AS x(f, t, y, tm, im, tv)
			ON CONFLICT (library_id, folder) DO UPDATE SET updated_at = now(),
				tmdb_id = CASE WHEN EXCLUDED.tmdb_id < 0 THEN EXCLUDED.tmdb_id ELSE vod_items.tmdb_id END -- a studio scanned before it had its stand-in id
			RETURNING id, folder, (xmax = 0)`, root.LibraryID, root.Kind, folders, titles, years, tmdbs, imdbs, tvdbs)
		if err != nil {
			return 0, mapErr(err)
		}
		for rows.Next() {
			var id int64
			var folder string
			var inserted bool
			if err := rows.Scan(&id, &folder, &inserted); err != nil {
				rows.Close()
				return 0, err
			}
			itemIDs[folder] = id
			if inserted {
				created++
			}
		}
		rows.Close()
	}

	// 2) episodes
	episodeIDs := map[[3]int64]int64{}
	if root.Kind == "series" {
		var eItems []int64
		var eSeasons, eNums []int32
		seen := map[[3]int64]bool{}
		for _, f := range files {
			id, ok := itemIDs[f.Folder]
			if !ok || f.Season < 0 || f.Episode < 0 {
				continue
			}
			k := [3]int64{id, int64(f.Season), int64(f.Episode)}
			if !seen[k] {
				seen[k] = true
				eItems = append(eItems, id)
				eSeasons = append(eSeasons, int32(f.Season))
				eNums = append(eNums, int32(f.Episode))
			}
		}
		if len(eItems) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO vod_episodes (item_id, season, episode)
				SELECT * FROM unnest($1::bigint[], $2::int[], $3::int[]) ON CONFLICT DO NOTHING`, eItems, eSeasons, eNums); err != nil {
				return 0, err
			}
			rows, err := tx.Query(ctx, `SELECT id, item_id, season, episode FROM vod_episodes WHERE item_id = ANY($1)`, eItems)
			if err != nil {
				return 0, err
			}
			for rows.Next() {
				var id, item int64
				var se, ep int
				if err := rows.Scan(&id, &item, &se, &ep); err != nil {
					rows.Close()
					return 0, err
				}
				episodeIDs[[3]int64{item, int64(se), int64(ep)}] = id
			}
			rows.Close()
			for _, f := range files {
				if f.EpTitle == "" {
					continue
				}
				if id, ok := episodeIDs[[3]int64{itemIDs[f.Folder], int64(f.Season), int64(f.Episode)}]; ok {
					if _, err := tx.Exec(ctx, `UPDATE vod_episodes SET title = `+own("vod_episodes", "title", "$2")+`, air_date = `+own("vod_episodes", "air_date", "$3")+` WHERE id = $1`, id, f.EpTitle, f.EpDate); err != nil {
						return 0, err
					}
				}
			}
		}
	}

	// 3) files
	n := len(files)
	paths, quals, codecs, groups, conts := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	sizes, mtimes, items, eps := make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n)
	res := make([]int32, n)
	hdrs := make([]bool, n)
	for i, f := range files {
		paths[i], sizes[i], mtimes[i] = f.RelPath, f.Size, f.MTime
		items[i] = itemIDs[f.Folder]
		eps[i] = episodeIDs[[3]int64{items[i], int64(f.Season), int64(f.Episode)}]
		res[i], quals[i], codecs[i], hdrs[i], groups[i], conts[i] = int32(f.Resolution), f.Quality, f.Codec, f.HDR, f.Group, f.Container
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO vod_files (root_id, rel_path, size, mtime, item_id, episode_id, resolution, quality, codec, hdr, release_group, container)
		SELECT $1, p, s, m, NULLIF(i, 0), NULLIF(e, 0), r, q, c, h, g, ct
		FROM unnest($2::text[], $3::bigint[], $4::bigint[], $5::bigint[], $6::bigint[], $7::int[], $8::text[], $9::text[], $10::bool[], $11::text[], $12::text[])
		     AS x(p, s, m, i, e, r, q, c, h, g, ct)
		ON CONFLICT (root_id, rel_path) DO UPDATE SET size = EXCLUDED.size, mtime = EXCLUDED.mtime, item_id = EXCLUDED.item_id,
			episode_id = EXCLUDED.episode_id, resolution = EXCLUDED.resolution, quality = EXCLUDED.quality, codec = EXCLUDED.codec,
			hdr = EXCLUDED.hdr, release_group = EXCLUDED.release_group, container = EXCLUDED.container`,
		root.ID, paths, sizes, mtimes, items, eps, res, quals, codecs, hdrs, groups, conts); err != nil {
		return 0, mapErr(err)
	}
	return created, tx.Commit(ctx)
}

// CleanupLibrary drops movies / series / episodes that no longer have files.
func (s *Store) CleanupLibrary(ctx context.Context, libraryID int) (int64, error) {
	if _, err := s.pool.Exec(ctx, `DELETE FROM vod_episodes e USING vod_items i
		WHERE e.item_id = i.id AND i.library_id = $1 AND NOT EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id)`, libraryID); err != nil {
		return 0, err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM vod_items i WHERE i.library_id = $1
		AND NOT EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id)`, libraryID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ---- metadata ----------------------------------------------------------------------------

type PendingItem struct {
	ID       int64
	Kind     string
	Title    string
	Year     int
	TMDB     int
	IMDB     string
	TVDB     int
	Language string
}

func (s *Store) PendingMetadata(ctx context.Context, limit int) ([]PendingItem, error) {
	// the language: the title's main category's (#516; "DE Movies" → de-DE), else
	// the one it was imported in, else the library's; an adult library always fetches in its own (en-US)
	rows, err := s.pool.Query(ctx, `SELECT i.id, i.kind, i.title, COALESCE(i.year, 0), COALESCE(i.tmdb_id, 0), i.imdb_id, COALESCE(i.tvdb_id, 0),
			CASE WHEN l.adult THEN l.language ELSE COALESCE(NULLIF(c.content_language, ''), NULLIF(i.language, ''), l.language) END
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
		LEFT JOIN vod_item_categories ic ON ic.item_id = i.id AND ic.main LEFT JOIN categories c ON c.id = ic.category_id
		WHERE i.metadata_at IS NULL AND (NOT l.adult OR i.tmdb_id > 0) AND (i.metadata_error = '' OR i.updated_at < now() - interval '15 minutes')
		ORDER BY i.metadata_queued, i.id LIMIT $1`, limit) // new titles before a scan started by hand
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingItem
	for rows.Next() {
		var p PendingItem
		if err := rows.Scan(&p.ID, &p.Kind, &p.Title, &p.Year, &p.TMDB, &p.IMDB, &p.TVDB, &p.Language); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type ItemMetadata struct {
	TMDB          int
	IMDB          string
	TVDB          int
	Title         string
	OriginalTitle string
	Year          int
	Overview      string
	Poster        string
	Backdrop      string
	Genres        []string
	GenreIDs      []int
	Rating        float32
	Runtime       int
	ReleaseDate   *time.Time
	Actors        string
	Director      string
	Trailer       string
	// Age: the age the title is released from, and the rating it was read
	// from ("PG-13 (US)"); nil: TMDB has none, what the title had stays.
	Age     *int
	AgeText string
}

func (s *Store) SaveItemMetadata(ctx context.Context, id int64, m ItemMetadata) error {
	genreIDs := m.GenreIDs
	if genreIDs == nil {
		genreIDs = []int{}
	}
	// what TMDB does not know stays as it was: the playlist's poster, the text of
	// another language (another title's goes with its match, ResetMetadata).
	// A field typed by hand stays too, whenever the edit came (own): what was
	// found for it is kept beside it.
	found := map[string]any{"title": m.Title, "year": m.Year, "overview": m.Overview, "poster": m.Poster, "backdrop": m.Backdrop,
		"rating": m.Rating, "runtime": m.Runtime, "actors": m.Actors, "director": m.Director, "trailer": m.Trailer}
	if len(m.Genres) > 0 {
		found["genres"], found["genre_ids"] = m.Genres, genreIDs
	}
	if m.ReleaseDate != nil {
		found["release_date"] = m.ReleaseDate.Format(time.DateOnly)
	}
	if m.Age != nil {
		found["age"], found["age_text"] = strconv.Itoa(*m.Age), m.AgeText
	}
	for k, v := range found {
		if v == "" || v == 0 || v == float32(0) {
			delete(found, k)
		}
	}
	js, err := json.Marshal(found)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE vod_items SET tmdb_id = NULLIF($2, 0), imdb_id = COALESCE(NULLIF($3, ''), imdb_id), tvdb_id = COALESCE(NULLIF($4, 0), tvdb_id),
		title = `+own("vod_items", "title", `COALESCE(NULLIF($5, ''), title)`)+`, original_title = COALESCE(NULLIF($6, ''), original_title),
		year = `+own("vod_items", "year", `COALESCE(NULLIF($7, 0), year)`)+`,
		overview = `+own("vod_items", "overview", `COALESCE(NULLIF($8, ''), overview)`)+`,
		poster = `+own("vod_items", "poster", `COALESCE(NULLIF($9, ''), poster)`)+`,
		backdrop = `+own("vod_items", "backdrop", `COALESCE(NULLIF($10, ''), backdrop)`)+`,
		genres = `+own("vod_items", "genres", `CASE WHEN cardinality($11::text[]) > 0 THEN $11 ELSE genres END`)+`,
		genre_ids = CASE WHEN 'genres' = ANY(own_fields) THEN genre_ids WHEN cardinality($11::text[]) > 0 THEN $18::int[] ELSE genre_ids END,
		rating = `+own("vod_items", "rating", `COALESCE(NULLIF($12::real, 0), rating)`)+`,
		runtime = `+own("vod_items", "runtime", `COALESCE(NULLIF($13::int, 0), runtime)`)+`,
		release_date = `+own("vod_items", "release_date", `COALESCE($14, release_date)`)+`,
		actors = `+own("vod_items", "actors", `COALESCE(NULLIF($15, ''), actors)`)+`,
		director = `+own("vod_items", "director", `COALESCE(NULLIF($16, ''), director)`)+`,
		trailer = `+own("vod_items", "trailer", `COALESCE(NULLIF($17, ''), trailer)`)+`,
		age = `+own("vod_items", "age", `COALESCE($20::smallint, age)`)+`,
		age_text = `+own("vod_items", "age", `CASE WHEN $20::smallint IS NULL THEN age_text ELSE $21 END`, "age_text")+`,
		found = `+foundOf("$19")+`,
		metadata_at = now(), metadata_error = '', metadata_queued = false, updated_at = now() WHERE id = $1`,
		id, m.TMDB, m.IMDB, m.TVDB, m.Title, m.OriginalTitle, m.Year, m.Overview, m.Poster, m.Backdrop,
		m.Genres, m.Rating, m.Runtime, m.ReleaseDate, m.Actors, m.Director, m.Trailer, genreIDs, string(js), m.Age, m.AgeText)
	return err
}

// ItemMetadataFailed is final (no match): the item is not tried again until reset.
func (s *Store) ItemMetadataFailed(ctx context.Context, id int64, msg string) error {
	_, err := s.pool.Exec(ctx, `UPDATE vod_items SET metadata_at = now(), metadata_error = $2, metadata_queued = false WHERE id = $1`, id, msg)
	return err
}

// ItemMetadataRetry keeps the item pending after a temporary TMDB error; the
// text is shown, and PendingMetadata leaves it alone for a while (updated_at).
func (s *Store) ItemMetadataRetry(ctx context.Context, id int64, msg string) error {
	_, err := s.pool.Exec(ctx, `UPDATE vod_items SET metadata_at = NULL, metadata_error = $2, updated_at = now() WHERE id = $1`, id, msg)
	return err
}

// ResetMetadata queues items for a new metadata fetch (optionally forcing a
// TMDB id: what the title had from another match goes).
func (s *Store) ResetMetadata(ctx context.Context, itemID int64, libraryID int, tmdbID int) (int64, error) {
	if itemID > 0 {
		if tmdbID > 0 {
			if err := s.dropMatch(ctx, itemID, tmdbID); err != nil {
				return 0, err
			}
		}
		tag, err := s.pool.Exec(ctx, `UPDATE vod_items SET metadata_at = NULL, metadata_error = '', metadata_queued = true,
			tmdb_id = CASE WHEN $2 > 0 THEN $2 ELSE tmdb_id END WHERE id = $1`, itemID, tmdbID)
		return tag.RowsAffected(), err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE vod_items SET metadata_at = NULL, metadata_error = '', metadata_queued = true WHERE library_id = $1`, libraryID)
	return tag.RowsAffected(), err
}

// dropMatch clears the details of a title that is matched with another TMDB
// id than tmdbID, and those of its episodes; the name stays, and so does what
// was typed by hand (what was found for those fields was the other title's).
func (s *Store) dropMatch(ctx context.Context, itemID int64, tmdbID int) error {
	_, err := s.pool.Exec(ctx, `WITH other AS (UPDATE vod_items SET imdb_id = '', tvdb_id = NULL, original_title = '',
			overview = `+own("vod_items", "overview", `''`)+`, poster = `+own("vod_items", "poster", `''`)+`, backdrop = `+own("vod_items", "backdrop", `''`)+`,
			genres = `+own("vod_items", "genres", `'{}'`)+`, genre_ids = `+own("vod_items", "genres", `'{}'`, "genre_ids")+`,
			rating = `+own("vod_items", "rating", `0`)+`, runtime = `+own("vod_items", "runtime", `0`)+`, release_date = `+own("vod_items", "release_date", `NULL`)+`,
			actors = `+own("vod_items", "actors", `''`)+`, director = `+own("vod_items", "director", `''`)+`, trailer = `+own("vod_items", "trailer", `''`)+`,
			found = '{}'
			WHERE id = $1 AND tmdb_id > 0 AND tmdb_id <> $2 RETURNING id)
		UPDATE vod_episodes e SET title = `+own("e", "title", `''`)+`, overview = `+own("e", "overview", `''`)+`, still = `+own("e", "still", `''`)+`,
			air_date = `+own("e", "air_date", `NULL`)+`, runtime = 0, found = '{}' FROM other WHERE e.item_id = other.id`, itemID, tmdbID)
	return mapErr(err)
}

// Metadata scans started by hand (#516).
const (
	MetadataMissing = "missing" // titles without a match, poster or overview
	MetadataAll     = "all"     // every title of the kind
)

// QueueMetadata queues the movies or series of a scan (scope MetadataMissing
// or MetadataAll) for a new TMDB fetch; titles already waiting and those of
// adult libraries without a TMDB id (never matched by name) are left out.
// How many were queued.
func (s *Store) QueueMetadata(ctx context.Context, kind, scope string) (int64, error) {
	where := ``
	switch scope {
	case MetadataMissing:
		where = ` AND (i.tmdb_id IS NULL OR i.metadata_error <> '' OR i.poster = '' OR i.overview = '')`
	case MetadataAll:
	default:
		return 0, ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `UPDATE vod_items i SET metadata_at = NULL, metadata_error = '', metadata_queued = true
		FROM vod_libraries l WHERE l.id = i.library_id AND i.kind = $1 AND i.metadata_at IS NOT NULL
		AND (NOT l.adult OR i.tmdb_id > 0)`+where, kind)
	return tag.RowsAffected(), err
}

// QueueStaleMetadata queues titles fetched more than days ago (the optional
// periodic refresh, Settings › Integrations › TMDB).
func (s *Store) QueueStaleMetadata(ctx context.Context, days int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE vod_items i SET metadata_at = NULL, metadata_error = '', metadata_queued = true
		FROM vod_libraries l WHERE l.id = i.library_id AND i.metadata_at < now() - make_interval(days => $1)
		AND (NOT l.adult OR i.tmdb_id > 0)`, days)
	return tag.RowsAffected(), err
}

// UnratedTitles counts the movies and series of the library without an age
// rating, which an age lock holds only with users.age_unrated. Not those of
// adult libraries: a lock always holds them.
func (s *Store) UnratedTitles(ctx context.Context) (n int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*) FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id WHERE i.age IS NULL AND NOT l.adult`).Scan(&n)
	return n, err
}

// MetadataQueue is what is waiting for TMDB among the movies or series:
// queued by a scan, and new titles fetched for the first time.
type MetadataQueue struct {
	Queued int `json:"queued"`
	New    int `json:"new"`
}

func (s *Store) MetadataQueueOf(ctx context.Context, kind string) (MetadataQueue, error) {
	var q MetadataQueue
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE i.metadata_queued), count(*) FILTER (WHERE NOT i.metadata_queued)
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
		WHERE i.kind = $1 AND i.metadata_at IS NULL AND (NOT l.adult OR i.tmdb_id > 0)`, kind).Scan(&q.Queued, &q.New)
	return q, err
}

// StopMetadataQueue ends a scan: the queued titles keep what they have (a
// title never matched shows up under "Fetch missing" again). New titles stay
// queued: their first fetch is part of the import. How many were stopped.
func (s *Store) StopMetadataQueue(ctx context.Context, kind string) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE vod_items SET metadata_at = now(), metadata_queued = false
		WHERE kind = $1 AND metadata_queued AND metadata_at IS NULL`, kind)
	return tag.RowsAffected(), err
}

// ItemSeasons lists the season numbers that have files.
func (s *Store) ItemSeasons(ctx context.Context, itemID int64) ([]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT season FROM vod_episodes WHERE item_id = $1 ORDER BY season`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ItemEpisodeNumbers are the episode numbers a series has in each season.
func (s *Store) ItemEpisodeNumbers(ctx context.Context, itemID int64) (map[int][]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT season, episode FROM vod_episodes WHERE item_id = $1 ORDER BY season, episode`, itemID)
	if err != nil {
		return nil, err
	}
	out := map[int][]int{}
	var season, episode int
	_, err = pgx.ForEachRow(rows, []any{&season, &episode}, func() error {
		out[season] = append(out[season], episode)
		return nil
	})
	return out, err
}

// SeasonsWithFiles lists the season numbers of these series that have
// something to play, in order.
func (s *Store) SeasonsWithFiles(ctx context.Context, itemIDs []int64) (map[int64][]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT e.item_id, e.season FROM vod_episodes e
		WHERE e.item_id = ANY($1) AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id AND NOT `+reusedLink+`)
		ORDER BY 1, 2`, itemIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = append(out[id], n)
	}
	return out, rows.Err()
}

type EpisodeMeta struct {
	Season   int
	Episode  int
	Title    string
	Overview string
	AirDate  *time.Time
	Still    string
	Runtime  int
}

func (s *Store) SaveEpisodeMeta(ctx context.Context, itemID int64, eps []EpisodeMeta) error {
	batch := &pgx.Batch{}
	for _, e := range eps {
		found := map[string]any{}
		if e.Title != "" {
			found["title"] = e.Title
		}
		if e.Overview != "" {
			found["overview"] = e.Overview
		}
		if e.Still != "" {
			found["still"] = e.Still
		}
		if e.AirDate != nil {
			found["air_date"] = e.AirDate.Format(time.DateOnly)
		}
		js, err := json.Marshal(found)
		if err != nil {
			return err
		}
		// a field typed by hand stays (own), like a title's
		batch.Queue(`UPDATE vod_episodes SET title = `+own("vod_episodes", "title", `COALESCE(NULLIF($4, ''), title)`)+`,
			overview = `+own("vod_episodes", "overview", `COALESCE(NULLIF($5, ''), overview)`)+`,
			air_date = `+own("vod_episodes", "air_date", `COALESCE($6, air_date)`)+`,
			still = `+own("vod_episodes", "still", `COALESCE(NULLIF($7, ''), still)`)+`, runtime = COALESCE(NULLIF($8::int, 0), runtime),
			found = `+foundOf("$9")+`
			WHERE item_id = $1 AND season = $2 AND episode = $3`, itemID, e.Season, e.Episode, e.Title, e.Overview, e.AirDate, e.Still, e.Runtime, string(js))
	}
	return s.pool.SendBatch(ctx, batch).Close()
}

// ---- browsing (admin) ---------------------------------------------------------------------

type VODItem struct {
	ID            int64      `json:"id"`
	LibraryID     int        `json:"library_id"`
	Kind          string     `json:"kind"`
	Folder        string     `json:"folder"`
	Title         string     `json:"title"`
	OriginalTitle string     `json:"original_title"`
	Year          *int       `json:"year"`
	TMDB          *int       `json:"tmdb_id"`
	IMDB          string     `json:"imdb_id"`
	TVDB          *int       `json:"tvdb_id"`
	Overview      string     `json:"overview"`
	Poster        string     `json:"poster"`
	Backdrop      string     `json:"backdrop"`
	Genres        []string   `json:"genres"`
	GenreIDs      []int      `json:"genre_ids"` // TMDB ids of Genres (same order)
	Rating        float32    `json:"rating"`
	Runtime       int        `json:"runtime"`
	ReleaseDate   *time.Time `json:"release_date"`
	Actors        string     `json:"actors"`
	Director      string     `json:"director"`
	Trailer       string     `json:"trailer"`
	Country       string     `json:"country"`
	Age           *int       `json:"age"`        // the age it is released from (nil: not known)
	AgeText       string     `json:"age_text"`   // the rating that is from: "PG-13 (US)"; "": typed by hand
	OwnFields     []string   `json:"own_fields"` // typed by hand: kept by every reload (titleedit.go)
	MetadataAt    *time.Time `json:"metadata_at"`
	MetadataError string     `json:"metadata_error"`
	AddedAt       time.Time  `json:"added_at"`
	ContentAt     time.Time  `json:"content_at"` // when it last got something to watch: a series with its newest episode
	Files         int        `json:"files"`
	Episodes      int        `json:"episodes"`
	Seasons       int        `json:"seasons"`
	MaxResolution int        `json:"max_resolution"`
	Container     string     `json:"container"` // of the best file
	// One film or series in several languages (titleworks.go): the work the
	// title is a version of (0: none), how it got there, the language it was
	// imported in ("": not known) and what its best file holds.
	WorkID     int64    `json:"work_id,omitempty"`
	WorkHand   string   `json:"work_hand,omitempty"`
	Language   string   `json:"language"`
	AudioLangs []string `json:"audio_langs"`
	SubLangs   []string `json:"sub_langs"`
	HDR        bool     `json:"hdr"`
}

// contentAt: when a title last got something to watch – a series its newest
// episode; content_at is stored only where that is later than the title itself.
const contentAt = `GREATEST(i.added_at, i.content_at)`

const itemCols = `SELECT i.id, i.library_id, i.kind, i.folder, i.title, i.original_title, i.year, i.tmdb_id, i.imdb_id, i.tvdb_id,
	i.overview, i.poster, i.backdrop, i.genres, i.genre_ids, i.rating, i.runtime, i.release_date, i.actors, i.director, i.trailer, i.country, i.age, i.age_text, i.own_fields,
	i.metadata_at, i.metadata_error, i.added_at, ` + contentAt + `,
	(SELECT count(*) FROM vod_files f WHERE f.item_id = i.id),
	(SELECT count(*) FROM vod_episodes e WHERE e.item_id = i.id),
	(SELECT count(DISTINCT e.season) FROM vod_episodes e WHERE e.item_id = i.id AND e.season > 0),
	COALESCE((SELECT max(f.resolution) FROM vod_files f WHERE f.item_id = i.id), 0),
	COALESCE((SELECT f.container FROM vod_files f WHERE f.item_id = i.id ORDER BY ` + bestFirst + ` LIMIT 1), ''),
	COALESCE(i.work_id, 0), i.work_hand, i.language, bf.audio, bf.subs, COALESCE(bf.hdr, false)
	FROM vod_items i
	LEFT JOIN LATERAL (SELECT array_to_string(f.audio_langs, ',') AS audio, array_to_string(f.sub_langs, ',') AS subs, f.hdr
		FROM vod_files f WHERE f.item_id = i.id ORDER BY ` + bestFirst + ` LIMIT 1) bf ON true`

func scanItem(row pgx.Row) (*VODItem, error) { return scanItemCols(row, true) }

// scanItemCols: work says whether the row ends with the title's work, its
// language and its best file's languages and HDR (a library's catalog has none).
func scanItemCols(row pgx.Row, work bool) (*VODItem, error) {
	var it VODItem
	var audio, subs *string
	dest := []any{&it.ID, &it.LibraryID, &it.Kind, &it.Folder, &it.Title, &it.OriginalTitle, &it.Year, &it.TMDB, &it.IMDB, &it.TVDB,
		&it.Overview, &it.Poster, &it.Backdrop, &it.Genres, &it.GenreIDs, &it.Rating, &it.Runtime, &it.ReleaseDate, &it.Actors, &it.Director, &it.Trailer, &it.Country, &it.Age, &it.AgeText, &it.OwnFields,
		&it.MetadataAt, &it.MetadataError, &it.AddedAt, &it.ContentAt, &it.Files, &it.Episodes, &it.Seasons, &it.MaxResolution, &it.Container}
	if work {
		dest = append(dest, &it.WorkID, &it.WorkHand, &it.Language, &audio, &subs, &it.HDR)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, mapErr(err)
	}
	it.AudioLangs, it.SubLangs = langList(audio), langList(subs)
	if it.Genres == nil {
		it.Genres = []string{}
	}
	if it.OwnFields == nil {
		it.OwnFields = []string{}
	}
	if it.GenreIDs == nil {
		it.GenreIDs = []int{}
	}
	return &it, nil
}

// SearchItems pages through a library. filter: all | missing (no metadata yet) | failed (metadata error).
func (s *Store) SearchItems(ctx context.Context, libraryID int, q, filter, sort string, limit, offset int) ([]VODItem, int, error) {
	where := ` WHERE i.library_id = $1 AND ($2 = '' OR i.title ILIKE '%' || $2 || '%' OR i.original_title ILIKE '%' || $2 || '%' OR i.folder ILIKE '%' || $2 || '%')`
	switch filter {
	case "missing":
		where += ` AND i.metadata_at IS NULL`
	case "failed":
		where += ` AND i.metadata_error <> ''`
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM vod_items i`+where, libraryID, q).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := ` ORDER BY i.added_at DESC, i.id DESC`
	switch sort {
	case "title":
		order = ` ORDER BY i.title, i.year`
	case "year":
		order = ` ORDER BY i.year DESC NULLS LAST, i.title`
	case "rating":
		order = ` ORDER BY i.rating DESC, i.title`
	}
	rows, err := s.pool.Query(ctx, itemCols+where+order+` LIMIT $3 OFFSET $4`, libraryID, q, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []VODItem{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *it)
	}
	return out, total, rows.Err()
}

func (s *Store) ItemByID(ctx context.Context, id int64) (*VODItem, error) {
	return scanItem(s.pool.QueryRow(ctx, itemCols+` WHERE i.id = $1`, id))
}

type VODFile struct {
	ID         int64     `json:"id"`
	RootID     int       `json:"root_id"`
	Root       string    `json:"root"`
	NodeID     int       `json:"node_id"`
	NodeName   string    `json:"node_name"`
	RelPath    string    `json:"rel_path"`
	Size       int64     `json:"size"`
	Resolution int       `json:"resolution"`
	Quality    string    `json:"quality"`
	Codec      string    `json:"codec"`
	HDR        bool      `json:"hdr"`
	Group      string    `json:"release_group"`
	Container  string    `json:"container"`
	EpisodeID  *int64    `json:"episode_id"`
	AddedAt    time.Time `json:"added_at"`
	SourceURL  string    `json:"source_url,omitempty"` // a remote title's URL (no root then); engine://<id>: a file on a stream server
	// a file on a stream server: NodeID and NodeName are its home, RelPath its name, EngineID its id there
	EngineID int64 `json:"engine_id,omitempty"`
	// a URL: the servers it plays through (0: the main server), its provider, since when the provider does
	// not list it (nil: it does), its name in the playlist and how it is asked for
	ServerIDs    []int      `json:"server_ids"`
	ProviderID   int64      `json:"provider_id,omitempty"`
	Provider     string     `json:"provider,omitempty"`
	ProviderOff  bool       `json:"provider_off,omitempty"`
	MissingSince *time.Time `json:"missing_since,omitempty"`
	Reused       bool       `json:"reused,omitempty"` // the playlist gives the link to another title: it does not play
	SourceName   string     `json:"source_name,omitempty"`
	ByHand       bool       `json:"by_hand,omitempty"`      // the link was edited: it no longer follows the playlist's
	PlaylistURL  string     `json:"playlist_url,omitempty"` // that one
	UserAgent    string     `json:"user_agent,omitempty"`
	Referer      string     `json:"referer,omitempty"`
	// a file on a stream server: what is wrong with it (streamlink/vodfault.go; "": nothing found), and the state of
	// the file being imported in its place (queued, importing, checking, faulty, failed; "": none) and its id
	Fault       string     `json:"fault,omitempty"`
	FaultDetail string     `json:"fault_detail,omitempty"`
	FaultAt     *time.Time `json:"fault_at,omitempty"`
	Replacing   string     `json:"replacing,omitempty"`
	ReplacingID int64      `json:"replacing_id,omitempty"`
}

const fileCols = `SELECT f.id, COALESCE(f.root_id, 0), COALESCE(r.root, ''), COALESCE(r.node_id, ev.home_lb, 0), COALESCE(n.name, es.name, ''),
	COALESCE(ev.name, f.rel_path), f.size, f.resolution, f.quality, f.codec, f.hdr, f.release_group, f.container, f.episode_id, f.added_at, f.source_url,
	COALESCE(ev.id, 0), f.server_ids, COALESCE(f.provider_id, 0), COALESCE(pr.name, ''), NOT COALESCE(pr.enabled, true), f.source_missing_at, ` + reusedLink + `, f.source_name,
	f.source_user_agent, f.source_referer, ` + playlistKnown + `, CASE WHEN ` + playlistKnown + ` THEN f.playlist_url ELSE '' END,
	COALESCE(ev.fault, ''), COALESCE(ev.fault_detail, ''), ev.fault_at,
	COALESCE(nw.state, ''), COALESCE(nw.id, 0)
	FROM vod_files f LEFT JOIN vod_roots r ON r.id = f.root_id LEFT JOIN nodes n ON n.id = r.node_id
	LEFT JOIN engine_vod_files ev ON ev.item_id = f.item_id AND f.source_url = 'engine://' || ev.id LEFT JOIN engine_servers es ON es.id = ev.home_lb
	LEFT JOIN providers pr ON pr.id = f.provider_id
	LEFT JOIN LATERAL (SELECT x.id, CASE WHEN x.state <> 'ready' THEN x.state WHEN x.fault = '' THEN 'checking' ELSE 'faulty' END AS state
		FROM engine_vod_files x WHERE x.replaces = ev.id AND (x.state IN ('queued', 'importing', 'failed') OR x.state = 'ready' AND NOT x.titled)
		ORDER BY x.id DESC LIMIT 1) nw ON true`

func (s *Store) queryFiles(ctx context.Context, where string, args ...any) ([]VODFile, error) {
	rows, err := s.pool.Query(ctx, fileCols+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VODFile{}
	for rows.Next() {
		var f VODFile
		var servers []int32
		if err := rows.Scan(&f.ID, &f.RootID, &f.Root, &f.NodeID, &f.NodeName, &f.RelPath, &f.Size, &f.Resolution, &f.Quality, &f.Codec, &f.HDR,
			&f.Group, &f.Container, &f.EpisodeID, &f.AddedAt, &f.SourceURL, &f.EngineID, &servers, &f.ProviderID, &f.Provider, &f.ProviderOff, &f.MissingSince,
			&f.Reused, &f.SourceName, &f.UserAgent, &f.Referer, &f.ByHand, &f.PlaylistURL,
			&f.Fault, &f.FaultDetail, &f.FaultAt, &f.Replacing, &f.ReplacingID); err != nil {
			return nil, err
		}
		f.ServerIDs = make([]int, len(servers))
		for i, n := range servers {
			f.ServerIDs[i] = int(n)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ItemFiles lists a title's files, the one that plays first.
func (s *Store) ItemFiles(ctx context.Context, itemID int64) ([]VODFile, error) {
	return s.queryFiles(ctx, ` WHERE f.item_id = $1 ORDER BY `+bestFirst, itemID)
}

// UnmatchedFiles lists files of a library that could not be grouped.
func (s *Store) UnmatchedFiles(ctx context.Context, libraryID, limit int) ([]VODFile, error) {
	// a series file without season / episode in its name is not playable either
	return s.queryFiles(ctx, ` WHERE r.library_id = $1 AND (f.item_id IS NULL OR (f.episode_id IS NULL AND EXISTS (SELECT 1 FROM vod_libraries l WHERE l.id = r.library_id AND l.kind = 'series')))
		ORDER BY f.rel_path LIMIT $2`, libraryID, limit)
}

type VODEpisode struct {
	ID        int64          `json:"id"`
	Season    int            `json:"season"`
	Episode   int            `json:"episode"`
	Title     string         `json:"title"`
	Overview  string         `json:"overview"`
	AirDate   *time.Time     `json:"air_date"`
	Still     string         `json:"still"`
	Runtime   int            `json:"runtime"`
	Container string         `json:"container"`
	Files     int            `json:"files"`
	Missing   bool           `json:"missing,omitempty"` // no provider lists any of its sources any more
	Reused    bool           `json:"reused,omitempty"`  // its links are other titles' by now: it does not play
	AddedAt   time.Time      `json:"added_at"`
	OwnFields []string       `json:"own_fields,omitempty"` // typed by hand
	Found     map[string]any `json:"found,omitempty"`      // what was found for those
}

func (s *Store) ItemEpisodes(ctx context.Context, itemID int64) ([]VODEpisode, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.id, e.season, e.episode, e.title, e.overview, e.air_date, e.still, e.runtime,
		COALESCE((SELECT f.container FROM vod_files f WHERE f.episode_id = e.id ORDER BY `+bestFirst+` LIMIT 1), ''),
		n.files, n.files > 0 AND n.missing = n.files, n.files > 0 AND n.reused = n.files, COALESCE(e.added_at, i.added_at), e.own_fields, e.found
		FROM vod_episodes e JOIN vod_items i ON i.id = e.item_id CROSS JOIN LATERAL (SELECT count(*) AS files, count(f.source_missing_at) AS missing, count(*) FILTER (WHERE `+reusedLink+`) AS reused FROM vod_files f WHERE f.episode_id = e.id) n
		WHERE e.item_id = $1 ORDER BY e.season, e.episode`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VODEpisode{}
	for rows.Next() {
		var e VODEpisode
		var found []byte
		if err := rows.Scan(&e.ID, &e.Season, &e.Episode, &e.Title, &e.Overview, &e.AirDate, &e.Still, &e.Runtime, &e.Container, &e.Files, &e.Missing, &e.Reused, &e.AddedAt, &e.OwnFields, &found); err != nil {
			return nil, err
		}
		if len(e.OwnFields) > 0 {
			all := map[string]any{}
			_ = json.Unmarshal(found, &all)
			e.Found = map[string]any{}
			for _, f := range e.OwnFields {
				if v, ok := all[f]; ok {
					e.Found[f] = v
				}
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- catalog (player API) ------------------------------------------------------------------

// catalogSelect: the titles with a file as the player API reads them. A
// whole library is read without what only a single title needs (lean): its
// work, its language and what its best file holds, which would cost every
// list a second value per file. Lists that name every work once get those
// from WorkIndex.
func catalogSelect(lean bool) string {
	best, pack := `b.best`, `f.container`
	if !lean {
		best = `split_part(b.best, chr(9), 1), COALESCE(i.work_id, 0), i.work_hand, i.language,
		       split_part(b.best, chr(9), 2), split_part(b.best, chr(9), 3), split_part(b.best, chr(9), 4) = 't'`
		pack = `f.container || chr(9) || array_to_string(f.audio_langs, ',') || chr(9) || array_to_string(f.sub_langs, ',') || chr(9) || CASE WHEN f.hdr THEN 't' ELSE '' END`
	}
	return `
		SELECT i.id, i.library_id, i.kind, i.folder, i.title, i.original_title, i.year, i.tmdb_id, i.imdb_id, i.tvdb_id,
		       i.overview, i.poster, i.backdrop, i.genres, i.genre_ids, i.rating, i.runtime, i.release_date, i.actors, i.director, i.trailer, i.country, i.age, i.age_text, i.own_fields,
		       i.metadata_at, i.metadata_error, i.added_at, ` + contentAt + `, b.files, 0, 0, b.res, ` + best + `
		FROM vod_items i
		JOIN LATERAL (SELECT count(*) AS files, max(f.resolution) AS res,
		                     (array_agg(` + pack + ` ORDER BY ` + bestFirst + `))[1] AS best
		              FROM vod_files f WHERE f.item_id = i.id AND NOT ` + reusedLink + `) b ON b.files > 0`
}

var catalogCols, lineTitleCols = catalogSelect(true), catalogSelect(false)

// CatalogItems returns every item of a library that has at least one file,
// the ones that got something new first.
func (s *Store) CatalogItems(ctx context.Context, libraryID int) ([]VODItem, error) {
	rows, err := s.pool.Query(ctx, catalogCols+` WHERE i.library_id = $1 ORDER BY `+contentAt+` DESC, i.id DESC`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VODItem
	for rows.Next() {
		it, err := scanItemCols(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

// LineTitle is one title as a line's lists see it: the title, its library,
// its manual categories (the main one first) and whether the line has the whole library
// in its bouquets. ErrNotFound: no such title, one without a file, or one of
// a library that is switched off.
type LineTitle struct {
	Item       *VODItem
	Library    Library // without its counters
	Categories []int
	Whole      bool
}

// LineTitle finds a film or series (itemID), or the series of an episode.
func (s *Store) LineTitle(ctx context.Context, userID, itemID, episodeID int64) (*LineTitle, error) {
	if episodeID > 0 {
		id, err := s.EpisodeItemID(ctx, episodeID)
		if err != nil {
			return nil, err
		}
		itemID = id
	}
	it, err := scanItem(s.pool.QueryRow(ctx, lineTitleCols+` WHERE i.id = $1`, itemID))
	if err != nil {
		return nil, err
	}
	t := &LineTitle{Item: it}
	l, err := scanLibrary(s.pool.QueryRow(ctx, libraryHead+` WHERE l.enabled AND l.id = $1`, it.LibraryID))
	if err != nil {
		return nil, err
	}
	t.Library = *l
	err = s.pool.QueryRow(ctx, `SELECT ARRAY(`+itemCategoriesOf+`),
		EXISTS (SELECT 1 FROM vod_libraries l WHERE l.id = $3 AND `+wholeLibrary+`)`, userID, itemID, it.LibraryID).Scan(&t.Categories, &t.Whole)
	return t, err
}

// wholeLibrary: line $1 sees all of library l – through a bouquet, or as a
// line without bouquets (Adult Content only through a bouquet).
const wholeLibrary = `((NOT l.adult AND NOT EXISTS (SELECT 1 FROM user_bouquets ub WHERE ub.user_id = $1))
		OR EXISTS (SELECT 1 FROM line_bouquets ub JOIN bouquet_libraries bl ON bl.bouquet_id = ub.bouquet_id
		           WHERE ub.user_id = $1 AND bl.library_id = l.id))`

// LibrariesForUser: enabled libraries a line may see (bouquet rules as for
// channels), without their counters.
func (s *Store) LibrariesForUser(ctx context.Context, userID int64) ([]Library, error) {
	rows, err := s.pool.Query(ctx, libraryHead+` WHERE l.enabled AND `+wholeLibrary+`
		ORDER BY l.sort_order, l.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Library{}
	for rows.Next() {
		l, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// SourceRequest is how a source is asked for: the user agent (its own, else
// its provider's), the referer and more request headers ("" / nil = none).
type SourceRequest struct {
	UserAgent string
	Referer   string
	Headers   map[string]string
}

// PlayFile is the file a movie (or episode) plays from (BestFile).
type PlayFile struct {
	FileID        int64
	ItemID        int64
	EpisodeID     int64 // 0 = a film
	ProviderID    int64 // 0 = none known
	RelPath       string
	Root          string
	Container     string
	NodeID        int
	PublicURL     string
	SecretEnc     string
	LibraryID     int
	Media         []byte // mediainfo.Info JSON, nil = not probed yet
	DurationMS    int64
	SourceURL     string // a remote title: the URL itself, no server (NodeID 0)
	RemoteMode    string // a remote title: direct | relay | servers (its library's)
	ServerIDs     []int  // the stream servers a remote title plays through (none or 0: the main server)
	SourceRequest        // how SourceURL is asked for
	Missing       bool   // its provider's playlist no longer lists it (and there is no other source)
	HLS           bool   // its stream server has it as HLS too, with the subtitles
}

// MeasuredMS is the file's length as it was read from the file itself (its
// header analysis); 0 when there is none. DurationMS may be a runtime a
// provider or a metadata source said, which is not the file's: what depends
// on the file's true bitrate (the pace films are sent at) uses this.
func (f *PlayFile) MeasuredMS() int64 {
	if len(f.Media) == 0 {
		return 0
	}
	var m struct {
		DurationMS int64 `json:"duration_ms"`
	}
	if json.Unmarshal(f.Media, &m) != nil || m.DurationMS <= 0 {
		return 0
	}
	return m.DurationMS
}

// PlayNode is a load balancer that can pass a remote title on (remote_mode servers).
type PlayNode struct {
	ID        int
	PublicURL string
	SecretEnc string
}

// RemoteServers are the load balancers among ids a remote title can be
// delivered through (#516): enabled, with a public address, and their agent
// answered the health check (node_status, every 15 s) within the last 3
// minutes without an error. only > 0: that server alone, healthy or not (the
// server a viewer was already given).
func (s *Store) RemoteServers(ctx context.Context, ids []int, only int) ([]PlayNode, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.public_url, n.secret_enc FROM nodes n JOIN node_status ns ON ns.node_id = n.id
		WHERE n.enabled AND n.id = ANY($2::int[]) AND n.public_url <> '' AND n.secret_enc <> ''
		AND CASE WHEN $1 > 0 THEN n.id = $1 ELSE ns.last_error = '' AND ns.last_seen_at > now() - interval '3 minutes' END
		ORDER BY n.id`, only, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlayNode
	for rows.Next() {
		var n PlayNode
		if err := rows.Scan(&n.ID, &n.PublicURL, &n.SecretEnc); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// sourceOrder orders a title's URLs (vod_files f), best first: one of a
// provider that is switched on, one its provider still lists, then the
// better picture, then the newest – the URL a later import brought before
// the one it replaced. bestFirst puts its own file on the stream servers in
// front, as players get it.
const (
	// reusedLink: file f's link is another title's by now, it does not play.
	// One edited since plays the new link.
	reusedLink  = `(f.source_reused AND f.playlist_url = '')`
	sourceOrder = reusedLink + `, COALESCE(f.provider_id IN (SELECT id FROM providers WHERE NOT enabled), false), f.source_missing_at IS NOT NULL,
		f.resolution DESC, COALESCE(f.source_at, f.added_at) DESC, f.id DESC`
	bestFirst = `f.source_url NOT LIKE 'engine://%', ` + sourceOrder
)

// BestFile picks the URL a movie (or episode) is passed on from (sourceOrder);
// its own file on the stream servers (engine://) only when it has no URL.
func (s *Store) BestFile(ctx context.Context, itemID, episodeID int64) (*PlayFile, error) {
	return s.playFile(ctx, itemID, episodeID, `f.source_url LIKE 'engine://%', `+sourceOrder)
}

// PlayingFile is the file a player gets: the title's own one on the stream
// servers, else BestFile's.
func (s *Store) PlayingFile(ctx context.Context, itemID, episodeID int64) (*PlayFile, error) {
	return s.playFile(ctx, itemID, episodeID, bestFirst)
}

// TitleFile is one source of a title.
func (s *Store) TitleFile(ctx context.Context, itemID, fileID int64) (*PlayFile, error) {
	return s.playFile(ctx, itemID, 0, sourceOrder, fileID)
}

func (s *Store) playFile(ctx context.Context, itemID, episodeID int64, order string, only ...int64) (*PlayFile, error) {
	// a remote title (migration 0124), a file on the stream servers (engine://):
	// its URL. Files in folders of the 1.x servers (root_id) have no server
	// any more (#61) and are left out.
	var p PlayFile
	var servers []int32
	err := s.pool.QueryRow(ctx, `SELECT f.id, f.item_id, COALESCE(f.episode_id, 0), COALESCE(f.provider_id, 0),
			f.source_url, f.container, i.library_id, f.duration_ms, f.media, l.remote_mode, f.server_ids,
			COALESCE(NULLIF(f.source_user_agent, ''), p.user_agent, ''), f.source_referer, f.source_headers, f.source_missing_at IS NOT NULL,
			f.source_url LIKE 'engine://%' AND EXISTS (SELECT 1 FROM engine_vod_files ev WHERE ev.item_id = f.item_id AND f.source_url = 'engine://' || ev.id AND ev.hls)
		FROM vod_files f JOIN vod_items i ON i.id = f.item_id JOIN vod_libraries l ON l.id = i.library_id
		LEFT JOIN providers p ON p.id = f.provider_id
		WHERE f.root_id IS NULL AND (($1 > 0 AND f.item_id = $1) OR ($2 > 0 AND f.episode_id = $2)) AND ($3::bigint[] IS NULL OR f.id = ANY($3)) AND NOT `+reusedLink+`
		ORDER BY `+order+` LIMIT 1`, itemID, episodeID, only).
		Scan(&p.FileID, &p.ItemID, &p.EpisodeID, &p.ProviderID, &p.SourceURL, &p.Container, &p.LibraryID, &p.DurationMS, &p.Media, &p.RemoteMode, &servers,
			&p.UserAgent, &p.Referer, &p.Headers, &p.Missing, &p.HLS)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, id := range servers {
		p.ServerIDs = append(p.ServerIDs, int(id))
	}
	return &p, nil
}

// SourceRequestOf is how a stream's main source is asked for: its own user
// agent, else its provider's, its referer and headers.
func (s *Store) SourceRequestOf(ctx context.Context, st *Stream) (SourceRequest, error) {
	r := SourceRequest{UserAgent: st.SourceUserAgent, Referer: st.SourceReferer, Headers: st.SourceHeaders}
	if r.UserAgent != "" || st.ProviderID == nil {
		return r, nil
	}
	err := s.pool.QueryRow(ctx, `SELECT user_agent FROM providers WHERE id = $1`, *st.ProviderID).Scan(&r.UserAgent)
	if errors.Is(err, pgx.ErrNoRows) { // deleted meanwhile
		err = nil
	}
	return r, err
}

// RecentItems lists the newest titles across all libraries (dashboard).
func (s *Store) RecentItems(ctx context.Context, limit int) ([]VODItem, error) {
	rows, err := s.pool.Query(ctx, itemCols+` WHERE EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id)
		AND NOT EXISTS (SELECT 1 FROM vod_libraries al WHERE al.id = i.library_id AND al.adult)
		ORDER BY `+contentAt+` DESC, i.id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VODItem{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

// ---- managed nodes (SSH) ---------------------------------------------------------------

// SetNodeSSH stores how the panel reaches a managed node.
func (s *Store) SetNodeSSH(ctx context.Context, id int, host string, port int, user, hostKey, roots string) error {
	_, err := s.pool.Exec(ctx, `UPDATE nodes SET managed = true, ssh_host = $2, ssh_port = $3, ssh_user = $4, ssh_host_key = $5, roots = $6 WHERE id = $1`,
		id, host, port, user, hostKey, roots)
	return err
}

// SetNodeSetup records the state and log of a provisioning / update run.
func (s *Store) SetNodeSetup(ctx context.Context, id int, status, log string) error {
	_, err := s.pool.Exec(ctx, `UPDATE nodes SET setup_status = $2, setup_log = $3 WHERE id = $1`, id, status, log)
	return err
}

func (s *Store) SetNodeRoots(ctx context.Context, id int, roots string) error {
	_, err := s.pool.Exec(ctx, `UPDATE nodes SET roots = $2 WHERE id = $1`, id, roots)
	return err
}

// SetNodeVOD switches VOD on or off for a server (with its library folders).
func (s *Store) SetNodeVOD(ctx context.Context, id int, vod bool, roots string) error {
	_, err := s.pool.Exec(ctx, `UPDATE nodes SET vod = $2, roots = $3 WHERE id = $1`, id, vod, roots)
	return err
}

// NodeLibraries counts the library folders that use a server.
func (s *Store) NodeLibraries(ctx context.Context, id int) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM vod_roots WHERE node_id = $1`, id).Scan(&n)
	return n, err
}

// PanelKey returns the panel's SSH key (sealed private key, public line).
func (s *Store) PanelKey(ctx context.Context, name string) (privateEnc, public string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT private_enc, public FROM panel_keys WHERE name = $1`, name).Scan(&privateEnc, &public)
	return privateEnc, public, mapErr(err)
}

// SavePanelKey stores a new key unless one exists (concurrent first use keeps the first).
func (s *Store) SavePanelKey(ctx context.Context, name, privateEnc, public string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO panel_keys (name, private_enc, public) VALUES ($1, $2, $3) ON CONFLICT (name) DO NOTHING`, name, privateEnc, public)
	return err
}

// ---- conversion to MP4 ----------------------------------------------------------------

// ConvertFile is a library file to convert to MP4 on its load balancer.
type ConvertFile struct {
	FileID  int64
	RootID  int
	NodeID  int
	Root    string // node root id
	RelPath string
	Replace bool // delete the original afterwards
}

// FilesToConvert lists files of libraries with conversion on that are no MP4
// yet, have no MP4 next to them and did not fail before.
func (s *Store) FilesToConvert(ctx context.Context, limit int) ([]ConvertFile, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.id, r.id, r.node_id, r.root, f.rel_path, l.convert = 'replace'
		FROM vod_files f JOIN vod_roots r ON r.id = f.root_id JOIN vod_libraries l ON l.id = r.library_id
		JOIN nodes n ON n.id = r.node_id AND n.enabled
		WHERE l.convert <> 'off' AND f.convert_error = '' AND lower(f.container) NOT IN ('mp4', 'm4v', 'mov')
		  AND NOT EXISTS (SELECT 1 FROM vod_files m WHERE m.root_id = f.root_id
		                  AND m.rel_path = regexp_replace(f.rel_path, '\.[^./]+$', '') || '.mp4')
		ORDER BY f.added_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ConvertFile
	for rows.Next() {
		var c ConvertFile
		if err := rows.Scan(&c.FileID, &c.RootID, &c.NodeID, &c.Root, &c.RelPath, &c.Replace); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetConvertError marks a file whose conversion failed (not tried again).
func (s *Store) SetConvertError(ctx context.Context, rootID int, relPath, msg string) error {
	if msg == "" {
		msg = "failed"
	}
	_, err := s.pool.Exec(ctx, `UPDATE vod_files SET convert_error = $3 WHERE root_id = $1 AND rel_path = $2`, rootID, relPath, msg)
	return err
}

// ResetConvertErrors lets failed files of a library be tried again.
func (s *Store) ResetConvertErrors(ctx context.Context, libraryID int) error {
	_, err := s.pool.Exec(ctx, `UPDATE vod_files f SET convert_error = '' FROM vod_roots r WHERE r.id = f.root_id AND r.library_id = $1`, libraryID)
	return err
}

// RootIDFor finds a library folder by its node and the node's root id.
func (s *Store) RootIDFor(ctx context.Context, nodeID int, root string) (int, error) {
	var id int
	err := s.pool.QueryRow(ctx, `SELECT id FROM vod_roots WHERE node_id = $1 AND root = $2`, nodeID, root).Scan(&id)
	return id, mapErr(err)
}

// NodesConverting lists the servers with at least one converting library.
func (s *Store) NodesConverting(ctx context.Context) (map[int]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT r.node_id FROM vod_roots r JOIN vod_libraries l ON l.id = r.library_id WHERE l.convert <> 'off'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// LibrariesOfBouquets: enabled libraries a line with these bouquets sees
// (none: every library, as for a line without bouquets), without their counters.
func (s *Store) LibrariesOfBouquets(ctx context.Context, bouquetIDs []int) ([]Library, error) {
	rows, err := s.pool.Query(ctx, libraryHead+` WHERE l.enabled AND (cardinality($1::int[]) = 0
		OR EXISTS (SELECT 1 FROM bouquet_libraries bl WHERE bl.bouquet_id = ANY($1) AND bl.library_id = l.id))
		ORDER BY l.sort_order, l.name`, bouquetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Library{}
	for rows.Next() {
		l, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// PlaylistEpisodes: the episodes with a file of the series (by item), in
// season and episode order, each with its best file's container – the M3U
// playlist lists them (get.php, Settings › playlist_library). One query for
// every series of the line.
func (s *Store) PlaylistEpisodes(ctx context.Context, itemIDs []int64) (map[int64][]VODEpisode, error) {
	out := map[int64][]VODEpisode{}
	if len(itemIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT e.item_id, e.id, e.season, e.episode, e.title, COALESCE(f.container, '')
		FROM vod_episodes e
		JOIN LATERAL (SELECT f.container FROM vod_files f WHERE f.episode_id = e.id AND NOT `+reusedLink+` ORDER BY `+bestFirst+` LIMIT 1) f ON true
		WHERE e.item_id = ANY($1) ORDER BY e.item_id, e.season, e.episode`, itemIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item int64
		var e VODEpisode
		if err := rows.Scan(&item, &e.ID, &e.Season, &e.Episode, &e.Title, &e.Container); err != nil {
			return nil, err
		}
		e.Files = 1
		out[item] = append(out[item], e)
	}
	return out, rows.Err()
}
