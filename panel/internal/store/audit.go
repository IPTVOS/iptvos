package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// AuditEntry is one change (or sign-in event) in the panel.
type AuditEntry struct {
	ID         int64           `json:"id"`
	At         time.Time       `json:"at"`
	ActorID    *int64          `json:"actor_id"`
	Actor      string          `json:"actor"`
	Role       string          `json:"role"`
	IP         string          `json:"ip"`
	Action     string          `json:"action"`
	TargetType string          `json:"target_type"`
	TargetID   string          `json:"target_id"`
	TargetName string          `json:"target_name"`
	Status     int             `json:"status"`
	NameNow    bool            `json:"name_now,omitempty"` // TargetName is the target's current name (FillAuditNames)
	Details    json.RawMessage `json:"details"`
	Method     string          `json:"method,omitempty"` // the request behind it
	Path       string          `json:"path,omitempty"`
	UserAgent  string          `json:"user_agent,omitempty"` // browser or app
}

func (s *Store) InsertAudit(ctx context.Context, e AuditEntry) error {
	if len(e.Details) == 0 {
		e.Details = json.RawMessage("{}")
	}
	e.UserAgent, e.Path = CutUTF8(e.UserAgent, 300), CutUTF8(e.Path, 300)
	for _, f := range []*string{&e.Actor, &e.Role, &e.IP, &e.Action, &e.TargetType, &e.TargetID, &e.TargetName, &e.Method} {
		*f = CutUTF8(*f, 1000)
	}
	e.Details = noZeroBytes(e.Details)
	_, err := s.pool.Exec(ctx, `INSERT INTO audit_log (actor_id, actor, role, ip, action, target_type, target_id, target_name, status, details, method, path, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		e.ActorID, e.Actor, e.Role, e.IP, e.Action, e.TargetType, e.TargetID, e.TargetName, e.Status, e.Details, e.Method, e.Path, e.UserAgent)
	return err
}

// noZeroBytes takes the zero bytes (\u0000) out of a JSON document's texts:
// Postgres keeps none and would refuse the whole entry.
func noZeroBytes(doc json.RawMessage) json.RawMessage {
	if !bytes.Contains(doc, []byte(`\u0000`)) {
		return doc
	}
	out := make(json.RawMessage, 0, len(doc))
	for i := 0; i < len(doc); i++ {
		if doc[i] == '\\' && i+1 < len(doc) {
			if bytes.HasPrefix(doc[i:], []byte(`\u0000`)) {
				i += 5
				continue
			}
			out = append(out, doc[i]) // an escape: its second character is none itself
			i++
		}
		out = append(out, doc[i])
	}
	return out
}

// CutUTF8 shortens s to at most n bytes without splitting a character and
// leaves out what is not text (Postgres refuses the whole entry for one
// broken character or zero byte).
func CutUTF8(s string, n int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// AuditFilter narrows the audit list; empty fields match everything.
type AuditFilter struct {
	Q          string // actor, action, target or IP contains
	Actor      string
	TargetType string
	TargetID   string
	Since      *time.Time
	Until      *time.Time
	Limit      int
	Before     int64 // keyset paging: entries with id < Before
}

// auditWhere is the filter's condition (without the paging cursor).
func auditWhere(f AuditFilter) (string, []any) {
	where, args := "TRUE", []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where += fmt.Sprintf(" AND "+cond, len(args))
	}
	if f.Q != "" {
		add("(actor ILIKE '%%' || $%[1]d || '%%' OR action ILIKE '%%' || $%[1]d || '%%' OR target_name ILIKE '%%' || $%[1]d || '%%' OR ip ILIKE '%%' || $%[1]d || '%%' OR target_id = $%[1]d)", f.Q)
	}
	if f.Actor != "" {
		add("actor = $%d", f.Actor)
	}
	if f.TargetType != "" {
		add("target_type = $%d", f.TargetType)
	}
	if f.TargetID != "" {
		add("target_id = $%d", f.TargetID)
	}
	if f.Since != nil {
		add("at >= $%d", *f.Since)
	}
	if f.Until != nil {
		add("at < $%d", *f.Until)
	}
	return where, args
}

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	where, args := auditWhere(f)
	if f.Before > 0 {
		args = append(args, f.Before)
		where += " AND id < $" + strconv.Itoa(len(args))
	}
	args = append(args, f.Limit)
	rows, err := s.pool.Query(ctx, `SELECT id, at, actor_id, actor, role, ip, action, target_type, target_id, target_name, status, details, method, path, user_agent
		FROM audit_log WHERE `+where+` ORDER BY id DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Actor, &e.Role, &e.IP, &e.Action, &e.TargetType, &e.TargetID, &e.TargetName, &e.Status, &e.Details, &e.Method, &e.Path, &e.UserAgent); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditFacets lists the actors and target types present (filter menus).
func (s *Store) AuditFacets(ctx context.Context) (actors, types []string, err error) {
	read := func(q string) ([]string, error) {
		rows, err := s.pool.Query(ctx, q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []string{}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	}
	if actors, err = read(`SELECT DISTINCT actor FROM audit_log WHERE at > now() - interval '90 days' ORDER BY 1 LIMIT 200`); err != nil {
		return nil, nil, err
	}
	types, err = read(`SELECT DISTINCT target_type FROM audit_log WHERE target_type <> '' ORDER BY 1 LIMIT 200`)
	return actors, types, err
}

// ---- retention ---------------------------------------------------------------------------

// LogTable is a growing table with an age-based cleanup.
type LogTable struct {
	Key   string // settings key suffix and UI id
	Table string
	Where string // which rows are old: $1 = cutoff time
}

// LogTables are the tables the retention job keeps small.
var LogTables = []LogTable{
	{"audit", "audit_log", "at < $1"},
	{"requests", "requests", "status IN ('declined', 'available') AND COALESCE(decided_at, created_at) < $1"},
	{"reports", "reports", "status IN ('resolved', 'rejected') AND updated_at < $1"},
	{"ip_history", "line_ips", "last_seen < $1"},
	{"watch_history", "line_history", "last_seen < $1"},
	{"refusals", "refusals", "hour < $1"},
	{"events", "stream_events", "last_at < $1 AND NOT open"},
	{"stats", "stat_samples", "t < $1"},
	{"stats_channels", "stat_channels", "day < $1::date"},
	{"stats_vod", "stat_vod", "day < $1::date"},
}

// PruneLog deletes rows older than cutoff in batches (short locks, no long
// transaction on busy tables). Returns the number of deleted rows.
func (s *Store) PruneLog(ctx context.Context, t LogTable, cutoff time.Time) (int64, error) {
	var total int64
	for {
		tag, err := s.pool.Exec(ctx, `DELETE FROM `+t.Table+` WHERE ctid IN (SELECT ctid FROM `+t.Table+` WHERE `+t.Where+` LIMIT 5000)`, cutoff)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < 5000 || ctx.Err() != nil {
			return total, ctx.Err()
		}
	}
}

// ClearLog deletes every row of a log table.
func (s *Store) ClearLog(ctx context.Context, t LogTable) error {
	table := t.Table
	if table == "stat_channels" {
		table += ", stat_channel_hours" // the same minutes by the hour
	}
	_, err := s.pool.Exec(ctx, `TRUNCATE `+table)
	return err
}

// LogStat is the size of a log table.
type LogStat struct {
	Key    string     `json:"key"`
	Rows   int64      `json:"rows"`
	Bytes  int64      `json:"bytes"`
	Oldest *time.Time `json:"oldest"`
}

func (s *Store) LogStats(ctx context.Context) ([]LogStat, error) {
	out := []LogStat{}
	for _, t := range LogTables {
		col := "created_at"
		switch t.Key {
		case "audit":
			col = "at"
		case "ip_history":
			col = "first_seen"
		case "watch_history":
			col = "started_at"
		case "refusals":
			col = "hour"
		case "events":
			col = "first_at"
		case "stats":
			col = "t"
		case "stats_channels", "stats_vod":
			col = "day"
		}
		var st LogStat
		st.Key = t.Key
		// reltuples is an estimate: exact counts of big tables are slow.
		if err := s.pool.QueryRow(ctx, `SELECT GREATEST(c.reltuples, 0)::bigint, pg_total_relation_size(c.oid) FROM pg_class c WHERE c.oid = $1::regclass`, t.Table).
			Scan(&st.Rows, &st.Bytes); err != nil {
			return nil, err
		}
		if st.Rows < 1_000_000 { // small enough to count exactly
			if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM `+t.Table).Scan(&st.Rows); err != nil {
				return nil, err
			}
		}
		if err := s.pool.QueryRow(ctx, `SELECT min(`+col+`) FROM `+t.Table).Scan(&st.Oldest); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// DatabaseVersion: the Postgres server's version ("16.4").
func (s *Store) DatabaseVersion(ctx context.Context) (string, error) {
	var v string
	err := s.pool.QueryRow(ctx, `SHOW server_version`).Scan(&v)
	return v, err
}

// DatabaseSize returns the size of the whole database in bytes.
func (s *Store) DatabaseSize(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&n)
	return n, err
}

// DBOverview: the database's state for Settings › Data & logs.
type DBOverview struct {
	Version     string    `json:"version"`
	Connections int       `json:"connections"`     // open to this database
	MaxConns    int       `json:"max_connections"` // the server's limit
	StartedAt   time.Time `json:"started_at"`
	Tables      []DBTable `json:"tables"` // the biggest ones
}

// DBTable is one table's size (with its indexes) and estimated rows.
type DBTable struct {
	Name  string `json:"name"`
	Rows  int64  `json:"rows"`
	Bytes int64  `json:"bytes"`
}

// DatabaseInfo is DatabaseOverview without the tables (cheap enough to poll).
func (s *Store) DatabaseInfo(ctx context.Context) (*DBOverview, error) {
	o := &DBOverview{Tables: []DBTable{}}
	err := s.pool.QueryRow(ctx, `SELECT split_part(version(), ' ', 2), (SELECT count(*) FROM pg_stat_activity WHERE datname = current_database()),
		current_setting('max_connections')::int, pg_postmaster_start_time()`).Scan(&o.Version, &o.Connections, &o.MaxConns, &o.StartedAt)
	return o, err
}

func (s *Store) DatabaseOverview(ctx context.Context) (*DBOverview, error) {
	o, err := s.DatabaseInfo(ctx)
	if err != nil {
		return nil, err
	}
	// n_live_tup: the statistics collector's count (reltuples stays 0 until a table is analysed)
	rows, err := s.pool.Query(ctx, `SELECT c.relname, COALESCE(st.n_live_tup, GREATEST(c.reltuples, 0))::bigint, pg_total_relation_size(c.oid) FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace LEFT JOIN pg_stat_user_tables st ON st.relid = c.oid
		WHERE c.relkind = 'r' AND n.nspname = current_schema()
		ORDER BY pg_total_relation_size(c.oid) DESC LIMIT 12`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t DBTable
		if err := rows.Scan(&t.Name, &t.Rows, &t.Bytes); err != nil {
			return nil, err
		}
		o.Tables = append(o.Tables, t)
	}
	return o, rows.Err()
}

// AuditSummary: how many entries match a filter, and the whole log's size.
type AuditSummary struct {
	Matching int64      `json:"matching"` // entries the filter finds
	Total    int64      `json:"total"`    // every entry (an estimate above a million)
	Bytes    int64      `json:"bytes"`
	Oldest   *time.Time `json:"oldest"`
	Newer    int64      `json:"newer"` // entries newer than the cursor (before): the page number
}

func (s *Store) AuditSummary(ctx context.Context, f AuditFilter) (*AuditSummary, error) {
	out := &AuditSummary{}
	if err := s.pool.QueryRow(ctx, `SELECT GREATEST(c.reltuples, 0)::bigint, pg_total_relation_size(c.oid) FROM pg_class c WHERE c.oid = 'audit_log'::regclass`).
		Scan(&out.Total, &out.Bytes); err != nil {
		return nil, err
	}
	if out.Total < 200_000 { // exact below that; above, the estimate (paging must stay quick)
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&out.Total); err != nil {
			return nil, err
		}
	}
	if err := s.pool.QueryRow(ctx, `SELECT min(at) FROM audit_log`).Scan(&out.Oldest); err != nil {
		return nil, err
	}
	where, args := auditWhere(f)
	if where == "TRUE" {
		out.Matching = out.Total
	} else if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE `+where, args...).Scan(&out.Matching); err != nil {
		return nil, err
	}
	if f.Before > 0 {
		args = append(args, f.Before)
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE `+where+` AND id >= $`+strconv.Itoa(len(args)), args...).Scan(&out.Newer); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PruneAudit deletes the entries older than days (0 = every entry); how many.
func (s *Store) PruneAudit(ctx context.Context, days int) (int64, error) {
	for _, t := range LogTables {
		if t.Key == "audit" {
			return s.PruneLog(ctx, t, time.Now().AddDate(0, 0, -days))
		}
	}
	return 0, nil
}

// auditNames: the table and column naming a target, by target type.
var auditNames = map[string][2]string{
	"streams": {"streams", "name"}, "lines": {"users", "username"}, "users": {"users", "username"},
	"providers": {"providers", "name"}, "categories": {"categories", "name"}, "bouquets": {"bouquets", "name"},
	"packages": {"packages", "name"}, "nodes": {"nodes", "name"}, "servers": {"nodes", "name"}, "accounts": {"admins", "username"},
}

// FillAuditNames names the targets an entry has only by id (a change without
// a name in its request): their current name, when they still exist.
func (s *Store) FillAuditNames(ctx context.Context, list []AuditEntry) {
	ids := map[string][]int64{}
	for _, e := range list {
		if _, ok := auditNames[e.TargetType]; ok && e.TargetName == "" {
			if id, err := strconv.ParseInt(e.TargetID, 10, 64); err == nil {
				ids[e.TargetType] = append(ids[e.TargetType], id)
			}
		}
	}
	names := map[string]string{}
	for typ, want := range ids {
		tc := auditNames[typ] // fixed table and column names, never the request's
		rows, err := s.pool.Query(ctx, `SELECT id::text, `+tc[1]+` FROM `+tc[0]+` WHERE id = ANY($1)`, want)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				names[typ+":"+id] = name
			}
		}
		rows.Close()
	}
	for i := range list {
		if n := names[list[i].TargetType+":"+list[i].TargetID]; list[i].TargetName == "" && n != "" {
			list[i].TargetName, list[i].NameNow = n, true
		}
	}
}
