package store

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"time"
)

// ProviderAutoResult is what the last run of the automatic additions did.
type ProviderAutoResult struct {
	At       time.Time `json:"at"`
	Channels int       `json:"channels"` // live channels added
	Movies   int       `json:"movies"`   // films added
	Episodes int       `json:"episodes"` // episodes added
	// Waiting: more new entries than the limit; none was added, a person decides.
	Waiting int `json:"waiting"`
	// Names of the entries added, or of those waiting (the first ones).
	Names []string `json:"names"`
	// Similar: new entries not added, a channel or film of that name or guide id is there.
	Similar int `json:"similar"`
	// NewGroups: groups of the playlist nothing was imported from yet, new since
	// the additions are on. They are only named.
	NewGroups []ProviderAutoGroup `json:"new_groups"`
	Error     string              `json:"error"`
}

type ProviderAutoGroup struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// SaveProviderAutoResult keeps the result of a run (nil: none).
func (s *Store) SaveProviderAutoResult(ctx context.Context, id int64, res *ProviderAutoResult) error {
	var raw *string
	if res != nil {
		b, err := json.Marshal(res)
		if err != nil {
			return err
		}
		v := string(b)
		raw = &v
	}
	_, err := s.pool.Exec(ctx, `UPDATE providers SET auto_add_result = $2::jsonb WHERE id = $1`, id, raw)
	return mapErr(err)
}

// ProviderKnownEntries are the hashes of the entries that are not new, and of
// the new ones waiting for a person's answer; ok false: never recorded.
func (s *Store) ProviderKnownEntries(ctx context.Context, id int64) (known, waiting map[uint64]bool, ok bool, err error) {
	var k, w []byte
	if err := s.pool.QueryRow(ctx, `SELECT hashes, waiting FROM provider_known_entries WHERE provider_id = $1`, id).Scan(&k, &w); err != nil {
		if mapErr(err) == ErrNotFound {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	return readHashes(k), readHashes(w), true, nil
}

func readHashes(raw []byte) map[uint64]bool {
	out := make(map[uint64]bool, len(raw)/8)
	for ; len(raw) >= 8; raw = raw[8:] {
		out[binary.BigEndian.Uint64(raw)] = true
	}
	return out
}

func writeHashes(m map[uint64]bool) []byte {
	raw := make([]byte, 0, 8*len(m))
	for h := range m {
		raw = binary.BigEndian.AppendUint64(raw, h)
	}
	return raw
}

// SaveProviderKnownEntries replaces them.
func (s *Store) SaveProviderKnownEntries(ctx context.Context, id int64, known, waiting map[uint64]bool) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO provider_known_entries (provider_id, hashes, waiting) VALUES ($1, $2, $3)
		ON CONFLICT (provider_id) DO UPDATE SET hashes = EXCLUDED.hashes, waiting = EXCLUDED.waiting, updated_at = now()`, id, writeHashes(known), writeHashes(waiting))
	return mapErr(err)
}

// ProviderPlacement is where an imported entry of a provider is: what a new
// entry of the same group takes over.
type ProviderPlacement struct {
	StreamID      int64 // live
	URL           string
	Kind          string // live | vod | series
	CategoryID    int
	ServerIDs     []int // in order
	ArchiveDays   int
	ArchiveServer int
	NameSync      bool
	LibraryID     int // series
	Language      string
}

// ProviderPlacements reads the provider's live channels and its library's
// films and episodes, those with a category.
func (s *Store) ProviderPlacements(ctx context.Context, providerID int64) ([]ProviderPlacement, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.source_url, 'live', s.category_id,
			COALESCE((SELECT array_agg(cs.server_id ORDER BY cs.position) FROM engine_channel_servers cs WHERE cs.stream_id = s.id), '{}'),
			s.archive_days, COALESCE(c.timeshift_server, 0), s.name_sync, 0, ''
		  FROM streams s LEFT JOIN engine_channels c ON c.stream_id = s.id
		 WHERE s.provider_id = $1 AND s.stream_type = 'live' AND s.category_id IS NOT NULL
		UNION ALL
		SELECT 0, f.source_url, CASE WHEN f.episode_id IS NULL THEN 'vod' ELSE 'series' END, ic.category_id, f.server_ids, 0, 0, false, i.library_id, i.language
		  FROM vod_files f JOIN vod_items i ON i.id = f.item_id JOIN vod_item_categories ic ON ic.item_id = i.id AND ic.main
		 WHERE f.provider_id = $1 AND f.source_url <> ''`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderPlacement
	for rows.Next() {
		var p ProviderPlacement
		if err := rows.Scan(&p.StreamID, &p.URL, &p.Kind, &p.CategoryID, &p.ServerIDs, &p.ArchiveDays, &p.ArchiveServer, &p.NameSync, &p.LibraryID, &p.Language); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
