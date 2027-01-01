package timetable

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var berlin = func() *time.Location {
	z, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return z
}()

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, berlin)
	if err != nil {
		panic(err)
	}
	return t
}

// day lists the airings from from on, as "15:04 A" per line of hours.
func airings(t *testing.T, tab *Table, from time.Time, n int) string {
	t.Helper()
	var out []string
	cur := from
	for range n {
		s, ok := tab.At(cur)
		if !ok || s.End.Sub(s.Start) <= 0 {
			t.Fatalf("no slot at %v: %+v", cur, s)
		}
		cut := ""
		if s.End.Sub(s.Start) < tab.titles[s.Title].Dur {
			cut = "-"
		}
		out = append(out, fmt.Sprintf("%s%c%s", s.Start.In(berlin).Format("Mon15:04"), 'A'+rune(s.Title), cut))
		cur = s.End
	}
	return strings.Join(out, " ")
}

func TestTable(t *testing.T) {
	h := time.Hour
	mon := at("2027-03-01 00:00")
	for name, c := range map[string]struct {
		titles []Title
		from   time.Time
		n      int
		want   string
	}{
		// B (5 h) does not fit before 20:00 and is first in line after it
		"passed over": {[]Title{{Dur: 16 * h}, {Dur: 5 * h}, {Dur: 2 * h}, {Dur: 2 * h, At: "20:00"}}, mon, 8,
			"Mon00:00A Mon16:00C Mon18:00B- Mon20:00D Mon22:00B Tue03:00A Tue19:00C- Tue20:00D"},
		"a short one steps in once": {[]Title{{Dur: 15 * h}, {Dur: 15 * h}, {Dur: h / 6}, {Dur: h, At: "20:00"}}, mon, 7,
			"Mon00:00A Mon15:00C Mon15:10B- Mon20:00D Mon21:00B Tue12:00C Tue12:10A-"},
		"taking turns": {[]Title{{Dur: 23 * h}, {Dur: h, At: "20:00"}, {Dur: h, At: "20:00"}}, mon, 6,
			"Mon00:00A- Mon20:00B Mon21:00A Tue20:00C Tue21:00A Wed20:00B"},
		"a day of its own": {[]Title{{Dur: 23 * h}, {Dur: h, At: "20:00"}, {Dur: h, At: "20:00", Days: 1 << 1}}, mon, 6,
			"Mon00:00A- Mon20:00B Mon21:00A Tue20:00C Tue21:00A Wed20:00B"},
		"one fixed time cuts another": {[]Title{{Dur: h}, {Dur: 3 * h, At: "01:00"}, {Dur: 2 * h, At: "02:00"}}, mon, 4,
			"Mon00:00A Mon01:00B- Mon02:00C Mon04:00A"},
		"too long for any gap": {[]Title{{Dur: 30 * h}, {Dur: h, At: "12:00"}}, mon, 4, "Mon00:00A- Mon12:00B Mon13:00A- Tue12:00B"},
		"only fixed":           {[]Title{{Dur: 10 * h, At: "08:00"}}, mon, 4, "Mon00:00A- Mon08:00A Mon18:00A Tue04:00A-"},
		"over midnight":        {[]Title{{Dur: 2 * h, At: "23:00"}, {Dur: 11 * h}}, mon, 5, "Mon00:00B Mon11:00B Mon22:00B- Mon23:00A Tue01:00B"},
		"from the middle":      {[]Title{{Dur: h}, {Dur: h, At: "20:00"}}, mon.Add(1000*h + 30*time.Minute), 1, "Sun17:00A"},
		// 28 March 2027: 02:00 to 03:00 is not there
		"clocks forward": {[]Title{{Dur: h}, {Dur: h, At: "02:30"}, {Dur: h, At: "06:00"}}, at("2027-03-28 00:00"), 6,
			"Sun00:00A Sun01:00A Sun03:00A- Sun03:30B Sun04:30A Sun05:30A-"},
	} {
		if got := airings(t, New(mon, berlin, c.titles), c.from, c.n); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
	if New(mon, berlin, []Title{{Dur: h}}) != nil || New(mon, berlin, []Title{{At: "10:00"}}) != nil {
		t.Error("a table without a fixed time or a length")
	}
	tab := New(mon, berlin, []Title{{Dur: h}, {Dur: h, At: "20:00"}})
	if _, ok := tab.At(mon.Add(-time.Second)); ok {
		t.Error("before the start")
	}
}

// TestTableLooksBack: the airings are the same whatever was asked before, and
// have no hole between them.
func TestTableLooksBack(t *testing.T) {
	var titles []Title
	for i := range 300 {
		x := Title{Dur: time.Duration(37+i*13%90)*time.Minute + time.Duration(i)*time.Second}
		switch i % 50 {
		case 0:
			x.At = "20:15"
		case 1:
			x.At, x.Days = "20:15", 1<<4|1<<5
		case 2:
			x.At = "06:00"
		}
		titles = append(titles, x)
	}
	epoch := at("2024-02-10 17:23")
	far := epoch.Add(900 * 24 * time.Hour)
	a, b := New(epoch, berlin, titles), New(epoch, berlin, titles)
	begin := time.Now()
	s, _ := a.At(far)
	if d := time.Since(begin); d > 2*time.Second {
		t.Errorf("900 days took %v", d)
	}
	cur := epoch
	for cur.Before(far) {
		x, _ := b.At(cur)
		if !x.Start.Equal(cur) || !x.End.After(cur) {
			t.Fatalf("at %v: %+v", cur, x)
		}
		cur = x.End
	}
	if again, _ := b.At(far); again != s {
		t.Errorf("%+v, %+v", s, again)
	}
	x, _ := a.At(epoch.Add(30 * time.Hour)) // far back
	y, _ := New(epoch, berlin, titles).At(epoch.Add(30 * time.Hour))
	if x != y {
		t.Errorf("looking back: %+v, %+v", x, y)
	}
}

func TestParseAt(t *testing.T) {
	for s, want := range map[string]int{"00:00": 0, "20:15": 1215, "23:59": 1439, "24:00": -1, "7:00": -1, "": -1, "07:60": -1, "07:00 ": -1} {
		got, err := ParseAt(s)
		if (err != nil) != (want < 0) || err == nil && got != want {
			t.Errorf("%q: %d %v", s, got, err)
		}
	}
}

// BenchmarkFar: a channel that has run for two years.
func BenchmarkFar(b *testing.B) {
	for _, d := range []time.Duration{3 * time.Minute, 50 * time.Minute} {
		b.Run(d.String(), func(b *testing.B) {
			titles := make([]Title, 400)
			for i := range titles {
				titles[i].Dur = d + time.Duration(i)*time.Second
			}
			titles[7].At, titles[8].At = "20:15", "06:00"
			epoch := at("2025-01-01 00:00")
			for b.Loop() {
				New(epoch, berlin, titles).At(epoch.Add(730 * 24 * time.Hour))
			}
		})
	}
}
