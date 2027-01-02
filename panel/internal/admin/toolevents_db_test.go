package admin

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// TestToolDeletesSendEvents: a line deleted by a cleanup tool is announced to
// the webhooks like one deleted by hand.
func TestToolDeletesSendEvents(t *testing.T) {
	e := newLineEnv(t)
	e.h.SetWebhooks(webhooks.New(e.st, nil, e.h.log))
	owner, res := e.account("towner", "owner", 0), e.account("tres", store.RoleReseller, 0)
	hook, err := e.st.SaveWebhook(e.ctx, 0, store.Webhook{AccountID: &res.ID, URL: "https://hooks.example.com/x", SecretEnc: "x", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	old, kept := e.line("told", res, e.pkg("t-pkg", 1, 0), 1, 5), e.line("tkept", res, e.pkg("t-pkg2", 1, 0), 1, 5)
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET exp_date = $2 WHERE id = $1`, old, time.Now().AddDate(0, 0, -90)); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/admin/tools/delete_expired_lines", strings.NewReader(`{"ids": [`+strconv.FormatInt(old, 10)+`, `+strconv.FormatInt(kept, 10)+`]}`))
	r.SetPathValue("key", "delete_expired_lines")
	r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: owner, Role: owner.Role}))
	w := httptest.NewRecorder()
	e.h.runTool(w, r)
	if w.Code != 200 {
		t.Fatalf("tool: %d %s", w.Code, w.Body)
	}
	if _, err := e.st.UserByID(e.ctx, kept); err != nil {
		t.Fatal("a running line was deleted")
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM webhook_outbox WHERE webhook_id = $1 AND event = 'line.deleted' AND body LIKE '%told%'`, hook.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("line.deleted sent %d times: %v", n, err)
	}
}
