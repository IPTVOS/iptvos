package admin

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// TestCleanupTools: "Delete test lines" and "Delete lines never used" show
// what they would take before they take it and take nothing else: not a line
// with money behind it, not one that changed since the list was made, not
// without the list or its time, not with days below the tool's minimum, and
// not for an account that may not edit lines. The log names the lines.
// "Restart channels without sound or picture" restarts the running channels
// the servers' meters name, and no other.
func TestCleanupTools(t *testing.T) {
	e := newLineEnv(t)
	owner, res := e.account("cowner", "owner", 0), e.account("cres", store.RoleReseller, 0)
	if _, err := e.st.AdjustCredits(e.ctx, res.ID, store.Grant{Amount: 10}); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	var trialPkg int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled, trial_hours)
		VALUES ($1, 1, 1, 0, true, true, 24) RETURNING id`, "c-trial"+e.sfx).Scan(&trialPkg); err != nil {
		t.Fatal(err)
	}
	var mine []int64
	t.Cleanup(func() {
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM users WHERE id = ANY($1)`, mine)
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM packages WHERE id = $1`, trialPkg)
	})
	// line makes the panel's own line (no reseller); trial: from the test package; paid: a reseller's, charged through the ledger
	line := func(name string, trial, paid bool) int64 {
		t.Helper()
		nu := store.NewUser{Username: name + e.sfx, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1}
		var charge *store.LineCharge
		if trial {
			exp := time.Now().Add(24 * time.Hour)
			nu.IsTrial, nu.PackageID, nu.ExpDate = true, &trialPkg, &exp
		}
		if paid {
			nu.OwnerID, charge = &res.ID, &store.LineCharge{AccountID: res.ID, Credits: 1, Reason: "line_create"}
		}
		u, err := e.st.CreateUser(e.ctx, nu, charge)
		if err != nil {
			t.Fatal(err)
		}
		mine = append(mine, u.ID)
		return u.ID
	}
	test, testPaid, testLate := line("ctest", true, false), line("ctestpaid", true, true), line("ctestlate", true, false)
	unused, unusedLate, paid, fresh := line("cunused", false, false), line("cunusedlate", false, false), line("cpaid", false, true), line("cfresh", false, false)
	exec(`UPDATE users SET created_at = now() - interval '20 days' WHERE id = ANY($1)`, []int64{unused, unusedLate, paid})

	call := func(p *adminauth.Principal, method, key, arg string, out any) int {
		t.Helper()
		path := "/api/admin/tools/" + key
		body := arg
		if method == "GET" {
			path, body = path+"/preview?days="+arg, ""
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.SetPathValue("key", key)
		r = r.WithContext(adminauth.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		if method == "GET" {
			e.h.previewTool(w, r)
		} else {
			e.h.runTool(w, r)
		}
		if w.Code == 200 && out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return w.Code
	}
	boss := &adminauth.Principal{Admin: owner, Role: owner.Role}
	type preview struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
		At time.Time `json:"at"`
	}
	shown := func(key string) ([]int64, time.Time) {
		t.Helper()
		var p preview
		if code := call(boss, "GET", key, "7", &p); code != 200 {
			t.Fatalf("preview of %s: %d", key, code)
		}
		var out []int64
		for _, x := range p.Items {
			if slices.Contains(mine, x.ID) {
				out = append(out, x.ID)
			}
		}
		return out, p.At
	}
	gone := func(id int64) bool { _, err := e.st.UserByID(e.ctx, id); return err != nil }
	body := func(v map[string]any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	var done struct {
		Affected int `json:"affected"`
	}

	// ---- what is refused
	if code := call(boss, "GET", "delete_unused_lines", "3", nil); code != 400 {
		t.Fatalf("never used, 3 days: %d, want 400", code)
	}
	if code := call(boss, "GET", "delete_expired_lines", "0", nil); code != 400 {
		t.Fatalf("expired, 0 days: %d, want 400", code)
	}
	if code := call(boss, "POST", "delete_unused_lines", body(map[string]any{"days": 0, "ids": []int64{unused}}), nil); code != 400 {
		t.Fatalf("a run with 0 days: %d, want 400", code)
	}
	if code := call(boss, "POST", "delete_unused_lines", body(map[string]any{"days": 7}), nil); code != 409 {
		t.Fatalf("a run without the list or its time: %d, want 409", code)
	}
	if code := call(boss, "POST", "delete_test_lines", body(map[string]any{"at": time.Now().Add(-2 * time.Hour)}), nil); code != 409 {
		t.Fatalf("a run after a list of two hours ago: %d, want 409", code)
	}
	// a team member with the Tools page but without the right to edit lines
	staff := e.account("cstaff", "staff", 0)
	staff.Permissions = map[string]string{"settings": "write", "lines": "read"}
	if code := call(&adminauth.Principal{Admin: staff, Role: "staff"}, "POST", "delete_test_lines", body(map[string]any{"ids": []int64{test}}), nil); code != 403 {
		t.Fatalf("a run without the right to edit lines: %d, want 403", code)
	}
	if gone(test) || gone(unused) {
		t.Fatal("a refused run deleted a line")
	}

	// ---- never used: the old lines nobody paid for; the run is held to what was shown,
	// and a line used after the list was made stays
	got, _ := shown("delete_unused_lines")
	if want := []int64{unused, unusedLate}; !slices.Equal(got, want) {
		t.Fatalf("never used, shown: %v, want %v", got, want)
	}
	if err := e.st.MarkLinesUsed(e.ctx, []int64{unusedLate}); err != nil {
		t.Fatal(err)
	}
	if code := call(boss, "POST", "delete_unused_lines", body(map[string]any{"days": 7, "ids": []int64{unused, unusedLate, paid, fresh}}), &done); code != 200 {
		t.Fatalf("never used: %d", code)
	}
	if done.Affected != 1 || !gone(unused) || gone(unusedLate) || gone(paid) || gone(fresh) || gone(test) {
		t.Fatalf("never used: %d deleted; unused gone %v, used meanwhile gone %v, paid gone %v, fresh gone %v",
			done.Affected, gone(unused), gone(unusedLate), gone(paid), gone(fresh))
	}

	// ---- test lines, by the time of the list (as when it is too long to show):
	// a test line made after the list stays, and so does one extended after it
	got, at := shown("delete_test_lines")
	if want := []int64{test, testLate}; !slices.Equal(got, want) {
		t.Fatalf("test lines, shown: %v, want %v", got, want)
	}
	if _, err := e.st.ExtendUser(e.ctx, testLate, 30, nil, nil); err != nil {
		t.Fatal(err)
	}
	testNew := line("ctestnew", true, false)
	if code := call(boss, "POST", "delete_test_lines", body(map[string]any{"at": at}), &done); code != 200 {
		t.Fatalf("test lines: %d", code)
	}
	if !gone(test) || gone(testPaid) || gone(testLate) || gone(testNew) || gone(fresh) {
		t.Fatalf("test lines: test gone %v, paid test gone %v, extended meanwhile gone %v, made after the list gone %v",
			gone(test), gone(testPaid), gone(testLate), gone(testNew))
	}

	// ---- the log names the deleted lines
	var details []byte
	for i := 0; i < 50 && details == nil; i++ { // written in the background
		time.Sleep(100 * time.Millisecond)
		_ = e.pool.QueryRow(e.ctx, `SELECT details FROM audit_log WHERE action = 'tools.lines_deleted' AND target_id = 'delete_unused_lines' AND actor = $1 ORDER BY id DESC LIMIT 1`,
			owner.Username).Scan(&details)
	}
	var entry struct {
		Deleted int `json:"deleted"`
		Lines   []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(details, &entry); err != nil || entry.Deleted != 1 || len(entry.Lines) != 1 || entry.Lines[0].ID != unused || entry.Lines[0].Name != "cunused"+e.sfx {
		t.Fatalf("the log entry: %s (%v)", details, err)
	}

	// channels: a frozen picture, silence, a healthy one and one that is down
	eng := &fakeEngine2{running: true, live: map[int64]streamlink.ChannelLive{}}
	e.h.engine2 = eng
	var chans []int64
	for i, q := range []uplink.ChannelQuality{{Frozen: true}, {Silent: true}, {}, {NoAudio: true}} {
		slug := "cleanup" + e.sfx + strconv.Itoa(i)
		s, err := e.st.CreateStream(e.ctx, store.NewStream{Name: "Title " + slug, Slug: slug, SourceURL: "http://source.example/" + slug, StreamType: "live", Category: "Cleanup test"})
		if err != nil {
			t.Fatal(err)
		}
		chans = append(chans, s.ID)
		eng.live[s.ID] = streamlink.ChannelLive{Online: i != 3, Quality: q}
	}
	t.Cleanup(func() { _, _ = e.pool.Exec(e.ctx, `DELETE FROM streams WHERE id = ANY($1)`, chans) })
	var p preview
	call(boss, "GET", "restart_no_av", "7", &p)
	got = nil
	for _, x := range p.Items {
		if slices.Contains(chans, x.ID) {
			got = append(got, x.ID)
		}
	}
	if !slices.Equal(got, chans[:2]) {
		t.Fatalf("without sound or picture, shown: %v, want %v", got, chans[:2])
	}
	call(boss, "POST", "restart_no_av", body(map[string]any{"ids": chans}), &done)
	if want := []string{"restart " + strconv.FormatInt(chans[0], 10), "restart " + strconv.FormatInt(chans[1], 10)}; done.Affected != 2 || !slices.Equal(eng.calls, want) {
		t.Fatalf("restarted %d: %v, want %v", done.Affected, eng.calls, want)
	}
}
