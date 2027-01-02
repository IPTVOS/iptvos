package streamlink

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func (p *playoutRig) row(name string) (id int64) {
	p.r.t.Helper()
	p.scan(&id, `SELECT id FROM engine_vod_files WHERE item_id = $1`, p.ids[name])
	return id
}

// says notes what a server says about the copy of a title.
func (p *playoutRig) says(name, key, state string) {
	p.r.t.Helper()
	size, ms := int64(0), int64(0)
	if state == "ready" {
		size, ms = 900000, 3600000
	}
	if ok, err := store.SetPlayoutCopy(p.r.ctx, p.r.st.Pool(), p.row(name), key, state, 0, size, ms, ""); err != nil || !ok {
		p.r.t.Fatalf("%s %s: %v %v", name, state, ok, err)
	}
}

func (p *playoutRig) options(o store.PlayoutOptions) {
	p.r.t.Helper()
	if err := p.r.st.SavePlayoutOptions(p.r.ctx, p.ch, o); err != nil {
		p.r.t.Fatal(err)
	}
}

// plays says what a list plays: "a b(h264-aac-0)".
func (p *playoutRig) plays(pl *uplink.Playout) string {
	if pl == nil {
		return "nothing"
	}
	var out []string
	for _, f := range pl.Files {
		s := strings.TrimPrefix(f.VOD, p.tag)
		if f.Copy != "" {
			s += "(" + f.Copy + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// TestPlayoutStaysOnAirOverAChange: no setting takes a channel off the air
// while its copies are made, not even when every title needs one, and not when
// the loop is started over with it.
func TestPlayoutStaysOnAirOverAChange(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "ms", 1)
	srv := pc.servers[0]
	pc.exec(`UPDATE engine_servers SET protocol = $2 WHERE id = $1`, srv, store.PlayoutCopyProtocol)
	for _, n := range []string{"a", "b"} {
		pc.file(n, srv, "")
		pc.tracks(n, "hevc", "aac:eng", "ac3:deu")
	}
	pc.save("a", "b")
	check := func(when, want string) {
		t.Helper()
		if got := pc.plays(pc.list(srv)); got != want {
			t.Fatalf("%s: plays %q, want %q", when, got, want)
		}
	}
	check("at first", "a b")
	opts := store.PlayoutOptions{Format: "h264/aac"}
	pc.options(opts)
	check("every title needs a copy", "a b")
	check("and again", "a b")
	opts.Lang = "de"
	if err := r.st.SavePlayoutAs(r.ctx, pc.ch, store.PlayoutSave{Items: pc.items("a", "b"), Zone: "UTC", Options: &opts, Restart: true}); err != nil {
		t.Fatal(err)
	}
	check("another language, and the loop starts over", "a b")
	if got, want := fmt.Sprint(pc.copies()), "[a h264-aac-1 queued b h264-aac-1 queued]"; got != want {
		t.Fatalf("copies %s, want %s", got, want)
	}
	pc.says("a", "h264-aac-1", "ready")
	check("the first copy", "a b")
	pc.says("b", "h264-aac-1", "ready")
	check("both", "a(h264-aac-1) b(h264-aac-1)")
	pl := pc.list(srv)
	if pl.Lead == nil || pl.Lead.Copy != "" || !pl.Lead.Until.After(time.Now()) { // the file on air goes on to its end
		t.Fatalf("what was on air: %+v", pl.Lead)
	}
	plan, err := store.PlayoutPlans(r.ctx, r.st.Pool(), pc.ch)
	if err != nil || plan[pc.ch].Moved() || plan[pc.ch].Waiting {
		t.Fatalf("the guide's plan is another one than the server's: %+v, %v", plan[pc.ch], err)
	}
	// the copies are lost with the disk: the files play as they are, and the copies are made again
	pc.says("a", "h264-aac-1", "queued")
	pc.says("b", "h264-aac-1", "queued")
	check("without the copies", "a b")
}

// TestPlayoutStartsByThePanelsClock: the loop starts at the panel's time, also
// when it is started over. By the database's, which may be ahead, nothing
// would be on air right after a save, and a change then would cut the title.
func TestPlayoutStartsByThePanelsClock(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mc", 1)
	pc.file("a", pc.servers[0], "")
	pc.tracks("a", "h264", "aac:eng")
	for _, restart := range []bool{false, true} {
		before := time.Now().Truncate(time.Microsecond)
		if err := r.st.SavePlayout(r.ctx, pc.ch, pc.items("a"), restart, "UTC"); err != nil {
			t.Fatal(err)
		}
		after := time.Now()
		var epoch time.Time
		if err := r.st.Pool().QueryRow(r.ctx, `SELECT epoch FROM playout_channels WHERE stream_id = $1`, pc.ch).Scan(&epoch); err != nil {
			t.Fatal(err)
		}
		if epoch.Before(before) || epoch.After(after) {
			t.Fatalf("started over %v: the loop starts at %v, saved between %v and %v", restart, epoch, before, after)
		}
	}
}

// TestPlayoutSourceWaitsForItsCopies: another server that should play the
// channel takes over once it can play as many titles; until then it makes its
// copies and the one that plays goes on.
func TestPlayoutSourceWaitsForItsCopies(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mw", 2)
	one, two := pc.servers[0], pc.servers[1]
	for _, s := range pc.servers {
		pc.exec(`UPDATE engine_servers SET protocol = $2 WHERE id = $1`, s, store.PlayoutCopyProtocol)
	}
	for _, n := range []string{"a", "b"} {
		pc.file(n, one, "")
		pc.tracks(n, "hevc", "aac:eng")
		pc.exec(`INSERT INTO engine_vod_files (kind, source, source_ref, file_id, state, duration, item_id, ready_at, home_lb, media, size)
			SELECT kind, source, source_ref || '-2', file_id || '-2', state, duration, item_id, ready_at, $2, media, size FROM engine_vod_files WHERE item_id = $1`, pc.ids[n], two)
	}
	pc.save("a", "b")
	pc.options(store.PlayoutOptions{Format: "h264/aac"})
	pc.list(one)
	pc.exec(`UPDATE playout_copies SET state = 'ready', size = 900000, duration_ms = 3600000`)
	if got, want := pc.plays(pc.list(one)), "a(h264-aac-0) b(h264-aac-0)"; got != want {
		t.Fatalf("server one plays %q, want %q", got, want)
	}
	if err := store.SetPlayingOn(r.ctx, r.st.Pool(), pc.ch, uint32(one)); err != nil {
		t.Fatal(err)
	}
	pc.exec(`UPDATE engine_channel_servers SET is_source = (server_id = $2) WHERE stream_id = $1`, pc.ch, two)
	lists := func() playoutLists {
		t.Helper()
		pc.list(one)
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		return r.e.chanInfo[chanID(pc.ch)].Playout
	}
	now := time.Now()
	seen := map[uint32]serverSeen{uint32(one): {true, now.Add(-time.Hour)}, uint32(two): {true, now.Add(-time.Hour)}}
	source := func(l playoutLists, can func(uint32) bool) uint32 {
		id, _ := l.source(uint32(one), uint32(two), []uint32{uint32(one), uint32(two)}, can, seen, now)
		return id
	}
	both := func(uint32) bool { return true }
	l := lists()
	if got := source(l, both); got != uint32(one) {
		t.Fatalf("without a copy there server %d plays, want %d: %+v", got, one, l)
	}
	if got := fmt.Sprint(pc.copies()); !strings.Contains(got, "a-2 h264-aac-0 queued") || !strings.Contains(got, "a h264-aac-0 ready") {
		t.Fatalf("copies %s", got)
	}
	// the server that plays is gone: the other one plays the files as they are
	seen[uint32(one)] = serverSeen{false, now.Add(-time.Hour)}
	if got := source(l, func(id uint32) bool { return id == uint32(two) }); got != uint32(two) {
		t.Fatalf("the other one is away: server %d plays", got)
	}
	if got := pc.plays(l.list(uint32(two))); got != "a-2 b-2" {
		t.Fatalf("server two would play %q", got)
	}
	seen[uint32(one)] = serverSeen{true, now.Add(-time.Hour)}
	pc.exec(`UPDATE playout_copies c SET state = 'ready', size = 900000, duration_ms = 3600000 FROM engine_vod_files f WHERE f.id = c.file_id AND f.item_id = $1`, pc.ids["a"])
	if got := source(lists(), both); got != uint32(one) {
		t.Fatalf("with one of two copies server %d plays", got)
	}
	pc.exec(`UPDATE playout_copies SET state = 'ready', size = 900000, duration_ms = 3600000`)
	if l = lists(); source(l, both) != uint32(two) {
		t.Fatalf("with both copies: %+v", l)
	}
	// it takes over at the same place
	a, b := l.on[uint32(one)], l.on[uint32(two)]
	if !a.Epoch.Equal(b.Epoch) || b.Lead != nil {
		t.Errorf("starts: %v and %v", a.Epoch, b.Epoch)
	}
}

// TestPlayoutGuideFollowsAChange: after a list changed, guide and servers
// have the same titles at the same times: the one on air to its end, also when
// it left the list, or to a fixed time that came.
func TestPlayoutGuideFollowsAChange(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mg", 1)
	srv := pc.servers[0]
	pc.exec(`UPDATE engine_servers SET protocol = $2 WHERE id = $1`, srv, store.PlayoutCopyProtocol)
	for _, n := range []string{"a", "b", "c", "n"} {
		pc.file(n, srv, "h264")
	}
	pc.save("a", "b", "c")
	pc.exec(`UPDATE playout_channels SET epoch = now() - interval '90 minutes' WHERE stream_id = $1`, pc.ch)
	guide := func() (names []string, starts []time.Time) {
		t.Helper()
		ch, entries, err := pc.play().Load(r.ctx, pc.slug)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		for _, a := range ch.Line.Airings(now, now.Add(4*time.Hour), 4) {
			name := "?"
			if a.Pos >= 0 {
				for _, e := range entries {
					if e.Pos == a.Pos {
						name = e.Title
					}
				}
			} else if g := ch.Gone[a.Key]; g != nil {
				name = g.Title
			}
			names, starts = append(names, name), append(starts, a.Start)
		}
		return names, starts
	}
	pc.list(srv)
	_, before := guide()
	pc.saveKeep("a", "c") // b is on air, for half an hour more
	for _, when := range []string{"before the servers have it", "after"} {
		names, starts := guide()
		if got := fmt.Sprint(names); got != "[b c a c]" || !starts[0].Equal(before[0]) || !starts[1].Equal(before[1]) {
			t.Fatalf("%s: %s at %v, b was on air from %v to %v", when, got, starts, before[0], before[1])
		}
		pl := pc.list(srv)
		if pl.Lead == nil || pl.Lead.VOD != pc.tag+"b" || !pl.Lead.Until.Equal(starts[1]) || !pl.Epoch.Equal(starts[1].Add(-time.Hour)) {
			t.Fatalf("%s: the server gets %+v after %+v", when, pl, pl.Lead)
		}
	}
	// a fixed time in the middle of b
	at := time.Now().UTC().Add(5 * time.Minute).Truncate(time.Minute)
	items := pc.items("a", "c", "n")
	items[2].At = at.Format("15:04")
	if err := r.st.SavePlayout(r.ctx, pc.ch, items, false, "UTC"); err != nil {
		t.Fatal(err)
	}
	pl := pc.list(srv)
	names, starts := guide()
	if got := fmt.Sprint(names[:2]); got != "[b n]" || !starts[1].Equal(at) || pl.Lead == nil || !pl.Lead.Until.Equal(at) {
		t.Fatalf("a fixed time at %v: %v %v, the server gets %+v", at, names, starts, pl.Lead)
	}
	// what aired before is still in the guide
	ch, _, _ := pc.play().Load(r.ctx, pc.slug)
	past := ch.Line.Airings(before[0].Add(-40*time.Minute), before[0].Add(time.Minute), 10)
	if len(past) != 2 || ch.Gone[past[0].Key] == nil || ch.Gone[past[0].Key].Title != "a" {
		t.Errorf("before: %+v", past)
	}
}

// TestPlayoutFileReplacedOnAir: a title whose file is replaced while it is on
// air plays the old one to its end, and so says the guide, also when the
// library no longer has it.
func TestPlayoutFileReplacedOnAir(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mr", 1)
	srv := pc.servers[0]
	pc.exec(`UPDATE engine_servers SET protocol = $2 WHERE id = $1`, srv, store.PlayoutCopyProtocol)
	for _, n := range []string{"a", "b"} {
		pc.file(n, srv, "h264")
	}
	pc.save("a", "b")
	pc.exec(`UPDATE playout_channels SET epoch = now() - interval '20 minutes' WHERE stream_id = $1`, pc.ch)
	start := pc.list(srv).Epoch
	old := pc.row("a")
	pc.exec(`INSERT INTO engine_vod_files (kind, source, source_ref, file_id, state, duration, item_id, ready_at, home_lb, media)
		SELECT kind, source, source_ref || '-new', file_id || '-new', state, 1800, item_id, now() + interval '1 second', home_lb, media FROM engine_vod_files WHERE id = $1`, old)
	for _, when := range []string{"a newer file", "the old one is gone"} {
		pl := pc.list(srv)
		if got := pc.plays(pl); got != "a-new b" || pl.Lead == nil || pl.Lead.VOD != pc.tag+"a" || !pl.Lead.Start.Equal(start) || !pl.Lead.Until.Equal(start.Add(time.Hour)) {
			t.Fatalf("%s: %q after %+v", when, got, pl.Lead)
		}
		ch, entries, err := pc.play().Load(r.ctx, pc.slug)
		if err != nil {
			t.Fatal(err)
		}
		slots := playout.ScheduleOf(ch, entries, time.Now(), time.Now().Add(4*time.Hour), 2)
		if len(slots) != 2 || slots[0].Entry.Title != "a" || !slots[0].Stop.Equal(start.Add(time.Hour)) || slots[1].Entry.Title != "b" {
			t.Fatalf("%s: the guide %+v", when, slots)
		}
		pc.exec(`DELETE FROM engine_vod_files WHERE id = $1`, old)
	}
}

// TestPlayoutCopyNotedAgain: a copy that was ready, was not needed and is
// needed again is ready as soon as its server says so once more, though it
// says the same as before.
func TestPlayoutCopyNotedAgain(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mn", 1)
	srv := pc.servers[0]
	pc.exec(`UPDATE engine_servers SET protocol = $2 WHERE id = $1`, srv, store.PlayoutCopyProtocol)
	pc.file("a", srv, "")
	pc.file("b", srv, "")
	pc.tracks("a", "h264", "aac:eng")
	pc.tracks("b", "hevc", "aac:eng")
	pc.save("a", "b")
	id := uint32(srv)
	known, home := map[uint32]map[string]int64{id: {pc.tag + "b": pc.row("b")}}, map[int64]uint32{pc.row("b"): id}
	said := uplink.VODCopyState{File: pc.tag + "b", Key: "h264-aac-0", State: "ready", Size: 900000, DurationMS: 3600000}
	tick := func() {
		r.e.copiesTick(r.ctx, map[uint32]vodSrv{id: {connected: true, st: &uplink.VODStatus{Library: true,
			Copies: &uplink.VODCopyReport{States: []uplink.VODCopyState{said}, Used: 5, Limit: 1000}}}}, known, home, time.Now())
	}
	format := store.PlayoutOptions{Format: "h264/aac"}
	for _, round := range []string{"the first time", "again", "and again"} {
		pc.options(format)
		pc.list(srv)
		tick()
		if got, want := pc.plays(pc.list(srv)), "a b(h264-aac-0)"; got != want {
			t.Fatalf("%s: plays %q, want %q (%v)", round, got, want, pc.copies())
		}
		pc.options(store.PlayoutOptions{})
		pc.list(srv)
		if c := pc.copies(); len(c) != 0 {
			t.Fatalf("%s: not needed, but %v", round, c)
		}
		tick() // the server still says it until it has the new list: that is not to be remembered
	}
	var used, room int64
	pc.scan(&used, `SELECT copies_used FROM engine_servers WHERE id = $1`, srv)
	pc.scan(&room, `SELECT copies_room FROM engine_servers WHERE id = $1`, srv)
	if used != 5 || room != 1000 {
		t.Errorf("the copies take %d of %d", used, room)
	}
}

// TestPlayoutSetsOfAdultAndDeletedCategories: adult titles stay out of a
// channel that is in no adult category, also when the category was marked
// later, and a category that is deleted leaves its titles in the list.
func TestPlayoutSetsOfAdultAndDeletedCategories(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mk", 1)
	srv := pc.servers[0]
	var cat, other int
	pc.scan(&cat, `INSERT INTO categories (name, category_type) VALUES ($1, 'vod') RETURNING id`, pc.tag)
	pc.scan(&other, `INSERT INTO categories (name, category_type, is_adult) VALUES ($1, 'live', true) RETURNING id`, pc.tag+"x")
	t.Cleanup(func() { pc.exec(`DELETE FROM categories WHERE id = ANY($1)`, []int{cat, other}) })
	for _, n := range []string{"a", "b"} {
		pc.file(n, srv, "h264")
		pc.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, container, source_url) VALUES ('', 0, 0, $1, 'mp4', 'engine://y')`, pc.ids[n])
		pc.exec(`INSERT INTO vod_item_categories (item_id, category_id) VALUES ($1, $2)`, pc.ids[n], cat)
	}
	if ok, err := r.st.SetChannelStreamServers(r.ctx, pc.ch, pc.servers); err != nil || !ok {
		t.Fatal(ok, err)
	}
	set := store.PlayoutSet{Kind: "category", CategoryID: cat}
	if !r.st.ValidPlayoutSet(r.ctx, &set) {
		t.Fatal("refused")
	}
	if err := r.st.SavePlayout(r.ctx, pc.ch, []store.PlayoutItem{{Set: &set}}, true, ""); err != nil {
		t.Fatal(err)
	}
	refresh := func(want string, out int) {
		t.Helper()
		if _, err := r.st.RefreshPlayoutSets(r.ctx, pc.ch); err != nil {
			t.Fatal(err)
		}
		if got := pc.plays(pc.list(srv)); got != want {
			t.Fatalf("plays %q, want %q", got, want)
		}
		sets, err := r.st.PlayoutSets(r.ctx, pc.ch)
		if err != nil || len(sets) != 1 || sets[0].AdultOut != out {
			t.Fatalf("sets %+v, %v, want %d left out", sets, err, out)
		}
	}
	refresh("a b", 0)
	pc.exec(`UPDATE categories SET is_adult = true WHERE id = $1`, cat)
	refresh("nothing", 2)
	pc.exec(`INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2)`, pc.ch, other)
	refresh("a b", 0)
	list, err := r.st.ListCategories(r.ctx)
	if i := slices.IndexFunc(list, func(c store.Category) bool { return c.ID == cat }); err != nil || i < 0 || list[i].PlayoutCount != 1 {
		t.Fatalf("the category does not say who follows it: %v", err)
	}
	// the category goes: the channel plays on
	if err := r.st.DeleteCategory(r.ctx, cat); err != nil {
		t.Fatal(err)
	}
	if got := pc.plays(pc.list(srv)); got != "a b" {
		t.Fatalf("after the category was deleted: plays %q", got)
	}
	if _, err := r.st.RefreshPlayoutSets(r.ctx, 0); err != nil {
		t.Fatal(err)
	}
	if sets, err := r.st.PlayoutSets(r.ctx, pc.ch); err != nil || len(sets) != 0 || pc.plays(pc.list(srv)) != "a b" {
		t.Fatalf("sets %+v, %v", sets, err)
	}
}

// TestPlayoutTwoEditors: who saves a channel somebody else saved meanwhile is
// told so, and nothing is saved.
func TestPlayoutTwoEditors(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "me", 1)
	for _, n := range []string{"a", "b", "c"} {
		pc.file(n, pc.servers[0], "h264")
	}
	pc.save("a")
	c, err := r.st.PlayoutByStream(r.ctx, pc.ch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.RefreshPlayoutSets(r.ctx, 0); err != nil { // the panel's own work is no edit
		t.Fatal(err)
	}
	german := store.PlayoutOptions{Lang: "de"}
	if err := r.st.SavePlayoutAs(r.ctx, pc.ch, store.PlayoutSave{Items: pc.items("a", "b"), Was: &c.Edits}); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SavePlayoutAs(r.ctx, pc.ch, store.PlayoutSave{Items: pc.items("c"), Options: &german, Was: &c.Edits}); err != store.ErrChangedMeanwhile {
		t.Fatalf("the second one: %v", err)
	}
	now, err := r.st.PlayoutByStream(r.ctx, pc.ch)
	if err != nil || now.AudioLang != "" || pc.plays(pc.list(pc.servers[0])) != "a b" {
		t.Fatalf("after it: %+v, %v", now, err)
	}
}

// TestPlayoutListsAreKept: the lists are made once and kept until something
// they are made of changes.
func TestPlayoutListsAreKept(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mc", 1)
	srv := pc.servers[0]
	pc.exec(`UPDATE engine_servers SET protocol = $2 WHERE id = $1`, srv, store.PlayoutCopyProtocol)
	for _, n := range []string{"a", "b", "c"} {
		pc.file(n, srv, "")
		pc.tracks(n, map[string]string{"a": "h264", "b": "hevc", "c": "h264"}[n], "aac:eng")
	}
	pc.save("a", "b")
	pc.options(store.PlayoutOptions{Format: "h264/aac"})
	pc.list(srv)
	settled := pc.list(srv)
	made := func() *playoutCache { r.e.build.Lock(); defer r.e.build.Unlock(); return r.e.playouts }
	was := made()
	same := func(what string) {
		t.Helper()
		if pl := pc.list(srv); pl != settled || made() != was {
			t.Errorf("%s: made anew", what)
		}
	}
	same("nothing changed")
	pc.says("b", "h264-aac-0", "queued") // another note of the same
	same("the same said again")
	changes := []struct {
		what string
		do   func()
		want string
	}{
		{"a copy is ready", func() { pc.says("b", "h264-aac-0", "ready") }, "a b(h264-aac-0)"},
		{"a title more", func() { pc.saveKeep("a", "b", "c") }, "a b(h264-aac-0) c"},
		{"another file of a title", func() { pc.exec(`UPDATE engine_vod_files SET duration = 1800 WHERE item_id = $1`, pc.ids["c"]) }, "a b(h264-aac-0) c"},
		{"a file is gone", func() { pc.exec(`UPDATE engine_vod_files SET state = 'failed' WHERE item_id = $1`, pc.ids["a"]) }, "b(h264-aac-0) c"},
		{"no format", func() { pc.options(store.PlayoutOptions{}) }, "b"},
		{"an older agent", func() { pc.exec(`UPDATE engine_servers SET protocol = 20 WHERE id = $1`, srv) }, "b"},
	}
	for _, c := range changes {
		c.do()
		pl := pc.list(srv)
		if got := pc.plays(pl); got != c.want || pl == settled {
			t.Errorf("%s: plays %q, want %q", c.what, got, c.want)
		}
		settled = pl
	}
	if !slices.Contains([]string{"b"}, pc.plays(settled)) || settled.Files[0].Copy != "" {
		t.Errorf("at last: %q", pc.plays(settled))
	}
}
