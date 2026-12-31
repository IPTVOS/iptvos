package adminauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestAccountNotes: the team and the reseller above keep separate notes about
// an account, and each reads only its own, in the list and after a change.
func TestAccountNotes(t *testing.T) {
	ctx, pool, st, s, account := accountEnv(t)
	owner := account("nowner", "owner", nil)
	top := account("ntop", store.RoleReseller, nil)
	mid := account("nmid", store.RoleReseller, &top.ID)
	sub := account("nsub", store.RoleReseller, &mid.ID)
	call := func(h http.HandlerFunc, method string, by *store.Admin, id int64, body string, out any) int {
		t.Helper()
		r := httptest.NewRequest(method, "/x", strings.NewReader(body))
		r.SetPathValue("id", strconv.FormatInt(id, 10))
		w := httptest.NewRecorder()
		h(w, r.WithContext(WithPrincipal(ctx, &Principal{Admin: by, Role: by.Role})))
		if out != nil && w.Code < 300 {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return w.Code
	}
	listed := func(by *store.Admin, id int64) string {
		t.Helper()
		var list []AdminView
		if c := call(s.listAccounts, "GET", by, 0, "", &list); c != 200 {
			t.Fatalf("list: %d", c)
		}
		for _, v := range list {
			if v.ID == id {
				return v.Notes + "|" + v.ParentNotes
			}
		}
		t.Fatalf("%d is not in the list of %s", id, by.Username)
		return ""
	}
	patch := func(by *store.Admin, id int64, body, want string) {
		t.Helper()
		var v AdminView
		if c := call(s.patchAccount, "PATCH", by, id, body, &v); c != 200 || v.Notes+"|"+v.ParentNotes != want {
			t.Errorf("%s %s: %d, %q, want %q", by.Username, body, c, v.Notes+"|"+v.ParentNotes, want)
		}
	}
	patch(owner, sub.ID, `{"notes":"team"}`, "team|")
	patch(mid, sub.ID, `{"company":"X"}`, "|")
	patch(mid, sub.ID, `{"parent_notes":"own"}`, "|own")
	patch(owner, sub.ID, `{"parent_notes":"x"}`, "team|") // not the team's to write
	for _, c := range []struct {
		by   *store.Admin
		want string
	}{{owner, "team|"}, {mid, "|own"}, {top, "|"}} {
		if got := listed(c.by, sub.ID); got != c.want {
			t.Errorf("%s reads %q, want %q", c.by.Username, got, c.want)
		}
	}
	patch(mid, sub.ID, `{"notes":"as before"}`, "|as before") // the field of before 2.0.5
	patch(mid, sub.ID, `{"parent_notes":""}`, "|")
	patch(mid, sub.ID, `{"parent_notes":"again"}`, "|again")

	// under another reseller the note of the one before is not shown
	if _, err := pool.Exec(ctx, `UPDATE admins SET parent_id = $2 WHERE id = $1`, sub.ID, top.ID); err != nil {
		t.Fatal(err)
	}
	if got := listed(top, sub.ID); got != "|" {
		t.Errorf("the new account above reads %q", got)
	}
	if a, err := st.AdminByID(ctx, sub.ID); err != nil || a.Notes != "team" {
		t.Errorf("the team's note: %+v, %v", a, err)
	}
}
