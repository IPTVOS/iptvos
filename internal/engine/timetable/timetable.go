// Package timetable works out what a 24/7 channel with fixed times plays
// when. The stream server that plays it and the panel that makes its guide use
// the same table from the same start, so they cannot differ.
//
// Titles with a fixed time start then, every day or on some days of the week;
// titles that share a time take turns, one each time. The others fill the time
// between in the order of the list: the first one that ends before the next
// fixed time plays, one passed over is first in line afterwards. When none
// fits that did not step in already since the last fixed time, the first in
// line is cut off, and plays from its start later.
package timetable

import (
	"container/list"
	"fmt"
	"slices"
	"time"
)

// Protocol is the first agent protocol that plays fixed times.
const Protocol = 28

// Title is one title of the list.
type Title struct {
	Dur time.Duration
	// At is its fixed time of day, "20:15"; "" has none.
	At string
	// Days are the days of the week it is for, bit 0 is Monday; 0: every day.
	Days uint8
	// Next: of the titles that share its fixed time it is the first one's
	// turn (none marked: the first in the list).
	Next bool
}

// Slot is one airing: title Title of the list from Start to End.
type Slot struct {
	Title      int
	Start, End time.Time
}

// turns are the titles that share a fixed time and its days.
type turns struct {
	min    int // of the day
	days   uint8
	titles []int
	first  int // whose turn it is at the table's start
	next   int
}

// Table is a channel's timetable. It is made for one user: not for several
// goroutines at once.
type Table struct {
	epoch  time.Time
	zone   *time.Location
	titles []Title
	from   int // the title the queue begins with
	fixed  []*turns
	// longest is the most time there is between two fixed titles: one that is
	// longer never fits and is cut off in its turn.
	longest time.Duration

	queue *list.List // the titles without a fixed time, the next one first
	now   time.Time  // where the next slot begins
	fresh bool       // a fixed title ended at now
	// stepped are the titles that played before their turn since the last
	// fixed time: a short one is not repeated to fill the time.
	stepped map[int]bool
	day     time.Time // the last day whose fixed times are in coming
	// coming are the fixed times from now on.
	coming []start
	recent []Slot // the last ones made, for a look back
}

type start struct {
	at time.Time
	t  *turns
}

// ParseAt reads a time of day, "00:00" to "23:59", as minutes.
func ParseAt(s string) (int, error) {
	if t, err := time.Parse("15:04", s); err == nil && len(s) == 5 {
		return t.Hour()*60 + t.Minute(), nil
	}
	return 0, fmt.Errorf("bad time of day %q", s)
}

// New makes the timetable of titles from epoch on; nil when none has a fixed
// time, or none has a length.
func New(epoch time.Time, zone *time.Location, titles []Title) *Table {
	return NewFrom(epoch, zone, titles, 0)
}

// NewFrom is New with the titles without a fixed time beginning at number
// from of the list, and going round.
func NewFrom(epoch time.Time, zone *time.Location, titles []Title, from int) *Table {
	if from < 0 || from >= len(titles) {
		from = 0
	}
	t := &Table{epoch: epoch, zone: zone, titles: titles, from: from}
	some := false
	for i, x := range titles {
		if x.Dur <= 0 {
			continue
		}
		some = true
		if x.At == "" {
			continue
		}
		min, err := ParseAt(x.At)
		if err != nil {
			continue
		}
		days := x.Days & 127
		if days == 0 {
			days = 127
		}
		k := slices.IndexFunc(t.fixed, func(f *turns) bool { return f.min == min && f.days == days })
		if k < 0 {
			k, t.fixed = len(t.fixed), append(t.fixed, &turns{min: min, days: days})
		}
		if x.Next {
			t.fixed[k].first = len(t.fixed[k].titles)
		}
		t.fixed[k].titles = append(t.fixed[k].titles, i)
	}
	if !some || len(t.fixed) == 0 {
		return nil
	}
	t.longest = t.longestGap()
	t.reset()
	return t
}

// of is the titles whose turn it is on weekday wd, by time of day; where two
// groups want the same time, the one for fewer days has it.
func (t *Table) of(wd time.Weekday) []*turns {
	bit := uint8(1) << ((int(wd) + 6) % 7)
	by := map[int]*turns{}
	for _, f := range t.fixed {
		if f.days&bit == 0 {
			continue
		}
		if o := by[f.min]; o == nil || count(f.days) < count(o.days) {
			by[f.min] = f
		}
	}
	out := make([]*turns, 0, len(by))
	for _, f := range by {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b *turns) int { return a.min - b.min })
	return out
}

func count(days uint8) (n int) {
	for ; days != 0; days &= days - 1 {
		n++
	}
	return n
}

// longestGap is over a week without a change of the clocks.
func (t *Table) longestGap() time.Duration {
	type at struct{ start, dur time.Duration }
	var week []at
	for d := range 7 {
		for _, f := range t.of(time.Weekday((d + 1) % 7)) {
			dur := t.titles[f.titles[0]].Dur
			for _, i := range f.titles {
				dur = min(dur, t.titles[i].Dur)
			}
			week = append(week, at{time.Duration(d*24*60+f.min) * time.Minute, dur})
		}
	}
	var gap time.Duration
	for i, a := range week {
		next := week[0].start + 7*24*time.Hour
		if i+1 < len(week) {
			next = week[i+1].start
		}
		gap = max(gap, next-a.start-a.dur)
	}
	return gap
}

func (t *Table) reset() {
	t.queue = list.New()
	for k := range t.titles {
		i := (t.from + k) % len(t.titles)
		x := t.titles[i]
		if x.Dur > 0 && !slices.ContainsFunc(t.fixed, func(f *turns) bool { return slices.Contains(f.titles, i) }) {
			t.queue.PushBack(i)
		}
	}
	if t.queue.Len() == 0 { // only fixed times: the same titles fill the rest
		for k := range t.titles {
			if i := (t.from + k) % len(t.titles); t.titles[i].Dur > 0 {
				t.queue.PushBack(i)
			}
		}
	}
	for _, f := range t.fixed {
		f.next = f.first
	}
	t.now, t.fresh, t.stepped, t.coming, t.recent = t.epoch, true, map[int]bool{}, nil, nil
	y, m, d := t.epoch.In(t.zone).Date()
	t.day = time.Date(y, m, d-1, 12, 0, 0, 0, t.zone)
}

// look fills coming with n fixed times from now on.
func (t *Table) look(n int) {
	for len(t.coming) < n {
		y, m, d := t.day.Date()
		t.day = time.Date(y, m, d+1, 12, 0, 0, 0, t.zone)
		y, m, d = t.day.Date()
		var day []start
		for _, f := range t.of(t.day.Weekday()) {
			if at := time.Date(y, m, d, f.min/60, f.min%60, 0, 0, t.zone); !at.Before(t.epoch) {
				day = append(day, start{at, f})
			}
		}
		// the day the clocks go forward has hours that are not there
		slices.SortStableFunc(day, func(a, b start) int { return a.at.Compare(b.at) })
		for _, s := range day {
			if k := len(t.coming); k == 0 || s.at.After(t.coming[k-1].at) {
				t.coming = append(t.coming, s)
			}
		}
	}
}

// Fixed is the first fixed time after at.
func Fixed(at time.Time, zone *time.Location, titles []Title) (time.Time, bool) {
	t := New(at.Add(time.Nanosecond), zone, titles)
	if t == nil {
		return time.Time{}, false
	}
	t.look(1)
	return t.coming[0].at, true
}

// HasFixed tells whether title i has a fixed time the table follows.
func (t *Table) HasFixed(i int) bool {
	return slices.ContainsFunc(t.fixed, func(f *turns) bool { return slices.Contains(f.titles, i) })
}

// Turns are the titles that share fixed times, group by group, where more
// than one does.
func (t *Table) Turns() (groups [][]int) {
	for _, f := range t.fixed {
		if len(f.titles) > 1 {
			groups = append(groups, f.titles)
		}
	}
	return groups
}

// sliver is a rest before a fixed time that is not worth a title.
const sliver = 2 * time.Second

// step makes the next slot.
func (t *Table) step() Slot {
	t.look(2)
	next := t.coming[0]
	s := Slot{Start: t.now}
	if gap := next.at.Sub(t.now); gap <= sliver {
		f := next.t
		s.Title = f.titles[f.next%len(f.titles)]
		f.next++
		t.coming = t.coming[1:]
		s.End = later(next.at, t.now).Add(t.titles[s.Title].Dur)
		if at := t.coming[0].at; s.End.After(at) {
			s.End = at
		}
		t.fresh = true
		clear(t.stepped)
	} else {
		e := t.queue.Front()
		whole := true
		if d := t.titles[e.Value.(int)].Dur; d > gap && !(t.fresh && d > t.longest) {
			for e != nil && (t.titles[e.Value.(int)].Dur > gap || t.stepped[e.Value.(int)]) {
				e = e.Next()
			}
			if e == nil {
				e, whole = t.queue.Front(), false
			} else {
				t.stepped[e.Value.(int)] = true
			}
		}
		s.Title = e.Value.(int)
		if whole {
			t.queue.MoveToBack(e)
		}
		s.End = t.now.Add(min(t.titles[s.Title].Dur, gap))
		t.fresh = false
	}
	t.now = s.End
	if len(t.recent) >= 64 {
		t.recent = append(t.recent[:0], t.recent[32:]...)
	}
	t.recent = append(t.recent, s)
	return s
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// At is the airing at the time at; false: before the start of the table.
func (t *Table) At(at time.Time) (Slot, bool) {
	if at.Before(t.epoch) {
		return Slot{}, false
	}
	if len(t.recent) > 0 && at.Before(t.recent[0].Start) {
		t.reset()
	}
	for _, s := range slices.Backward(t.recent) {
		if !at.Before(s.Start) && at.Before(s.End) {
			return s, true
		}
	}
	for {
		if s := t.step(); at.Before(s.End) {
			return s, true
		}
	}
}
