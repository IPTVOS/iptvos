package store

import "context"

// The text "Copy access" gives for a line (admin/accesstext.go): one per
// language, the panel's (account nil) or a reseller's own.

// AccessApps is the "language" the panel's app links are kept under.
const AccessApps = "apps"

// AccessTexts are the texts account wrote (nil: the panel's), by language.
func (s *Store) AccessTexts(ctx context.Context, account *int64) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT lang, body FROM access_texts WHERE COALESCE(account_id, 0) = COALESCE($1::bigint, 0)`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var lang, body string
		if err := rows.Scan(&lang, &body); err != nil {
			return nil, err
		}
		out[lang] = body
	}
	return out, rows.Err()
}

// SetAccessText saves account's text for lang; an empty one removes it.
func (s *Store) SetAccessText(ctx context.Context, account *int64, lang, body string) error {
	if body == "" {
		_, err := s.pool.Exec(ctx, `DELETE FROM access_texts WHERE COALESCE(account_id, 0) = COALESCE($1::bigint, 0) AND lang = $2`, account, lang)
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO access_texts (account_id, lang, body) VALUES ($1, $2, $3)
		ON CONFLICT ((COALESCE(account_id, 0)), lang) DO UPDATE SET body = EXCLUDED.body, updated_at = now()`, account, lang, body)
	return mapErr(err)
}
