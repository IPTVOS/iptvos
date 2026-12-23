package store_test

import (
	"testing"
)

// TestUserOnEdgeCopy: an edge's copy of users has updated_at NULL (the feed
// redacts it, the copy has no NOT NULL). The line lookups still work there –
// with updated_at in the select every viewer of an edge got 500 (IPT-535).
func TestUserOnEdgeCopy(t *testing.T) {
	st, pool, ctx := sfDB(t)
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password, kind, portal_token) VALUES ('edgecopy', 'x', 'mag', 'Gu4XUC9hT2kq') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE users ALTER updated_at DROP NOT NULL; ALTER TABLE users DISABLE TRIGGER USER;
		UPDATE users SET updated_at = NULL`); err != nil {
		t.Fatal(err)
	}
	u, err := st.UserByID(ctx, id)
	if err != nil {
		t.Fatalf("UserByID on an edge copy: %v", err)
	}
	if !u.UpdatedAt.Equal(u.CreatedAt) {
		t.Errorf("updated_at %v, want created_at %v in its place", u.UpdatedAt, u.CreatedAt)
	}
	if _, err := st.UserByUsername(ctx, "edgecopy"); err != nil {
		t.Errorf("UserByUsername on an edge copy: %v", err)
	}
	if _, err := st.UserByPortalToken(ctx, "Gu4XUC9hT2kq"); err != nil {
		t.Errorf("UserByPortalToken on an edge copy: %v", err)
	}
}
