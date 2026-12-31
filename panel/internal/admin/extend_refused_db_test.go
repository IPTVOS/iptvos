package admin

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestExtendRefused: a reseller does not pay to extend a line that stays
// banned, and a restream line does not take a package for normal lines. The
// quote leaves both out.
func TestExtendRefused(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("extref", store.RoleReseller, 100)
	pkg := e.pkg("extref", 1, 2)
	ok, banned, rs := e.line("extref-ok", res, pkg, 1, 5), e.line("extref-ban", res, pkg, 1, 5), e.line("extref-rs", res, pkg, 1, 5)
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET status = 'banned' WHERE id = $1`, banned); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET kind = 'restream', package_id = NULL WHERE id = $1`, rs); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"action":"extend","package_id":%d,"ids":[%d,%d,%d]}`, pkg, ok, banned, rs)
	var q lineQuote
	if c := e.call(e.h.quoteLines, res, "POST", 0, body, &q); c != 200 || q.Lines != 1 || q.Skipped != 2 || q.Credits != credit.Whole(2) {
		t.Fatalf("quote: %d %+v", c, q)
	}
	var r bulkResult
	c := e.call(e.h.bulkLines, res, "POST", 0, body, &r)
	if took := credit.Whole(100) - e.credits(res); c != 200 || r.OK != 1 || len(r.Failed) != 2 || took != q.Credits {
		t.Errorf("%d %+v for %s credits", c, r, took)
	}
}
