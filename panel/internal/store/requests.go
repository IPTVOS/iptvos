package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- requests ("please add …") -------------------------------------------------------

type Request struct {
	ID            int64      `json:"id"`
	RequesterKind string     `json:"requester_kind"`
	RequesterID   int64      `json:"requester_id"`
	RequesterName string     `json:"requester_name"`
	Kind          string     `json:"kind"`
	TMDB          int        `json:"tmdb_id"`
	Title         string     `json:"title"`
	Year          *int       `json:"year"`
	Poster        string     `json:"poster"`
	Language      string     `json:"language"`
	Note          string     `json:"note"`
	Status        string     `json:"status"`
	Reply         string     `json:"reply"`
	DecidedBy     string     `json:"decided_by"`
	CreatedAt     time.Time  `json:"created_at"`
	DecidedAt     *time.Time `json:"decided_at"`
	Votes         int        `json:"votes"` // requests for the same title
}

const requestCols = `SELECT r.id, r.requester_kind, r.requester_id, r.requester_name, r.kind, r.tmdb_id, r.title, r.year, r.poster, r.language,
	r.note, r.status, r.reply, r.decided_by, r.created_at, r.decided_at,
	(SELECT count(*) FROM requests o WHERE o.kind = r.kind AND o.tmdb_id = r.tmdb_id AND o.language = r.language)
	FROM requests r`

func (s *Store) queryRequests(ctx context.Context, sql string, args ...any) ([]Request, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Request{}
	for rows.Next() {
		var r Request
		if err := rows.Scan(&r.ID, &r.RequesterKind, &r.RequesterID, &r.RequesterName, &r.Kind, &r.TMDB, &r.Title, &r.Year, &r.Poster, &r.Language,
			&r.Note, &r.Status, &r.Reply, &r.DecidedBy, &r.CreatedAt, &r.DecidedAt, &r.Votes); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListRequests: status "" = all; requester filter when kind != "".
func (s *Store) ListRequests(ctx context.Context, status, requesterKind string, requesterIDs []int64, limit int) ([]Request, error) {
	return s.queryRequests(ctx, requestCols+` WHERE ($1 = '' OR r.status = $1)
		AND ($2 = '' OR (r.requester_kind = $2 AND r.requester_id = ANY($3)))
		ORDER BY (r.status = 'pending') DESC, r.created_at DESC LIMIT $4`, status, requesterKind, requesterIDs, limit)
}

func (s *Store) RequestByID(ctx context.Context, id int64) (*Request, error) {
	list, err := s.queryRequests(ctx, requestCols+` WHERE r.id = $1`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

type NewRequest struct {
	RequesterKind string
	RequesterID   int64
	RequesterName string
	Kind          string
	TMDB          int
	Title         string
	Year          int
	Poster        string
	Language      string
	Note          string
}

func (s *Store) CreateRequest(ctx context.Context, in NewRequest) (*Request, error) {
	var id int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO requests (requester_kind, requester_id, requester_name, kind, tmdb_id, title, year, poster, language, note)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, 0), $8, $9, $10) RETURNING id`, in.RequesterKind, in.RequesterID, in.RequesterName,
		in.Kind, in.TMDB, in.Title, in.Year, in.Poster, in.Language, in.Note).Scan(&id); err != nil {
		return nil, mapErr(err)
	}
	return s.RequestByID(ctx, id)
}

// RequestsToday counts a requester's requests in the last 24 hours (rate limit).
func (s *Store) RequestsToday(ctx context.Context, kind string, id int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM requests WHERE requester_kind = $1 AND requester_id = $2 AND created_at > now() - interval '1 day'`,
		kind, id).Scan(&n)
	return n, err
}

// OpenRequestFor returns an existing pending / approved request of the same requester.
func (s *Store) OpenRequestFor(ctx context.Context, kind string, id int64, mediaKind string, tmdb int, lang string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM requests WHERE requester_kind = $1 AND requester_id = $2 AND kind = $3
		AND tmdb_id = $4 AND language = $5 AND status IN ('pending', 'approved'))`, kind, id, mediaKind, tmdb, lang).Scan(&ok)
	return ok, err
}

// DecideRequest sets the decision on every open request for the same title
// and language (several people often ask for the same movie).
func (s *Store) DecideRequest(ctx context.Context, id int64, status, reply, by string) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE requests o SET status = $2, reply = $3, decided_by = $4, decided_at = now()
		FROM requests r WHERE r.id = $1 AND o.kind = r.kind AND o.tmdb_id = r.tmdb_id AND o.language = r.language
		AND (o.id = r.id OR o.status = 'pending')`, id, status, reply, by)
	return tag.RowsAffected(), err
}

// titleLanguage is the language of a title (vod_items i in vod_libraries l):
// its own, as one library holds titles of several, else its library's.
const titleLanguage = `COALESCE(NULLIF(i.language, ''), l.language)`

// MarkRequestsAvailable completes approved requests whose title is now in a
// library of their kind and language with a file (the operator added it).
func (s *Store) MarkRequestsAvailable(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE requests r SET status = 'available'
		WHERE r.status = 'approved' AND EXISTS (SELECT 1 FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
			WHERE i.tmdb_id = r.tmdb_id AND l.kind = r.kind AND NOT l.adult AND `+titleLanguage+` LIKE r.language || '%'
			AND EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id))`)
	return tag.RowsAffected(), err
}

// HasLibraryIn: is there a library of a kind for a language: its own, or
// that of titles in it.
func (s *Store) HasLibraryIn(ctx context.Context, kind, lang string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vod_libraries l WHERE l.enabled AND NOT l.adult AND l.source = 'remote' AND l.kind = $1
		AND (l.language LIKE $2 || '%' OR EXISTS (SELECT 1 FROM vod_items i WHERE i.library_id = l.id AND i.language LIKE $2 || '%')))`, kind, lang).Scan(&ok)
	return ok, err
}

// MediaState tells, per TMDB id, whether a library has the title in the given
// language ("de", "en" …) or already requested.
type MediaState struct {
	ItemID    int64
	Requested bool
}

func (s *Store) MediaState(ctx context.Context, kind, lang string, tmdbIDs []int) (map[int]MediaState, error) {
	out := map[int]MediaState{}
	if len(tmdbIDs) == 0 {
		return out, nil
	}
	ids := make([]int32, len(tmdbIDs))
	for i, v := range tmdbIDs {
		ids[i] = int32(v)
	}
	rows, err := s.pool.Query(ctx, `SELECT t.id,
		COALESCE((SELECT i.id FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
		          WHERE i.tmdb_id = t.id AND l.kind = $1 AND NOT l.adult AND `+titleLanguage+` LIKE $2 || '%'
		            AND EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id) LIMIT 1), 0),
		EXISTS (SELECT 1 FROM requests r WHERE r.tmdb_id = t.id AND r.kind = $1 AND r.language = $2 AND r.status IN ('pending', 'approved'))
		FROM unnest($3::int[]) AS t(id)`, kind, lang, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var m MediaState
		if err := rows.Scan(&id, &m.ItemID, &m.Requested); err != nil {
			return nil, err
		}
		out[id] = m
	}
	return out, rows.Err()
}

func (s *Store) DeleteRequest(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM requests WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- reports ("does not work") -----------------------------------------------------------

type Report struct {
	ID           int64     `json:"id"`
	ReporterKind string    `json:"reporter_kind"`
	ReporterID   int64     `json:"reporter_id"`
	ReporterName string    `json:"reporter_name"`
	TargetKind   string    `json:"target_kind"`
	TargetID     *int64    `json:"target_id"`
	TargetName   string    `json:"target_name"`
	Reason       string    `json:"reason"`
	Message      string    `json:"message"`
	Status       string    `json:"status"`
	Reply        string    `json:"reply"`
	HandledBy    string    `json:"handled_by"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	Same         int       `json:"same"` // open reports for the same target
}

const reportCols = `SELECT r.id, r.reporter_kind, r.reporter_id, r.reporter_name, r.target_kind, r.target_id, r.target_name, r.reason, r.message,
	r.status, r.reply, r.handled_by, r.created_at, r.updated_at,
	(SELECT count(*) FROM reports o WHERE o.target_kind = r.target_kind AND o.target_id IS NOT DISTINCT FROM r.target_id AND o.status IN ('open', 'in_progress'))
	FROM reports r`

func scanReport(row pgx.Row) (*Report, error) {
	var r Report
	if err := row.Scan(&r.ID, &r.ReporterKind, &r.ReporterID, &r.ReporterName, &r.TargetKind, &r.TargetID, &r.TargetName, &r.Reason, &r.Message,
		&r.Status, &r.Reply, &r.HandledBy, &r.CreatedAt, &r.UpdatedAt, &r.Same); err != nil {
		return nil, mapErr(err)
	}
	return &r, nil
}

func (s *Store) ListReports(ctx context.Context, status, reporterKind string, reporterIDs []int64, limit int) ([]Report, error) {
	rows, err := s.pool.Query(ctx, reportCols+` WHERE ($1 = '' OR r.status = $1 OR ($1 = 'active' AND r.status IN ('open', 'in_progress')))
		AND ($2 = '' OR (r.reporter_kind = $2 AND r.reporter_id = ANY($3)))
		ORDER BY (r.status IN ('open', 'in_progress')) DESC, r.created_at DESC LIMIT $4`, status, reporterKind, reporterIDs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Report{}
	for rows.Next() {
		r, err := scanReport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

type NewReport struct {
	ReporterKind string
	ReporterID   int64
	ReporterName string
	TargetKind   string
	TargetID     *int64
	TargetName   string
	Reason       string
	Message      string
}

func (s *Store) CreateReport(ctx context.Context, in NewReport) (*Report, error) {
	var id int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO reports (reporter_kind, reporter_id, reporter_name, target_kind, target_id, target_name, reason, message)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, in.ReporterKind, in.ReporterID, in.ReporterName, in.TargetKind, in.TargetID,
		in.TargetName, in.Reason, in.Message).Scan(&id); err != nil {
		return nil, mapErr(err)
	}
	return scanReport(s.pool.QueryRow(ctx, reportCols+` WHERE r.id = $1`, id))
}

func (s *Store) ReportsToday(ctx context.Context, kind string, id int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM reports WHERE reporter_kind = $1 AND reporter_id = $2 AND created_at > now() - interval '1 day'`,
		kind, id).Scan(&n)
	return n, err
}

// UpdateReport changes the status; with sameTarget every open report about
// the same channel / title is closed together.
func (s *Store) UpdateReport(ctx context.Context, id int64, status, reply, by string, sameTarget bool) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE reports o SET status = $2, reply = CASE WHEN $3 = '' THEN o.reply ELSE $3 END, handled_by = $4, updated_at = now()
		FROM reports r WHERE r.id = $1 AND (o.id = r.id OR ($5 AND o.target_kind = r.target_kind
		AND o.target_id IS NOT DISTINCT FROM r.target_id AND o.status IN ('open', 'in_progress')))`, id, status, reply, by, sameTarget)
	return tag.RowsAffected(), err
}

func (s *Store) OpenCounts(ctx context.Context) (requests, reports int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM requests WHERE status = 'pending'),
		(SELECT count(*) FROM reports WHERE status IN ('open', 'in_progress'))`).Scan(&requests, &reports)
	return
}

// RequestedTitle is a title open requests ask for, with how many asked.
type RequestedTitle struct {
	TMDB   int
	Title  string
	Year   int
	Poster string
	Count  int
}

// RequestedTitles lists the titles of a kind and language with open
// requests (pending or approved), the most asked first.
func (s *Store) RequestedTitles(ctx context.Context, kind, lang string, limit int) ([]RequestedTitle, error) {
	rows, err := s.pool.Query(ctx, `SELECT tmdb_id, max(title), COALESCE(max(year), 0), max(poster), count(*)
		FROM requests WHERE kind = $1 AND language = $2 AND status IN ('pending', 'approved')
		GROUP BY tmdb_id ORDER BY count(*) DESC, max(created_at) DESC LIMIT $3`, kind, lang, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RequestedTitle{}
	for rows.Next() {
		var t RequestedTitle
		if err := rows.Scan(&t.TMDB, &t.Title, &t.Year, &t.Poster, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
