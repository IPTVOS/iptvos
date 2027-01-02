package streamlink

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestPlayoutGuideIsTheServersList: the guide of a custom channel is what its
// source server plays. The programmes are the files the server is sent, in
// their order and with their exact length; a title whose file is on another
// server, one without a copy and one with other codecs than the list are in
// neither, and the check says why.
func TestPlayoutGuideIsTheServersList(t *testing.T) {
	r := newRig(t)
	ctx, pool := r.ctx, r.st.Pool()
	tag := strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	q := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	bg := func(sql string, args ...any) {
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), sql, args...) })
	}
	var lib int
	q(&lib, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, "pg-"+tag)
	bg(`DELETE FROM vod_libraries WHERE id = $1`, lib)
	bg(`DELETE FROM engine_vod_files WHERE source_ref LIKE $1`, "pg-"+tag+"%")
	server := func(name string) (id int) {
		q(&id, `INSERT INTO engine_servers (name, play_url, relay_addr, capacity, status) VALUES ($1, 'https://play.example', '', 0, 'active') RETURNING id`, name+tag)
		bg(`DELETE FROM engine_servers WHERE id = $1`, id)
		return id
	}
	a, b := server("pg-a"), server("pg-b")
	title := func(name string) (id int64) {
		q(&id, `INSERT INTO vod_items (library_id, kind, folder, title, runtime) VALUES ($1, 'movie', $2, $2, 90) RETURNING id`, lib, name)
		return id
	}
	file := func(id int64, home int, name, codec string, dur float64) {
		t.Helper()
		media := any(nil)
		if codec != "" {
			media = `{"video":{"codec":"` + codec + `","width":1920,"height":1080},"audio":[{"codec":"aac","lang":""}]}`
		}
		if _, err := pool.Exec(ctx, `INSERT INTO engine_vod_files (kind, source, source_ref, file_id, state, duration, item_id, ready_at, home_lb, media)
			VALUES ('movie', 'path', $1, $2, 'ready', $3, $4, now(), $5, $6)`, "pg-"+tag+name, name+tag, dur, id, home, media); err != nil {
			t.Fatal(err)
		}
	}
	first, both, elsewhere, none, codec, last := title("First"), title("Both"), title("Elsewhere"), title("None"), title("Codec"), title("Last")
	file(first, a, "first", "h264", 5400.5)
	file(both, a, "both-a", "h264", 61.234)
	file(both, b, "both-b", "h264", 61.5) // newer, but not on the source server
	file(elsewhere, b, "else", "h264", 1000)
	file(codec, a, "codec", "hevc", 1000)
	file(last, a, "last", "h264", 30.75)
	// the way the library stores it: whole minutes
	if _, err := r.st.Pool().Exec(ctx, `INSERT INTO vod_files (rel_path, size, mtime, item_id, container, source_url, duration_ms)
		SELECT '', 0, 0, item_id, 'mp4', 'engine://' || id, 90 * 60000 FROM engine_vod_files WHERE source_ref LIKE $1`, "pg-"+tag+"%"); err != nil {
		t.Fatal(err)
	}

	slug := "247-pg-" + tag
	st, err := r.st.CreateStream(ctx, store.NewStream{Name: slug, Slug: slug, SourceURL: playout.SourcePrefix, StreamType: "live", EPGChannelID: playout.EPGPrefix + slug})
	if err != nil {
		t.Fatal(err)
	}
	bg(`DELETE FROM streams WHERE id = $1`, st.ID)
	if ok, err := r.st.SetChannelStreamServers(ctx, st.ID, []int{b, a}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	var items []store.PlayoutItem
	for _, id := range []int64{first, both, elsewhere, none, codec, last} {
		items = append(items, store.PlayoutItem{ItemID: id})
	}
	if err := r.st.SavePlayout(ctx, st.ID, items, true, "UTC"); err != nil {
		t.Fatal(err)
	}

	sent := func() *uplink.Playout {
		t.Helper()
		if err := r.e.Build(ctx); err != nil {
			t.Fatal(err)
		}
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		for _, c := range r.e.chans {
			if c.ID == chanID(st.ID) {
				return c.Sources[0].Playout
			}
		}
		return nil
	}
	pl := sent() // a has most of the files, though b is first in the list
	want := []uplink.PlayoutFile{{VOD: "first" + tag, DurationMS: 5400500}, {VOD: "both-a" + tag, DurationMS: 61234}, {VOD: "last" + tag, DurationMS: 30750}}
	if pl == nil || fmt.Sprint(pl.Files) != fmt.Sprint(want) {
		t.Fatalf("sent %+v, want %+v", pl, want)
	}

	svc := playout.New(r.st, nil, nil)
	guide, err := svc.Programmes(ctx, []string{playout.EPGPrefix + slug}, pl.Epoch, pl.Epoch.Add(24*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(guide) < 2*len(want) {
		t.Fatalf("%d programmes in the guide of a day", len(guide))
	}
	names, at := []string{"First", "Both", "Last"}, pl.Epoch
	for i, p := range guide {
		f := pl.Files[i%len(want)]
		stop := at.Add(time.Duration(f.DurationMS) * time.Millisecond)
		if p.Title != names[i%len(want)] || !p.Start.Equal(at) || !p.Stop.Equal(stop) {
			t.Fatalf("programme %d: %s %v – %v, the server plays %s %v – %v", i, p.Title, p.Start, p.Stop, names[i%len(want)], at, stop)
		}
		at = stop
	}
	ch, entries, err := svc.Load(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	if ch.DurationMS != 5400500+61234+30750 || ch.Items != len(items) {
		t.Errorf("the loop: %d titles, %d ms", ch.Items, ch.DurationMS)
	}
	var got []string
	for _, e := range entries {
		got = append(got, fmt.Sprint(e.Check.Status, e.Check.Reasons))
	}
	if w := "[ok[] ok[] skip[other_server] skip[no_file] skip[codec] ok[]]"; fmt.Sprint(got) != w {
		t.Errorf("checks %v, want %s", got, w)
	}

	// the operator's source server decides, even when most files are elsewhere
	if _, err := pool.Exec(ctx, `UPDATE engine_channel_servers SET is_source = true WHERE stream_id = $1 AND server_id = $2`, st.ID, b); err != nil {
		t.Fatal(err)
	}
	want = []uplink.PlayoutFile{{VOD: "both-b" + tag, DurationMS: 61500}, {VOD: "else" + tag, DurationMS: 1000000}}
	if pl = sent(); pl == nil || fmt.Sprint(pl.Files) != fmt.Sprint(want) {
		t.Fatalf("with a source server: sent %+v, want %+v", pl, want)
	}
	// titles not saved yet are checked the same way
	draft, _, err := r.st.CheckPlayout(ctx, items, []int{a, b}, 0, store.PlayoutOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var skips []string
	for _, e := range draft {
		skips = append(skips, e.Skip)
	}
	if w := []string{"", "", "other_server", "no_file", "codec", ""}; fmt.Sprintf("%q", skips) != fmt.Sprintf("%q", w) {
		t.Errorf("before saving: %q, want %q", skips, w)
	}
}

// TestPlayoutCodecsApplyOnce: what is in the files is reported one by one
// after they are ready. A running channel's list does not change with each
// report, only once, when all its files are known; the check before saving
// says what is known by then.
func TestPlayoutCodecsApplyOnce(t *testing.T) {
	// no rounds beside the test: one would write its older copy of a file's row
	// over what the test reports about it
	r := newRig(t, func(o *Options) { o.Tick = time.Hour })
	pc := newPlayoutRig(r, "po", 1)
	srv := pc.servers[0]
	for _, n := range []string{"a", "b", "c", "d"} {
		pc.file(n, srv, "")
	}
	pc.save("a", "b", "c", "d")
	all := fmt.Sprint(pc.vods("a", "b", "c", "d"))
	if got := pc.sent(srv); got != all {
		t.Fatalf("at first: %s, want %s", got, all)
	}
	for _, x := range [][2]string{{"a", "h264"}, {"b", "hevc"}, {"c", "h264"}} {
		pc.media(x[0], x[1])
		if got := pc.sent(srv); got != all {
			t.Fatalf("after the report about %s: %s, want %s", x[0], got, all)
		}
	}
	draft, _, err := r.st.CheckPlayout(r.ctx, pc.items("a", "b"), pc.servers, 0, store.PlayoutOptions{})
	if err != nil || draft[1].Skip != "codec" {
		t.Fatalf("the check: %+v, %v", draft, err)
	}
	pc.media("d", "hevc")
	if got, want := pc.sent(srv), fmt.Sprint(pc.vods("a", "c")); got != want {
		t.Fatalf("all known: %s, want %s", got, want)
	}
	// decided: a file nothing is known about yet changes nothing for the others
	pc.file("e", srv, "")
	pc.save("a", "b", "c", "d", "e")
	if got, want := pc.sent(srv), fmt.Sprint(pc.vods("a", "c", "e")); got != want {
		t.Fatalf("one more, not reported: %s, want %s", got, want)
	}
	pc.media("e", "hevc")
	if got, want := pc.sent(srv), fmt.Sprint(pc.vods("a", "c")); got != want {
		t.Fatalf("it is reported: %s, want %s", got, want)
	}
}

// TestPlayoutCodecNeverReported: a file that is never reported, the first one
// here, holds the codec check up for half an hour, not for good.
func TestPlayoutCodecNeverReported(t *testing.T) {
	r := newRig(t)
	pc := newPlayoutRig(r, "pn", 1)
	srv := pc.servers[0]
	pc.file("a", srv, "")
	pc.file("b", srv, "h264")
	pc.file("c", srv, "hevc")
	pc.save("a", "b", "c")
	if got, want := pc.sent(srv), fmt.Sprint(pc.vods("a", "b", "c")); got != want {
		t.Fatalf("at first: %s, want %s", got, want)
	}
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE playout_channels SET codecs_from = codecs_from - interval '31 minutes' WHERE stream_id = $1`, pc.ch); err != nil {
		t.Fatal(err)
	}
	if got, want := pc.sent(srv), fmt.Sprint(pc.vods("a", "b")); got != want {
		t.Fatalf("half an hour later: %s, want %s", got, want)
	}
}

// TestPlayoutFailsOver: each server of a custom channel is sent the titles it
// has. When the one with the most of them goes away, the next one with files
// plays its own (not a server before it in the list that has none), the guide
// says what it plays, and the list of a server that runs the channel does not
// change; when the first is back, it plays again. Both only after a while: a
// control stream that drops for a moment changes nothing.
func TestPlayoutFailsOver(t *testing.T) {
	grace, settled := playoutGrace.Swap(int64(4*time.Second)), playoutSettled.Swap(int64(6*time.Second))
	t.Cleanup(func() { playoutGrace.Store(grace); playoutSettled.Store(settled) })
	r := newRig(t)
	pc := newPlayoutRig(r, "pf", 0)
	l1, l2, l3 := r.addServer("one"), r.addServer("two"), r.addServer("three")
	waitUntil(t, "three servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[l1.id].Connected && s[l2.id].Connected && s[l3.id].Connected
	})
	pc.servers = []int{int(l1.id), int(l2.id), int(l3.id)} // two has no file
	pc.file("a", int(l1.id), "h264")
	pc.file("b", int(l1.id), "h264")
	pc.file("c", int(l3.id), "h264")
	pc.file("d", int(l1.id), "h264")
	pc.file("e", int(l3.id), "h264")
	pc.save("a", "b", "c", "d", "e")
	r.e.Replan(r.ctx)
	first, third := fmt.Sprint(pc.vods("a", "b", "d")), fmt.Sprint(pc.vods("c", "e"))
	state := func(when string, source *testLB, titles string, lists map[*testLB]string) {
		t.Helper()
		waitUntil(t, when, 15*time.Second, func() bool {
			for l, want := range lists {
				if want != pc.gets(l) || (routeOf(l, pc.ch) == "seed") != (l == source) {
					return false
				}
			}
			return true
		})
		waitUntil(t, when+": the guide", 5*time.Second, func() bool { return pc.guide(3) == titles })
	}
	state("one plays", l1, "a b d", map[*testLB]string{l1: first, l2: first, l3: third})
	source := func() uint32 { return r.e.Plans()[pc.ch].Source }
	stays := func(when string, want *testLB, d time.Duration) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if got := source(); got != want.id {
				t.Fatalf("%s: server %d plays, want %d", when, got, want.id)
			}
		}
	}
	for range 2 { // away for a moment
		l1.kill()
		stays("a short drop", l1, time.Second)
		l1.restart()
		stays("back at once", l1, time.Second)
	}
	l1.kill()
	stays("not away for long yet", l1, 2*time.Second)
	state("one is away", l3, "c e c", map[*testLB]string{l2: first, l3: third})
	l1.restart()
	stays("one is only just back", l3, 3*time.Second)
	state("one is back", l1, "a b d", map[*testLB]string{l1: first, l2: first, l3: third})
}

// playoutRig is a custom channel of movies in the files of its servers.
type playoutRig struct {
	r       *rig
	tag     string
	lib     int
	ch      int64
	slug    string
	servers []int
	ids     map[string]int64
}

func newPlayoutRig(r *rig, name string, servers int) *playoutRig {
	r.t.Helper()
	p := &playoutRig{r: r, tag: name + strconv.FormatInt(time.Now().UnixNano()%1e9, 10), ids: map[string]int64{}}
	p.slug = "247-" + p.tag
	p.scan(&p.lib, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, p.tag)
	st, err := r.st.CreateStream(r.ctx, store.NewStream{Name: p.slug, Slug: p.slug, SourceURL: playout.SourcePrefix, StreamType: "live", EPGChannelID: playout.EPGPrefix + p.slug})
	if err != nil {
		r.t.Fatal(err)
	}
	p.ch = st.ID
	r.t.Cleanup(func() {
		for sql, arg := range map[string]any{`DELETE FROM streams WHERE id = $1`: p.ch, `DELETE FROM engine_vod_files WHERE source_ref LIKE $1`: p.tag + "%",
			`DELETE FROM vod_libraries WHERE id = $1`: p.lib} {
			_, _ = r.st.Pool().Exec(context.Background(), sql, arg)
		}
	})
	for i := range servers {
		var id int
		p.scan(&id, `INSERT INTO engine_servers (name, play_url, relay_addr, capacity, status) VALUES ($1, 'https://play.example', '', 0, 'active') RETURNING id`, fmt.Sprint(p.tag, i))
		p.servers = append(p.servers, id)
		r.t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM engine_servers WHERE id = $1`, id) })
	}
	return p
}

func (p *playoutRig) scan(dst any, sql string, args ...any) {
	p.r.t.Helper()
	if err := p.r.st.Pool().QueryRow(p.r.ctx, sql, args...).Scan(dst); err != nil {
		p.r.t.Fatal(err)
	}
}

// file makes a movie of an hour with a ready file; codec "" = not reported.
func (p *playoutRig) file(name string, home int, codec string) {
	p.r.t.Helper()
	var id, f int64
	p.scan(&id, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', $2, $2) RETURNING id`, p.lib, name)
	p.ids[name] = id
	p.scan(&f, `INSERT INTO engine_vod_files (kind, source, source_ref, file_id, state, duration, item_id, ready_at, home_lb)
		VALUES ('movie', 'path', $1, $1, 'ready', 3600, $2, now(), $3) RETURNING id`, p.tag+name, id, home)
	if codec != "" {
		p.media(name, codec)
	}
}

func (p *playoutRig) media(name, codec string) {
	p.r.t.Helper()
	if _, err := p.r.st.Pool().Exec(p.r.ctx, `UPDATE engine_vod_files SET media = jsonb_build_object('video', jsonb_build_object('codec', $2::text)) WHERE item_id = $1`, p.ids[name], codec); err != nil {
		p.r.t.Fatal(err)
	}
}

func (p *playoutRig) items(names ...string) (out []store.PlayoutItem) {
	for _, n := range names {
		out = append(out, store.PlayoutItem{ItemID: p.ids[n]})
	}
	return out
}

func (p *playoutRig) save(names ...string) {
	p.r.t.Helper()
	if ok, err := p.r.st.SetChannelStreamServers(p.r.ctx, p.ch, p.servers); err != nil || !ok {
		p.r.t.Fatal(ok, err)
	}
	if err := p.r.st.SavePlayout(p.r.ctx, p.ch, p.items(names...), true, "UTC"); err != nil {
		p.r.t.Fatal(err)
	}
}

func (p *playoutRig) vods(names ...string) (out []string) {
	for _, n := range names {
		out = append(out, p.tag+n)
	}
	return out
}

// sent is the list a server would get now.
func (p *playoutRig) sent(server int) string {
	p.r.t.Helper()
	if err := p.r.e.Build(p.r.ctx); err != nil {
		p.r.t.Fatal(err)
	}
	p.r.e.mu.Lock()
	defer p.r.e.mu.Unlock()
	return files(p.r.e.chanInfo[chanID(p.ch)].Playout.list(uint32(server)))
}

// gets is the list a connected server was sent last ("?": another one than
// the engine has for it).
func (p *playoutRig) gets(l *testLB) string {
	e := p.r.e
	e.mu.Lock()
	defer e.mu.Unlock()
	pl := e.chanInfo[chanID(p.ch)].Playout.list(l.id)
	for _, c := range e.chans {
		if c.ID != chanID(p.ch) || e.live[l.id] == nil {
			continue
		}
		c.Sources = []uplink.Source{{URL: playoutPrefix, Playout: pl}}
		if b, _ := json.Marshal([]uplink.Channel{c}); sha256.Sum256(b) == e.live[l.id].chanHash {
			return files(pl)
		}
	}
	return "?"
}

func files(pl *uplink.Playout) string {
	if pl == nil {
		return "none"
	}
	out := []string{}
	for _, f := range pl.Files {
		out = append(out, f.VOD)
	}
	return fmt.Sprint(out)
}

// TestPlayoutFixedTimes: titles with a fixed time are in the guide when the
// servers play them, and an agent that does not know them is not given the
// channel.
func TestPlayoutFixedTimes(t *testing.T) {
	p := newPlayoutRig(newRig(t), "fixed", 2)
	for _, n := range []string{"one", "two", "news", "late"} {
		p.file(n, p.servers[0], "h264")
	}
	p.save("one", "two", "news", "late") // names its server
	items := p.items("one", "two", "news", "late")
	items[2].At = "20:15"
	items[3].At, items[3].Days = "20:15", 1<<4 // Fridays
	if err := p.r.st.SavePlayout(p.r.ctx, p.ch, items, true, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	p.sent(p.servers[0])
	p.r.e.mu.Lock()
	pl := p.r.e.chanInfo[chanID(p.ch)].Playout.list(uint32(p.servers[0]))
	p.r.e.mu.Unlock()
	if pl == nil || pl.Zone != "Europe/Berlin" || len(pl.Files) != 4 || pl.Files[2].At != "20:15" || pl.Files[3].Days != 1<<4 || pl.Files[0].At != "" {
		t.Fatalf("sent %+v", pl)
	}
	old := p.servers[1]
	if _, err := p.r.st.Pool().Exec(p.r.ctx, `UPDATE engine_servers SET protocol = $2 WHERE id = $1`, old, timetable.Protocol-1); err != nil {
		t.Fatal(err)
	}
	conf := chanConf{Mode: seed.Single, Dist: seed.Weighted, Servers: []chanServer{{ID: uint32(p.servers[0]), Source: true}, {ID: uint32(old)}}}
	var refused oldServers
	if err := p.r.e.d.setChannelConf(p.r.ctx, p.ch, conf); !errors.As(err, &refused) {
		t.Errorf("a server with an old agent: %v", err)
	}
	conf.Servers = conf.Servers[:1]
	if err := p.r.e.d.setChannelConf(p.r.ctx, p.ch, conf); err != nil {
		t.Error(err)
	}
	c := uplink.Channel{Sources: []uplink.Source{{URL: playoutPrefix, Playout: pl}}}
	if _, ok := forProtocol(c, timetable.Protocol-1); ok || needProtocol(c) != timetable.Protocol {
		t.Error("an older agent gets the channel")
	}
	zone, err := time.LoadLocation(pl.Zone)
	if err != nil {
		t.Fatal(err)
	}
	titles := make([]timetable.Title, len(pl.Files))
	for i, f := range pl.Files {
		titles[i] = timetable.Title{Dur: time.Duration(f.DurationMS) * time.Millisecond, At: f.At, Days: f.Days}
	}
	tab := timetable.New(pl.Epoch, zone, titles)
	ch, entries, err := playout.New(p.r.st, nil, nil).Load(p.r.ctx, p.slug)
	if err != nil {
		t.Fatal(err)
	}
	slots := playout.Schedule(ch.Epoch, ch.Zone, entries, pl.Epoch, pl.Epoch.Add(8*24*time.Hour), 0)
	fixed := 0
	for i, sl := range slots {
		s, ok := tab.At(sl.Start)
		if !ok || !s.Start.Equal(sl.Start) || !s.End.Equal(sl.Stop) || s.Title != sl.Entry.Position {
			t.Fatalf("slot %d: guide %d %v – %v, server %+v", i, sl.Entry.Position, sl.Start, sl.Stop, s)
		}
		if at := sl.Start.In(zone); sl.Entry.Position >= 2 {
			fixed++
			if at.Format("15:04") != "20:15" || (at.Weekday() == time.Friday) != (sl.Entry.Position == 3) {
				t.Errorf("title %d at %v", sl.Entry.Position, at)
			}
		}
	}
	if fixed != 8 {
		t.Errorf("%d fixed airings in 8 days of %d", fixed, len(slots))
	}
}

// guide is the titles of the channel's first n hours.
func (p *playoutRig) guide(n int) string {
	p.r.t.Helper()
	var epoch time.Time
	p.scan(&epoch, `SELECT epoch FROM playout_channels WHERE stream_id = $1`, p.ch)
	list, err := playout.New(p.r.st, nil, nil).Programmes(p.r.ctx, []string{playout.EPGPrefix + p.slug}, epoch, epoch.Add(time.Duration(n)*time.Hour), n)
	if err != nil {
		p.r.t.Fatal(err)
	}
	out := []string{}
	for _, x := range list {
		out = append(out, x.Title)
	}
	return strings.Join(out, " ")
}
