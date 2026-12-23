package store

import (
	"context"
	"encoding/json"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
)

// PlayoutChannel is a 24/7 channel: a stream whose source is a looping list of VOD files.
type PlayoutChannel struct {
	StreamID   int64     `json:"stream_id"`
	Name       string    `json:"name"`
	Slug       string    `json:"stream_slug"`
	LogoURL    string    `json:"logo_url"`
	Enabled    bool      `json:"enabled"`
	Mode       string    `json:"mode"` // auto | copy | transcode
	Height     int       `json:"height"`
	AudioLang  string    `json:"audio_lang"` // '' = first track
	Epoch      time.Time `json:"epoch"`
	UpdatedAt  time.Time `json:"updated_at"`
	Items      int       `json:"items"`
	DurationMS int64     `json:"duration_ms"` // one loop (unprobed files use their runtime)
}

// PlayoutEntry is one programme of the loop with the file that plays it.
type PlayoutEntry struct {
	Position     int      `json:"position"`
	ItemID       int64    `json:"item_id"`
	EpisodeID    *int64   `json:"episode_id"`
	Kind         string   `json:"kind"`
	Title        string   `json:"title"`
	Year         *int     `json:"year"`
	Season       int      `json:"season,omitempty"`
	Episode      int      `json:"episode,omitempty"`
	EpisodeTitle string   `json:"episode_title,omitempty"`
	Overview     string   `json:"overview"`
	Genres       []string `json:"genres"`
	Poster       string   `json:"poster"`
	RuntimeMin   int      `json:"runtime_min"`
	// Best file (nil fields when no file is available on an enabled server).
	FileID     *int64          `json:"file_id"`
	DurationMS int64           `json:"duration_ms"` // 0 = not probed yet, -1 = unreadable
	Resolution int             `json:"resolution"`
	Codec      string          `json:"codec"`
	Container  string          `json:"container"`
	Size       int64           `json:"size"`
	NodeName   string          `json:"node_name"`
	Media      *mediainfo.Info `json:"media"` // nil = not analysed yet
	Check      FileCheck       `json:"check"` // filled in by the playout service
	// Folder: the entry is a file of this folder (the editor keeps the folder as one programme).
	Folder    *PlayoutFolder `json:"folder,omitempty"`
	RelPath   string         `json:"-"`
	Root      string         `json:"-"`
	APIURL    string         `json:"-"`
	SecretEnc string         `json:"-"`
}

// PlayoutItem is what the editor saves: a movie, one episode of a series, a
// single file or a whole folder of a library root.
type PlayoutItem struct {
	ItemID    int64          `json:"item_id"`
	EpisodeID *int64         `json:"episode_id"`
	FileID    *int64         `json:"file_id"`
	Folder    *PlayoutFolder `json:"folder"`
}

// PlayoutFolder is a folder of a library root played as a whole.
type PlayoutFolder struct {
	RootID    int    `json:"root_id"`
	Prefix    string `json:"prefix"` // '' = the whole root, else 'dir/sub/'
	Recursive bool   `json:"recursive"`
}

// Items and DurationMS are filled in from the expanded loop (folders count with their files).
const playoutCols = `SELECT s.id, s.name, s.stream_slug, s.logo_url, s.enabled, p.mode, p.height, p.audio_lang, p.epoch, p.updated_at
	FROM playout_channels p JOIN streams s ON s.id = p.stream_id`

func scanPlayout(row interface{ Scan(...any) error }) (*PlayoutChannel, error) {
	var c PlayoutChannel
	err := row.Scan(&c.StreamID, &c.Name, &c.Slug, &c.LogoURL, &c.Enabled, &c.Mode, &c.Height, &c.AudioLang, &c.Epoch, &c.UpdatedAt)
	return &c, err
}

// withLoop fills in the number of programmes and the length of one loop.
func (s *Store) withLoop(ctx context.Context, c *PlayoutChannel) error {
	entries, err := s.PlayoutEntries(ctx, c.StreamID)
	if err != nil {
		return err
	}
	c.Items, c.DurationMS = len(entries), 0
	for _, e := range entries {
		c.DurationMS += e.LoopMS()
	}
	return nil
}

func (s *Store) ListPlayout(ctx context.Context) ([]PlayoutChannel, error) {
	rows, err := s.pool.Query(ctx, playoutCols+` ORDER BY s.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlayoutChannel{}
	for rows.Next() {
		c, err := scanPlayout(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if err := s.withLoop(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) PlayoutByStream(ctx context.Context, streamID int64) (*PlayoutChannel, error) {
	c, err := scanPlayout(s.pool.QueryRow(ctx, playoutCols+` WHERE p.stream_id = $1`, streamID))
	if err != nil {
		return nil, mapErr(err)
	}
	return c, s.withLoop(ctx, c)
}

func (s *Store) PlayoutBySlug(ctx context.Context, slug string) (*PlayoutChannel, error) {
	c, err := scanPlayout(s.pool.QueryRow(ctx, playoutCols+` WHERE s.stream_slug = $1`, slug))
	if err != nil {
		return nil, mapErr(err)
	}
	return c, s.withLoop(ctx, c)
}

// LoopMS is how long the programme takes in the schedule (unprobed files use
// the runtime from TMDB, else 45 minutes).
func (e PlayoutEntry) LoopMS() int64 {
	switch {
	case e.DurationMS > 0:
		return e.DurationMS
	case e.RuntimeMin > 0:
		return int64(e.RuntimeMin) * 60000
	}
	return 2700000
}

// PlayoutEntries returns the loop in order, each with its best playable file;
// a folder becomes its files (natural order), positions count through.
func (s *Store) PlayoutEntries(ctx context.Context, streamID int64) ([]PlayoutEntry, error) {
	rows, err := s.pool.Query(ctx, `SELECT i.position, COALESCE(i.item_id, 0), i.episode_id, COALESCE(v.kind, 'file'), COALESCE(v.title, ''), v.year,
			COALESCE(e.season, 0), COALESCE(e.episode, 0), COALESCE(e.title, ''), COALESCE(NULLIF(e.overview, ''), v.overview, ''),
			COALESCE(v.genres, '{}'), COALESCE(v.poster, ''), COALESCE(NULLIF(e.runtime, 0), v.runtime, 0),
			f.id, COALESCE(f.duration_ms, 0), COALESCE(f.resolution, 0), COALESCE(f.codec, ''), COALESCE(f.container, ''), COALESCE(f.size, 0),
			COALESCE(f.node_name, ''), COALESCE(f.rel_path, ''), COALESCE(f.root, ''), COALESCE(f.api_url, ''), COALESCE(f.secret_enc, ''), f.media,
			i.folder_root_id, COALESCE(i.folder_prefix, ''), i.folder_recursive
		FROM playout_items i LEFT JOIN vod_items v ON v.id = i.item_id LEFT JOIN vod_episodes e ON e.id = i.episode_id
		LEFT JOIN LATERAL (SELECT f.id, f.duration_ms, f.resolution, f.codec, f.container, f.size, f.rel_path, f.media, r.root, n.name AS node_name, n.api_url, n.secret_enc
			FROM vod_files f JOIN vod_roots r ON r.id = f.root_id JOIN nodes n ON n.id = r.node_id AND n.enabled
			LEFT JOIN node_status ns ON ns.node_id = n.id
			WHERE (i.file_id IS NOT NULL AND f.id = i.file_id)
			   OR (i.item_id IS NOT NULL AND ((i.episode_id IS NULL AND f.item_id = i.item_id) OR f.episode_id = i.episode_id))
			ORDER BY (COALESCE(ns.last_error, '') = '') DESC, f.resolution DESC, f.size DESC LIMIT 1) f ON true
		WHERE i.stream_id = $1 ORDER BY i.position`, streamID)
	if err != nil {
		return nil, err
	}
	type folder struct {
		at        int // index in out where its files go
		root      int
		prefix    string
		recursive bool
	}
	out := []PlayoutEntry{}
	var folders []folder
	for rows.Next() {
		var e PlayoutEntry
		var media []byte
		var froot *int
		var fprefix string
		var frec bool
		if err := rows.Scan(&e.Position, &e.ItemID, &e.EpisodeID, &e.Kind, &e.Title, &e.Year, &e.Season, &e.Episode, &e.EpisodeTitle, &e.Overview,
			&e.Genres, &e.Poster, &e.RuntimeMin, &e.FileID, &e.DurationMS, &e.Resolution, &e.Codec, &e.Container, &e.Size,
			&e.NodeName, &e.RelPath, &e.Root, &e.APIURL, &e.SecretEnc, &media, &froot, &fprefix, &frec); err != nil {
			rows.Close()
			return nil, err
		}
		if froot != nil {
			folders = append(folders, folder{len(out), *froot, fprefix, frec})
			continue
		}
		if len(media) > 0 {
			var m mediainfo.Info
			if json.Unmarshal(media, &m) == nil {
				e.Media = &m
			}
		}
		if e.Title == "" {
			e.Title = fileTitle(e.RelPath)
		}
		out = append(out, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// folders, from the last so the insert positions stay right
	for k := len(folders) - 1; k >= 0; k-- {
		f := folders[k]
		files, err := s.folderEntries(ctx, f.root, f.prefix, f.recursive)
		for i := range files {
			files[i].Folder = &PlayoutFolder{RootID: f.root, Prefix: f.prefix, Recursive: f.recursive}
		}
		if err != nil {
			return nil, err
		}
		out = append(out[:f.at], append(files, out[f.at:]...)...)
	}
	for i := range out {
		out[i].Position = i
	}
	return out, nil
}

// folderEntries lists the files of a folder of a library root (only files on enabled servers), naturally ordered.
func (s *Store) folderEntries(ctx context.Context, rootID int, prefix string, recursive bool) ([]PlayoutEntry, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.id, f.duration_ms, f.resolution, f.codec, f.container, f.size, f.rel_path, f.media,
			r.root, n.name, n.api_url, n.secret_enc, COALESCE(v.title, ''), COALESCE(v.kind, 'file'), COALESCE(v.id, 0), COALESCE(v.poster, '')
		FROM vod_files f JOIN vod_roots r ON r.id = f.root_id JOIN nodes n ON n.id = r.node_id AND n.enabled
		LEFT JOIN vod_items v ON v.id = f.item_id
		WHERE f.root_id = $1 AND left(f.rel_path, length($2)) = $2
		  AND ($3 OR strpos(substr(f.rel_path, length($2) + 1), '/') = 0)`, rootID, prefix, recursive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlayoutEntry{}
	for rows.Next() {
		var e PlayoutEntry
		var id int64
		var media []byte
		var title string
		if err := rows.Scan(&id, &e.DurationMS, &e.Resolution, &e.Codec, &e.Container, &e.Size, &e.RelPath, &media,
			&e.Root, &e.NodeName, &e.APIURL, &e.SecretEnc, &title, &e.Kind, &e.ItemID, &e.Poster); err != nil {
			return nil, err
		}
		e.FileID, e.Genres = &id, []string{}
		e.Title = fileTitle(e.RelPath) // the file plays, not the whole title
		if len(media) > 0 {
			var m mediainfo.Info
			if json.Unmarshal(media, &m) == nil {
				e.Media = &m
			}
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(a, b int) bool { return naturalLess(out[a].RelPath, out[b].RelPath) })
	return out, rows.Err()
}

// fileTitle is the file name without folder and extension ("Show/S01/Ep 03.mkv" → "Ep 03").
func fileTitle(rel string) string {
	name := path.Base(rel)
	return strings.TrimSuffix(name, path.Ext(name))
}

// naturalLess compares like a person: "Ep 2" before "Ep 10", case-insensitive.
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		ca, cb := a[0], b[0]
		if isDigit(ca) && isDigit(cb) {
			na, ra := leadingNumber(a)
			nb, rb := leadingNumber(b)
			if na != nb {
				return na < nb
			}
			a, b = ra, rb
			continue
		}
		if ca != cb {
			return ca < cb
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func leadingNumber(s string) (uint64, string) {
	var n uint64
	i := 0
	for i < len(s) && isDigit(s[i]) {
		n = n*10 + uint64(s[i]-'0')
		i++
	}
	return n, s[i:]
}

// FolderListing is one folder of a library root in the 24/7 editor.
type FolderListing struct {
	Folders []FolderInfo `json:"folders"`
	Files   []FileInfo   `json:"files"`
}

type FolderInfo struct {
	Name       string `json:"name"`
	Path       string `json:"path"` // prefix for the next listing ("dir/sub/")
	Files      int    `json:"files"`
	DurationMS int64  `json:"duration_ms"`
}

type FileInfo struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	DurationMS int64  `json:"duration_ms"`
	Title      string `json:"title"` // library title it belongs to ('' = unmatched)
}

// BrowseFolder lists the subfolders (with their file counts) and files directly in a folder of a library root.
func (s *Store) BrowseFolder(ctx context.Context, rootID int, prefix string) (*FolderListing, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.id, substr(f.rel_path, length($2) + 1), f.size, f.duration_ms, COALESCE(v.title, '')
		FROM vod_files f LEFT JOIN vod_items v ON v.id = f.item_id
		WHERE f.root_id = $1 AND left(f.rel_path, length($2)) = $2`, rootID, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &FolderListing{Folders: []FolderInfo{}, Files: []FileInfo{}}
	sub := map[string]*FolderInfo{}
	for rows.Next() {
		var f FileInfo
		var rest string
		if err := rows.Scan(&f.ID, &rest, &f.Size, &f.DurationMS, &f.Title); err != nil {
			return nil, err
		}
		if dir, _, ok := strings.Cut(rest, "/"); ok {
			fi := sub[dir]
			if fi == nil {
				fi = &FolderInfo{Name: dir, Path: prefix + dir + "/"}
				sub[dir] = fi
			}
			fi.Files++
			if f.DurationMS > 0 {
				fi.DurationMS += f.DurationMS
			} else {
				fi.DurationMS += 2700000
			}
			continue
		}
		f.Name = rest
		out.Files = append(out.Files, f)
	}
	for _, fi := range sub {
		out.Folders = append(out.Folders, *fi)
	}
	sort.Slice(out.Folders, func(a, b int) bool { return naturalLess(out.Folders[a].Name, out.Folders[b].Name) })
	sort.Slice(out.Files, func(a, b int) bool { return naturalLess(out.Files[a].Name, out.Files[b].Name) })
	return out, rows.Err()
}

// SavePlayout creates or updates the channel settings and replaces its items.
// resetEpoch restarts the loop at the first item now.
func (s *Store) SavePlayout(ctx context.Context, streamID int64, mode string, height int, audioLang string, items []PlayoutItem, resetEpoch bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO playout_channels (stream_id, mode, height, audio_lang) VALUES ($1, $2, $3, $5)
		ON CONFLICT (stream_id) DO UPDATE SET mode = $2, height = $3, audio_lang = $5, updated_at = now(),
			epoch = CASE WHEN $4 THEN now() ELSE playout_channels.epoch END`, streamID, mode, height, resetEpoch, audioLang); err != nil {
		return mapErr(err)
	}
	if items != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM playout_items WHERE stream_id = $1`, streamID); err != nil {
			return err
		}
		n := len(items)
		pos, ids, eps, files := make([]int32, n), make([]*int64, n), make([]*int64, n), make([]*int64, n)
		roots, prefixes, recs := make([]*int32, n), make([]*string, n), make([]bool, n)
		for i, it := range items {
			pos[i], eps[i], files[i], recs[i] = int32(i), it.EpisodeID, it.FileID, true
			switch {
			case it.Folder != nil:
				r, p := int32(it.Folder.RootID), it.Folder.Prefix
				roots[i], prefixes[i], recs[i], eps[i] = &r, &p, it.Folder.Recursive, nil
			case it.FileID != nil:
				eps[i] = nil
			default:
				id := it.ItemID
				ids[i] = &id
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO playout_items (stream_id, position, item_id, episode_id, file_id, folder_root_id, folder_prefix, folder_recursive)
			SELECT $1, p, i, e, f, r, x, rc FROM unnest($2::int[], $3::bigint[], $4::bigint[], $5::bigint[], $6::int[], $7::text[], $8::bool[]) AS t(p, i, e, f, r, x, rc)`,
			streamID, pos, ids, eps, files, roots, prefixes, recs); err != nil {
			return mapErr(err)
		}
	}
	return tx.Commit(ctx)
}

// SetFileMedia stores a file's header analysis; info nil marks it unreadable (duration -1).
func (s *Store) SetFileMedia(ctx context.Context, fileID int64, info *mediainfo.Info) error {
	if info == nil {
		_, err := s.pool.Exec(ctx, `UPDATE vod_files SET duration_ms = -1, media = NULL WHERE id = $1`, fileID)
		return err
	}
	b, err := json.Marshal(info)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE vod_files SET duration_ms = $2, media = $3 WHERE id = $1`, fileID, info.DurationMS, b)
	return err
}

// SeriesEpisodes lists the episodes of a series that have a file (season 0 = all), in order.
func (s *Store) SeriesEpisodes(ctx context.Context, itemID int64, season int) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.id FROM vod_episodes e
		WHERE e.item_id = $1 AND ($2 = 0 OR e.season = $2) AND e.season > 0
			AND EXISTS (SELECT 1 FROM vod_files f WHERE f.episode_id = e.id)
		ORDER BY e.season, e.episode`, itemID, season)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ItemKind returns movie / series for an item (validation of saved items).
func (s *Store) ItemKind(ctx context.Context, itemID int64) (string, error) {
	var k string
	err := s.pool.QueryRow(ctx, `SELECT kind FROM vod_items WHERE id = $1`, itemID).Scan(&k)
	return k, mapErr(err)
}

// FileCheck is the pre-check result of one programme for its channel.
type FileCheck struct {
	Status     string   `json:"status"`      // ok | warn | skip | pending
	Reasons    []string `json:"reasons"`     // resolution, codec, profile, no_video, no_audio, lang_missing, unreadable, no_file
	AudioIndex int      `json:"audio_index"` // audio track to play (-1 = none: silence)
}

// RootExists tells whether a library root exists.
func (s *Store) RootExists(ctx context.Context, id int) bool {
	var ok bool
	_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vod_roots WHERE id = $1)`, id).Scan(&ok)
	return ok
}

// FileExists tells whether a library file exists.
func (s *Store) FileExists(ctx context.Context, id int64) bool {
	var ok bool
	_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vod_files WHERE id = $1)`, id).Scan(&ok)
	return ok
}
