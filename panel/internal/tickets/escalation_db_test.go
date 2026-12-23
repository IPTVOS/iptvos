package tickets

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestEscalationGoesUp: a reseller's escalation goes to the account directly
// above it at any depth; a top-level reseller's to the team (nil); a team
// account does not escalate.
func TestEscalationGoesUp(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	s := &Service{st: st}
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	mk := func(name, role string, parent *int64) *store.Admin {
		t.Helper()
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, ParentID: parent})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	team := mk("esc-team", "admin", nil)
	top := mk("esc-top", store.RoleReseller, nil)
	mid := mk("esc-mid", store.RoleReseller, &top.ID)
	low := mk("esc-low", store.RoleReseller, &mid.ID)
	l4 := mk("esc-l4", store.RoleReseller, &low.ID)
	for _, c := range []struct {
		a    *store.Admin
		want *int64
	}{{top, nil}, {mid, &top.ID}, {low, &mid.ID}, {l4, &low.ID}} {
		got, err := s.handlerFor(ctx, Actor{AdminID: c.a.ID, Role: c.a.Role})
		if err != nil || (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: %v %v", c.a.Username, got, err)
		}
	}
	if _, err := s.handlerFor(ctx, Actor{AdminID: team.ID, Role: team.Role}); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("team: %v", err)
	}
}
