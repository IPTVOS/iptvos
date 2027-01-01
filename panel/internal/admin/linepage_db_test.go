package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLinePages: the pages of the list hold what the whole list holds, filter
// by filter, and show each line the same way.
func TestLinePages(t *testing.T) {
	e := newLineEnv(t)
	if _, err := e.pool.Exec(e.ctx, `TRUNCATE users, customers CASCADE`); err != nil {
		t.Fatal(err)
	}
	a, b := e.account("pagea", store.RoleReseller, 0), e.account("pageb", store.RoleReseller, 0)
	boss := e.account("pageboss", "owner", 0)
	was := auth.SuspendedOwner
	auth.SuspendedOwner = func(id int64) bool { return id == b.ID }
	t.Cleanup(func() { auth.SuspendedOwner = was })
	n := 0
	for _, owner := range []any{a.ID, b.ID, nil} {
		for _, status := range []string{"active", "disabled", "banned"} {
			for _, end := range []any{nil, "-40 days", "-1 hour", "2 days", "30 days"} {
				n++
				if _, err := e.pool.Exec(e.ctx, `INSERT INTO users (username, password, status, exp_date, owner_id, is_trial, kind, notes, admin_notes)
					VALUES ('Page' || $1::int, 'x', $2, now() + $3::text::interval, $4, $1 % 5 = 0, CASE WHEN $1 % 3 = 0 THEN 'mag' ELSE 'line' END,
						CASE WHEN $1 = 7 THEN '50%_Note' ELSE '' END, CASE WHEN $1 = 8 THEN 'team only' ELSE '' END)`, n, status, end, owner); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, q := range []string{
		`INSERT INTO customers (email, name, password_hash, lang) VALUES ('page@example.com', '', 'x', 'en')`,
		`UPDATE users SET customer_id = (SELECT id FROM customers) WHERE username = 'Page31'`,
		`INSERT INTO stb_devices (user_id, mac) SELECT id, '00:1A:79:00:00:0' || (row_number() OVER (ORDER BY id))::text FROM users WHERE username IN ('Page3', 'Page6')`,
	} {
		if _, err := e.pool.Exec(e.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	type line = lineView
	type answer struct {
		Items  []line
		Page   int
		Total  int
		Counts store.LinePageCounts
	}
	get := func(who *store.Admin, fn http.HandlerFunc, query string, want int, out any) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/admin/lines"+query, nil)
		w := httptest.NewRecorder()
		fn(w, r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: who, Role: who.Role})))
		if w.Code != want {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	now := time.Now()
	state := func(l line) string {
		u := store.User{Status: l.Status, ExpDate: l.ExpDate, OwnerID: l.OwnerID, MaxConnections: 1}
		switch err := auth.CheckAccount(&u); {
		case err == nil:
			return "active"
		case errors.Is(err, auth.ErrExpired):
			return "expired"
		}
		return "disabled"
	}
	due := func(l line) bool {
		return !l.IsTrial && l.ExpDate != nil && state(l) != "disabled" && l.ExpDate.Sub(now).Abs() < 7*24*time.Hour
	}
	for _, who := range []*store.Admin{boss, a, b} {
		var whole []line
		get(who, e.h.listLines, "", 200, &whole)
		byID := map[int64]line{}
		for _, l := range whole {
			byID[l.ID] = l
		}
		for _, f := range []struct {
			query string
			keep  func(line) bool
		}{
			{"", func(line) bool { return true }},
			{"&state=due", due},
			{"&state=active", func(l line) bool { return state(l) == "active" }},
			{"&state=expired", func(l line) bool { return state(l) == "expired" }},
			{"&state=disabled", func(l line) bool { return state(l) == "disabled" }},
			{"&type=mag", func(l line) bool { return l.Kind == "mag" }},
			{"&type=line&state=active", func(l line) bool { return l.Kind != "mag" && state(l) == "active" }},
			{"&owner=none", func(l line) bool { return l.OwnerID == nil }},
			{fmt.Sprintf("&owner=%d&type=mag&state=expired", a.ID), func(l line) bool {
				return l.OwnerID != nil && *l.OwnerID == a.ID && l.Kind == "mag" && state(l) == "expired"
			}},
			{"&q=PAGE1", func(l line) bool { return strings.HasPrefix(l.Username, "Page1") }},
			{"&q=0%25_note", func(l line) bool { return l.Notes != "" }},
			{"&q=TEAM", func(l line) bool { return l.AdminNotes != nil && *l.AdminNotes != "" }},
			{"&q=00:1a:79", func(l line) bool { return len(l.MACs) > 0 }},
			{"&q=page@ex", func(l line) bool { return l.CustomerEmail != "" }},
			{"&q=nothing", func(line) bool { return false }},
		} {
			var want, got []int64
			for _, l := range whole {
				if f.keep(l) {
					want = append(want, l.ID)
				}
			}
			for page := 1; page <= 20; page++ {
				var x answer
				get(who, e.h.listLines, fmt.Sprintf("?page=%d&per_page=7&sort=expires&dir=desc%s", page, f.query), 200, &x)
				if x.Total != len(want) {
					t.Fatalf("%s %s: total %d, want %d", who.Username, f.query, x.Total, len(want))
				}
				if x.Page < page || x.Total == 0 {
					break
				}
				for _, l := range x.Items {
					got = append(got, l.ID)
					one, _ := json.Marshal(l)
					other, _ := json.Marshal(byID[l.ID])
					if string(one) != string(other) {
						t.Errorf("%s: shown as\n%s\nin the whole list as\n%s", l.Username, one, other)
					}
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s %s: %v, want %v", who.Username, f.query, got, want)
			}
			var all struct{ IDs []int64 }
			get(who, e.h.lineIDs, "/ids?"+strings.TrimPrefix(f.query, "&"), 200, &all)
			if !slices.Equal(all.IDs, want) && len(all.IDs)+len(want) > 0 {
				t.Errorf("%s %s: ids %v, want %v", who.Username, f.query, all.IDs, want)
			}
		}
		var want store.LinePageCounts
		for _, l := range whole {
			want.All++
			if due(l) {
				want.Due++
			}
			switch state(l) {
			case "active":
				want.Active++
			case "expired":
				want.Expired++
			default:
				want.Disabled++
			}
			if l.Kind == "mag" {
				want.MAG++
			} else {
				want.Line++
			}
		}
		var x answer
		get(who, e.h.listLines, "?page=1&q=nothing", 200, &x)
		if x.Counts != want {
			t.Errorf("%s: counts %+v, want %+v", who.Username, x.Counts, want)
		}
	}
	// every column sorts, in both directions, without losing a line
	for _, by := range []string{"username", "status", "expires", "conns", "owner", "unknown"} {
		for _, dir := range []string{"asc", "desc"} {
			var x answer
			get(boss, e.h.listLines, "?page=1&per_page=200&sort="+by+"&dir="+dir, 200, &x)
			if len(x.Items) != n {
				t.Errorf("%s %s: %d lines, want %d", by, dir, len(x.Items), n)
			}
		}
	}
	busy := e.line("pagebusy", a, e.pkg("page", 1, 1), 1, 30)
	list, _, _, err := e.st.LinePage(e.ctx, store.LineQuery{Sort: "conns", Desc: true, Limit: 1, Active: map[int64]int{busy: 2}})
	if err != nil || len(list) != 1 || list[0].ID != busy {
		t.Errorf("the busiest line: %v %v", list, err)
	}
	for _, bad := range []string{"&state=x", "&type=x", "&owner=x", "&owner=-1"} {
		get(boss, e.h.listLines, "?page=1"+bad, 400, nil)
	}
}
