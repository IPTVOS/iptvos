package admin

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLineCodes: activation codes are paid for when they are made, all or
// none; their time starts once, when they are first played; until then they
// are in no list of what ends soon and an extension adds to their time.
func TestLineCodes(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("codes", store.RoleReseller, 10)
	pkg := e.pkg("codes-pkg", 2, 3)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET duration_days = 30 WHERE id = $1`, pkg); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		Codes []lineCode `json:"codes"`
		Days  int        `json:"days"`
	}
	body := func(n int, more string) string {
		return fmt.Sprintf(`{"package_id":%d,"count":%d,"prefix":"tv-","valid_days":5,"notes":" spring "%s}`, pkg, n, more)
	}
	// four cost 12 of the 10 credits: nothing is made, nothing charged
	if c := e.call(e.h.createLineCodes, res, "POST", 0, body(4, ""), nil); c < 400 || e.credits(res) != credit.Whole(10) {
		t.Fatalf("too few credits: %d, %s left", c, e.credits(res))
	}
	var lines int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM users WHERE owner_id = $1`, res.ID).Scan(&lines); err != nil || lines != 0 {
		t.Fatalf("%d lines left behind: %v", lines, err)
	}
	for _, bad := range []string{
		fmt.Sprintf(`{"package_id":%d,"count":0}`, pkg), fmt.Sprintf(`{"package_id":%d,"count":201}`, pkg), `{"count":1}`,
		fmt.Sprintf(`{"package_id":%d,"count":1,"prefix":"-tv"}`, pkg), fmt.Sprintf(`{"package_id":%d,"count":1,"valid_days":2000}`, pkg),
		fmt.Sprintf(`{"package_id":%d,"count":1,"owner_id":1}`, pkg),
	} {
		if c := e.call(e.h.createLineCodes, res, "POST", 0, bad, nil); c < 400 || c >= 500 {
			t.Errorf("%s: %d", bad, c)
		}
	}
	var a answer
	if c := e.call(e.h.createLineCodes, res, "POST", 0, body(3, ""), &a); c != 201 || len(a.Codes) != 3 || a.Days != 30 {
		t.Fatalf("made: %d %+v", c, a)
	}
	if got := e.credits(res); got != credit.Whole(1) {
		t.Fatalf("credits left: %s", got)
	}
	svc := auth.NewService(e.st, e.c)
	for _, l := range a.Codes {
		if !strings.HasPrefix(l.Username, "tv-") || l.Username == l.Password || len(l.Password) != 8 {
			t.Errorf("code %+v", l)
		}
		if u, err := svc.Authenticate(e.ctx, l.Username, l.Password); err != nil || u.StartHours == nil || *u.StartHours != 720 || u.MaxConnections != 2 || u.Notes != "spring" {
			t.Fatalf("signs in: %+v, %v", u, err)
		}
	}
	first, second := a.Codes[0].ID, a.Codes[1].ID
	own := []int64{res.ID}
	due := func() (page, ending, mail, unused int) {
		t.Helper()
		_, _, n, err := e.st.LinePage(e.ctx, store.LineQuery{Owners: own, State: "due", Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		end, err := e.st.LinesEnding(e.ctx, own, time.Now().AddDate(0, 0, 7), nil)
		if err != nil {
			t.Fatal(err)
		}
		exp, err := e.st.ExpiringLines(e.ctx, 7*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range exp {
			if u.OwnerID != nil && *u.OwnerID == res.ID {
				mail++
			}
		}
		return n.Due, len(end), mail, n.Unused
	}
	if p, l, m, u := due(); p+l+m != 0 || u != 3 {
		t.Errorf("unused codes: %d due, %d ending, %d mailed, %d unused", p, l, m, u)
	}
	r := httptest.NewRequest("GET", "/api/admin/lines?state=unused", nil)
	r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: res, Role: res.Role}))
	if q, ok := lineQuery(r, own); !ok {
		t.Error("the list knows no unused codes")
	} else if _, total, _, err := e.st.LinePage(e.ctx, q); err != nil || total != 3 {
		t.Errorf("the list of unused codes: %d, %v", total, err)
	}
	// extended before its first use: more time, no end yet
	var v lineView
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET credits = $2 WHERE id = $1`, res.ID, int64(credit.Whole(10))); err != nil {
		t.Fatal(err)
	}
	if c := e.call(e.h.extendLine, res, "POST", second, fmt.Sprintf(`{"package_id":%d}`, pkg), &v); c != 200 || v.StartHours == nil || *v.StartHours != 1440 {
		t.Fatalf("extended: %d %+v", c, v)
	}
	if got := e.credits(res); got != credit.Whole(7) {
		t.Errorf("an extension costs the package's price: %s left", got)
	}
	// played
	got, err := e.st.StartLines(e.ctx, []int64{first})
	if err != nil || len(got) != 1 || got[0].StartHours != nil {
		t.Fatalf("started: %+v, %v", got, err)
	}
	if d := time.Until(*got[0].ExpDate); d < 719*time.Hour || d > 721*time.Hour {
		t.Errorf("runs for %s", d)
	}
	if again, err := e.st.StartLines(e.ctx, []int64{first}); err != nil || len(again) != 0 {
		t.Errorf("started twice: %+v, %v", again, err)
	}
	if _, _, _, u := due(); u != 2 {
		t.Errorf("%d unused after one was played", u)
	}
	// too late
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET exp_date = now() - interval '1 minute' WHERE id = $1`, second); err != nil {
		t.Fatal(err)
	}
	if late, err := e.st.StartLines(e.ctx, []int64{second}); err != nil || len(late) != 0 {
		t.Errorf("started after its last day: %+v, %v", late, err)
	}
	// a date set by hand: an ordinary line from now on
	staff := e.account("codestaff", "owner", 0)
	third := a.Codes[2].ID
	if c := e.call(e.h.updateLine, staff, "PATCH", third, `{"notes":"x"}`, &v); c != 200 || v.StartHours == nil {
		t.Errorf("a note changes the time: %d %+v", c, v)
	}
	v = lineView{}
	if c := e.call(e.h.updateLine, staff, "PATCH", third, `{"exp_date":"2099-01-01T00:00:00Z"}`, &v); c != 200 || v.StartHours != nil {
		t.Errorf("date set by hand: %d %+v", c, v)
	}
}

// TestLineCodesOnPlan: codes count towards the lines of an unlimited plan and
// cost nothing on it.
func TestLineCodesOnPlan(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("codeplan", store.RoleReseller, 5)
	pkg := e.pkg("codeplan-pkg", 1, 3)
	svc := plans.New(e.st, e.set, nil)
	e.h.SetPlans(svc)
	up, err := e.st.SaveUnlimitedPlan(e.ctx, 0, store.UnlimitedPlan{Name: "C" + e.sfx, MaxLines: 2, MonthlyCredits: credit.Whole(1), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(e.ctx, res.ID, up.ID, false, nil); err != nil {
		t.Fatal(err)
	}
	before := e.credits(res)
	for _, c := range []struct{ n, want int }{{3, 409}, {2, 201}, {1, 409}} {
		if got := e.call(e.h.createLineCodes, res, "POST", 0, fmt.Sprintf(`{"package_id":%d,"count":%d}`, pkg, c.n), nil); got != c.want {
			t.Errorf("%d codes on a plan for 2: %d, want %d", c.n, got, c.want)
		}
	}
	if got := e.credits(res); got != before {
		t.Errorf("charged on a plan: %s, was %s", got, before)
	}
}

// TestLineCodesAtOnce: calls at the same time do not pass the plan's limit together.
func TestLineCodesAtOnce(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("codeonce", store.RoleReseller, 5)
	pkg := e.pkg("codeonce-pkg", 1, 3)
	svc := plans.New(e.st, e.set, nil)
	e.h.SetPlans(svc)
	up, err := e.st.SaveUnlimitedPlan(e.ctx, 0, store.UnlimitedPlan{Name: "O" + e.sfx, MaxLines: 5, MonthlyCredits: credit.Whole(1), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(e.ctx, res.ID, up.ID, false, nil); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var made atomic.Int32
	for range 4 {
		wg.Go(func() {
			if e.call(e.h.createLineCodes, res, "POST", 0, fmt.Sprintf(`{"package_id":%d,"count":3}`, pkg), nil) == 201 {
				made.Add(1)
			}
		})
	}
	wg.Wait()
	if ap, err := e.st.PlanFor(e.ctx, res.ID); err != nil || ap.LinesActive != 3 || made.Load() != 1 {
		t.Errorf("%d calls passed, %+v, %v", made.Load(), ap, err)
	}
}

// TestLineCodeRenewal: the difference to a bigger package is for the code's
// whole time as long as nobody played it, whenever the order was priced; more
// time before the payment makes it another line; played later, the days before
// do not count.
func TestLineCodeRenewal(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("coderenew", store.RoleReseller, 100)
	small, big := e.pkg("coderenew-s", 1, 3), e.pkg("coderenew-b", 2, 9)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET duration_days = 30 WHERE id = ANY($1)`, []int{small, big}); err != nil {
		t.Fatal(err)
	}
	var a struct {
		Codes []lineCode `json:"codes"`
	}
	if c := e.call(e.h.createLineCodes, res, "POST", 0, fmt.Sprintf(`{"package_id":%d,"count":1}`, small), &a); c != 201 {
		t.Fatal(c)
	}
	id := a.Codes[0].ID
	due := func(at time.Time) store.RenewalDue {
		t.Helper()
		d, err := e.st.RenewalDue(e.ctx, id, store.RenewalWith{PackageID: &big}, store.RenewalPricing{Seller: &res.ID, CreditsOnly: true}, at)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	ago := time.Now().AddDate(0, 0, -20)
	first := due(time.Now())
	if first.Credits != credit.Whole(6) {
		t.Errorf("30 days at 9 instead of 3: %s", first.Credits)
	}
	if d := due(ago); d.Credits != first.Credits || d.State != first.State {
		t.Errorf("priced 20 days ago: %+v, now %+v", d, first)
	}
	if c := e.call(e.h.extendLine, res, "POST", id, fmt.Sprintf(`{"package_id":%d}`, small), nil); c != 200 {
		t.Fatal(c)
	}
	if d := due(time.Now()); d.State == first.State || d.Credits != credit.Whole(12) {
		t.Errorf("after an extension: %+v", d)
	}
	if got, err := e.st.StartLines(e.ctx, []int64{id}); err != nil || len(got) != 1 || got[0].StartedAt == nil {
		t.Fatalf("started: %+v, %v", got, err)
	}
	if d := due(ago); d.Credits != credit.Whole(12) {
		t.Errorf("played after the order of 20 days ago: %s", d.Credits)
	}
}
