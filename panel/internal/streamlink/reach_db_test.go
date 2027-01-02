package streamlink

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// TestReachDB: the arrivals of two hours, a network that stops arriving, a
// panel restart in the middle, the page's answers, the end and the cleanup.
func TestReachDB(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		for _, q := range []string{`DELETE FROM reach_quarters`, `DELETE FROM reach_findings`, `DELETE FROM reach_networks`,
			`DELETE FROM engine_servers WHERE name LIKE 'reach-%'`, `DELETE FROM settings WHERE key = 'engine_reach'`} {
			if _, err := pool.Exec(context.Background(), q); err != nil {
				t.Log(err)
			}
		}
	}
	clean()
	t.Cleanup(clean)
	var ids []uint32
	for _, n := range []string{"reach-1", "reach-2"} {
		var id int32
		if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, status, play_url) VALUES ($1, 'active', '') RETURNING id`, n).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, uint32(id))
	}
	start := func() *Engine {
		e := pickRig(t)
		e.o.Pool, e.d, e.hub = pool, db{pool: pool}, &uplink.Hub{}
		e.o.ASN = func(string) (int64, string) { return 0, "" }
		e.servers, e.live = map[uint32]Server{}, map[uint32]*lbLive{}
		for i, id := range ids {
			e.servers[id] = Server{ID: id, Name: "reach-" + strconv.Itoa(i+1), Status: StatusActive, Role: RoleLB}
			e.live[id] = &lbLive{connected: true, rep: uplink.Report{TellsArrivals: true}}
		}
		return e
	}
	e := start()
	now := time.Now().Truncate(15 * time.Minute).Add(-3 * time.Hour)
	// a minute: every network's lines are sent once in ten minutes
	minute := func(bad bool) {
		r := &e.reach
		r.mu.Lock()
		m := now.Unix() / 60
		for _, id := range ids {
			r.server(id).samples[m] = 6
		}
		for n, asn := range []int64{64500, 64501} {
			for i := int(m % 10); i < 40; i += 10 {
				for _, id := range ids {
					r.count(id, netKey{asn, "ES"}, "Example Net "+strconv.FormatInt(asn, 10), reachEnded{lb: id, line: uint64(1000*n + i + 1),
						at: now.Add(-time.Minute), failed: bad && n == 0 && id == ids[0], delay: 200 * time.Millisecond})
				}
			}
		}
		r.mu.Unlock()
		now = now.Add(time.Minute)
		e.reachFlush(ctx, now)
		e.reachCheck(ctx, now)
	}
	open := func() []ReachFindingRow {
		t.Helper()
		list, err := e.d.findings(ctx, `WHERE ended_at IS NULL`)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	for range 120 {
		minute(false)
	}
	if l := open(); len(l) != 0 {
		t.Fatalf("too early: %+v", l)
	}
	for range 20 {
		minute(true)
	}
	l := open()
	if len(l) != 1 || l[0].Server != ids[0] || l[0].ASN != 64500 || l[0].Country != "ES" || l[0].Network != "Example Net 64500" || l[0].State != ReachGone ||
		len(l[0].Lines) != 40 || l[0].LineCount != 40 || len(l[0].Others) != 1 || l[0].Others[0].Arrived != 40 {
		t.Fatalf("the finding: %+v", l)
	}
	id := l[0].ID
	for i := 0; l[0].Checks == nil && i < 100; i++ { // the look runs beside
		time.Sleep(50 * time.Millisecond)
		l = open()
	}
	if c := l[0].Checks; c == nil || c.Verdict != VerdictUnknown { // these servers have no address
		t.Fatalf("the look: %+v", c)
	}

	// the panel restarts: the finding goes on, and is not found twice
	e = start()
	for range 20 {
		minute(true)
	}
	if l := open(); len(l) != 1 || l[0].ID != id || l[0].Checks == nil {
		t.Fatalf("after a restart: %+v", l)
	}

	// the page
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	a := api{e: e, b: b}
	get := func(h http.HandlerFunc, q url.Values, out any, viewer bool) {
		t.Helper()
		rq := httptest.NewRequest("GET", "/x?"+q.Encode(), nil)
		if viewer {
			rq = rq.WithContext(WithoutAddresses(rq.Context()))
		}
		w := httptest.NewRecorder()
		h(w, rq)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	var over struct {
		Findings []ReachFindingView `json:"findings"`
		Servers  []ReachServer      `json:"servers"`
	}
	get(a.reachOverview, nil, &over, false)
	if len(over.Findings) != 1 || over.Findings[0].Lines != 40 || over.Findings[0].Server != "reach-1" || len(over.Servers) != 2 || !over.Servers[0].Follows {
		t.Fatalf("overview: %+v", over)
	}
	var nets struct {
		Rows      []ReachNetwork `json:"rows"`
		Countries []string       `json:"countries"`
	}
	get(a.reachNetworks, url.Values{"hours": {"24"}}, &nets, false)
	if len(nets.Rows) != 4 || nets.Rows[0].State != ReachGone || nets.Rows[0].ASN != 64500 || nets.Rows[0].Arrived >= nets.Rows[0].Sent ||
		nets.Rows[1].DelayMS != 200 || nets.Rows[1].Network == "" || !slices.Equal(nets.Countries, []string{"ES"}) {
		t.Fatalf("networks: %+v", nets)
	}
	get(a.reachNetworks, url.Values{"hours": {"24"}, "q": {"as64501"}, "server": {strconv.Itoa(int(ids[1]))}}, &nets, false)
	if len(nets.Rows) != 1 || nets.Rows[0].ServerID != ids[1] {
		t.Fatalf("filtered: %+v", nets)
	}
	var hist struct {
		Step   int          `json:"step"`
		Points []ReachPoint `json:"points"`
	}
	get(a.reachHistory, url.Values{"hours": {"24"}, "server": {strconv.Itoa(int(ids[0]))}, "asn": {"64500"}, "country": {"ES"}}, &hist, true)
	sent, arrived := 0, 0
	for _, p := range hist.Points {
		sent, arrived = sent+p.Sent, arrived+p.Arrived
	}
	if hist.Step != 900 || len(hist.Points) != 97 || sent < 300 || arrived >= sent || arrived < 200 {
		t.Fatalf("history: %d parts, %d of %d", len(hist.Points), arrived, sent)
	}
	get(a.reachHistory, url.Values{"hours": {"720"}, "asn": {"64500"}, "country": {"ES"}}, &hist, true)
	if hist.Step != 6*3600 || len(hist.Points) > 122 {
		t.Fatalf("a month: %d parts of %d", len(hist.Points), hist.Step)
	}
	lines, more, found, err := e.ReachFindingLines(ctx, id)
	if err != nil || !found || more || len(lines) != 40 || lines[0] != 1 {
		t.Fatalf("lines: %v %v %v %v", lines, more, found, err)
	}

	// it arrives again
	for range 17 {
		minute(false)
	}
	done, err := e.d.findings(ctx, `WHERE ended_at IS NOT NULL`)
	if err != nil || len(done) != 1 || done[0].EndedWhy != "recovered" {
		t.Fatalf("the end: %+v %v", done, err)
	}

	// a quarter written twice is added up, one of a removed server left out
	q := now.Truncate(15 * time.Minute)
	row := reachRow{Server: ids[0], ASN: 64999, Country: "DE", Quarter: q, Sent: 5, Arrived: 4, DelayMS: 100}
	gone := row
	gone.Server = 1 << 30
	for range 2 {
		if err := e.d.saveReach(ctx, []reachRow{row, gone}, map[int64]string{64999: "Nine"}); err != nil {
			t.Fatal(err)
		}
	}
	base, err := e.d.reachBase(ctx, now.Add(-24*time.Hour))
	if err != nil || base[reachPairKey{ids[0], netKey{64999, "DE"}}] != (reachBase{10, 8}) {
		t.Fatalf("added up: %+v %v", base, err)
	}
	// limits saved when starts were counted
	for raw, want := range map[string]ReachSettings{
		`{"on":true,"min_viewers":20,"drop_pct":90,"min_starts":25,"fail_pct":50,"min_ips":5}`:   DefaultReach,
		`{"on":false,"min_viewers":30,"drop_pct":80,"min_starts":200,"fail_pct":60,"min_ips":8}`: {false, 30, 80, 80, 60, 8},
		`{"on":true,"min_viewers":20,"drop_pct":90,"min_starts":5,"fail_pct":50,"min_ips":1}`:    {true, 20, 90, 5, 50, 1},
		`{"on":true,"min_viewers":20,"drop_pct":90,"min_sent":25,"fail_pct":50,"min_lines":3}`:   {true, 20, 90, 25, 50, 3},
	} {
		if err := e.d.setSetting(ctx, settingReach, raw); err != nil {
			t.Fatal(err)
		}
		if got, err := e.ReachSettings(ctx); err != nil || got != want {
			t.Errorf("%s: %+v %v, want %+v", raw, got, err, want)
		}
	}
	if err := e.SetReachSettings(ctx, ReachSettings{true, 20, 90, 12, 50, 4}); err != nil {
		t.Fatal(err)
	}
	if got, err := e.ReachSettings(ctx); err != nil || got.MinSent != 12 || got.MinLines != 4 {
		t.Errorf("saved: %+v %v", got, err)
	}
	// the cleanup: at most so many rows, whole quarters, and nothing older
	count := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM reach_quarters`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := e.d.pruneReach(ctx, now.Add(-24*time.Hour), 10); err != nil || count() > 10 || count() < 5 {
		t.Fatalf("bounded: %d %v", count(), err)
	}
	if rest, err := e.d.findings(ctx, ``); err != nil || len(rest) != 1 {
		t.Fatalf("a finding of today went with the oldest quarters: %+v %v", rest, err)
	}
	if err := e.d.pruneReach(ctx, now.Add(time.Hour), 1000); err != nil || count() != 0 {
		t.Fatalf("old rows: %d %v", count(), err)
	}
	if rest, err := e.d.findings(ctx, ``); err != nil || len(rest) != 0 {
		t.Fatalf("old findings: %+v %v", rest, err)
	}
}

// What the watch costs with 50,000 viewers of 2,000 networks on ten
// servers: the part under the engine's lock, and the check of a minute.
func BenchmarkReach(b *testing.B) {
	setup := func(b *testing.B) (*Engine, time.Time) {
		e := pickRig(&testing.T{})
		now := time.Unix(1_800_000_000, 0)
		e.servers, e.live = map[uint32]Server{}, map[uint32]*lbLive{}
		for id := uint32(1); id <= 10; id++ {
			e.servers[id] = Server{ID: id}
			l := &lbLive{connected: true, repAt: now, rep: uplink.Report{TellsArrivals: true}}
			for i := range 5000 {
				l.rep.Sessions = append(l.rep.Sessions, uplink.ReportSession{Line: uint64(i), IP: simIP(int(id), i).String()})
			}
			e.live[id] = l
		}
		e.o.ASN = func(ip string) (int64, string) {
			n := int64(0)
			for _, c := range ip {
				n = (n*31 + int64(c)) % 2000
			}
			return n + 1, "Net"
		}
		e.o.Country = func(string) string { return "DE" }
		return e, now
	}
	b.Run("sample under the lock", func(b *testing.B) {
		e, now := setup(b)
		for i := range 7500 { // 50,000 viewers that start a channel every five minutes: 45 s of them
			e.tokens = append(e.tokens, issued{line: uint64(i), ch: 1, nonce: uint64(i + 1), lb: uint32(1 + i%10), ip: simIP(1+i%10, i), at: now.Add(-time.Duration(i%44) * time.Second)})
		}
		for b.Loop() {
			e.reach.at = time.Time{}
			e.reachSample(now)
		}
	})
	b.Run("look", func(b *testing.B) {
		e, now := setup(b)
		r := &e.reach
		r.base = map[reachPairKey]reachBase{}
		names := map[uint32]string{}
		for i := range 50000 {
			lb := uint32(1 + i%10)
			r.count(lb, netKey{int64(1 + i/10%2000), "DE"}, "Net", reachEnded{lb: lb, line: uint64(i), at: now.Add(-time.Minute)})
			names[lb] = "lb"
			r.server(lb).samples[now.Unix()/60-1] = 6
		}
		b.ReportMetric(float64(len(r.pairs)), "pairs")
		for b.Loop() {
			r.look(now, DefaultReach, names)
		}
	})
}
