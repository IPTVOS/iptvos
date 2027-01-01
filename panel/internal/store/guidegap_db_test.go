package store

import (
	"testing"
	"time"
)

// A channel's guide goes on with the next source after the last programme of
// the first one; where the first lists something, nothing is mixed in.
func TestGuideGoesOnWithTheNextSource(t *testing.T) {
	ctx, pool, s := figuresDB(t)
	day := time.Now().UTC().Truncate(time.Hour)
	src := func(name string, prio, offset int, enabled bool) (id int) {
		if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url, priority, time_offset, enabled) VALUES ($1, 'http://guide.example/'||$1, $2, $3, $4) RETURNING id`,
			name, prio, offset, enabled).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE id = $1`, id) })
		return id
	}
	ch := func(source int, id string) {
		if _, err := pool.Exec(ctx, `INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, $2, $2)`, source, id); err != nil {
			t.Fatal(err)
		}
	}
	prog := func(source int, id, title string, from, to time.Duration) {
		if _, err := pool.Exec(ctx, `INSERT INTO epg_programmes (source_id, channel_id, start, stop, title) VALUES ($1, $2, $3, $4, $5)`,
			source, id, day.Add(from), day.Add(to), title); err != nil {
			t.Fatal(err)
		}
	}
	h := time.Hour
	first, second, off := src("gap-first", 1, 0, true), src("gap-second", 5, 60, true), src("gap-off", 2, 0, false)
	for _, id := range []string{"gap.short", "gap.empty", "gap.full", "gap.over"} {
		ch(first, id)
		ch(second, id)
		ch(off, id)
		prog(off, id, "switched off", 0, 24*h)
	}
	ch(second, "gap.only")
	// the second source's times are an hour early: its time offset corrects them
	for _, id := range []string{"gap.short", "gap.empty", "gap.full", "gap.only", "gap.over"} {
		prog(second, id, "B1", -1*h, 1*h)
		prog(second, id, "B2", 1*h, 3*h)
		prog(second, id, "B3", 3*h, 5*h)
	}
	prog(first, "gap.short", "A1", 0, 1*h)
	prog(first, "gap.short", "A2", 2*h, 3*h) // a hole between them stays one
	prog(first, "gap.full", "A1", 0, 6*h)
	prog(first, "gap.over", "A1", 0, 4*h) // a short item within the last film does not end it
	prog(first, "gap.over", "A2", 1*h, 2*h)

	type p struct {
		title    string
		from, to time.Duration
	}
	want := map[string][]p{
		"gap.short": {{"A1", 0, 1 * h}, {"A2", 2 * h, 3 * h}, {"B2", 3 * h, 4 * h}, {"B3", 4 * h, 6 * h}},
		"gap.empty": {{"B1", 0, 2 * h}, {"B2", 2 * h, 4 * h}, {"B3", 4 * h, 6 * h}},
		"gap.full":  {{"A1", 0, 6 * h}},
		"gap.over":  {{"A1", 0, 4 * h}, {"A2", 1 * h, 2 * h}, {"B3", 4 * h, 6 * h}},
		"gap.only":  {{"B1", 0, 2 * h}, {"B2", 2 * h, 4 * h}, {"B3", 4 * h, 6 * h}},
	}
	check := func(how, id string, got []EPGProgramme, want []p) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s %s: %d programmes %+v", how, id, len(got), got)
		}
		for i, w := range want {
			if g := got[i]; g.Title != w.title || !g.Start.Equal(day.Add(w.from)) || !g.Stop.Equal(day.Add(w.to)) {
				t.Errorf("%s %s %d: %+v, want %+v", how, id, i, g, w)
			}
		}
	}
	ids := []string{"gap.short", "gap.empty", "gap.full", "gap.only", "gap.none", "gap.over"}
	all, err := s.Programmes(ctx, ids, day, day.Add(24*h), 0)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string][]EPGProgramme{}
	for _, g := range all {
		by[g.ChannelID] = append(by[g.ChannelID], g)
	}
	for id, w := range want {
		check("Programmes", id, by[id], w)
	}
	// now and next across the joint
	two, err := s.Programmes(ctx, []string{"gap.short"}, day.Add(150*time.Minute), day.Add(24*h), 2)
	if err != nil {
		t.Fatal(err)
	}
	check("now and next", "gap.short", two, want["gap.short"][1:3])

	ws := make([]EPGWindow, len(ids))
	for i, id := range ids {
		ws[i] = EPGWindow{ID: id, From: day, To: day.Add(24 * h)}
	}
	// the last window lies wholly after the first source's end
	ws = append(ws, EPGWindow{ID: "gap.short", From: day.Add(4 * h), To: day.Add(5 * h)})
	if err := s.ReadGuide(ctx, func(g *GuideSnapshot) error {
		listed, err := g.Listed(ctx, ws)
		if err != nil {
			return err
		}
		if len(listed) != 7 || !listed[0] || !listed[1] || !listed[2] || !listed[3] || listed[4] || !listed[5] || !listed[6] {
			t.Errorf("listed %v", listed)
		}
		got := make([][]EPGProgramme, len(ws))
		if err := g.Each(ctx, ws, func(i int, p *EPGProgramme) error { got[i] = append(got[i], *p); return nil }); err != nil {
			return err
		}
		for i, id := range ids {
			check("Each", id, got[i], want[id])
		}
		check("Each", "the last window", got[6], want["gap.short"][3:])
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
