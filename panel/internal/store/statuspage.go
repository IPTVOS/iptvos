package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// The status page (#187, migration 0212; the logic is internal/statuspage,
// the checks internal/admin/statuspage.go).

// StatusComponent is a component of the status page with its check state.
type StatusComponent struct {
	Key        string     `json:"key"`
	PublicName string     `json:"public_name"` // the operator's ("": the panel's word for it)
	Hidden     bool       `json:"hidden"`
	Position   int        `json:"position"`
	State      string     `json:"state"`       // public: ok | degraded | outage | maintenance
	LastResult string     `json:"last_result"` // the last check: ok | degraded | down
	Fails      int        `json:"fails"`
	Goods      int        `json:"goods"`
	FailSince  *time.Time `json:"fail_since,omitempty"`
	LastCheck  *time.Time `json:"last_check,omitempty"`
	OpsKey     string     `json:"ops_key,omitempty"`
	OpsOwn     bool       `json:"-"`
	IncidentID *int64     `json:"incident_id,omitempty"`
	Retired    bool       `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
}

const statusCompCols = `key, public_name, hidden, position, state, last_result, fails, goods, fail_since, last_check, ops_key, ops_own, incident_id, retired, created_at`

func scanStatusComp(row pgx.Row) (StatusComponent, error) {
	var c StatusComponent
	err := row.Scan(&c.Key, &c.PublicName, &c.Hidden, &c.Position, &c.State, &c.LastResult, &c.Fails, &c.Goods, &c.FailSince, &c.LastCheck,
		&c.OpsKey, &c.OpsOwn, &c.IncidentID, &c.Retired, &c.CreatedAt)
	return c, err
}

// StatusComponents lists the components in their order (retired ones too
// when all is set).
func (s *Store) StatusComponents(ctx context.Context, all bool) ([]StatusComponent, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+statusCompCols+` FROM status_components WHERE $1 OR NOT retired ORDER BY position, key`, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusComponent{}
	for rows.Next() {
		c, err := scanStatusComp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// StatusComponent is one component (ErrNotFound: none).
func (s *Store) StatusComponent(ctx context.Context, key string) (StatusComponent, error) {
	c, err := scanStatusComp(s.pool.QueryRow(ctx, `SELECT `+statusCompCols+` FROM status_components WHERE key = $1`, key))
	return c, mapErr(err)
}

// SyncStatusComponents makes sure the checked components exist (new ones at
// position, in the order given) and retires the others; a retired one that
// is checked again comes back. unknown are components (or, ending in ":",
// kinds of them) that could not be asked for: they stay as they are.
func (s *Store) SyncStatusComponents(ctx context.Context, keys []string, positions []int, unknown []string) error {
	if len(keys) == 0 { // nothing was checked: that says nothing about any of them
		return nil
	}
	if unknown == nil {
		unknown = []string{}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // after Commit a no-op
	for i, k := range keys {
		if _, err := tx.Exec(ctx, `INSERT INTO status_components (key, position) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET retired = false`, k, positions[i]); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE status_components SET retired = true WHERE NOT (key = ANY($1)) AND NOT retired
		AND NOT EXISTS (SELECT 1 FROM unnest($2::text[]) u WHERE key = u OR (right(u, 1) = ':' AND starts_with(key, u)))`, keys, unknown); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SaveStatusCheck stores a component's check state.
func (s *Store) SaveStatusCheck(ctx context.Context, c StatusComponent) error {
	return s.exec1(ctx, `UPDATE status_components SET state = $2, last_result = $3, fails = $4, goods = $5, fail_since = $6, last_check = $7,
		ops_key = $8, ops_own = $9, incident_id = $10 WHERE key = $1`,
		c.Key, c.State, c.LastResult, c.Fails, c.Goods, c.FailSince, c.LastCheck, c.OpsKey, c.OpsOwn, c.IncidentID)
}

// SetStatusComponent sets what the operator chooses: the public name, shown
// or hidden, the place.
func (s *Store) SetStatusComponent(ctx context.Context, key, name string, hidden bool, position int) error {
	return s.exec1(ctx, `UPDATE status_components SET public_name = $2, hidden = $3, position = $4 WHERE key = $1`, key, name, hidden, position)
}

// StatusComponentByOps is the component whose team incident is the
// operations incident of key (ErrNotFound: none).
func (s *Store) StatusComponentByOps(ctx context.Context, opsKey string) (StatusComponent, error) {
	c, err := scanStatusComp(s.pool.QueryRow(ctx, `SELECT `+statusCompCols+` FROM status_components WHERE ops_key = $1 AND ops_key <> '' LIMIT 1`, opsKey))
	return c, mapErr(err)
}

// StatusPeriod is a public state of a component over a time.
type StatusPeriod struct {
	Component string     `json:"component"`
	State     string     `json:"state"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

// SetStatusPeriod ends the component's open period at at and, unless state
// is ok or maintenance, opens one of state.
func (s *Store) SetStatusPeriod(ctx context.Context, key, state string, at time.Time) error {
	if _, err := s.pool.Exec(ctx, `UPDATE status_periods SET ended_at = $2 WHERE component = $1 AND ended_at IS NULL`, key, at); err != nil {
		return err
	}
	if state != "degraded" && state != "outage" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO status_periods (component, state, started_at) VALUES ($1, $2, $3)`, key, state, at)
	return err
}

// StatusPeriodsSince lists the periods that touch the time since t, oldest first.
func (s *Store) StatusPeriodsSince(ctx context.Context, t time.Time) ([]StatusPeriod, error) {
	rows, err := s.pool.Query(ctx, `SELECT component, state, started_at, ended_at FROM status_periods
		WHERE ended_at IS NULL OR ended_at >= $1 ORDER BY started_at`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusPeriod{}
	for rows.Next() {
		var p StatusPeriod
		if err := rows.Scan(&p.Component, &p.State, &p.StartedAt, &p.EndedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PruneStatusHistory drops periods, finished maintenance and notes that ended before t.
func (s *Store) PruneStatusHistory(ctx context.Context, t time.Time) {
	_, _ = s.pool.Exec(ctx, `DELETE FROM status_periods WHERE ended_at < $1`, t)
	_, _ = s.pool.Exec(ctx, `DELETE FROM status_maintenance WHERE state IN ('done', 'cancelled') AND ends_at < $1`, t)
	_, _ = s.pool.Exec(ctx, `DELETE FROM status_notes WHERE ends_at < $1`, t)
}

// Maintenance is a maintenance window, announced ahead.
type Maintenance struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"`
	Body         string     `json:"body"`
	Components   []string   `json:"components"` // empty: everything
	StartsAt     time.Time  `json:"starts_at"`
	EndsAt       time.Time  `json:"ends_at"`
	AnnounceFrom *time.Time `json:"announce_from,omitempty"` // nil: at once
	State        string     `json:"state"`                   // scheduled | running | done | cancelled
	Broadcast    bool       `json:"broadcast"`
	// ResellerReadOnly: while it runs, resellers read their panel but change nothing.
	ResellerReadOnly bool       `json:"reseller_read_only"`
	BroadcastSet     *string    `json:"-"`
	BroadcastWas     *string    `json:"-"`
	Emergency        bool       `json:"emergency"`
	CreatedBy        string     `json:"created_by"`
	CreatedAt        time.Time  `json:"created_at"`
	StartedAt        *time.Time `json:"started_at,omitempty"`
	EndedAt          *time.Time `json:"ended_at,omitempty"`
}

// Announced: the window is public now (from its announcement until it ends).
func (m Maintenance) Announced(now time.Time) bool {
	if m.State == "running" {
		return true
	}
	return m.State == "scheduled" && (m.AnnounceFrom == nil || !now.Before(*m.AnnounceFrom))
}

// Covers: the window is about component key.
func (m Maintenance) Covers(key string) bool {
	if len(m.Components) == 0 {
		return true
	}
	for _, c := range m.Components {
		if c == key || (c == "servers" && len(key) > 7 && key[:7] == "server:") {
			return true
		}
	}
	return false
}

const maintCols = `id, title, body, components, starts_at, ends_at, announce_from, state, broadcast, broadcast_set, broadcast_was, emergency, created_by, created_at, started_at, ended_at, reseller_read_only`

func scanMaint(row pgx.Row) (Maintenance, error) {
	var m Maintenance
	err := row.Scan(&m.ID, &m.Title, &m.Body, &m.Components, &m.StartsAt, &m.EndsAt, &m.AnnounceFrom, &m.State, &m.Broadcast, &m.BroadcastSet,
		&m.BroadcastWas, &m.Emergency, &m.CreatedBy, &m.CreatedAt, &m.StartedAt, &m.EndedAt, &m.ResellerReadOnly)
	if m.Components == nil {
		m.Components = []string{}
	}
	return m, err
}

func (s *Store) maintQuery(ctx context.Context, where string, args ...any) ([]Maintenance, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+maintCols+` FROM status_maintenance `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Maintenance{}
	for rows.Next() {
		m, err := scanMaint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Maintenances lists the windows: the open ones (scheduled, running) by
// start, then the latest finished ones (limit).
func (s *Store) Maintenances(ctx context.Context, limit int) ([]Maintenance, error) {
	return s.maintQuery(ctx, `ORDER BY state IN ('scheduled', 'running') DESC,
		CASE WHEN state IN ('scheduled', 'running') THEN extract(epoch FROM starts_at) ELSE -extract(epoch FROM ends_at) END LIMIT $1`, limit)
}

// OpenMaintenances lists the scheduled and running windows by start.
func (s *Store) OpenMaintenances(ctx context.Context) ([]Maintenance, error) {
	return s.maintQuery(ctx, `WHERE state IN ('scheduled', 'running') ORDER BY starts_at`)
}

// MaintenancesSince lists the windows that ran (or run) after t: the bars.
func (s *Store) MaintenancesSince(ctx context.Context, t time.Time) ([]Maintenance, error) {
	return s.maintQuery(ctx, `WHERE state IN ('running', 'done') AND COALESCE(ended_at, ends_at) >= $1 ORDER BY starts_at`, t)
}

// MaintenanceByID is one window.
func (s *Store) MaintenanceByID(ctx context.Context, id int64) (Maintenance, error) {
	m, err := scanMaint(s.pool.QueryRow(ctx, `SELECT `+maintCols+` FROM status_maintenance WHERE id = $1`, id))
	return m, mapErr(err)
}

// SaveMaintenance creates (ID 0) or changes a window (only its text, times,
// components and broadcast while it is not finished).
func (s *Store) SaveMaintenance(ctx context.Context, m Maintenance) (int64, error) {
	if m.Components == nil {
		m.Components = []string{}
	}
	if m.ID == 0 {
		err := s.pool.QueryRow(ctx, `INSERT INTO status_maintenance (title, body, components, starts_at, ends_at, announce_from, broadcast, emergency, created_by, state, started_at, reseller_read_only)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`, m.Title, m.Body, m.Components, m.StartsAt, m.EndsAt, m.AnnounceFrom, m.Broadcast,
			m.Emergency, m.CreatedBy, defaultStr(m.State, "scheduled"), m.StartedAt, m.ResellerReadOnly).Scan(&m.ID)
		return m.ID, mapErr(err)
	}
	return m.ID, s.exec1(ctx, `UPDATE status_maintenance SET title = $2, body = $3, components = $4, starts_at = $5, ends_at = $6, announce_from = $7, broadcast = $8, reseller_read_only = $9
		WHERE id = $1 AND state IN ('scheduled', 'running')`, m.ID, m.Title, m.Body, m.Components, m.StartsAt, m.EndsAt, m.AnnounceFrom, m.Broadcast, m.ResellerReadOnly)
}

// ResellerReadOnly: a running window keeps the reseller panel read only.
func (s *Store) ResellerReadOnly(ctx context.Context) (bool, error) {
	var on bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM status_maintenance WHERE state = 'running' AND reseller_read_only)`).Scan(&on)
	return on, err
}

func defaultStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// SetMaintenanceState moves a window: running (started_at = at), done or
// cancelled (ended_at = at). from: the states it may be in.
func (s *Store) SetMaintenanceState(ctx context.Context, id int64, state string, at time.Time, from ...string) error {
	q := `UPDATE status_maintenance SET state = $2, ended_at = $3 WHERE id = $1 AND state = ANY($4)`
	if state == "running" {
		q = `UPDATE status_maintenance SET state = $2, started_at = $3 WHERE id = $1 AND state = ANY($4)`
	}
	return s.exec1(ctx, q, id, state, at, from)
}

// StartMaintenance starts a scheduled window at at. Ahead of its time it
// keeps its length (the end moves with the start), and the time it was to be
// announced from goes: customers see it from now on.
func (s *Store) StartMaintenance(ctx context.Context, id int64, at time.Time) error {
	return s.exec1(ctx, `UPDATE status_maintenance SET state = 'running', started_at = $2,
		ends_at = CASE WHEN starts_at > $2 THEN $2 + (ends_at - starts_at) ELSE ends_at END,
		announce_from = CASE WHEN starts_at > $2 THEN NULL ELSE announce_from END,
		starts_at = LEAST(starts_at, $2) WHERE id = $1 AND state = 'scheduled'`, id, at)
}

// SetMaintenanceEnd moves a running or scheduled window's end (extend, or
// "end now" with the actual end).
func (s *Store) SetMaintenanceEnd(ctx context.Context, id int64, end time.Time) error {
	return s.exec1(ctx, `UPDATE status_maintenance SET ends_at = $2 WHERE id = $1 AND state IN ('scheduled', 'running') AND starts_at < $2`, id, end)
}

// SetMaintenanceBroadcast records the broadcast message a window set (and
// the one before it); nil, nil: taken back.
func (s *Store) SetMaintenanceBroadcast(ctx context.Context, id int64, set, was *string) error {
	_, err := s.pool.Exec(ctx, `UPDATE status_maintenance SET broadcast_set = $2, broadcast_was = $3 WHERE id = $1`, id, set, was)
	return err
}

// PassMaintenanceBroadcast: a window ended while another one's message is
// shown. The one shown puts back what was there before both (was), not the
// ended window's message (set).
func (s *Store) PassMaintenanceBroadcast(ctx context.Context, set, was string) error {
	_, err := s.pool.Exec(ctx, `UPDATE status_maintenance SET broadcast_was = $2 WHERE broadcast_set IS NOT NULL AND broadcast_was = $1`, set, was)
	return err
}

// IncidentUpdate is a public update of an incident (status page, feeds).
type IncidentUpdate struct {
	ID         int64     `json:"id"`
	IncidentID int64     `json:"incident_id"`
	Body       string    `json:"body"`
	CreatedBy  string    `json:"created_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// AddIncidentUpdate posts a public update and makes it the incident's
// message (what the customer area shows), in every language: the message in
// other languages goes, the update is newer than it.
func (s *Store) AddIncidentUpdate(ctx context.Context, incident int64, body, by string) (IncidentUpdate, error) {
	u := IncidentUpdate{IncidentID: incident, Body: body, CreatedBy: by}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO ticket_incident_updates (incident_id, body, created_by) VALUES ($1, $2, $3) RETURNING id, created_at`,
			incident, body, by).Scan(&u.ID, &u.CreatedAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE ticket_incidents SET message = $2, translations = CASE WHEN jsonb_typeof(translations) = 'object' THEN
				(SELECT COALESCE(jsonb_object_agg(t.key, CASE WHEN jsonb_typeof(t.value) = 'object' THEN t.value - 'message' ELSE t.value END), '{}') FROM jsonb_each(translations) t)
			ELSE translations END WHERE id = $1`, incident, body)
		return err
	})
	return u, mapErr(err)
}

// SetIncidentStreams changes only the channels of an incident.
func (s *Store) SetIncidentStreams(ctx context.Context, id int64, streamIDs []int64) error {
	if streamIDs == nil {
		streamIDs = []int64{}
	}
	return s.exec1(ctx, `UPDATE ticket_incidents SET stream_ids = $2 WHERE id = $1`, id, streamIDs)
}

// SetIncidentLevel changes the severity of an incident and its title: in
// the languages given, and the one without a language ("": kept).
func (s *Store) SetIncidentLevel(ctx context.Context, id int64, severity, title string, titles map[string]string) error {
	if titles == nil {
		titles = map[string]string{}
	}
	return s.exec1(ctx, `UPDATE ticket_incidents SET severity = $2, title = COALESCE(NULLIF($3, ''), title), translations = translations ||
			(SELECT COALESCE(jsonb_object_agg(t.key, COALESCE(translations -> t.key, '{}') || jsonb_build_object('title', t.value)), '{}') FROM jsonb_each_text($4::jsonb) t)
		WHERE id = $1`, id, severity, title, titles)
}

// IncidentUpdates lists the public updates of the incidents, oldest first.
func (s *Store) IncidentUpdates(ctx context.Context, ids []int64) (map[int64][]IncidentUpdate, error) {
	out := map[int64][]IncidentUpdate{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id, incident_id, body, created_by, created_at FROM ticket_incident_updates WHERE incident_id = ANY($1) ORDER BY id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u IncidentUpdate
		if err := rows.Scan(&u.ID, &u.IncidentID, &u.Body, &u.CreatedBy, &u.CreatedAt); err != nil {
			return nil, err
		}
		out[u.IncidentID] = append(out[u.IncidentID], u)
	}
	return out, rows.Err()
}

// HasLibrary: the panel has movies or series (the status page's VOD row).
func (s *Store) HasLibrary(ctx context.Context) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vod_items)`).Scan(&ok)
	return ok, err
}

// EPGSourceGuide is what an enabled source's guide in use still has.
type EPGSourceGuide struct {
	Until     *time.Time // the end of its last programme; nil = not known, or no guide yet
	LastError string     // of the last import
}

// EPGGuides lists the enabled guide sources.
func (s *Store) EPGGuides(ctx context.Context) ([]EPGSourceGuide, error) {
	rows, err := s.pool.Query(ctx, `SELECT guide_until + make_interval(mins => time_offset), last_error FROM epg_sources WHERE enabled`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EPGSourceGuide])
}
