package store

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"
)

// TestLineTools: what the tools that delete lines may take. In doubt a line
// stays: a test line only while its end is where its trial put it, a line
// "never used" only when the panel has noted its use since it was made; a
// line with money, a billing id or an import behind it never. A test line
// whose end moves beyond its trial becomes a normal line.
func TestLineTools(t *testing.T) {
	ctx, pool, st := figuresDB(t)
	stamp := strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	var made []int64
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE ref LIKE 'linetools-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_import_map WHERE source = 'linetools'`)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, made)
		_, _ = pool.Exec(ctx, `DELETE FROM packages WHERE name LIKE 'linetools-%'`)
	})
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	var trialPkg int
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled, trial_hours)
		VALUES ($1, 1, 1, 0, true, true, 24) RETURNING id`, "linetools-trial-"+stamp).Scan(&trialPkg); err != nil {
		t.Fatal(err)
	}
	res, err := st.CreateAdmin(ctx, NewAdmin{Username: "linetools-res" + stamp, Email: "linetools" + stamp + "@example.com", PasswordHash: "x", Role: RoleReseller, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdjustCredits(ctx, res.ID, Grant{Amount: 10}); err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	now := time.Now()
	n := 0
	// line makes a line; trial: from the trial package, ending in a day
	line := func(trial bool, change func(*NewUser), charge *LineCharge) int64 {
		t.Helper()
		n++
		nu := NewUser{Username: "linetools-" + stamp + "-" + strconv.Itoa(n), PasswordHash: "x", Status: "active", MaxConnections: 1}
		if trial {
			exp := now.Add(day)
			nu.IsTrial, nu.PackageID, nu.ExpDate = true, &trialPkg, &exp
		}
		if change != nil {
			change(&nu)
		}
		u, err := st.CreateUser(ctx, nu, charge)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, u.ID)
		return u.ID
	}
	aged := func(id int64, age time.Duration) int64 {
		t.Helper()
		exec(`UPDATE users SET created_at = now() - make_interval(secs => $2) WHERE id = $1`, id, age.Seconds())
		return id
	}
	isTrial := func(id int64) bool {
		t.Helper()
		u, err := st.UserByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return u.IsTrial
	}
	own := func(ids []int64) []int64 {
		return slices.DeleteFunc(ids, func(id int64) bool { return !slices.Contains(made, id) })
	}
	order := func(id int64, status string) {
		t.Helper()
		n++
		exec(`INSERT INTO orders (ref, kind, status, user_id, description, amount_cents, currency) VALUES ($1, 'line', $2, $3, 'x', 100, 'EUR')`,
			"linetools-"+stamp+"-"+strconv.Itoa(n), status, id)
	}
	imported := func(id int64) {
		t.Helper()
		exec(`INSERT INTO xui_import_map (source, kind, xui_id, local_id) VALUES ('linetools', 'line', $1, $1)`, id)
	}

	// ---- test lines
	test := line(true, nil, nil)
	shorter := line(true, nil, nil) // its end moved to an earlier day: a test line still
	if _, err := st.UpdateUser(ctx, shorter, UserPatch{SetExpDate: true, ExpDate: ptr(now.Add(time.Hour))}); err != nil {
		t.Fatal(err)
	}
	byDays := line(true, nil, nil) // extended by hand, without a package
	if _, err := st.ExtendUser(ctx, byDays, 365, nil, nil); err != nil {
		t.Fatal(err)
	}
	byDate := line(true, nil, nil) // a new end date
	if _, err := st.UpdateUser(ctx, byDate, UserPatch{SetExpDate: true, ExpDate: ptr(now.Add(90 * day))}); err != nil {
		t.Fatal(err)
	}
	forever := line(true, nil, nil) // never expires now
	if _, err := st.UpdateUser(ctx, forever, UserPatch{SetExpDate: true}); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]int64{"extended by days": byDays, "a new end date": byDate, "no end": forever} {
		if isTrial(id) {
			t.Errorf("a test line with %s is still a test line", name)
		}
	}
	if !isTrial(shorter) || !isTrial(test) {
		t.Error("an untouched or shortened test line is no test line any more")
	}
	longAtStart := line(true, func(u *NewUser) { e := now.Add(365 * day); u.ExpDate = &e }, nil) // made with a longer time than its trial
	noPackage := line(true, func(u *NewUser) { u.PackageID = nil }, nil)                         // marked as a test by hand
	billed := line(true, func(u *NewUser) { u.ExternalRef = "svc-" + stamp }, nil)
	ordered := line(true, nil, nil)
	order(ordered, "pending")
	charged := line(true, func(u *NewUser) { u.OwnerID = &res.ID }, &LineCharge{AccountID: res.ID, Credits: 1, Reason: "line_create"})
	watching := line(true, nil, nil)
	exec(`UPDATE users SET active_connections = 1 WHERE id = $1`, watching)
	fromImport := line(true, nil, nil)
	imported(fromImport)

	tests, err := st.ToolLines(ctx, ToolTestLines, time.Now(), 0)
	if want := []int64{test, shorter}; err != nil || !slices.Equal(own(tests), want) {
		t.Fatalf("test lines: %v %v, want %v (extended %d %d %d, long %d, by hand %d, billed %d, ordered %d, charged %d, watching %d, imported %d)",
			own(tests), err, want, byDays, byDate, forever, longAtStart, noPackage, billed, ordered, charged, watching, fromImport)
	}
	// a run that follows a preview takes nothing made after it
	if before, err := st.ToolLines(ctx, ToolTestLines, now.Add(-time.Hour), 0); err != nil || len(own(before)) != 0 {
		t.Fatalf("test lines as of an hour ago: %v %v", own(before), err)
	}

	// ---- expired test lines: the same hole, closed
	expired := line(true, nil, nil)
	exec(`UPDATE users SET exp_date = now() - interval '1 hour', trial_until = now() - interval '1 hour' WHERE id = $1`, expired)
	oldShort := aged(line(true, func(u *NewUser) { u.PackageID = nil }, nil), 30*day) // from before the mark: ended a day after it was made
	exec(`UPDATE users SET exp_date = created_at + interval '1 day' WHERE id = $1`, oldShort)
	oldLong := aged(line(true, func(u *NewUser) { u.PackageID = nil }, nil), 400*day) // from before the mark: a year long
	exec(`UPDATE users SET exp_date = now() - interval '1 day' WHERE id = $1`, oldLong)
	expiredCharged := line(true, func(u *NewUser) { u.OwnerID = &res.ID }, &LineCharge{AccountID: res.ID, Credits: 1, Reason: "line_create"}) // a test that cost credits
	exec(`UPDATE users SET exp_date = now() - interval '1 hour', trial_until = now() - interval '1 hour' WHERE id = $1`, expiredCharged)
	expiredPaid := line(true, nil, nil)
	exec(`UPDATE users SET exp_date = now() - interval '1 hour', trial_until = now() - interval '1 hour' WHERE id = $1`, expiredPaid)
	order(expiredPaid, "paid")
	got, err := st.ToolLines(ctx, ToolExpiredTrials, time.Now(), 0)
	if want := []int64{expired, oldShort, expiredCharged}; err != nil || !slices.Equal(own(got), want) {
		t.Fatalf("expired test lines: %v %v, want %v (a year long %d, paid %d)", own(got), err, want, oldLong, expiredPaid)
	}

	// ---- never used
	unused := aged(line(false, nil, nil), 20*day)
	young := aged(line(false, nil, nil), 5*day)
	before0315 := aged(line(false, nil, nil), 20*day) // here before the panel noted the use
	exec(`UPDATE users SET use_tracked = false WHERE id = $1`, before0315)
	used := aged(line(false, nil, nil), 20*day)
	if err := st.TouchLineIP(ctx, used, "192.0.2.9", "", "", nil); err != nil {
		t.Fatal(err)
	}
	exec(`DELETE FROM line_ips WHERE user_id = $1`, used) // its history ran out: the first use stays
	reported := aged(line(false, nil, nil), 20*day)       // a stream server reported it watching
	if err := st.MarkLinesUsed(ctx, []int64{reported}); err != nil {
		t.Fatal(err)
	}
	code := aged(line(false, func(u *NewUser) { e := now.Add(30 * day); u.ExpDate, u.StartHours = &e, 24 }, nil), 20*day)
	started := aged(line(false, func(u *NewUser) { e := now.Add(30 * day); u.ExpDate, u.StartHours = &e, 24 }, nil), 20*day)
	if l, err := st.StartLines(ctx, []int64{started}); err != nil || len(l) != 1 {
		t.Fatalf("start: %v %v", l, err)
	}
	resLine := aged(line(false, func(u *NewUser) { u.OwnerID = &res.ID }, nil), 20*day)
	resTrial := aged(line(true, func(u *NewUser) { u.OwnerID = &res.ID }, nil), 20*day)
	refLine := aged(line(false, func(u *NewUser) { u.ExternalRef = "svc2-" + stamp }, nil), 20*day)
	ordLine := aged(line(false, nil, nil), 20*day)
	order(ordLine, "expired")
	impLine := aged(line(false, nil, nil), 20*day)
	imported(impLine)
	boxed := aged(line(false, nil, nil), 20*day)
	exec(`INSERT INTO stb_devices (user_id, mac, last_seen_at) VALUES ($1, $2, now())`, boxed, "00:1A:79:"+stamp[:2]+":"+stamp[2:4]+":"+stamp[4:6])

	at := time.Now()
	got, err = st.ToolLines(ctx, ToolUnusedLines, at, 7)
	// the two old test lines of above were never used either; the reseller's untouched test line counts
	if want := []int64{oldShort, oldLong, unused, resTrial}; err != nil || !slices.Equal(own(got), want) {
		t.Fatalf("never used: %v %v, want %v (young %d, before %d, used %d, reported %d, code %d, started %d, reseller's %d, billed %d, ordered %d, imported %d, box %d)",
			own(got), err, want, young, before0315, used, reported, code, started, resLine, refLine, ordLine, impLine, boxed)
	}
	if got, err = st.ToolLines(ctx, ToolUnusedLines, at, 3); err != nil || !slices.Contains(got, young) {
		t.Fatalf("never used, older than 3 days: the 5 days old line is missing: %v", err)
	}

	// ---- the DELETE asks again: a line used since the list was made stays
	if err := st.MarkLinesUsed(ctx, []int64{unused}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteToolLine(ctx, ToolUnusedLines, at, 7, unused); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a line used meanwhile: %v", err)
	}
	if _, err := st.UserByID(ctx, unused); err != nil {
		t.Fatal("a line used meanwhile was deleted")
	}
	if u, err := st.DeleteToolLine(ctx, ToolUnusedLines, at, 7, resTrial); err != nil || u.ID != resTrial {
		t.Fatalf("delete: %v", err)
	}
	if _, err := st.DeleteToolLine(ctx, ToolTestLines, at, 0, byDays); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a line that is no test line any more: %v", err)
	}
	if _, err := st.DeleteToolLine(ctx, ToolTestLines, at, 0, test); err != nil {
		t.Fatalf("delete a test line: %v", err)
	}
	if _, err := st.ToolLines(ctx, "delete_everything", at, 0); !errors.Is(err, ErrNoLineTool) {
		t.Fatalf("an unknown tool: %v", err)
	}
}
