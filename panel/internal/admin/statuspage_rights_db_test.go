package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestIncidentUpdateRights: public updates of an incident the support team
// opened are the support team's; those of the status watch also the servers'.
func TestIncidentUpdateRights(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	incident := func(source string) string {
		var id int64
		if err := h.st.Pool().QueryRow(ctx, `INSERT INTO ticket_incidents (title, message, created_by, source) VALUES ('Picture stops', '', 'ann', $1) RETURNING id`, source).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM ticket_incidents WHERE id = $1`, id) })
		return strconv.FormatInt(id, 10)
	}
	own, watch, quality := incident(""), incident(statusSourcePref+"test"), incident(sourceQuality+":test")
	for _, c := range []struct {
		role, area, id string
		want           int
	}{
		{"staff", "servers", own, http.StatusForbidden},
		{"staff", "servers", watch, http.StatusCreated},
		{"staff", "servers", quality, http.StatusCreated},
		{"staff", "support", own, http.StatusCreated},
		{"staff", "support", watch, http.StatusCreated},
		{"admin", "", own, http.StatusCreated},
	} {
		r := httptest.NewRequest("POST", "/api/admin/status-page/incidents/"+c.id+"/updates", strings.NewReader(`{"text":"We are on it."}`))
		r.SetPathValue("id", c.id)
		perms := map[string]string{"support": "read"} // reading there is not enough
		perms[c.area] = "write"
		a := &store.Admin{Username: "ann", Role: c.role, Permissions: perms}
		w := httptest.NewRecorder()
		h.incidentUpdateAdd(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: c.role, Admin: a})))
		if w.Code != c.want {
			t.Errorf("%s %s on %s: %d %s", c.role, c.area, c.id, w.Code, w.Body)
		}
	}
}
