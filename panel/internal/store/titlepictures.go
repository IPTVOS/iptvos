package store

import (
	"context"
	"regexp"
)

var titlePicture = regexp.MustCompile(`own/titles/([0-9a-f]+\.jpg)`)

// TitlePicturesInUse: the file names of the uploaded pictures (own/titles) a
// title, season or episode shows, or would show again when an own field is
// given back (found).
func (s *Store) TitlePicturesInUse(ctx context.Context) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT poster FROM vod_items WHERE poster LIKE '%own/titles/%'
		UNION ALL SELECT backdrop FROM vod_items WHERE backdrop LIKE '%own/titles/%'
		UNION ALL SELECT found::text FROM vod_items WHERE found::text LIKE '%own/titles/%'
		UNION ALL SELECT still FROM vod_episodes WHERE still LIKE '%own/titles/%'
		UNION ALL SELECT found::text FROM vod_episodes WHERE found::text LIKE '%own/titles/%'
		UNION ALL SELECT poster FROM vod_seasons WHERE poster LIKE '%own/titles/%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	used := map[string]bool{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		for _, m := range titlePicture.FindAllStringSubmatch(v, -1) {
			used[m[1]] = true
		}
	}
	return used, rows.Err()
}
