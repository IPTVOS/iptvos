package admin

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestBulkDuplicateIDs: a line named twice in a bulk request is extended and
// charged once, as the quote says.
func TestBulkDuplicateIDs(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("bulkdup", store.RoleReseller, 100)
	pkg := e.pkg("bulkdup", 1, 2)
	id := e.line("bulkdup", res, pkg, 1, 5)
	body := fmt.Sprintf(`{"action":"extend","package_id":%d,"ids":[%d,%d]}`, pkg, id, id)
	var q lineQuote
	if c := e.call(e.h.quoteLines, res, "POST", 0, body, &q); c != 200 || q.Credits != credit.Whole(2) {
		t.Fatalf("quote: %d %+v", c, q)
	}
	var r bulkResult
	c := e.call(e.h.bulkLines, res, "POST", 0, body, &r)
	if took := credit.Whole(100) - e.credits(res); c != 200 || r.OK != 1 || took != q.Credits {
		t.Errorf("%d, %d lines extended for %s credits; the quote said %s", c, r.OK, took, q.Credits)
	}
}
