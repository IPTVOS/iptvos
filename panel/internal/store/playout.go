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
	Mode       string    `json:"mode"`       // before 2.0.4: auto | copy | transcode; nothing reads it
	Height     int       `json:"height"`     // the same
	AudioLang  string    `json:"audio_lang"` // the same
	Epoch      time.Time `json:"epoch"`
	Zone       string    `json:"zone"` // of the fixed times ("": saved before they came)
	UpdatedAt  time.Time `json:"updated_at"`
	Items      int       `json:"items"`
	DurationMS int64     `json:"duration_ms"` // one loop: the titles that play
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
	// The file that plays it (nil fields: no copy on a stream server), as PlayoutPlans chooses it.
	FileID     *int64          `json:"file_id"`
	DurationMS int64           `json:"duration_ms"` // 0 = not known
	Resolution int             `json:"resolution"`
	Codec      string          `json:"codec"`
	Container  string          `json:"container"`
	Size       int64           `json:"size"`
	NodeName   string          `json:"node_name"`
	Media      *mediainfo.Info `json:"media"` // nil = its server has not reported it
	Check      FileCheck       `json:"check"` // filled in by the playout service
	// Folder: the entry is a file of this folder (the editor keeps the folder as one programme).
	Folder *PlayoutFolder `json:"folder,omitempty"`
	// At is its fixed time of day ("20:15", "": none), Days the days of the week (bit 0: Monday; 0: every day).
	At      string `json:"at"`
	Days    int    `json:"days"`
	RelPath string `json:"-"`
	Skip    string `json:"-"` // why it does not play (PlayoutFile.Reason)
}

// PlayoutItem is what the editor saves: a movie, one episode of a series, a
// single file or a whole folder of a library root.
type PlayoutItem struct {
	ItemID    int64          `json:"item_id"`
	EpisodeID *int64         `json:"episode_id"`
	FileID    *int64         `json:"file_id"`
	Folder    *PlayoutFolder `json:"folder"`
	At        string         `json:"at"` // its fixed time and days (PlayoutEntry)
	Days      int            `json:"days"`
}

// PlayoutFolder is a folder of a library root played as a whole.
type PlayoutFolder struct {
	RootID    int    `json:"root_id"`
	Prefix    string `json:"prefix"` // '' = the whole root, else 'dir/sub/'
	Recursive bool   `json:"recursive"`
}

// Items and DurationMS are filled in by the playout service.
const playoutCols = `SELECT s.id, s.name, s.stream_slug, s.logo_url, s.enabled, p.mode, p.height, p.audio_lang, p.epoch, p.zone, p.updated_at
	FROM playout_channels p JOIN streams s ON s.id = p.stream_id`

func scanPlayout(row interface{ Scan(...any) error }) (*PlayoutChannel, error) {
	var c PlayoutChannel
	err := row.Scan(&c.StreamID, &c.Name, &c.Slug, &c.LogoURL, &c.Enabled, &c.Mode, &c.Height, &c.AudioLang, &c.Epoch, &c.Zone, &c.UpdatedAt)
	return &c, err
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
	return out, rows.Err()
}

func (s *Store) PlayoutByStream(ctx context.Context, streamID int64) (*PlayoutChannel, error) {
	c, err := scanPlayout(s.pool.QueryRow(ctx, playoutCols+` WHERE p.stream_id = $1`, streamID))
	if err != nil {
		return nil, mapErr(err)
	}
	return c, nil
}

func (s *Store) PlayoutBySlug(ctx context.Context, slug string) (*PlayoutChannel, error) {
	c, err := scanPlayout(s.pool.QueryRow(ctx, playoutCols+` WHERE s.stream_slug = $1`, slug))
	if err != nil {
		return nil, mapErr(err)
	}
	return c, nil
}

// PlayoutEntries returns the loop in order, each title with the file of the
// plan that plays it; a folder becomes its files (natural order), positions
// count through.
func (s *Store) PlayoutEntries(ctx context.Context, streamID int64, plan *PlayoutPlan) ([]PlayoutEntry, error) {
	files, err := s.playoutFileInfo(ctx, plan.rows())
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT i.position, COALESCE(i.item_id, 0), i.episode_id, COALESCE(v.kind, 'file'), COALESCE(v.title, ''), v.year,
			COALESCE(e.season, 0), COALESCE(e.episode, 0), COALESCE(e.title, ''), COALESCE(NULLIF(e.overview, ''), v.overview, ''),
			COALESCE(v.genres, '{}'), COALESCE(v.poster, ''), COALESCE(NULLIF(e.runtime, 0), v.runtime, 0),
			i.file_id, COALESCE(f.rel_path, ''), i.folder_root_id, COALESCE(i.folder_prefix, ''), i.folder_recursive, i.at_time, i.days
		FROM playout_items i LEFT JOIN vod_items v ON v.id = i.item_id LEFT JOIN vod_episodes e ON e.id = i.episode_id
		LEFT JOIN vod_files f ON f.id = i.file_id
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
		var froot *int
		var fprefix string
		var frec bool
		if err := rows.Scan(&e.Position, &e.ItemID, &e.EpisodeID, &e.Kind, &e.Title, &e.Year, &e.Season, &e.Episode, &e.EpisodeTitle, &e.Overview,
			&e.Genres, &e.Poster, &e.RuntimeMin, &e.FileID, &e.RelPath, &froot, &fprefix, &frec, &e.At, &e.Days); err != nil {
			rows.Close()
			return nil, err
		}
		if froot != nil {
			folders = append(folders, folder{len(out), *froot, fprefix, frec})
			continue
		}
		if e.Title == "" {
			e.Title = fileTitle(e.RelPath)
		}
		f, ok := plan.Files[e.Position]
		if !ok { // saved a moment ago: the next look has it
			f.Reason = "no_file"
		}
		e.setFile(f, files)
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

// folderEntries lists the files of a folder of a 1.x library, naturally
// ordered. The stream servers play none of them: the list keeps its folder
// and says so.
func (s *Store) folderEntries(ctx context.Context, rootID int, prefix string, recursive bool) ([]PlayoutEntry, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.id, f.container, f.size, f.rel_path, COALESCE(v.kind, 'file'), COALESCE(v.id, 0), COALESCE(v.poster, '')
		FROM vod_files f LEFT JOIN vod_items v ON v.id = f.item_id
		WHERE f.root_id = $1 AND left(f.rel_path, length($2)) = $2
		  AND ($3 OR strpos(substr(f.rel_path, length($2) + 1), '/') = 0)`, rootID, prefix, recursive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlayoutEntry{}
	for rows.Next() {
		var id int64
		e := PlayoutEntry{Genres: []string{}, Skip: "no_file"}
		if err := rows.Scan(&id, &e.Container, &e.Size, &e.RelPath, &e.Kind, &e.ItemID, &e.Poster); err != nil {
			return nil, err
		}
		e.FileID, e.Title = &id, fileTitle(e.RelPath) // the file, not the whole title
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
// resetEpoch restarts the loop at the first item now. zone is the time zone of
// the items' fixed times.
func (s *Store) SavePlayout(ctx context.Context, streamID int64, items []PlayoutItem, resetEpoch bool, zone string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO playout_channels (stream_id) VALUES ($1)
		ON CONFLICT (stream_id) DO UPDATE SET updated_at = now(),
			epoch = CASE WHEN $2 THEN now() ELSE playout_channels.epoch END`, streamID, resetEpoch); err != nil {
		return mapErr(err)
	}
	if items != nil {
		if _, err := tx.Exec(ctx, `UPDATE playout_channels SET zone = $2 WHERE stream_id = $1`, streamID, zone); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM playout_items WHERE stream_id = $1`, streamID); err != nil {
			return err
		}
		n := len(items)
		pos, ids, eps, files := make([]int32, n), make([]*int64, n), make([]*int64, n), make([]*int64, n)
		roots, prefixes, recs := make([]*int32, n), make([]*string, n), make([]bool, n)
		ats, days := make([]string, n), make([]int16, n)
		for i, it := range items {
			pos[i], eps[i], files[i], recs[i] = int32(i), it.EpisodeID, it.FileID, true
			ats[i], days[i] = it.At, int16(it.Days)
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
		if _, err := tx.Exec(ctx, `INSERT INTO playout_items (stream_id, position, item_id, episode_id, file_id, folder_root_id, folder_prefix, folder_recursive, at_time, days)
			SELECT $1, p, i, e, f, r, x, rc, a, d FROM unnest($2::int[], $3::bigint[], $4::bigint[], $5::bigint[], $6::int[], $7::text[], $8::bool[], $9::text[], $10::smallint[])
				AS t(p, i, e, f, r, x, rc, a, d)`,
			streamID, pos, ids, eps, files, roots, prefixes, recs, ats, days); err != nil {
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
	Status     string   `json:"status"`      // ok | warn | skip
	Reasons    []string `json:"reasons"`     // no_file, other_server, codec, no_video (skip); resolution, profile, no_audio (warn)
	AudioIndex int      `json:"audio_index"` // the audio track that plays (-1 = none)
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
