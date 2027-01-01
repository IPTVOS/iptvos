package store

import "testing"

// TestLineMayWatch: a ticket's channel is checked on its own, whatever its
// place in the list of channels.
func TestLineMayWatch(t *testing.T) {
	ctx, pool, st := figuresDB(t)
	u, err := st.CreateUser(ctx, NewUser{Username: "maywatch", PasswordHash: "x", Status: "active", MaxConnections: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'maywatch-%'`)
		_, _ = st.DeleteUser(ctx, u.ID)
	})
	if _, err := pool.Exec(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type, enabled)
		SELECT 'Demo ' || lpad(g::text, 5, '0'), 'maywatch-' || g, 'http://192.0.2.1/' || g, 'live', g <> 5002 FROM generate_series(1, 5002) g`); err != nil {
		t.Fatal(err)
	}
	id := func(slug string) (id int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT id FROM streams WHERE stream_slug = $1`, slug).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for slug, want := range map[string]bool{"maywatch-1": true, "maywatch-5001": true, "maywatch-5002": false} {
		if ok, err := st.LineMayWatch(ctx, u.ID, id(slug)); err != nil || ok != want {
			t.Errorf("%s: %v %v", slug, ok, err)
		}
	}
}
