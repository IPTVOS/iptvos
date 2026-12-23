package db

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestDeleteLibraryWithEpisodeFiles (#124): a library whose series has
// files on the stream servers (engine_vod_files) and remote files
// (vod_files) pointing at its title and episodes is deleted; the files
// stay, without their links. Postgres fires a table's referential triggers
// in the order of their names, which differs between databases; the test
// renames the triggers so the file's item_id SET NULL comes before the
// episodes' delete (the order that failed with "violates foreign key
// constraint engine_vod_files_episode_id_fkey" on CI). All in one
// transaction, rolled back.
func TestDeleteLibraryWithEpisodeFiles(t *testing.T) {
	ctx, pool := testPool(t, PoolOptions{MaxConns: 2})
	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())

	// the item_id SET NULL triggers on vod_items first ("RI_0…" sorts
	// before "RI_ConstraintTrigger_…")
	rows, err := tx.Query(ctx, `SELECT t.tgname FROM pg_trigger t JOIN pg_constraint c ON c.oid = t.tgconstraint
		WHERE t.tgrelid = 'vod_items'::regclass AND c.conname IN ('engine_vod_files_item_id_fkey', 'vod_files_item_id_fkey')`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) == 0 {
		t.Fatalf("triggers: %v %v", names, err)
	}
	for i, n := range names {
		if _, err := tx.Exec(ctx, `ALTER TRIGGER `+pgx.Identifier{n}.Sanitize()+` ON vod_items RENAME TO `+
			pgx.Identifier{fmt.Sprintf("RI_0_test_%d", i)}.Sanitize()); err != nil {
			t.Fatal(err)
		}
	}

	var lib, other, node, root int
	var item, ep1, ep2 int64
	q := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := tx.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	q(&lib, `INSERT INTO vod_libraries (name, kind, source) VALUES ('Example shows', 'series', 'remote') RETURNING id`)
	q(&other, `INSERT INTO vod_libraries (name, kind, source) VALUES ('Example other', 'series', 'remote') RETURNING id`)
	q(&item, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', 's', 'Example Show') RETURNING id`, lib)
	q(&ep1, `INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, 1, 1) RETURNING id`, item)
	q(&ep2, `INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, 1, 2) RETURNING id`, item)
	q(&node, `INSERT INTO nodes (name, api_url, public_url, secret_enc) VALUES ('example-node', 'http://example.invalid', 'http://example.invalid', '') RETURNING id`)
	q(&root, `INSERT INTO vod_roots (library_id, node_id, root) VALUES ($1, $2, '/example') RETURNING id`, other, node)
	for _, ep := range []int64{ep1, ep2} {
		if _, err := tx.Exec(ctx, `INSERT INTO engine_vod_files (kind, library_id, source, source_ref, state, item_id, episode_id)
			VALUES ('series', $1, 'path', '/example', 'ready', $2, $3)`, lib, item, ep); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO vod_files (root_id, rel_path, size, mtime, item_id, episode_id)
			VALUES ($1, $2, 0, 0, $3, $4)`, root, fmt.Sprintf("e%d.mkv", ep), item, ep); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM vod_libraries WHERE id = $1`, lib); err != nil {
		t.Fatalf("delete the library: %v", err)
	}
	if _, err := tx.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil { // the deferred checks, as at the commit
		t.Fatalf("the checks after the delete: %v", err)
	}
	var left, linked int
	q(&left, `SELECT count(*) FROM engine_vod_files WHERE source_ref = '/example'`)
	q(&linked, `SELECT count(*) FROM engine_vod_files WHERE source_ref = '/example' AND (item_id IS NOT NULL OR episode_id IS NOT NULL OR library_id IS NOT NULL)`)
	if left != 2 || linked != 0 {
		t.Fatalf("engine files after the delete: %d, %d still linked", left, linked)
	}
	q(&left, `SELECT count(*) FROM vod_files WHERE root_id = $1`, root)
	q(&linked, `SELECT count(*) FROM vod_files WHERE root_id = $1 AND (item_id IS NOT NULL OR episode_id IS NOT NULL)`, root)
	if left != 2 || linked != 0 {
		t.Fatalf("remote files after the delete: %d, %d still linked", left, linked)
	}
}
