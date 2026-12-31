package store

import (
	"context"
	"testing"
	"time"
)

// The order of the channels is kept for every line only when it was read to
// the end: a player that hangs up meanwhile leaves nothing half read behind.
func TestOrderingIsWhole(t *testing.T) {
	s, ctx := listStore(t)
	const channels = 20000
	if _, err := s.pool.Exec(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type)
		SELECT 'Channel ' || g, 'lm-' || g, 'http://example.com/' || g, 'live' FROM generate_series(1, $1) g`, channels); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO categories (name, category_type) SELECT 'lm ' || g, 'live' FROM generate_series(1, $1) g`, channels); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.pool.Exec(context.Background(), `DELETE FROM categories WHERE name LIKE 'lm %'`) })
	var bouquet int
	if err := s.pool.QueryRow(ctx, `INSERT INTO bouquets (name) VALUES ('lm') RETURNING id`).Scan(&bouquet); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO bouquet_categories (bouquet_id, category_id) SELECT $1, id FROM categories WHERE name LIKE 'lm %'`, bouquet); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	if _, err := s.orderBase(ctx); err != nil {
		t.Fatal(err)
	}
	whole := time.Since(begin)
	for i := range 200 {
		s.lists.invalidate()
		c, cancel := context.WithTimeout(ctx, whole*time.Duration(i)/150)
		b, err := s.orderBase(c)
		cancel()
		if err == nil && len(b.bouquetCats[bouquet]) != channels {
			t.Fatalf("read %d of %d categories and kept them", len(b.bouquetCats[bouquet]), channels)
		}
	}
}
