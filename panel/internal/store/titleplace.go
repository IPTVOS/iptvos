package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
)

// What the title list shows per row besides the counters: the best file's
// stream (codecs, bitrate, audio languages) and where the players find the
// title (its categories and bouquets, worked out by the admin handler).

// TitleStream: a title's best file.
type TitleStream struct {
	Resolution int      `json:"resolution"`
	Codec      string   `json:"codec"` // video codec (analysed, else from the name)
	HDR        bool     `json:"hdr"`
	Container  string   `json:"container"`
	Bitrate    int      `json:"bitrate"`     // kbit/s (0 = unknown)
	DurationMS int64    `json:"duration_ms"` // 0 = not analysed
	Audio      []string `json:"audio"`       // "EAC3 5.1 ger"
	Languages  []string `json:"languages"`   // audio languages, once each ("ger", "eng")
	Subs       []string `json:"subs"`        // subtitle languages ("ger", "eng forced")
	Servers    []string `json:"servers"`     // the stream servers holding its own files
}

// TitlePlace: a category or bouquet a title is in.
type TitlePlace struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Auto bool   `json:"auto,omitempty"` // category: by the library's rule (else placed by hand)
	Main bool   `json:"main,omitempty"` // category: the main one of those placed by hand
}

// TitleStreams: the file of each item that plays (bestFirst).
func (s *Store) TitleStreams(ctx context.Context, itemIDs []int64) (map[int64]TitleStream, error) {
	out := map[int64]TitleStream{}
	if len(itemIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT b.item_id, b.resolution, b.codec, b.hdr, b.container, b.size, COALESCE(b.duration_ms, 0), b.media,
		(SELECT array_agg(DISTINCT e.name) FROM engine_vod_files ev JOIN engine_servers e ON e.id = ev.home_lb WHERE ev.item_id = b.item_id AND ev.state = 'ready')
		FROM (SELECT DISTINCT ON (f.item_id) f.* FROM vod_files f WHERE f.item_id = ANY($1)
			ORDER BY f.item_id, `+bestFirst+`) b`, itemIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, size, dur int64
		var t TitleStream
		var media []byte
		if err := rows.Scan(&id, &t.Resolution, &t.Codec, &t.HDR, &t.Container, &size, &dur, &media, &t.Servers); err != nil {
			return nil, err
		}
		t.Audio, t.Languages, t.Subs = []string{}, []string{}, []string{}
		var m mediainfo.Info
		if len(media) > 0 && json.Unmarshal(media, &m) == nil {
			if m.Video != nil && m.Video.Codec != "" {
				t.Codec = m.Video.Codec
			}
			for _, a := range m.Audio {
				s := a.Codec
				switch {
				case a.Channels >= 6:
					s += fmt.Sprintf(" %d.1", a.Channels-1)
				case a.Channels == 2:
					s += " 2.0"
				}
				if a.Lang != "" {
					s += " " + a.Lang
				}
				t.Audio = append(t.Audio, s)
				if a.Lang != "" && !slices.Contains(t.Languages, a.Lang) {
					t.Languages = append(t.Languages, a.Lang)
				}
			}
			for _, sb := range m.Subs {
				l := sb.Lang
				if l == "" {
					l = "und"
				}
				if sb.Forced {
					l += " forced"
				}
				if !slices.Contains(t.Subs, l) {
					t.Subs = append(t.Subs, l)
				}
			}
		}
		if dur > 0 {
			t.DurationMS = dur
			t.Bitrate = int(size * 8 / dur) // bits per ms = kbit/s
		}
		out[id] = t
	}
	return out, rows.Err()
}

// BouquetPlaces: the bouquets holding each library and each movie / series
// category, and the bouquets' names.
func (s *Store) BouquetPlaces(ctx context.Context) (byLib, byCat map[int][]int, names map[int]string, err error) {
	byLib, byCat, names = map[int][]int{}, map[int][]int{}, map[int]string{}
	rows, err := s.pool.Query(ctx, `SELECT 'l', bouquet_id, library_id FROM bouquet_libraries
		UNION ALL SELECT 'c', bc.bouquet_id, bc.category_id FROM bouquet_categories bc JOIN categories c ON c.id = bc.category_id AND c.category_type IN ('vod', 'series')`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var b, x int
		if err := rows.Scan(&k, &b, &x); err != nil {
			return nil, nil, nil, err
		}
		switch k {
		case "l":
			byLib[x] = append(byLib[x], b)
		case "c":
			byCat[x] = append(byCat[x], b)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	nrows, err := s.pool.Query(ctx, `SELECT id, name FROM bouquets`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer nrows.Close()
	for nrows.Next() {
		var id int
		var n string
		if err := nrows.Scan(&id, &n); err != nil {
			return nil, nil, nil, err
		}
		names[id] = n
	}
	return byLib, byCat, names, nrows.Err()
}

// ProbeFile: a library file whose headers were not read yet, with its server.
type ProbeFile struct {
	ID        int64
	Root      string
	RelPath   string
	Size      int64
	APIURL    string
	SecretEnc string
}

// UnprobedFiles: library files without media info on enabled servers, newest first.
func (s *Store) UnprobedFiles(ctx context.Context, limit int) ([]ProbeFile, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.id, r.root, f.rel_path, f.size, n.api_url, n.secret_enc
		FROM vod_files f JOIN vod_roots r ON r.id = f.root_id JOIN nodes n ON n.id = r.node_id AND n.enabled
		WHERE f.duration_ms = 0 AND f.media IS NULL AND f.size > 0 AND n.api_url <> ''
		ORDER BY f.added_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProbeFile
	for rows.Next() {
		var p ProbeFile
		if err := rows.Scan(&p.ID, &p.Root, &p.RelPath, &p.Size, &p.APIURL, &p.SecretEnc); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
