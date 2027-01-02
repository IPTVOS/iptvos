package store

import (
	"context"
	"fmt"
	"strings"
)

// ReplaceFilter limits a source URL replacement (zero values = all).
type ReplaceFilter struct {
	ProviderID   *int64 // 0 = streams without provider
	StreamType   string // live | vod | ""
	CategoryID   int
	WithBackups  bool // also the backup sources
	CaseInsensit bool
}

// ReplaceSample shows one change.
type ReplaceSample struct {
	StreamID int64  `json:"stream_id"`
	Name     string `json:"name"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Backup   bool   `json:"backup"`
}

// ReplaceResult counts the changed sources.
type ReplaceResult struct {
	Streams int             `json:"streams"`
	Backups int             `json:"backups"`
	Samples []ReplaceSample `json:"samples"`
	Slugs   []string        `json:"-"` // changed streams (to restart)
}

// ReplaceSourceURLs replaces find with repl in the source URLs of streams
// (24/7 channels excluded) and, optionally, their backup sources. With
// apply=false nothing is written (preview). Both texts are taken literally. A
// source that would be no address any more refuses it all (ErrInvalid).
func (s *Store) ReplaceSourceURLs(ctx context.Context, find, repl string, f ReplaceFilter, apply bool) (*ReplaceResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// regexp_replace with a quoted pattern = plain text, optionally case-insensitive.
	repl = strings.ReplaceAll(repl, `\`, `\\`) // a backslash in the new text is one
	flags := "g"
	if f.CaseInsensit {
		flags = "gi"
	}
	const quote = `regexp_replace($1, '([.^$*+?()\[\]{}|\\])', '\\\1', 'g')`
	var prov any
	provNone := false
	if f.ProviderID != nil {
		if *f.ProviderID == 0 {
			provNone = true
		} else {
			prov = *f.ProviderID
		}
	}
	// the provider is the source's own: a backup may be another one's
	cond := func(src string) string {
		return `s.source_url NOT LIKE 'playout:%' AND ` + src + `.source_url NOT LIKE 'ingest:%'
		AND ($3::bigint IS NULL OR ` + src + `.provider_id = $3) AND (NOT $4 OR ` + src + `.provider_id IS NULL)
		AND ($5 = '' OR s.stream_type = $5)
		AND ($6 = 0 OR EXISTS (SELECT 1 FROM stream_categories sc WHERE sc.stream_id = s.id AND sc.category_id = $6))`
	}
	res := &ReplaceResult{Samples: []ReplaceSample{}}
	rows, err := tx.Query(ctx, `SELECT s.id, s.name, s.stream_slug, s.source_url,
		regexp_replace(s.source_url, `+quote+`, $2, '`+flags+`')
		FROM streams s WHERE `+cond("s")+` AND s.source_url ~* `+quote+` ORDER BY s.id`,
		find, repl, prov, provNone, f.StreamType, f.CategoryID)
	if err != nil {
		return nil, err
	}
	type change struct {
		id    int64
		after string
	}
	var changes []change
	for rows.Next() {
		var smp ReplaceSample
		var slug string
		if err := rows.Scan(&smp.StreamID, &smp.Name, &slug, &smp.Before, &smp.After); err != nil {
			rows.Close()
			return nil, err
		}
		if smp.Before == smp.After { // case-sensitive search, only the ~* prefilter matched
			continue
		}
		if err := replacedURL(smp); err != nil {
			rows.Close()
			return nil, err
		}
		res.Streams++
		res.Slugs = append(res.Slugs, slug)
		changes = append(changes, change{smp.StreamID, smp.After})
		if len(res.Samples) < 10 {
			res.Samples = append(res.Samples, smp)
		}
	}
	rows.Close()
	var bchanges []change
	if f.WithBackups {
		rows, err = tx.Query(ctx, `SELECT ss.id, s.name, ss.source_url,
			regexp_replace(ss.source_url, `+quote+`, $2, '`+flags+`'), s.id
			FROM stream_sources ss JOIN streams s ON s.id = ss.stream_id WHERE `+cond("ss")+` AND ss.source_url ~* `+quote+` ORDER BY ss.id`,
			find, repl, prov, provNone, f.StreamType, f.CategoryID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, sid int64
			var smp ReplaceSample
			if err := rows.Scan(&id, &smp.Name, &smp.Before, &smp.After, &sid); err != nil {
				rows.Close()
				return nil, err
			}
			if smp.Before == smp.After {
				continue
			}
			if err := replacedURL(smp); err != nil {
				rows.Close()
				return nil, err
			}
			res.Backups++
			bchanges = append(bchanges, change{id, smp.After})
			if len(res.Samples) < 10 {
				smp.StreamID, smp.Backup = sid, true
				res.Samples = append(res.Samples, smp)
			}
		}
		rows.Close()
	}
	if !apply {
		return res, nil
	}
	ids := make([]int64, 0, len(changes))
	for _, c := range changes {
		ids = append(ids, c.id)
		if _, err := tx.Exec(ctx, `UPDATE streams SET source_url = $2, updated_at = now() WHERE id = $1`, c.id, c.after); err != nil {
			return nil, err
		}
	}
	for _, c := range bchanges {
		if _, err := tx.Exec(ctx, `UPDATE stream_sources SET source_url = $2 WHERE id = $1`, c.id, c.after); err != nil {
			return nil, err
		}
	}
	if err := dropMainBackups(ctx, tx, ids); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return res, nil
}

// replacedURL refuses a change that leaves a stream without a valid address.
func replacedURL(c ReplaceSample) error {
	if err := SourceURLError(c.After); err != nil && SourceURLError(c.Before) == nil {
		return fmt.Errorf("%w: %s: %w", ErrInvalid, c.Name, err)
	}
	return nil
}
