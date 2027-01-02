package admin

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLineMadeAtOnce: the network rules, PINs and modes of a new line are
// written with it: when one of them cannot be saved there is neither a line
// nor a charge.
func TestLineMadeAtOnce(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("ares", store.RoleReseller, 10)
	pkg := e.pkg("a-pkg", 1, 3)
	body := func(name string) string {
		return fmt.Sprintf(`{"username":%q,"password":"demo-pass-1","package_id":%d,"adult_pin":"2468","isp_lock":true,"play_scheme":"https"}`, name+e.sfx, pkg)
	}
	var v lineView
	if c := e.call(e.h.createLine, res, "POST", 0, body("aok"), &v); c != 201 || !v.ISPLock || v.PlayScheme != "https" { // the VPN exemption is the team's to give (linerules_db_test.go)
		t.Fatalf("created: %d %+v", c, v)
	}
	if u, err := e.st.UserByID(e.ctx, v.ID); err != nil || u.AdultPinHash == "" {
		t.Fatalf("PIN: %v", err)
	}
	if got := e.credits(res); got != credit.Whole(7) {
		t.Fatalf("credits left: %s", got)
	}
	// the second part fails in the database
	name := "afail" + e.sfx
	if _, err := e.pool.Exec(e.ctx, `ALTER TABLE users ADD CONSTRAINT atonce CHECK (username <> '`+name+`' OR play_scheme = 'auto')`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = e.pool.Exec(e.ctx, `ALTER TABLE users DROP CONSTRAINT atonce`) }()
	if c := e.call(e.h.createLine, res, "POST", 0, body("afail"), nil); c < 400 {
		t.Fatalf("answer: %d", c)
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM users WHERE username = $1`, name).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d lines left behind: %v", n, err)
	}
	if got := e.credits(res); got != credit.Whole(7) {
		t.Errorf("charged for a line that was not made: %s left", got)
	}
}
