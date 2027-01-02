package store

import (
	"testing"
	"time"
)

// TestAddonDays: every day that has begun counts, in spans of 24 hours: the
// calendar, its months of different length, a leap day and the time zone of
// the server change nothing.
func TestAddonDays(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	at := func(loc *time.Location, y int, m time.Month, d, h, min int) time.Time {
		return time.Date(y, m, d, h, min, 0, 0, loc)
	}
	for _, c := range []struct {
		name     string
		now, exp time.Time
		want     int
	}{
		{"one hour left", at(time.UTC, 2027, 3, 10, 12, 0), at(time.UTC, 2027, 3, 10, 13, 0), 1},
		{"one second left", at(time.UTC, 2027, 3, 10, 12, 0), at(time.UTC, 2027, 3, 10, 12, 0).Add(time.Second), 1},
		{"exactly one day", at(time.UTC, 2027, 3, 10, 12, 0), at(time.UTC, 2027, 3, 11, 12, 0), 1},
		{"one day and a minute", at(time.UTC, 2027, 3, 10, 12, 0), at(time.UTC, 2027, 3, 11, 12, 1), 2},
		{"over", at(time.UTC, 2027, 3, 10, 12, 0), at(time.UTC, 2027, 3, 10, 12, 0), 0},
		{"past", at(time.UTC, 2027, 3, 10, 12, 0), at(time.UTC, 2027, 3, 9, 12, 0), 0},
		{"January: 31 days", at(time.UTC, 2027, 1, 1, 0, 0), at(time.UTC, 2027, 2, 1, 0, 0), 31},
		{"February: 28 days", at(time.UTC, 2027, 2, 1, 0, 0), at(time.UTC, 2027, 3, 1, 0, 0), 28},
		{"February of a leap year: 29 days", at(time.UTC, 2028, 2, 1, 0, 0), at(time.UTC, 2028, 3, 1, 0, 0), 29},
		{"over a leap day", at(time.UTC, 2028, 2, 28, 12, 0), at(time.UTC, 2028, 3, 1, 12, 0), 2},
		{"April: 30 days", at(time.UTC, 2027, 4, 1, 0, 0), at(time.UTC, 2027, 5, 1, 0, 0), 30},
		{"a year", at(time.UTC, 2027, 1, 1, 0, 0), at(time.UTC, 2028, 1, 1, 0, 0), 365},
		{"a leap year", at(time.UTC, 2028, 1, 1, 0, 0), at(time.UTC, 2029, 1, 1, 0, 0), 366},
		// the same two moments, told in other time zones
		{"zones: Berlin and Tokyo", at(berlin, 2027, 3, 10, 13, 0), at(tokyo, 2027, 3, 12, 21, 0), 2},
		{"zones: the same in UTC", at(time.UTC, 2027, 3, 10, 12, 0), at(time.UTC, 2027, 3, 12, 12, 0), 2},
		// the night the clocks go forward has 23 hours: two calendar days, 47 hours
		{"summer time begins", at(berlin, 2027, 3, 27, 12, 0), at(berlin, 2027, 3, 29, 12, 0), 2},
		// the night they go back has 25: two calendar days, 49 hours, a third day has begun
		{"summer time ends", at(berlin, 2027, 10, 30, 12, 0), at(berlin, 2027, 11, 1, 12, 0), 3},
	} {
		if got := AddonDays(c.exp.Sub(c.now)); got != c.want {
			t.Errorf("%s: %d days, want %d", c.name, got, c.want)
		}
	}
}

// TestAddonPrice: the price for a month times the days over 30, rounded up
// to the next tenth of a credit or cent; never negative, never more than the
// days are worth.
func TestAddonPrice(t *testing.T) {
	for _, c := range []struct {
		name    string
		monthly int64
		days    int
		want    int64
	}{
		{"a month", 100, 30, 100},
		{"half a month", 100, 15, 50},
		{"one day of 10 credits", 100, 1, 4}, // 3.33 tenths → 0.4 credit
		{"one day of 0.1 credit", 1, 1, 1},   // the least: 0.1
		{"29 days of 0.1 credit", 1, 29, 1},  //
		{"31 days of 0.1 credit", 1, 31, 2},  // a day more than a month
		{"31 days", 100, 31, 104},            // 103.33
		{"28 days", 100, 28, 94},             // 93.33
		{"a year of days", 100, 365, 1217},   // 1216.67
		{"7 days of 9.99", 999, 7, 234},      // 233.1 cents → 2.34
		{"no days", 100, 0, 0},               //
		{"negative days", 100, -3, 0},        //
		{"free", 0, 30, 0},                   //
		{"a negative price", -50, 30, 0},     //
		{"the largest price for ten years", 1e7, 3660, 1_220_000_000},
	} {
		if got := AddonPrice(c.monthly, c.days); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// more days never cost less, and a day never costs more than a month's thirtieth rounded up
	for _, monthly := range []int64{1, 7, 25, 100, 999} {
		last := int64(0)
		for days := 1; days <= 400; days++ {
			got := AddonPrice(monthly, days)
			if got < last || got*30 < monthly*int64(days) || (got-1)*30 >= monthly*int64(days) {
				t.Fatalf("monthly %d, %d days: %d (before %d)", monthly, days, got, last)
			}
			last = got
		}
	}
}

// TestAddonTermDays: a renewal of whole months is 30 days a month – a month,
// a quarter and a year cost 1, 3 and 12 times the price –, any other term its days.
func TestAddonTermDays(t *testing.T) {
	for _, c := range []struct{ days, months, want int }{
		{30, 0, 30}, {28, 0, 30}, {31, 0, 30}, // a package of a month, however it is written
		{90, 0, 90}, {180, 0, 180}, {365, 0, 360}, {360, 0, 360}, {366, 0, 360}, {730, 0, 720},
		{7, 0, 7}, {1, 0, 1}, {45, 0, 45}, {100, 0, 100},
		// the shop sells calendar months: February's 28 days are a month too
		{28, 1, 30}, {31, 1, 30}, {92, 3, 90}, {365, 12, 360}, {731, 24, 720},
	} {
		if got := AddonTermDays(c.days, c.months); got != c.want {
			t.Errorf("%d days, %d months: %d, want %d", c.days, c.months, got, c.want)
		}
	}
	if got := AddonPrice(50, AddonTermDays(365, 0)); got != 600 {
		t.Errorf("a year of 5 credits a month: %d tenths, want 600", got)
	}
}

// TestAddonBlock: which lines take an add-on.
func TestAddonBlock(t *testing.T) {
	now := time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC)
	pkg, hours := 3, 720
	later, before := now.Add(time.Hour), now.Add(-time.Hour)
	ok := User{Kind: "line", Status: "active", PackageID: &pkg, ExpDate: &later}
	with := func(f func(*User)) *User { u := ok; f(&u); return &u }
	for _, c := range []struct {
		name string
		u    *User
		own  bool
		want string
	}{
		{"a running line with a package", &ok, true, ""},
		{"a MAG line", with(func(u *User) { u.Kind = "mag" }), true, ""},
		{"a restream line", with(func(u *User) { u.Kind = "restream" }), true, AddonRestream},
		{"no package", with(func(u *User) { u.PackageID = nil }), true, AddonNoPackage},
		{"a test line", with(func(u *User) { u.IsTrial = true }), true, AddonTrial},
		{"switched off", with(func(u *User) { u.Status = "disabled" }), true, AddonOff},
		{"banned", with(func(u *User) { u.Status = "banned" }), true, AddonOff},
		{"starts with the first use", with(func(u *User) { u.StartHours = &hours }), true, AddonNotStarted},
		{"no end", with(func(u *User) { u.ExpDate = nil }), true, AddonNoEnd},
		{"expired", with(func(u *User) { u.ExpDate = &before }), true, AddonExpired},
		{"ends this moment", with(func(u *User) { u.ExpDate = &now }), true, AddonExpired},
		{"every channel", &ok, false, AddonAllChannels},
	} {
		if got := AddonBlock(c.u, c.own, now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
