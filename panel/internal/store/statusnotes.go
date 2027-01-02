package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// StatusNote is a note of the operator on the public status page for the
// customers of one network, written by hand.
type StatusNote struct {
	ID        int64             `json:"id"`
	Texts     map[string]string `json:"texts"` // by language
	ASN       int64             `json:"asn"`
	Country   string            `json:"country"`
	Network   string            `json:"network"`  // its name, for the team's list
	Audience  string            `json:"audience"` // all | network: only visitors whose address belongs to it
	EndsAt    time.Time         `json:"ends_at"`
	FindingID *int64            `json:"finding_id"` // the finding it was written from
	CreatedBy string            `json:"created_by"`
	CreatedAt time.Time         `json:"created_at"`
}

// For tells whether a visitor of network asn in country sees the note.
func (n StatusNote) For(asn int64, country string) bool {
	return n.Audience == "all" || n.ASN != 0 && n.ASN == asn && (n.Country == "" || n.Country == country)
}

// StatusNotes lists the notes that end after t, the newest first.
func (s *Store) StatusNotes(ctx context.Context, t time.Time) ([]StatusNote, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, texts, asn, country, network, audience, ends_at, finding_id, created_by, created_at
		FROM status_notes WHERE ends_at > $1 ORDER BY id DESC LIMIT 200`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusNote{}
	for rows.Next() {
		var n StatusNote
		var texts []byte
		if err := rows.Scan(&n.ID, &texts, &n.ASN, &n.Country, &n.Network, &n.Audience, &n.EndsAt, &n.FindingID, &n.CreatedBy, &n.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(texts, &n.Texts); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SaveStatusNote stores a note: a new one (ID 0), or the texts, the audience
// and the end of one there is. A finding that is gone is left out.
func (s *Store) SaveStatusNote(ctx context.Context, n StatusNote) (int64, error) {
	texts, err := json.Marshal(n.Texts)
	if err != nil {
		return 0, err
	}
	id := n.ID
	if id == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO status_notes (texts, asn, country, network, audience, ends_at, finding_id, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, (SELECT id FROM reach_findings WHERE id = $7), $8) RETURNING id`,
			texts, n.ASN, n.Country, n.Network, n.Audience, n.EndsAt, n.FindingID, n.CreatedBy).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE status_notes SET texts = $2, audience = $3, ends_at = $4
			WHERE id = $1 AND ($3 = 'all' OR asn > 0) RETURNING id`, id, texts, n.Audience, n.EndsAt).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// DeleteStatusNote takes a note off the page.
func (s *Store) DeleteStatusNote(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM status_notes WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
