package store

import (
	"context"
	"time"
)

// ---- title sync (channel names follow the provider) ---------------------------------

// SyncedStream is a channel with title sync on.
type SyncedStream struct {
	ID        int64
	Name      string
	SourceURL string
}

// ProvidersWithNameSync lists the providers that have channels with title sync.
func (s *Store) ProvidersWithNameSync(ctx context.Context) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT provider_id FROM streams WHERE name_sync AND provider_id IS NOT NULL`)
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

// NameSyncStreams lists a provider's channels with title sync.
func (s *Store) NameSyncStreams(ctx context.Context, providerID int64) ([]SyncedStream, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, source_url FROM streams WHERE name_sync AND provider_id = $1`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncedStream
	for rows.Next() {
		var x SyncedStream
		if err := rows.Scan(&x.ID, &x.Name, &x.SourceURL); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SyncName renames a channel to its provider's name and keeps the change in
// the history; false when the name was edited meanwhile (nothing changed).
func (s *Store) SyncName(ctx context.Context, id int64, oldName, newName string, providerID int64) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE streams SET name = $3, updated_at = now() WHERE id = $1 AND name = $2 AND name_sync`, id, oldName, newName)
	if err != nil {
		return false, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO stream_name_history (stream_id, old_name, new_name, provider_id, source) VALUES ($1, $2, $3, $4, 'sync')`,
		id, oldName, newName, providerID); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	s.lists.invalidate()
	return true, nil
}

// NameChange is an entry of a channel's name history.
type NameChange struct {
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	OldName    string    `json:"old_name"`
	NewName    string    `json:"new_name"`
	ProviderID *int64    `json:"provider_id"`
	Source     string    `json:"source"` // sync | restore
}

// NameHistory lists a channel's name changes, newest first.
func (s *Store) NameHistory(ctx context.Context, streamID int64, limit int) ([]NameChange, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, at, old_name, new_name, provider_id, source FROM stream_name_history
		WHERE stream_id = $1 ORDER BY at DESC, id DESC LIMIT $2`, streamID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NameChange{}
	for rows.Next() {
		var c NameChange
		if err := rows.Scan(&c.ID, &c.At, &c.OldName, &c.NewName, &c.ProviderID, &c.Source); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RestoreName sets a channel back to the name before a change and switches
// title sync off for it (or the provider would rename it again).
func (s *Store) RestoreName(ctx context.Context, streamID, changeID int64) (*Stream, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var old, cur string
	if err := tx.QueryRow(ctx, `SELECT h.old_name, s.name FROM stream_name_history h JOIN streams s ON s.id = h.stream_id
		WHERE h.id = $2 AND h.stream_id = $1`, streamID, changeID).Scan(&old, &cur); err != nil {
		return nil, mapErr(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE streams SET name = $2, name_sync = false, updated_at = now() WHERE id = $1`, streamID, old); err != nil {
		return nil, mapErr(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO stream_name_history (stream_id, old_name, new_name, source) VALUES ($1, $2, $3, 'restore')`, streamID, cur, old); err != nil {
		return nil, err
	}
	st, err := scanStream(tx.QueryRow(ctx, streamSelect+` WHERE s.id = $1`, streamID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return st, nil
}

// PruneNameHistory drops name changes older than before.
func (s *Store) PruneNameHistory(ctx context.Context, before time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM stream_name_history WHERE at < $1`, before)
	return err
}
