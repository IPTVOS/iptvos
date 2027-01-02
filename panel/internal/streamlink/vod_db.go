package streamlink

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
)

// VOD file states (engine_vod_files.state).
const (
	vodQueued    = "queued"    // sent to the home node (or waiting for one), not imported yet
	vodImporting = "importing" // in the home node's import
	vodReady     = "ready"     // imported: a title when it has a library
	vodFailed    = "failed"
	vodDuplicate = "duplicate" // the same content as another file: not imported again
	vodDeleting  = "deleting"  // deleted here; the home node is told (when it is back)
	vodDeleted   = "deleted"   // the home node no longer reports it: kept so the file is never taken in again
)

// Title numbers: what tokens name a VOD file by, the
// Xtream stream id of its movie or episode (xtream/vod.go: movieOffset,
// episodeOffset), so the URLs a player knows name it too.
const (
	vodMovieOffset   = 100_000_000
	vodEpisodeOffset = 200_000_000
)

// VODFile is a file on the stream servers (engine_vod_files).
type VODFile struct {
	ID           int64      `json:"id"`
	Kind         string     `json:"kind"`
	LibraryID    *int       `json:"library_id"`
	Source       string     `json:"source"` // url | path | upload | watch | record (a part of a recording, keep.go)
	SourceRef    string     `json:"source_ref"`
	Name         string     `json:"name"`
	Home         *uint32    `json:"home"`
	Mirrors      []uint32   `json:"mirrors"`
	FileID       *string    `json:"file_id"`
	State        string     `json:"state"`
	Stage        string     `json:"stage"`
	Error        string     `json:"error"`
	Size         int64      `json:"size"`
	ETag         string     `json:"-"`
	Duration     float64    `json:"duration"`
	NeedsVariant bool       `json:"needs_variant"`
	HLS          bool       `json:"hls"`
	ItemID       *int64     `json:"item_id"`
	EpisodeID    *int64     `json:"episode_id"`
	CreatedAt    time.Time  `json:"created_at"`
	ReadyAt      *time.Time `json:"ready_at"`
	Titled       bool       `json:"titled"`
	// MoveTo: the server copying the file to become its new home (vodMove);
	// Left: copies on former homes, "<server>/<file id>", deleted there
	// once the server is back.
	MoveTo *uint32  `json:"move_to"`
	Left   []string `json:"-"`
	// MoveStopped: a move the admin stopped, or one given up; not started
	// again by itself while the home stays lost. MoveAuto: the move going
	// on was started by itself (a lost home): dropped when the home is
	// back before the copy is ready.
	MoveStopped bool `json:"move_stopped"`
	MoveAuto    bool `json:"-"`
	// Media: its picture, sound and subtitles, as its home node reported
	// them (nil: not reported yet, vodmedia.go).
	Media *mediainfo.Info `json:"media"`
	// Fault: something is wrong with the file on its home server
	// (uplink.VODFault*; "": nothing found), vodfault.go.
	Fault       string     `json:"fault"`
	FaultDetail string     `json:"fault_detail,omitempty"`
	FaultAt     *time.Time `json:"fault_at,omitempty"`
	// Replaces: the file whose title this one takes over once it is ready.
	Replaces *int64 `json:"replaces"`
	// SubsHave: the set of added subtitles its home server has taken, as it
	// reported ("": none), vodsubs.go.
	SubsHave string `json:"-"`
	// WatchFolder: the panel's Watch Folder that found it (watch.go).
	WatchFolder *int64 `json:"watch_folder,omitempty"`
}

// Num is the title number the file plays under (0: no title yet).
func (f VODFile) Num() uint64 {
	switch {
	case f.EpisodeID != nil:
		return uint64(vodEpisodeOffset + *f.EpisodeID)
	case f.ItemID != nil && f.Kind == "movie":
		return uint64(vodMovieOffset + *f.ItemID)
	}
	return 0
}

// ref is the file's name in import requests.
func (f VODFile) ref() string { return strconv.FormatInt(f.ID, 10) }

const vodCols = `id, kind, library_id, source, source_ref, name, home_lb, mirrors, file_id, state, stage, error, size, etag,
	duration, needs_variant, hls, item_id, episode_id, created_at, ready_at, titled, move_to, left_copies,
	move_stopped, move_auto, media, fault, fault_detail, fault_at, replaces, subs_rev, watch_folder`

func scanVOD(row pgx.Row) (VODFile, error) {
	var f VODFile
	var home, moveTo *int32
	var mirrors []int32
	err := row.Scan(&f.ID, &f.Kind, &f.LibraryID, &f.Source, &f.SourceRef, &f.Name, &home, &mirrors, &f.FileID, &f.State, &f.Stage,
		&f.Error, &f.Size, &f.ETag, &f.Duration, &f.NeedsVariant, &f.HLS, &f.ItemID, &f.EpisodeID, &f.CreatedAt, &f.ReadyAt, &f.Titled,
		&moveTo, &f.Left, &f.MoveStopped, &f.MoveAuto, &f.Media,
		&f.Fault, &f.FaultDetail, &f.FaultAt, &f.Replaces, &f.SubsHave, &f.WatchFolder)
	if home != nil {
		h := uint32(*home)
		f.Home = &h
	}
	if moveTo != nil {
		m := uint32(*moveTo)
		f.MoveTo = &m
	}
	if f.Left == nil {
		f.Left = []string{}
	}
	f.Mirrors = make([]uint32, 0, len(mirrors))
	for _, m := range mirrors {
		f.Mirrors = append(f.Mirrors, uint32(m))
	}
	return f, err
}

func (d db) vodFiles(ctx context.Context) ([]VODFile, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+vodCols+` FROM engine_vod_files ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VODFile
	for rows.Next() {
		f, err := scanVOD(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (d db) vodFile(ctx context.Context, id int64) (VODFile, error) {
	f, err := scanVOD(d.pool.QueryRow(ctx, `SELECT `+vodCols+` FROM engine_vod_files WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return f, errNotFound
	}
	return f, err
}

func (d db) addVOD(ctx context.Context, f VODFile) (VODFile, error) {
	return scanVOD(d.pool.QueryRow(ctx, `INSERT INTO engine_vod_files (kind, library_id, source, source_ref, name, home_lb, state, file_id,
		size, etag, duration, needs_variant, hls, ready_at, stage, replaces, watch_folder)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) RETURNING `+vodCols,
		f.Kind, f.LibraryID, f.Source, f.SourceRef, f.Name, i32p(f.Home), f.State, f.FileID, f.Size, f.ETag, f.Duration, f.NeedsVariant, f.HLS, f.ReadyAt,
		f.Stage, f.Replaces, f.WatchFolder)) // an upload's "uploading": not sent to its home before it is here
}

// saveVOD writes what the import changes of a file. A file being deleted
// (the admin API) is not taken back by a tick that loaded it before. Its
// title and episode are written only while they exist: this tick's copy may
// still name ones a library delete just removed (it set them to NULL, #124).
func (d db) saveVOD(ctx context.Context, f VODFile) error {
	mirrors := make([]int32, len(f.Mirrors))
	for i, m := range f.Mirrors {
		mirrors[i] = int32(m)
	}
	_, err := d.pool.Exec(ctx, `UPDATE engine_vod_files SET home_lb = $2, mirrors = $3, file_id = $4, state = $5, stage = $6, error = $7,
		size = $8, etag = $9, duration = $10, needs_variant = $11, hls = $12,
		item_id = (SELECT id FROM vod_items WHERE id = $13), episode_id = (SELECT id FROM vod_episodes WHERE id = $14), ready_at = $15, titled = $16,
		move_to = $17, left_copies = $18, move_stopped = $19, move_auto = $20, name = $21, media = $22, fault = $23, fault_detail = $24, fault_at = $25,
		subs_rev = $26, updated_at = now()
		WHERE id = $1 AND (state NOT IN ('deleting', 'deleted') OR $5 IN ('deleting', 'deleted'))`, f.ID, i32p(f.Home), mirrors, f.FileID, f.State, f.Stage,
		f.Error, f.Size, f.ETag, f.Duration, f.NeedsVariant, f.HLS, f.ItemID, f.EpisodeID, f.ReadyAt, f.Titled, i32p(f.MoveTo), nonNilStrings(f.Left),
		f.MoveStopped, f.MoveAuto, f.Name, f.Media, f.Fault, f.FaultDetail, f.FaultAt, f.SubsHave)
	if err != nil || f.State != vodReady {
		return err
	}
	return d.saveVODTitleFile(ctx, f)
}

// failCutUpload fails an upload row that still says uploading; false: it
// does not (the upload finished meanwhile).
func (d db) failCutUpload(ctx context.Context, id int64, code string) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE engine_vod_files SET state = 'failed', stage = '', error = $2, updated_at = now()
		WHERE id = $1 AND state = 'queued' AND stage = 'uploading'`, id, code)
	return tag.RowsAffected() == 1, err
}

func (d db) deleteVOD(ctx context.Context, id int64) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM engine_vod_files WHERE id = $1`, id)
	return err
}

// dropVODTitle removes the title's file row of f (engine://<id>), and the
// episode or movie when it has no other file.
func (d db) dropVODTitle(ctx context.Context, f VODFile) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := dropVODTitleIn(ctx, tx, f); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func dropVODTitleIn(ctx context.Context, tx pgx.Tx, f VODFile) error {
	rows, err := tx.Query(ctx, `DELETE FROM vod_files WHERE root_id IS NULL AND source_url = $1 RETURNING COALESCE(episode_id, 0)`, vodSourceURL(f.ID))
	if err != nil {
		return err
	}
	episodes, err := pgx.CollectRows(rows, pgx.RowTo[int64]) // a file of two episodes: both
	if err != nil {
		return err
	}
	if f.EpisodeID != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM vod_episodes e WHERE e.id = ANY($1) AND NOT EXISTS (SELECT 1 FROM vod_files x WHERE x.episode_id = e.id)`,
			append(episodes, *f.EpisodeID)); err != nil {
			return err
		}
	}
	if f.ItemID != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM vod_items i WHERE i.id = $1 AND NOT EXISTS (SELECT 1 FROM vod_files x WHERE x.item_id = i.id)`,
			*f.ItemID); err != nil {
			return err
		}
	}
	return nil
}

// vodFirstEpisode is the episode a stream server file with episode id plays
// under, when id is a further one in that file (0: none).
func (d db) vodFirstEpisode(ctx context.Context, id int64) (int64, error) {
	var first int64
	err := d.pool.QueryRow(ctx, `SELECT COALESCE((SELECT f.episode_id FROM vod_files v JOIN engine_vod_files f ON f.item_id = v.item_id AND v.source_url = 'engine://' || f.id
		WHERE v.episode_id = $1 AND v.root_id IS NULL AND f.episode_id <> $1 AND f.state = 'ready' ORDER BY f.ready_at DESC NULLS LAST LIMIT 1), 0)`, id).Scan(&first)
	return first, err
}

// vodTitles names the files' titles ("Show · S01E02" for an episode,
// "Show · S01E02–E03" for a file of two).
func (d db) vodTitles(ctx context.Context) (map[int64]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT f.id, i.title, e.season, e.episode,
			(SELECT max(x.episode) FROM vod_files v JOIN vod_episodes x ON x.id = v.episode_id WHERE v.item_id = f.item_id AND v.root_id IS NULL AND v.source_url = 'engine://' || f.id)
		FROM engine_vod_files f
		JOIN vod_items i ON i.id = f.item_id LEFT JOIN vod_episodes e ON e.id = f.episode_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var title string
		var season, episode, last *int
		if err := rows.Scan(&id, &title, &season, &episode, &last); err != nil {
			return nil, err
		}
		if season != nil && episode != nil {
			title += fmt.Sprintf(" · S%02dE%02d", *season, *episode)
			if last != nil && *last > *episode {
				title += fmt.Sprintf("–E%02d", *last)
			}
		}
		out[id] = title
	}
	return out, rows.Err()
}

// vodLibrary is a library a stream server file can go to: one with source
// "remote" (its titles have no scanned folder).
type vodLibrary struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Adult bool   `json:"adult"`
}

func (d db) vodLibraries(ctx context.Context) ([]vodLibrary, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, name, kind, adult FROM vod_libraries WHERE source = 'remote' AND enabled
		ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []vodLibrary{}
	for rows.Next() {
		var l vodLibrary
		if err := rows.Scan(&l.ID, &l.Name, &l.Kind, &l.Adult); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// vodPopular is the titles played most in the last 7 days.
func (d db) vodPopular(ctx context.Context, limit int) ([]int64, error) {
	rows, err := d.pool.Query(ctx, `SELECT item_id FROM stat_vod WHERE day >= current_date - 7
		GROUP BY item_id ORDER BY sum(plays) DESC, item_id LIMIT $1`, limit)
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

func nonNilStrings(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func i32p(v *uint32) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v)
	return &n
}

// vodSourceURL is what a title's file row names a stream server file by.
func vodSourceURL(id int64) string { return "engine://" + strconv.FormatInt(id, 10) }

// The largest file an import takes (#71): the setting engine_vod_max_gb,
// for uploads (checked before the file comes in) and downloads (the home
// node stops at it).
const (
	settingVODMaxGB = "engine_vod_max_gb"
	vodMaxGBDefault = 100
	vodMaxGBLimit   = 10_000
)

// vodMaxBytes is the setting in bytes.
func (e *Engine) vodMaxBytes(ctx context.Context) (int64, error) {
	v, err := e.d.setting(ctx, settingVODMaxGB, strconv.Itoa(vodMaxGBDefault))
	if err != nil {
		return 0, err
	}
	gb, err := strconv.Atoi(v)
	if err != nil || gb < 1 || gb > vodMaxGBLimit {
		gb = vodMaxGBDefault
	}
	return int64(gb) << 30, nil
}
