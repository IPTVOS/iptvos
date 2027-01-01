package admin

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLineCountsMean: what the database counts as active, ended and off is
// what auth.CheckAccount decides line by line, for the dashboard, the tools
// and the statistics of the API.
func TestLineCountsMean(t *testing.T) {
	e := newLineEnv(t)
	a, b := e.account("countsa", store.RoleReseller, 0), e.account("countsb", store.RoleReseller, 0)
	was := auth.SuspendedOwner
	auth.SuspendedOwner = func(id int64) bool { return id == b.ID }
	t.Cleanup(func() { auth.SuspendedOwner = was })
	n := 0
	for _, owner := range []any{a.ID, b.ID, nil} {
		for _, status := range []string{"active", "disabled", "banned"} {
			for _, end := range []any{nil, "-40 days", "-1 hour", "2 days", "30 days"} {
				n++
				if _, err := e.pool.Exec(e.ctx, `INSERT INTO users (username, password, status, exp_date, owner_id, is_trial, isp_lock, isp_asn)
					VALUES ('counts' || $1::int || $2, 'x', $3, now() + $4::text::interval, $5, $1 % 2 = 0, $1 % 3 = 0, $1 % 4)`, n, e.sfx, status, end, owner); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, scope := range [][]int64{nil, {a.ID}, {b.ID}, {a.ID, b.ID}, {}} {
		users, err := e.st.ListUsers(e.ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		var want store.LineCounts
		var all, runs, ending, ended, trials, locked []int64
		now := time.Now()
		for i := range users {
			u := &users[i]
			all = append(all, u.ID)
			want.Total++
			if u.IsTrial {
				want.Trial++
			}
			if u.ISPLock && u.ISPASN != 0 {
				locked = append(locked, u.ID)
			}
			switch err := auth.CheckAccount(u); {
			case err == nil:
				want.Active++
				runs = append(runs, u.ID)
				if u.ExpDate != nil && u.ExpDate.Before(now.AddDate(0, 0, 7)) {
					ending = append(ending, u.ID)
				}
			case errors.Is(err, auth.ErrExpired):
				want.Expired++
				if u.ExpDate.Before(now.AddDate(0, 0, -30)) {
					ended = append(ended, u.ID)
				}
				if u.IsTrial {
					trials = append(trials, u.ID)
				}
			default:
				want.Off++
			}
		}
		if got, err := e.st.CountLines(e.ctx, scope, auth.SuspendedOwner); err != nil || got != want {
			t.Errorf("scope %v: %+v %v, want %+v", scope, got, err, want)
		}
		same := func(what string, got, want []int64, err error) {
			t.Helper()
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("scope %v, %s: %v %v, want %v", scope, what, got, err, want)
			}
		}
		ids := func(list []store.LineRef) (out []int64) {
			for _, l := range list {
				out = append(out, l.ID)
			}
			return out
		}
		r, err := e.st.RunningLines(e.ctx, scope, all, auth.SuspendedOwner)
		same("running", ids(r), runs, err)
		r, err = e.st.LinesEnding(e.ctx, scope, now.AddDate(0, 0, 7), auth.SuspendedOwner)
		same("ending", ids(r), ending, err)
		r, err = e.st.LinesOf(e.ctx, scope, all)
		same("in scope", ids(r), all, err)
		if scope == nil {
			got, err := e.st.EndedLines(e.ctx, now.AddDate(0, 0, -30), false)
			same("ended", got, ended, err)
			got, err = e.st.EndedLines(e.ctx, now, true)
			same("ended test lines", got, trials, err)
			got, err = e.st.ISPLockedLines(e.ctx)
			same("locked", got, locked, err)
		}
	}
}
