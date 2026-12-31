package admin

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLinePatchAllOrNothing: a change with a bouquet that does not exist is
// refused as a whole; with a good one everything is saved and the cached line
// is gone.
func TestLinePatchAllOrNothing(t *testing.T) {
	e := newLineEnv(t)
	owner, res := e.account("lpowner", "owner", 0), e.account("lpres", store.RoleReseller, 1)
	id := e.line("lpatch", res, e.pkg("lpatch", 1, 1), 1, 5)
	var bouquet int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, "lp"+e.sfx).Scan(&bouquet); err != nil {
		t.Fatal(err)
	}
	u, err := e.st.UserByID(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.c.PutUser(e.ctx, u); err != nil {
		t.Fatal(err)
	}
	state := func() (string, []int) {
		t.Helper()
		u, err := e.st.UserByID(e.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		ids, err := e.st.LineBouquetIDs(e.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return u.Status, ids
	}
	if c := e.call(e.h.updateLine, owner, "PATCH", id, fmt.Sprintf(`{"status":"disabled","bouquet_ids":[%d,2000000000]}`, bouquet), nil); c != 400 {
		t.Errorf("an unknown bouquet: %d", c)
	}
	if s, ids := state(); s != "active" || len(ids) != 0 {
		t.Errorf("after the refused change: %s, bouquets %v", s, ids)
	}
	if c := e.call(e.h.updateLine, owner, "PATCH", id, fmt.Sprintf(`{"status":"disabled","bouquet_ids":[%d]}`, bouquet), nil); c != 200 {
		t.Errorf("a good change: %d", c)
	}
	if s, ids := state(); s != "disabled" || len(ids) != 1 {
		t.Errorf("after the change: %s, bouquets %v", s, ids)
	}
	if u, _ := e.c.UserByID(e.ctx, id); u != nil && u.Status == "active" {
		t.Error("the cache still has the line as active")
	}
}
