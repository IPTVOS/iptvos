package store

import (
	"context"
	"encoding/json"
	"time"
)

// Operations incidents (migration 0098; the logic is internal/notify/incidents.go).

type OpsIncident struct {
	ID          int64             `json:"id"`
	Key         string            `json:"key"`
	Type        string            `json:"type"`
	Level       string            `json:"level"`
	TitleKey    string            `json:"title_key"`
	Title       string            `json:"title,omitempty"` // TitleKey rendered in the reader's language (the API fills it in)
	Args        map[string]string `json:"args"`
	Link        string            `json:"link"`
	State       string            `json:"state"`
	OpenedAt    time.Time         `json:"opened_at"`
	LastSeenAt  time.Time         `json:"last_seen_at"`
	Occurrences int               `json:"occurrences"`
	AckAt       *time.Time        `json:"ack_at,omitempty"`
	AckBy       string            `json:"ack_by,omitempty"`
	ResolvedAt  *time.Time        `json:"resolved_at,omitempty"`
	ResolvedBy  string            `json:"resolved_by,omitempty"`
	Notes       []OpsIncidentNote `json:"notes,omitempty"`
}

type OpsIncidentNote struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	Actor string    `json:"actor,omitempty"`
	Text  string    `json:"text,omitempty"`
}

const opsIncidentCols = `id, key, type, level, title_key, args, link, state, opened_at, last_seen_at, occurrences, ack_at, ack_by, resolved_at, resolved_by`

func scanOpsIncident(row interface{ Scan(...any) error }) (*OpsIncident, error) {
	var i OpsIncident
	err := row.Scan(&i.ID, &i.Key, &i.Type, &i.Level, &i.TitleKey, &i.Args, &i.Link, &i.State, &i.OpenedAt, &i.LastSeenAt, &i.Occurrences, &i.AckAt, &i.AckBy, &i.ResolvedAt, &i.ResolvedBy)
	if i.Args == nil {
		i.Args = map[string]string{}
	}
	return &i, mapErr(err)
}

// RaiseOpsIncident opens the incident of key or, when one is open, counts the
// alert again (a critical one raises its level). created: it is new.
func (s *Store) RaiseOpsIncident(ctx context.Context, key, typ, level, titleKey string, args map[string]string, link string, resolveAfter time.Duration) (id int64, created bool, escalated bool, err error) {
	a, _ := json.Marshal(args)
	secs := int(resolveAfter.Seconds())
	if resolveAfter < 0 {
		secs = -1
	}
	var prev string
	err = s.pool.QueryRow(ctx, `UPDATE ops_incidents SET last_seen_at = now(), occurrences = occurrences + 1, resolve_after_s = $3,
		level = CASE WHEN $2 = 'critical' THEN 'critical' ELSE level END
		WHERE key = $1 AND state <> 'resolved' RETURNING id, (SELECT level FROM ops_incidents x WHERE x.key = $1 AND x.state <> 'resolved')`, key, level, secs).Scan(&id, &prev)
	if err == nil {
		escalated = prev != "critical" && level == "critical"
		if escalated {
			_, _ = s.pool.Exec(ctx, `INSERT INTO ops_incident_notes (incident_id, kind) VALUES ($1, 'escalated')`, id)
		}
		return id, false, escalated, nil
	}
	err = s.pool.QueryRow(ctx, `INSERT INTO ops_incidents (key, type, level, title_key, args, link, resolve_after_s) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (key) WHERE state <> 'resolved' DO UPDATE SET last_seen_at = now(), occurrences = ops_incidents.occurrences + 1 RETURNING id, (xmax = 0)`,
		key, typ, level, titleKey, a, link, secs).Scan(&id, &created)
	if err == nil && created {
		_, _ = s.pool.Exec(ctx, `INSERT INTO ops_incident_notes (incident_id, kind) VALUES ($1, 'opened')`, id)
	}
	return id, created, false, mapErr(err)
}

// ResolveOpsIncident closes the open incident of key (by: "auto" or the account).
func (s *Store) ResolveOpsIncident(ctx context.Context, key, by string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `UPDATE ops_incidents SET state = 'resolved', resolved_at = now(), resolved_by = $2 WHERE key = $1 AND state <> 'resolved' RETURNING id`, key, by).Scan(&id)
	if err == nil {
		_, _ = s.pool.Exec(ctx, `INSERT INTO ops_incident_notes (incident_id, kind, actor) VALUES ($1, 'resolved', $2)`, id, by)
	}
	return id, mapErr(err)
}

// ResolveQuietOpsIncidents closes the ops_incidents not seen again for their time (returns them).
func (s *Store) ResolveQuietOpsIncidents(ctx context.Context) ([]OpsIncident, error) {
	rows, err := s.pool.Query(ctx, `UPDATE ops_incidents SET state = 'resolved', resolved_at = now(), resolved_by = 'auto'
		WHERE state <> 'resolved' AND resolve_after_s > 0 AND last_seen_at < now() - make_interval(secs => resolve_after_s) RETURNING `+opsIncidentCols)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OpsIncident
	for rows.Next() {
		i, err := scanOpsIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	rows.Close()
	for _, i := range out {
		_, _ = s.pool.Exec(ctx, `INSERT INTO ops_incident_notes (incident_id, kind, actor) VALUES ($1, 'auto_resolved', 'auto')`, i.ID)
	}
	return out, nil
}

// OpenOpsIncidentKeys: the keys of every open incident.
func (s *Store) OpenOpsIncidentKeys(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT key FROM ops_incidents WHERE state <> 'resolved'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			out = append(out, k)
		}
	}
	return out, rows.Err()
}

// OpsIncidentsWith: the incidents whose key begins with prefix that are open or
// were raised since.
func (s *Store) OpsIncidentsWith(ctx context.Context, prefix string, since time.Time) ([]OpsIncident, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+opsIncidentCols+` FROM ops_incidents WHERE starts_with(key, $1) AND (state <> 'resolved' OR last_seen_at >= $2) ORDER BY id`, prefix, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OpsIncident
	for rows.Next() {
		i, err := scanOpsIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	return out, rows.Err()
}

// OpsIncidentsToRemind: critical, open, not acknowledged, quiet about it for
// every; except: without those whose key begins so, they stay due ("": all).
func (s *Store) OpsIncidentsToRemind(ctx context.Context, every time.Duration, except string) ([]OpsIncident, error) {
	rows, err := s.pool.Query(ctx, `UPDATE ops_incidents SET reminded_at = now() WHERE state = 'open' AND level = 'critical' AND ($2 = '' OR NOT starts_with(key, $2))
		AND COALESCE(reminded_at, opened_at) < now() - make_interval(secs => $1) RETURNING `+opsIncidentCols, every.Seconds(), except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OpsIncident
	for rows.Next() {
		i, err := scanOpsIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	return out, rows.Err()
}

// OpsIncidents lists them: open (and acknowledged) or resolved.
func (s *Store) OpsIncidents(ctx context.Context, resolved bool, limit int) ([]OpsIncident, error) {
	q := `SELECT ` + opsIncidentCols + ` FROM ops_incidents WHERE state <> 'resolved' ORDER BY level = 'critical' DESC, opened_at DESC LIMIT $1`
	if resolved {
		q = `SELECT ` + opsIncidentCols + ` FROM ops_incidents WHERE state = 'resolved' ORDER BY resolved_at DESC LIMIT $1`
	}
	rows, err := s.pool.Query(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OpsIncident{}
	for rows.Next() {
		i, err := scanOpsIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	return out, rows.Err()
}

func (s *Store) OpsIncidentByID(ctx context.Context, id int64) (*OpsIncident, error) {
	i, err := scanOpsIncident(s.pool.QueryRow(ctx, `SELECT `+opsIncidentCols+` FROM ops_incidents WHERE id = $1`, id))
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT at, kind, actor, text FROM ops_incident_notes WHERE incident_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n OpsIncidentNote
		if rows.Scan(&n.At, &n.Kind, &n.Actor, &n.Text) == nil {
			i.Notes = append(i.Notes, n)
		}
	}
	return i, rows.Err()
}

// AckOpsIncident: someone is on it (reminders stop).
func (s *Store) AckOpsIncident(ctx context.Context, id int64, by string) error {
	if err := s.exec1(ctx, `UPDATE ops_incidents SET state = 'acknowledged', ack_at = now(), ack_by = $2 WHERE id = $1 AND state = 'open'`, id, by); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO ops_incident_notes (incident_id, kind, actor) VALUES ($1, 'acknowledged', $2)`, id, by)
	return err
}

// CloseOpsIncident: resolved by hand, with a note.
func (s *Store) CloseOpsIncident(ctx context.Context, id int64, by, note string) error {
	if err := s.exec1(ctx, `UPDATE ops_incidents SET state = 'resolved', resolved_at = now(), resolved_by = $2 WHERE id = $1 AND state <> 'resolved'`, id, by); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO ops_incident_notes (incident_id, kind, actor, text) VALUES ($1, 'resolved', $2, $3)`, id, by, note)
	return err
}

func (s *Store) AddOpsIncidentNote(ctx context.Context, id int64, kind, by, text string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO ops_incident_notes (incident_id, kind, actor, text) SELECT id, $2, $3, $4 FROM ops_incidents WHERE id = $1`, id, kind, by, text)
	return mapErr(err)
}

// OpsIncidentStats: open and critical now; the last 30 days' count and mean time to resolve.
func (s *Store) OpsIncidentStats(ctx context.Context) (open, critical, month int, mttr time.Duration, err error) {
	var secs *float64
	err = s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE state <> 'resolved'),
		count(*) FILTER (WHERE state <> 'resolved' AND level = 'critical'),
		count(*) FILTER (WHERE opened_at > now() - interval '30 days'),
		avg(extract(epoch FROM resolved_at - opened_at)) FILTER (WHERE state = 'resolved' AND opened_at > now() - interval '30 days')
		FROM ops_incidents`).Scan(&open, &critical, &month, &secs)
	if secs != nil {
		mttr = time.Duration(*secs * float64(time.Second)) // not whole seconds: an average under one second is not "none"
	}
	return open, critical, month, mttr, mapErr(err)
}

// PruneOpsIncidents drops resolved ones older than a year.
func (s *Store) PruneOpsIncidents(ctx context.Context) {
	_, _ = s.pool.Exec(ctx, `DELETE FROM ops_incidents WHERE state = 'resolved' AND resolved_at < now() - interval '365 days'`)
}

// ---- the notifier's dedupe, kept across restarts ----

// NotifySentLoad: the dedupe keys sent within the last two days and when.
func (s *Store) NotifySentLoad(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.pool.Query(ctx, `SELECT key, sent_at FROM notify_sent WHERE sent_at > now() - interval '2 days'`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var k string
		var at time.Time
		if rows.Scan(&k, &at) == nil {
			out[k] = at
		}
	}
	return out, rows.Err()
}

// NotifySentMark notes that key was sent now; old rows go with it.
func (s *Store) NotifySentMark(ctx context.Context, key string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO notify_sent (key, sent_at) VALUES ($1, now()) ON CONFLICT (key) DO UPDATE SET sent_at = now()`, key)
	if err == nil {
		_, _ = s.pool.Exec(ctx, `DELETE FROM notify_sent WHERE sent_at < now() - interval '2 days'`)
	}
	return mapErr(err)
}
