package billing

import (
	"encoding/json"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// TestOrdersEmitLineEvents: a line bought or renewed in the shop is announced
// to the webhooks as one the team creates or extends.
func TestOrdersEmitLineEvents(t *testing.T) {
	e := newSales(t)
	e.s.SetWebhooks(webhooks.New(e.s.st, e.s.box, e.s.log))
	var hook int64
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO webhooks (url, secret_enc, events, enabled, description)
		VALUES ('https://hooks.example.test/x', 'x', '{line.created,line.extended}', true, '') RETURNING id`).Scan(&hook); err != nil {
		t.Fatal(err)
	}
	pkg := e.pkg("Events", 30, 1, 1000, 0)
	last := func(event string) map[string]any {
		t.Helper()
		var body string
		if err := e.pool.QueryRow(e.ctx, `SELECT body FROM webhook_outbox WHERE webhook_id = $1 AND event = $2 ORDER BY id DESC LIMIT 1`, hook, event).Scan(&body); err != nil {
			t.Fatalf("%s: %v", event, err)
		}
		var ev struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &ev); err != nil {
			t.Fatal(err)
		}
		return ev.Data
	}
	o, err := e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "line", PackageID: pkg}, Pay{Method: "manual"}, "", "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	bought := e.confirm(o)
	if d := last("line.created"); d["order"] != bought.Ref || d["username"] != e.user(*bought.UserID).Username || d["exp_date"] == nil {
		t.Errorf("bought: %v", d)
	}
	renewed := e.confirm(e.renew(e.user(*bought.UserID), CheckoutRequest{PackageID: pkg}))
	if d := last("line.extended"); d["order"] != renewed.Ref || int64(d["id"].(float64)) != *bought.UserID || d["addon_ids"] == nil {
		t.Errorf("renewed: %v", d)
	}
	if n := e.num(`SELECT count(*) FROM webhook_outbox WHERE webhook_id = $1`, hook); n != 2 {
		t.Errorf("%d events, want 2", n)
	}
}
