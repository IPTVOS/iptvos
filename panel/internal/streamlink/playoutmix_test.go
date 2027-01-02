package streamlink

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func (p *playoutRig) exec(sql string, args ...any) {
	p.r.t.Helper()
	if _, err := p.r.st.Pool().Exec(p.r.ctx, sql, args...); err != nil {
		p.r.t.Fatal(err)
	}
}

// tracks says what is in a file: its video codec and its audio tracks ("aac:deu").
func (p *playoutRig) tracks(name, video string, audio ...string) {
	list := "["
	for i, a := range audio {
		if i > 0 {
			list += ","
		}
		list += fmt.Sprintf(`{"codec":%q,"lang":%q}`, a[:len(a)-4], a[len(a)-3:])
	}
	p.exec(`UPDATE engine_vod_files SET media = $2::jsonb, size = 1000000 WHERE item_id = $1`, p.ids[name],
		fmt.Sprintf(`{"video":{"codec":%q,"width":1280,"height":720},"audio":%s]}`, video, list))
}

func (p *playoutRig) list(server int) *uplink.Playout {
	p.r.t.Helper()
	if err := p.r.e.Build(p.r.ctx); err != nil {
		p.r.t.Fatal(err)
	}
	p.r.e.mu.Lock()
	defer p.r.e.mu.Unlock()
	return p.r.e.chanInfo[chanID(p.ch)].Playout.list(uint32(server))
}

func (p *playoutRig) copies() (out []string) {
	p.r.t.Helper()
	rows, err := p.r.st.Pool().Query(p.r.ctx, `SELECT f.file_id || ' ' || c.key || ' ' || c.state FROM playout_copies c JOIN engine_vod_files f ON f.id = c.file_id
		WHERE f.source_ref LIKE $1 ORDER BY 1`, p.tag+"%")
	if err != nil {
		p.r.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			p.r.t.Fatal(err)
		}
		out = append(out, s[len(p.tag):])
	}
	return out
}

// TestPlayoutPreparedCopies: a channel with a format wants a copy of every
// title in another one on the server that plays it, leaves the title out
// until the server says the copy is ready, and plays the copy from then on.
// The format most titles have becomes the channel's own. A copy no channel
// needs any more is no longer wanted, and the server is sent the list
// without it. A channel without a format wants none.
func TestPlayoutPreparedCopies(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mx", 1)
	srv := pc.servers[0]
	pc.exec(`UPDATE engine_servers SET protocol = $2 WHERE id = $1`, srv, store.PlayoutCopyProtocol)
	for _, n := range []string{"a", "b", "c"} {
		pc.file(n, srv, "")
	}
	pc.tracks("a", "h264", "aac:eng", "aac:deu")
	pc.tracks("b", "hevc", "aac:deu")
	pc.tracks("c", "h264", "ac3:deu", "aac:eng")
	pc.save("a", "b", "c")
	if got, want := pc.sent(srv), fmt.Sprint(pc.vods("a")); got != want { // as before: b and c differ from the first
		t.Fatalf("without a format: %s, want %s", got, want)
	}
	if c := pc.copies(); len(c) != 0 {
		t.Fatalf("without a format: copies %v", c)
	}
	if err := r.st.SavePlayoutOptions(r.ctx, pc.ch, store.PlayoutOptions{Format: store.FormatAuto, Lang: "de"}); err != nil {
		t.Fatal(err)
	}
	// German: a's second track (aac), b's only one (aac, but HEVC), c's first (ac3)
	pl := pc.list(srv)
	if len(pl.Files) != 1 || pl.Files[0].VOD != pc.tag+"a" || !slices.Equal(pl.Files[0].Audio, []int{1}) || pl.Files[0].Copy != "" {
		t.Fatalf("before the copies: %+v", pl.Files)
	}
	if got, want := fmt.Sprint(pc.copies()), "[b h264-aac-0 queued c h264-aac-0 queued]"; got != want {
		t.Fatalf("copies %s, want %s", got, want)
	}
	var format string
	pc.scan(&format, `SELECT format FROM playout_channels WHERE stream_id = $1`, pc.ch)
	if format != "h264/aac" {
		t.Fatalf("the channel's format is %q", format)
	}
	r.e.vod.mu.Lock()
	want := r.e.vod.copies[uint32(srv)]
	r.e.vod.mu.Unlock()
	if len(want) != 2 || want[0].Video != "h264" || want[0].Audio != "aac" || want[0].Have || !slices.Equal(want[0].Tracks, []int{0}) {
		t.Fatalf("the server's list: %+v", want)
	}
	// the server reports: one building, then ready
	var row int64
	pc.scan(&row, `SELECT id FROM engine_vod_files WHERE item_id = $1`, pc.ids["b"])
	if _, err := store.SetPlayoutCopy(r.ctx, r.st.Pool(), row, "h264-aac-0", "building", 40, 0, 0, ""); err != nil {
		t.Fatal(err)
	}
	entries, _, err := r.st.CheckPlayout(r.ctx, pc.items("a", "b", "c"), pc.servers, 0, store.PlayoutOptions{Format: "h264/aac", Lang: "de"})
	if err != nil || entries[1].Skip != "preparing" || entries[1].Percent != 40 || entries[2].Skip != "preparing" {
		t.Fatalf("the check: %+v, %v", entries, err)
	}
	if changed, err := store.SetPlayoutCopy(r.ctx, r.st.Pool(), row, "h264-aac-0", "ready", 100, 900000, 3590000, ""); err != nil || !changed {
		t.Fatal(changed, err)
	}
	pl = pc.list(srv)
	if len(pl.Files) != 2 || pl.Files[1].VOD != pc.tag+"b" || pl.Files[1].Copy != "h264-aac-0" || pl.Files[1].DurationMS != 3590000 || pl.Files[1].Audio != nil {
		t.Fatalf("with b's copy: %+v", pl.Files)
	}
	r.e.vod.mu.Lock()
	want = r.e.vod.copies[uint32(srv)]
	r.e.vod.mu.Unlock()
	if len(want) != 2 || want[0].Have || !want[1].Have { // what is still to be made comes first
		t.Fatalf("the server's list with a ready copy: %+v", want)
	}
	// the guide is the list: b with its copy's length
	_, guide, err := pc.play().Load(r.ctx, pc.slug)
	if err != nil || len(guide) != 3 || guide[1].Skip != "" || guide[1].DurationMS != 3590000 || guide[2].Skip != "preparing" {
		t.Fatalf("the guide: %+v, %v", guide, err)
	}
	// a title that leaves the channel: its copy is wanted no more
	pc.saveKeep("a", "c")
	pc.list(srv)
	if got, want := fmt.Sprint(pc.copies()), "[c h264-aac-0 queued]"; got != want {
		t.Fatalf("after b left: copies %s, want %s", got, want)
	}
	// and a channel that goes back to no format wants none
	if err := r.st.SavePlayoutOptions(r.ctx, pc.ch, store.PlayoutOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, want := pc.sent(srv), fmt.Sprint(pc.vods("a")); got != want {
		t.Fatalf("no format again: %s, want %s", got, want)
	}
	if c := pc.copies(); len(c) != 0 {
		t.Fatalf("no format again: copies %v", c)
	}
}

// saveKeep saves the list without starting the loop over.
func (p *playoutRig) saveKeep(names ...string) {
	p.r.t.Helper()
	if err := p.r.st.SavePlayout(p.r.ctx, p.ch, p.items(names...), false, "UTC"); err != nil {
		p.r.t.Fatal(err)
	}
}

// TestPlayoutOlderServerMakesNoCopies: a server whose agent is older gets
// nothing it does not know: no copy, no track, and the titles that differ
// stay out.
func TestPlayoutOlderServerMakesNoCopies(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mo", 1)
	srv := pc.servers[0]
	pc.exec(`UPDATE engine_servers SET protocol = $2 WHERE id = $1`, srv, store.PlayoutCopyProtocol-1)
	for _, n := range []string{"a", "b", "c"} {
		pc.file(n, srv, "")
	}
	pc.tracks("a", "hevc", "aac:deu")
	pc.tracks("b", "h264", "aac:eng", "aac:deu")
	pc.tracks("c", "h264", "aac:deu")
	pc.save("a", "b", "c")
	if err := r.st.SavePlayoutOptions(r.ctx, pc.ch, store.PlayoutOptions{Format: "h264/aac", Lang: "de", Shuffle: false}); err != nil {
		t.Fatal(err)
	}
	pl := pc.list(srv)
	if len(pl.Files) != 2 || pl.Files[0].VOD != pc.tag+"b" || pl.Files[0].Audio != nil || pl.Files[0].Copy != "" {
		t.Fatalf("sent %+v", pl.Files)
	}
	if c := pc.copies(); len(c) != 0 {
		t.Fatalf("copies %v", c)
	}
}

// TestPlayoutKeepsTheTitleOnAir: a list that changes while it plays goes on
// with the title on air: the loop's start moves so that list and guide are
// exact again, and starting the loop over does start it over.
func TestPlayoutKeepsTheTitleOnAir(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "ma", 1)
	srv := pc.servers[0]
	for _, n := range []string{"a", "b", "c", "x"} {
		pc.file(n, srv, "h264")
	}
	pc.save("a", "b", "c")
	pc.exec(`UPDATE playout_channels SET epoch = now() - interval '90 minutes' WHERE stream_id = $1`, pc.ch)
	onAir := func() (string, time.Duration) {
		t.Helper()
		pl := pc.list(srv)
		now := time.Now()
		var cycle int64
		for _, f := range pl.Files {
			cycle += f.DurationMS
		}
		off := max(now.Sub(pl.Epoch).Milliseconds(), 0) % cycle
		for _, f := range pl.Files {
			if off < f.DurationMS {
				return f.VOD[len(pc.tag):], time.Duration(off) * time.Millisecond
			}
			off -= f.DurationMS
		}
		return "", 0
	}
	near := func(when, title string, into time.Duration) {
		t.Helper()
		got, at := onAir()
		if got != title || at < into-time.Second || at > into+10*time.Second { // the database's clock is not quite this one
			t.Fatalf("%s: %s at %v, want %s at %v", when, got, at, title, into)
		}
		// and the guide says the same
		ch, entries, err := pc.play().Load(r.ctx, pc.slug)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		slots := playout.ScheduleOf(ch, entries, now, now.Add(5*time.Second), 1)
		if len(slots) != 1 || slots[0].Entry.ItemID != pc.ids[title] || now.Sub(slots[0].Start) < into-time.Second || now.Sub(slots[0].Start) > into+10*time.Second {
			t.Fatalf("%s: the guide has %+v", when, slots)
		}
	}
	near("at first", "b", 30*time.Minute)
	pc.saveKeep("x", "a", "b", "c")
	near("one added in front", "b", 30*time.Minute)
	pc.saveKeep("x", "c", "b")
	near("another order", "b", 30*time.Minute)
	pc.saveKeep("x", "c", "a")
	near("it left the list", "x", 0) // the title that came after it in the list before
	if err := r.st.SavePlayout(r.ctx, pc.ch, pc.items("a", "b", "c"), true, "UTC"); err != nil {
		t.Fatal(err)
	}
	near("started over", "a", 0)
}

// TestPlayoutShuffle: a shuffled channel's list and guide are the same
// order, every round has every title once, and it is the same order the
// next time it is made.
func TestPlayoutShuffle(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "ms", 1)
	srv := pc.servers[0]
	names := []string{"a", "b", "c", "d", "e", "f"}
	for _, n := range names {
		pc.file(n, srv, "h264")
	}
	pc.save(names...)
	if err := r.st.SavePlayoutOptions(r.ctx, pc.ch, store.PlayoutOptions{Shuffle: true}); err != nil {
		t.Fatal(err)
	}
	pl := pc.list(srv)
	if len(pl.Files) != 60 {
		t.Fatalf("%d files", len(pl.Files))
	}
	var first []string
	for i, f := range pl.Files {
		if i < 6 {
			first = append(first, f.VOD[len(pc.tag):])
		}
		if f.VOD == pl.Files[(i+1)%60].VOD {
			t.Fatalf("%s twice in a row at %d", f.VOD, i)
		}
	}
	sorted := slices.Clone(first)
	slices.Sort(sorted)
	if !slices.Equal(sorted, names) {
		t.Fatalf("the first round: %v", first)
	}
	again := pc.list(srv)
	if fmt.Sprint(again.Files) != fmt.Sprint(pl.Files) {
		t.Fatal("another order the second time")
	}
	ch, entries, err := pc.play().Load(r.ctx, pc.slug)
	if err != nil {
		t.Fatal(err)
	}
	slots := playout.ScheduleOf(ch, entries, pl.Epoch, pl.Epoch.Add(60*time.Hour), 0)
	if len(slots) != 60 {
		t.Fatalf("%d programmes in sixty hours", len(slots))
	}
	for i, s := range slots {
		if pc.tag+s.Entry.Title != pl.Files[i].VOD || !s.Start.Equal(pl.Epoch.Add(time.Duration(i)*time.Hour)) {
			t.Fatalf("programme %d: %s at %v, the list has %s", i, s.Entry.Title, s.Start, pl.Files[i].VOD)
		}
	}
}

// TestPlayoutSets: a Watch Folder, a series and a category as parts of a
// list: their titles are in it, in the set's order, between the titles
// picked by hand; a new file joins, one that is gone is dropped, and a list
// that did not change is not written.
func TestPlayoutSets(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "mf", 1)
	srv := pc.servers[0]
	var folder int64
	pc.scan(&folder, `INSERT INTO engine_watch_folders (server_id, path, kind) VALUES ($1, '/media/in', 'movie') RETURNING id`, srv)
	inFolder := func(name, dir string) {
		pc.file(name, srv, "h264")
		pc.exec(`UPDATE engine_vod_files SET watch_folder = $2, watch_dir = $3, name = $4 WHERE item_id = $1`, pc.ids[name], folder, dir, name+".mkv")
	}
	pc.file("hand", srv, "h264")
	inFolder("k2", "kids")
	inFolder("k10", "kids")
	inFolder("old", "kids/old")
	inFolder("top", "")
	titles := func() string {
		t.Helper()
		rows, err := r.st.Pool().Query(r.ctx, `SELECT v.title FROM playout_items i JOIN vod_items v ON v.id = i.item_id WHERE i.stream_id = $1 ORDER BY i.position`, pc.ch)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := ""
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out += s + " "
		}
		return out
	}
	save := func(items ...store.PlayoutItem) {
		t.Helper()
		if ok, err := r.st.SetChannelStreamServers(r.ctx, pc.ch, pc.servers); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if err := r.st.SavePlayout(r.ctx, pc.ch, items, true, "UTC"); err != nil {
			t.Fatal(err)
		}
	}
	set := func(dir string, rec bool, sort string) store.PlayoutItem {
		s := store.PlayoutSet{Kind: "folder", WatchFolder: folder, Dir: dir, Recursive: rec, Sort: sort}
		if !r.st.ValidPlayoutSet(r.ctx, &s) {
			t.Fatalf("set %+v is refused", s)
		}
		return store.PlayoutItem{Set: &s}
	}
	hand := store.PlayoutItem{ItemID: pc.ids["hand"]}
	save(set("kids", false, "name"), hand)
	if got, want := titles(), "k2 k10 hand "; got != want { // by name: 2 before 10
		t.Fatalf("a directory: %q, want %q", got, want)
	}
	save(hand, set("kids/", true, "name"))
	if got, want := titles(), "hand k2 k10 old "; got != want {
		t.Fatalf("with the ones below: %q, want %q", got, want)
	}
	save(hand, set("", true, "newest"))
	pc.exec(`UPDATE engine_vod_files SET ready_at = now() + interval '1 hour' WHERE item_id = $1`, pc.ids["k2"])
	if changed, err := r.st.RefreshPlayoutSets(r.ctx, pc.ch); err != nil || len(changed) != 1 {
		t.Fatal(changed, err)
	}
	if got := titles(); got[:8] != "hand k2 " || len(got) != len("hand k2 k10 old top ") {
		t.Fatalf("newest first: %q", got)
	}
	if changed, err := r.st.RefreshPlayoutSets(r.ctx, 0); err != nil || slices.Contains(changed, pc.ch) {
		t.Fatalf("nothing changed, but %v %v", changed, err)
	}
	// a new file joins, one that is gone is dropped; the channel plays what the list has
	inFolder("new", "kids")
	pc.exec(`DELETE FROM engine_vod_files WHERE item_id = $1`, pc.ids["old"])
	if changed, err := r.st.RefreshPlayoutSets(r.ctx, 0); err != nil || !slices.Contains(changed, pc.ch) {
		t.Fatal(changed, err)
	}
	got := titles()
	for _, want := range []string{"hand ", "k2 ", "k10 ", "top ", "new "} {
		if !contains(got, want) {
			t.Fatalf("after the change: %q has no %q", got, want)
		}
	}
	if contains(got, "old ") {
		t.Fatalf("after the change: %q", got)
	}
	if pl := pc.list(srv); len(pl.Files) != 5 {
		t.Fatalf("the server gets %d files", len(pl.Files))
	}
	sets, err := r.st.PlayoutSets(r.ctx, pc.ch)
	if err != nil || len(sets) != 1 || sets[0].Titles != 4 || sets[0].Position != 1 || sets[0].Label == "" {
		t.Fatalf("sets %+v, %v", sets, err)
	}
	// random: the same order every time
	save(set("", true, "random"))
	one := titles()
	save(set("", true, "random"))
	if two := titles(); one != two {
		t.Fatalf("random order: %q, then %q", one, two)
	}
	// a set of something that is not there is refused
	bad := store.PlayoutSet{Kind: "folder", WatchFolder: folder, Dir: "../x"}
	if r.st.ValidPlayoutSet(r.ctx, &bad) {
		t.Error("a directory outside the folder is taken")
	}
	bad = store.PlayoutSet{Kind: "series", ItemID: pc.ids["hand"]}
	if r.st.ValidPlayoutSet(r.ctx, &bad) {
		t.Error("a movie is taken as a series")
	}

	// a whole series in its order, and a category
	var series, cat int64
	pc.scan(&series, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', 'show', 'show') RETURNING id`, pc.lib)
	pc.scan(&cat, `INSERT INTO categories (name, category_type) VALUES ($1, 'vod') RETURNING id`, pc.tag)
	t.Cleanup(func() { pc.exec(`DELETE FROM categories WHERE id = $1`, cat) })
	episode := func(season, ep int) {
		var id int64
		pc.scan(&id, `INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, $2, $3) RETURNING id`, series, season, ep)
		pc.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, episode_id, container, source_url) VALUES ('', 0, 0, $1, $2, 'mp4', 'engine://x')`, series, id)
	}
	episode(2, 1)
	episode(1, 2)
	episode(1, 1)
	order := func() string {
		t.Helper()
		rows, err := r.st.Pool().Query(r.ctx, `SELECT COALESCE('s' || e.season || 'e' || e.episode, v.title) FROM playout_items i JOIN vod_items v ON v.id = i.item_id
			LEFT JOIN vod_episodes e ON e.id = i.episode_id WHERE i.stream_id = $1 ORDER BY i.position`, pc.ch)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := ""
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out += s + " "
		}
		return out
	}
	s := store.PlayoutSet{Kind: "series", ItemID: series}
	if !r.st.ValidPlayoutSet(r.ctx, &s) {
		t.Fatal("the series is refused")
	}
	save(store.PlayoutItem{Set: &s})
	if got, want := order(), "s1e1 s1e2 s2e1 "; got != want {
		t.Fatalf("the series: %q, want %q", got, want)
	}
	episode(2, 2)
	if _, err := r.st.RefreshPlayoutSets(r.ctx, pc.ch); err != nil {
		t.Fatal(err)
	}
	if got, want := order(), "s1e1 s1e2 s2e1 s2e2 "; got != want {
		t.Fatalf("with the new episode: %q, want %q", got, want)
	}
	pc.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, container, source_url) VALUES ('', 0, 0, $1, 'mp4', 'engine://y')`, pc.ids["top"])
	pc.exec(`INSERT INTO vod_item_categories (item_id, category_id) VALUES ($1, $3), ($2, $3)`, pc.ids["top"], series, cat)
	c := store.PlayoutSet{Kind: "category", CategoryID: int(cat)}
	if !r.st.ValidPlayoutSet(r.ctx, &c) {
		t.Fatal("the category is refused")
	}
	save(store.PlayoutItem{Set: &c})
	if got, want := order(), "s1e1 s1e2 s2e1 s2e2 top "; got != want { // by name: "show" before "top", a series in its order
		t.Fatalf("the category: %q, want %q", got, want)
	}
}

func contains(s, part string) bool {
	for i := 0; i+len(part) <= len(s); i++ {
		if (i == 0 || s[i-1] == ' ') && s[i:i+len(part)] == part {
			return true
		}
	}
	return false
}

// play is the guide, read anew.
func (p *playoutRig) play() *playout.Service { return playout.New(p.r.st, nil, nil) }

// TestPlayoutCopiesOverTheLink: the server is sent the copies its channels
// need and what it says about them arrives: here that it cannot make one
// (it does not have the file the panel lists for it), which the title shows.
func TestPlayoutCopiesOverTheLink(t *testing.T) {
	r := newRig(t)
	dir := t.TempDir()
	open := make(chan struct{})
	close(open)
	lb := r.addVODServer("copier", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), Media: fakeMedia{gate: open}, VariantPrebuild: -1})
	waitUntil(t, "the server reports copies", 10*time.Second, func() bool {
		s := r.e.vodServers(time.Now())[lb.id]
		return s.connected && s.st != nil && s.st.Copies != nil
	})
	pc := newPlayoutRig(r, "ml", 0)
	pc.servers = []int{int(lb.id)}
	pc.file("a", int(lb.id), "")
	pc.file("b", int(lb.id), "")
	pc.tracks("a", "h264", "aac:eng")
	pc.tracks("b", "hevc", "aac:eng")
	pc.save("a", "b")
	if err := r.st.SavePlayoutOptions(r.ctx, pc.ch, store.PlayoutOptions{Format: "h264/aac"}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the copy's state arrives", 20*time.Second, func() bool {
		c := pc.copies()
		return len(c) == 1 && c[0] == "b h264-aac-0 failed"
	})
	entries, _, err := r.st.CheckPlayout(r.ctx, pc.items("a", "b"), pc.servers, 0, store.PlayoutOptions{Format: "h264/aac"})
	if err != nil || entries[0].Skip != "" || entries[1].Skip != "copy_failed" {
		t.Fatalf("the check: %+v, %v", entries, err)
	}
	// no channel needs it any more: the server's list is empty again
	if err := r.st.SavePlayoutOptions(r.ctx, pc.ch, store.PlayoutOptions{}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the copy is wanted no more", 20*time.Second, func() bool {
		s := r.e.vodServers(time.Now())[lb.id]
		return len(pc.copies()) == 0 && s.st != nil && s.st.Copies != nil && len(s.st.Copies.States) == 0
	})
}
