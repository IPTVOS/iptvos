package billing

import (
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestPaidWhileLineDeleted: a line deleted at the moment its renewal is paid:
// the deletion goes through, and an order that found the line gone says so
// and can be closed.
func TestPaidWhileLineDeleted(t *testing.T) {
	e := newSales(t)
	small := e.pkg("Small", 30, 1, 1000, 0)
	for i := range 60 {
		u := e.line("gone"+strconv.Itoa(i), small, 1, inDays(50))
		o := e.renew(u, CheckoutRequest{PackageID: small})
		var wg sync.WaitGroup
		wg.Go(func() { _, _ = e.s.ConfirmManual(e.ctx, o.ID) })
		wg.Go(func() {
			if _, _, err := e.s.st.DeleteUserRefund(e.ctx, u.ID, 60, nil); err != nil {
				t.Errorf("delete: %v", err)
			}
		})
		wg.Wait()
		done, err := e.s.st.OrderByID(e.ctx, o.ID)
		if err != nil {
			t.Fatal(err)
		}
		if done.Status == "failed" && !strings.HasSuffix(done.Error, "the line was deleted") {
			t.Fatalf("order: %s", done.Error)
		}
	}
	u := e.line("goneafter", small, 1, inDays(50))
	o := e.renew(u, CheckoutRequest{PackageID: small})
	if _, _, err := e.s.st.DeleteUserRefund(e.ctx, u.ID, 60, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.ConfirmManual(e.ctx, o.ID); err == nil {
		t.Error("delivered to a deleted line")
	}
	if err := e.s.CancelManual(e.ctx, o.ID); err != nil {
		t.Error(err)
	}
	if done, _ := e.s.st.OrderByID(e.ctx, o.ID); done.Status != "invalid" {
		t.Errorf("status %s", done.Status)
	}
}
