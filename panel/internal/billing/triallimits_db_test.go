package billing

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// TestShopTrialLimits: a free trial of a reseller's storefront counts towards
// the reseller's test lines per day and those running at the same time, and
// is not offered when it may make none. The team's storefronts have no limit.
func TestShopTrialLimits(t *testing.T) {
	e := newSales(t)
	trial := e.pkg("Test", 1, 1, 0, 0)
	e.exec(`UPDATE packages SET is_trial = true WHERE id = $1`, trial)
	seller := e.reseller()
	limits := func(day, active int) {
		e.exec(`UPDATE admins SET rights_override = jsonb_build_object('trials_per_day', $2::int, 'trials_max_active', $3::int) WHERE id = $1`, seller, day, active)
	}
	n := 0
	try := func(f *store.Storefront) error {
		t.Helper()
		n++
		c, err := e.s.st.CreateCustomer(e.ctx, fmt.Sprintf("trial%d@example.test", n), "", "x", "en", true, "")
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.s.Trial(storefront.With(e.ctx, f), c, "line", "", fmt.Sprintf("198.51.100.%d", n), 0)
		if err != nil && e.num(`SELECT count(*) FROM customers WHERE id = $1 AND trial_at IS NOT NULL`, c.ID) != 0 {
			t.Error("a refused trial is used up for the customer")
		}
		return err
	}
	front := externalFront()
	front.OwnerID, front.TrialPackageIDs = &seller, []int{trial}

	limits(2, 0)
	for range 2 {
		if err := try(front); err != nil {
			t.Fatal(err)
		}
	}
	if err := try(front); !errors.Is(err, ErrTrialsFull) {
		t.Errorf("a third trial of the day: %v", err)
	}
	limits(10, 2)
	if err := try(front); !errors.Is(err, ErrTrialsFull) {
		t.Errorf("a third trial at the same time: %v", err)
	}
	// six people at the same moment, one place left
	limits(10, 3)
	people := make([]*store.Customer, 6)
	for i := range people {
		c, err := e.s.st.CreateCustomer(e.ctx, fmt.Sprintf("crowd%d@example.test", i), "", "x", "en", true, "")
		if err != nil {
			t.Fatal(err)
		}
		people[i] = c
	}
	var wg sync.WaitGroup
	var got atomic.Int32
	for i, c := range people {
		wg.Go(func() {
			if _, err := e.s.Trial(storefront.With(e.ctx, front), c, "line", "", fmt.Sprintf("203.0.113.%d", i), 0); err == nil {
				got.Add(1)
			} else if !errors.Is(err, ErrTrialsFull) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got.Load() != 1 {
		t.Errorf("%d trials for one place", got.Load())
	}
	limits(10, 0)
	if err := try(front); err != nil {
		t.Errorf("within the limits: %v", err)
	}
	limits(0, 0)
	if e.s.OfferIn(e.ctx, front).Trial || len(e.s.TrialPackages(e.ctx, front)) != 0 {
		t.Error("offered by a reseller without test lines")
	}
	if err := try(front); !errors.Is(err, ErrNotOffered) {
		t.Errorf("no test lines: %v", err)
	}
	team := externalFront()
	team.TrialPackageIDs = []int{trial}
	for range 7 { // more than the default of 5
		if err := try(team); err != nil {
			t.Fatalf("the team's storefront: %v", err)
		}
	}
}

// TestRemindTestLines: test lines are reminded from the set length on, and
// once half of their time is over.
func TestRemindTestLines(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Any", 1, 1, 0, 0)
	add := func(name string, trial bool, runs, over string) {
		u := e.line(name, pkg, 1, inDays(1))
		e.exec(`UPDATE users SET is_trial = $2, created_at = now() - $4::interval, exp_date = now() - $4::interval + $3::interval - interval '1 second' WHERE id = $1`, u.ID, trial, runs, over)
	}
	add("paying", false, "30 days", "29 days")
	add("t6", true, "6 hours", "5 hours")
	add("t24", true, "24 hours", "13 hours")
	add("t24new", true, "24 hours", "1 hour")
	add("t72", true, "72 hours", "50 hours")
	for hours, want := range map[int][]string{
		24: {"paying", "t24", "t72"}, 48: {"paying", "t72"}, 0: {"paying", "t24", "t6", "t72"}, -1: {"paying"},
	} {
		list, err := e.s.st.LinesToRemind(e.ctx, []int{3}, hours)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range list {
			got = append(got, l.Username)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("from %d hours: %v, want %v", hours, got, want)
		}
	}
	// the setting is kept, and one that does not send it changes nothing
	h := 48
	if _, err := e.s.SaveSetup(e.ctx, SetupInput{ReminderDays: 3, ReminderTrialHours: &h}); err != nil {
		t.Fatal(err)
	}
	if set, err := e.s.SaveSetup(e.ctx, SetupInput{ReminderDays: 3}); err != nil || set.ReminderTrialHours != 48 {
		t.Errorf("setup: %+v, %v", set, err)
	}
	e.exec(`UPDATE billing_config SET reminder_trial_hours = 24 WHERE id = 1`)
}
