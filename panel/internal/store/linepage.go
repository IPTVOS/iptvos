package store

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// arg is the placeholder of the nth argument.
func arg(n int) string { return "$" + strconv.Itoa(n) }

// LineQuery is a page of the line list (the Lines page).
type LineQuery struct {
	Owners        []int64 // nil: every line
	State         string  // due | active | expired | disabled; "": all
	Kind          string  // line (restream lines too) | mag; "": all
	Owner         *int64  // of this account; 0: the operator's own
	Q             string  // part of the name, notes, customer's e-mail or a MAC
	IDs           []int64 // only these lines (nil: every one)
	TeamNotes     bool    // search the team's notes, too
	Sort          string  // a key of lineSorts ("": username)
	Desc          bool
	Limit, Offset int
	Active        map[int64]int // open connections, for that sort
	Paused        func(owner int64) bool
}

// LinePageCounts are the numbers beside the filters: of every line in the
// scope, whatever the filters are.
type LinePageCounts struct {
	All      int `json:"all"`
	Due      int `json:"due"`
	Active   int `json:"active"`
	Expired  int `json:"expired"`
	Disabled int `json:"disabled"`
	Line     int `json:"line"`
	MAG      int `json:"mag"`
	Unused   int `json:"unused"` // activation codes nobody has played yet
}

const (
	// $2: the accounts whose lines are paused
	linePaused   = `COALESCE(u.owner_id = ANY($2::bigint[]), false)`
	lineStateSQL = `CASE WHEN u.` + lineOff + ` THEN 'disabled' WHEN u.exp_date < now() THEN 'expired' WHEN ` + linePaused + ` THEN 'disabled' ELSE 'active' END`
	lineDue      = `(NOT u.is_trial AND ` + lineStateSQL + ` <> 'disabled' AND u.exp_date > now() - interval '7 days' AND u.exp_date < now() + interval '7 days' AND u.start_hours IS NULL)`
	lineScope    = `($1::bigint[] IS NULL OR u.owner_id = ANY($1))`
)

// lineSorts are the columns the list sorts by; equal ones by name.
var lineSorts = map[string]string{
	"username": `lower(u.username)`,
	"status":   lineStateSQL,
	"expires":  `COALESCE(u.exp_date, 'infinity')`,
	"conns":    `COALESCE(a.n, 0)`,
	"owner":    `lower(COALESCE(c.email, (SELECT ad.username FROM admins ad WHERE ad.id = u.owner_id), ''))`,
}

// pausedOwners are the accounts with lines whose lines are paused.
func (s *Store) pausedOwners(ctx context.Context, paused func(int64) bool) ([]int64, error) {
	out := []int64{}
	if paused == nil {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT owner_id FROM users WHERE owner_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	for _, id := range ids {
		if paused(id) {
			out = append(out, id)
		}
	}
	return out, err
}

func (q *LineQuery) where(paused []int64) (string, []any) {
	w := ` WHERE ` + lineScope
	args := []any{q.Owners, paused}
	switch q.State {
	case "due":
		w += ` AND ` + lineDue
	case "unused":
		w += ` AND u.start_hours IS NOT NULL AND $2::bigint[] IS NOT NULL`
	case "active", "expired", "disabled":
		args = append(args, q.State)
		w += ` AND ` + lineStateSQL + ` = ` + arg(len(args))
	default:
		w += ` AND $2::bigint[] IS NOT NULL` // the argument is always used
	}
	switch q.Kind {
	case "mag":
		w += ` AND u.kind = 'mag'`
	case "line":
		w += ` AND u.kind <> 'mag'`
	}
	if q.Owner != nil {
		args = append(args, *q.Owner)
		w += ` AND COALESCE(u.owner_id, 0) = ` + arg(len(args))
	}
	if q.IDs != nil {
		args = append(args, q.IDs)
		w += ` AND u.id = ANY(` + arg(len(args)) + `::bigint[])`
	}
	if t := strings.TrimSpace(q.Q); t != "" {
		args = append(args, t)
		n := arg(len(args))
		hay := `u.username || ' ' || u.notes || ' ' || COALESCE(c.email, '')`
		if q.TeamNotes {
			hay += ` || ' ' || u.admin_notes`
		}
		w += ` AND (position(lower(` + n + `) in lower(` + hay + `)) > 0
			OR EXISTS (SELECT 1 FROM stb_devices d WHERE d.user_id = u.id AND position(lower(` + n + `) in lower(d.mac)) > 0))`
	}
	return w, args
}

const lineFrom = ` FROM users u LEFT JOIN customers c ON c.id = u.customer_id`

// LinePage returns a page of the lines, how many match and the numbers
// beside the filters.
func (s *Store) LinePage(ctx context.Context, q LineQuery) (list []User, total int, n LinePageCounts, err error) {
	paused, err := s.pausedOwners(ctx, q.Paused)
	if err != nil {
		return nil, 0, n, err
	}
	if err = s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE `+lineDue+`), count(*) FILTER (WHERE st = 'active'),
			count(*) FILTER (WHERE st = 'expired'), count(*) FILTER (WHERE st = 'disabled'), count(*) FILTER (WHERE u.kind <> 'mag'), count(*) FILTER (WHERE u.kind = 'mag'), count(*) FILTER (WHERE u.start_hours IS NOT NULL)
		FROM users u, LATERAL (SELECT `+lineStateSQL+` AS st) x WHERE `+lineScope, q.Owners, paused).
		Scan(&n.All, &n.Due, &n.Active, &n.Expired, &n.Disabled, &n.Line, &n.MAG, &n.Unused); err != nil {
		return nil, 0, n, err
	}
	w, args := q.where(paused)
	if err = s.pool.QueryRow(ctx, `SELECT count(*)`+lineFrom+w, args...).Scan(&total); err != nil {
		return nil, 0, n, err
	}
	by, ok := lineSorts[q.Sort]
	if !ok {
		by = lineSorts["username"]
	}
	dir := ""
	if q.Desc {
		dir = " DESC"
	}
	var ids, open []int64
	if q.Sort == "conns" {
		for id, k := range q.Active {
			ids, open = append(ids, id), append(open, int64(k))
		}
	}
	args = append(args, ids, open, q.Limit, q.Offset)
	k := len(args)
	rows, err := s.pool.Query(ctx, `SELECT u.id`+lineFrom+`
		LEFT JOIN unnest(`+arg(k-3)+`::bigint[], `+arg(k-2)+`::bigint[]) AS a (id, n) ON a.id = u.id`+w+`
		ORDER BY `+by+dir+`, lower(u.username), u.id LIMIT `+arg(k-1)+` OFFSET `+arg(k), args...)
	if err != nil {
		return nil, 0, n, err
	}
	page, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(page) == 0 {
		return []User{}, total, n, err
	}
	rows, err = s.pool.Query(ctx, `SELECT `+userCols+` FROM users WHERE id = ANY($1) ORDER BY array_position($1::bigint[], id)`, page)
	if err != nil {
		return nil, 0, n, err
	}
	defer rows.Close()
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, n, err
		}
		list = append(list, *u)
	}
	return list, total, n, rows.Err()
}

// LineIDs are the lines LinePage would return on all its pages.
func (s *Store) LineIDs(ctx context.Context, q LineQuery) ([]int64, error) {
	paused, err := s.pausedOwners(ctx, q.Paused)
	if err != nil {
		return nil, err
	}
	w, args := q.where(paused)
	rows, err := s.pool.Query(ctx, `SELECT u.id`+lineFrom+w+` ORDER BY u.id`, args...)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if ids == nil {
		ids = []int64{}
	}
	return ids, err
}

// LineExtras is what a list shows of lines beside their own row.
type LineExtras struct {
	Bouquets []int
	MACs     []string
	Email    string
	VODMode  string
	Notes    string // the team's
	Addons   []int  // the add-ons it has now
}

// LineExtras reads them for the lines ids.
func (s *Store) LineExtras(ctx context.Context, ids []int64) (map[int64]LineExtras, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id, COALESCE(c.email, ''), u.vod_mode, u.admin_notes,
			ARRAY(SELECT b.bouquet_id::int FROM user_bouquets b WHERE b.user_id = u.id ORDER BY b.bouquet_id),
			ARRAY(SELECT d.mac FROM stb_devices d WHERE d.user_id = u.id ORDER BY d.id),
			ARRAY(SELECT a.addon_id FROM line_addons a WHERE a.user_id = u.id AND (a.ends_at IS NULL OR a.ends_at > now()) ORDER BY a.addon_id)
		FROM users u LEFT JOIN customers c ON c.id = u.customer_id WHERE u.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]LineExtras, len(ids))
	for rows.Next() {
		var id int64
		var x LineExtras
		if err := rows.Scan(&id, &x.Email, &x.VODMode, &x.Notes, &x.Bouquets, &x.MACs, &x.Addons); err != nil {
			return nil, err
		}
		out[id] = x
	}
	return out, rows.Err()
}
