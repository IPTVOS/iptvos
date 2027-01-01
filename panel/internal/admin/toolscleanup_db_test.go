package admin

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// TestCleanupTools: "Delete test lines" and "Delete lines never used" show
// what they would take before they take it, and spare a line that was paid
// for; "Restart channels without sound or picture" restarts the running
// channels the servers' meters name, and no other.
func TestCleanupTools(t *testing.T) {
	e := newLineEnv(t)
	owner, res := e.account("cowner", "owner", 0), e.account("cres", store.RoleReseller, 0)
	if _, err := e.st.AdjustCredits(e.ctx, res.ID, store.Grant{Amount: 10}); err != nil {
		t.Fatal(err)
	}
	// a line the reseller paid credits for: the charge goes through the ledger
	charged := func(name string) int64 {
		t.Helper()
		u, err := e.st.CreateUser(e.ctx, store.NewUser{Username: name + e.sfx, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1, OwnerID: &res.ID},
			&store.LineCharge{AccountID: res.ID, Credits: 1, Reason: "line_create"})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	pkg := e.pkg("c-pkg", 1, 0)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	test, testPaid, unused, paid, fresh := e.line("ctest", res, pkg, 1, 5), charged("ctestpaid"), e.line("cunused", res, pkg, 1, 5),
		charged("cpaid"), e.line("cfresh", res, pkg, 1, 5)
	mine := []int64{test, testPaid, unused, paid, fresh}
	t.Cleanup(func() { _, _ = e.pool.Exec(e.ctx, `DELETE FROM users WHERE id = ANY($1)`, mine) })
	exec(`UPDATE users SET is_trial = true WHERE id = ANY($1)`, []int64{test, testPaid})
	exec(`UPDATE users SET created_at = now() - interval '20 days' WHERE id = ANY($1)`, []int64{unused, paid})

	call := func(method, key, body string, out any) {
		t.Helper()
		path := "/api/admin/tools/" + key
		if method == "GET" {
			path += "/preview?days=7"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.SetPathValue("key", key)
		r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: owner, Role: owner.Role}))
		w := httptest.NewRecorder()
		if method == "GET" {
			e.h.previewTool(w, r)
		} else {
			e.h.runTool(w, r)
		}
		if w.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, key, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	type preview struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}
	shown := func(key string) []int64 {
		var p preview
		call("GET", key, "", &p)
		var out []int64
		for _, x := range p.Items {
			if slices.Contains(mine, x.ID) {
				out = append(out, x.ID)
			}
		}
		return out
	}
	gone := func(id int64) bool { _, err := e.st.UserByID(e.ctx, id); return err != nil }
	ids := func(list ...int64) string {
		b, _ := json.Marshal(map[string]any{"days": 7, "ids": list})
		return string(b)
	}
	var done struct {
		Affected int `json:"affected"`
	}

	// never used: only the old line nobody paid for; the run is held to what was shown
	if got := shown("delete_unused_lines"); !slices.Equal(got, []int64{unused}) {
		t.Fatalf("never used, shown: %v, want %d", got, unused)
	}
	call("POST", "delete_unused_lines", ids(unused, paid, fresh), &done)
	if done.Affected != 1 || !gone(unused) || gone(paid) || gone(fresh) || gone(test) {
		t.Fatalf("never used: %d deleted; unused gone %v, paid gone %v, fresh gone %v", done.Affected, gone(unused), gone(paid), gone(fresh))
	}
	// test lines: the one without money
	if got := shown("delete_test_lines"); !slices.Equal(got, []int64{test}) {
		t.Fatalf("test lines, shown: %v, want %d", got, test)
	}
	call("POST", "delete_test_lines", ids(test, testPaid, fresh), &done)
	if done.Affected != 1 || !gone(test) || gone(testPaid) || gone(fresh) {
		t.Fatalf("test lines: %d deleted; test gone %v, paid test gone %v, fresh gone %v", done.Affected, gone(test), gone(testPaid), gone(fresh))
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
	call("GET", "restart_no_av", "", &p)
	var got []int64
	for _, x := range p.Items {
		if slices.Contains(chans, x.ID) {
			got = append(got, x.ID)
		}
	}
	if !slices.Equal(got, chans[:2]) {
		t.Fatalf("without sound or picture, shown: %v, want %v", got, chans[:2])
	}
	call("POST", "restart_no_av", ids(chans...), &done)
	if want := []string{"restart " + strconv.FormatInt(chans[0], 10), "restart " + strconv.FormatInt(chans[1], 10)}; done.Affected != 2 || !slices.Equal(eng.calls, want) {
		t.Fatalf("restarted %d: %v, want %v", done.Affected, eng.calls, want)
	}
}
