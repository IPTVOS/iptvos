package streamlink

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
)

// Viewers of the tests: where GeoIP puts their addresses.
const (
	viewerDE  = "192.0.2.10"    // DE, network 64500
	viewerDE2 = "192.0.2.11"    // DE, network 64501
	viewerTR  = "198.51.100.10" // TR, network 64510
	viewerLAN = "10.0.0.5"      // unknown
)

// preferRig is pickRig with n servers, each carrying channel 1, and a GeoIP
// database of the addresses above.
func preferRig(t *testing.T, n uint32) *Engine {
	t.Helper()
	e := pickRig(t)
	e.addrRR = map[string]uint64{}
	e.orders["c1"] = nil
	for id := uint32(1); id <= n; id++ {
		e.orders["c1"] = append(e.orders["c1"], id)
		e.servers[id] = Server{ID: id, Status: StatusActive, PlayURL: "http://lb" + strconv.Itoa(int(id)) + ".example.test"}
		e.live[id] = &lbLive{connected: true, repAt: time.Now(), carry: map[string]bool{"c1": true},
			rep: uplink.Report{Protocol: uplink.ProtocolVersion, Host: &uplink.HostLoad{}}}
	}
	e.o.Country = func(ip string) string {
		return map[string]string{viewerDE: "DE", viewerDE2: "DE", viewerTR: "TR"}[ip]
	}
	e.o.ASN = func(ip string) (int64, string) {
		return map[string]int64{viewerDE: 64500, viewerDE2: 64501, viewerTR: 64510}[ip], "Example"
	}
	return e
}

func (e *Engine) rule(id uint32, mode string, asns []int64, countries ...string) {
	s := e.servers[id]
	s.PreferMode, s.PreferCountries, s.PreferASNs = mode, countries, asns
	e.servers[id] = s
}

func (e *Engine) full(id uint32, on bool) {
	s := e.servers[id]
	s.Capacity = 0
	if on {
		s.Capacity = 1
		e.live[id].rep.Viewers, e.live[id].rep.Sessions = 1, []uplink.ReportSession{{Session: "x", Line: 9999, Channel: 1, IP: "203.0.113.1"}}
	}
	e.servers[id] = s
}

// goes is the servers two viewers from ip get on channel 1, in order ("-":
// refused).
func goes(t *testing.T, e *Engine, line int64, ip string) string {
	t.Helper()
	out := []string{}
	for i := 0; i < 2; i++ {
		lb, _, _, _, err := e.issue(line, 0, ip, 1, 0, time.Now())
		if errors.Is(err, ErrNoServer) {
			out = append(out, "-")
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, strconv.Itoa(int(lb)))
	}
	return strings.Join(out, " ")
}

func TestPreferOrder(t *testing.T) {
	e := preferRig(t, 4)
	e.rule(1, PreferOnly, nil, "DE")
	e.rule(2, PreferFirst, nil, "TR", "GR")
	// 3 and 4 take everybody
	check := func(what, ip, want string) {
		t.Helper()
		if got := goes(t, e, 7, ip); got != want {
			t.Errorf("%s: servers %s, want %s", what, got, want)
		}
	}
	check("the country's only server", viewerDE, "1 1")
	check("the country's preferred server", viewerTR, "2 2")
	check("an unknown viewer: the servers without a rule in turn", viewerLAN, "3 4")

	e.full(2, true)
	check("the preferred server is full: those without a rule", viewerTR, "3 4")
	e.full(2, false)
	e.live[2].connected = false
	check("… or away", viewerTR, "3 4")
	e.live[2].connected = true

	e.full(3, true)
	e.full(4, true)
	check("others go to a prefer server at the end", viewerLAN, "2 2")
	e.full(2, true)
	check("… and never to an only server", viewerLAN, "- -")
	check("its own viewers still play", viewerDE, "1 1")
	e.full(1, true)
	for _, id := range []uint32{2, 3, 4} {
		e.full(id, false)
	}
	check("the only server is full: its viewers go on elsewhere", viewerDE, "3 4")
}

// A provider's server comes before its country's.
func TestPreferNetwork(t *testing.T) {
	e := preferRig(t, 3)
	e.rule(2, PreferFirst, nil, "DE")
	e.rule(3, PreferFirst, []int64{64500})
	if got := goes(t, e, 7, viewerDE); got != "3 3" {
		t.Errorf("the provider's server: %s", got)
	}
	if got := goes(t, e, 7, viewerDE2); got != "2 2" {
		t.Errorf("another provider of the country: %s", got)
	}
	if got := goes(t, e, 7, viewerTR); got != "1 1" {
		t.Errorf("neither: %s", got)
	}
}

// Within a group the distribution goes on as without rules, whoever asks in
// between.
func TestPreferKeepsTheTurn(t *testing.T) {
	e := preferRig(t, 4)
	e.rule(1, PreferFirst, nil, "DE")
	e.rule(2, PreferFirst, nil, "DE")
	var de, others []uint32
	for i := 0; i < 4; i++ {
		for ip, to := range map[string]*[]uint32{viewerDE: &de, viewerTR: &others} {
			lb, _, _, _, err := e.issue(int64(100+i), 0, ip, 1, 0, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			*to = append(*to, lb)
		}
	}
	if !slices.Equal(de, []uint32{1, 2, 1, 2}) || !slices.Equal(others, []uint32{3, 4, 3, 4}) {
		t.Errorf("DE %v, others %v", de, others)
	}
}

// Without the GeoIP database a rule cannot be checked: nobody is locked out
// by it, and the servers without one come first.
func TestPreferWithoutGeoIP(t *testing.T) {
	e := preferRig(t, 2)
	e.rule(1, PreferOnly, nil, "DE")
	e.rule(2, PreferOnly, nil, "TR")
	if got := goes(t, e, 7, viewerLAN); got != "- -" {
		t.Errorf("with the database, an unknown viewer: %s", got)
	}
	country := e.o.Country
	e.o.Country = func(string) string { return "" }
	e.o.GeoReady = func() (bool, bool) { return false, true }
	if got := goes(t, e, 7, viewerLAN); got != "1 2" {
		t.Errorf("without it, only servers alone: %s", got)
	}
	e.rule(2, "", nil)
	if got := goes(t, e, 7, viewerLAN); got != "2 2" {
		t.Errorf("without it, beside a server without a rule: %s", got)
	}
	// the network database is missing: the country still counts, and a rule by
	// country alone stays strict
	e.o.Country, e.o.GeoReady = country, func() (bool, bool) { return true, false }
	e.rule(2, PreferOnly, []int64{64510})
	if got := goes(t, e, 7, viewerDE); got != "1 1" {
		t.Errorf("no network database, by country: %s", got)
	}
	if got := goes(t, e, 7, viewerTR); got != "2 2" {
		t.Errorf("no network database, by network: %s", got)
	}
}

// Staff previews play from every server, and so does what one server alone
// may serve (only: its recording).
func TestPreferNotForStaffAndRecordings(t *testing.T) {
	e := preferRig(t, 2)
	e.rule(1, PreferOnly, nil, "DE")
	e.rule(2, PreferOnly, nil, "DE")
	if got := goes(t, e, PreviewLine, viewerTR); got != "1 2" {
		t.Errorf("a staff preview: %s", got)
	}
	if got := goes(t, e, 7, viewerTR); got != "- -" {
		t.Errorf("a viewer: %s", got)
	}
	if lb, _, _, _, err := e.issue(7, 0, viewerTR, 1, 2, time.Now(), true); err != nil || lb != 2 {
		t.Errorf("the recording's server: %d %v", lb, err)
	}
}

func TestPreferArchive(t *testing.T) {
	e := preferRig(t, 3)
	hold := func(id uint32, first, last int64) {
		e.live[id].rep.Record = &uplink.RecordReport{Archives: []uplink.RecordArchive{{Channel: "c1", First: first, Last: last}}}
	}
	hold(1, 1000, 9000) // the timeshift server
	hold(2, 1000, 5000)
	hold(3, 3000, 9000)
	e.planView = map[string]*seed.Plan{"c1": {Timeshift: "1"}}
	now := time.Now()
	at := func(ip string, from, to int64) uint32 {
		t.Helper()
		p := e.placeOfViewer(7, e.o.Country(ip), netip.MustParseAddr(ip))
		return e.archiveServerFor("c1", from, to, viewerAt{}, p, now)
	}
	if got := at(viewerDE, 2000, 3000); got != 1 {
		t.Errorf("no rules: %d", got)
	}
	e.rule(1, PreferOnly, nil, "TR")
	e.rule(2, PreferFirst, nil, "DE")
	if got := at(viewerDE, 2000, 3000); got != 2 {
		t.Errorf("both hold it: %d, want the viewer's server 2", got)
	}
	if got := at(viewerDE, 4000, 6000); got != 3 {
		t.Errorf("2 holds only a part: %d, want 3", got)
	}
	if got := at(viewerTR, 2000, 3000); got != 1 {
		t.Errorf("the timeshift server's own viewer: %d", got)
	}
	if got := at(viewerDE, 2000, 9000); got != 1 {
		t.Errorf("1 alone holds all of it: %d", got)
	}
	// a hole in the timeshift server's: the rest is longer elsewhere, but 1 alone holds the start
	e.live[1].rep.Record.Archives = []uplink.RecordArchive{{Channel: "c1", First: 1000, Last: 2500}, {Channel: "c1", First: 3000, Last: 9000}}
	hold(2, 2700, 9000)
	if got := at(viewerDE, 2000, 9000); got != 1 {
		t.Errorf("1 alone holds the start: %d", got)
	}
	e.live[2].rep.Record, e.live[3].rep.Record = nil, nil
	if got := at(viewerDE, 2000, 3000); got != 1 {
		t.Errorf("1 alone has the recording: %d", got)
	}
}

func TestPreferTitles(t *testing.T) {
	e := preferRig(t, 2)
	e.dist = string(seed.Weighted)
	e.rule(1, PreferOnly, nil, "DE")
	e.rule(2, PreferFirst, nil, "TR")
	home := uint32(1)
	const own, remote = 42, 43
	e.vod.byNum = map[uint64]VODFile{uint64(vodMovieOffset + own): {Home: &home}}
	e.live[1].rep.VOD, e.live[2].rep.VOD = &uplink.VODStatus{Library: true}, &uplink.VODStatus{Cache: true}
	e.remoteTitles = func(context.Context, int64, int64) (RemoteTitle, error) {
		return RemoteTitle{ItemID: remote, Servers: []int{1, 2}, Container: "mp4",
			Source: func(context.Context) (vodremote.Source, error) { return vodremote.Source{}, nil }}, nil
	}
	play := func(ip string, item int64) (string, bool, error) {
		t.Helper()
		dest, _, found, err := e.VODPlayURL(context.Background(), 7, 0, ip, item, 0, false)
		host, _, _ := strings.Cut(strings.TrimPrefix(dest, "http://"), "/")
		return host, found, err
	}
	for _, item := range []int64{own, remote} {
		if h, _, err := play(viewerDE, item); h != "lb1.example.test" || err != nil {
			t.Errorf("title %d, DE: %s %v", item, h, err)
		}
		if h, _, err := play(viewerTR, item); h != "lb2.example.test" || err != nil {
			t.Errorf("title %d, TR: %s %v", item, h, err)
		}
	}
	e.live[2].connected = false
	if _, found, err := play(viewerTR, own); !found || !errors.Is(err, ErrNoServer) {
		t.Errorf("only another region's server has the file: %v %v", found, err)
	}
	if _, found, err := play(viewerTR, remote); found || err != nil {
		t.Errorf("a playlist title: %v %v, want the panel to pass it on", found, err)
	}
}

func TestPreferCheck(t *testing.T) {
	ok := preferIn{Mode: PreferOnly, Countries: []string{"de", "DE", " tr"}, ASNs: []int64{64500, 64500, 4294967295}}
	if err := ok.check(); err != nil || !slices.Equal(ok.Countries, []string{"DE", "TR"}) || !slices.Equal(ok.ASNs, []int64{64500, 4294967295}) {
		t.Errorf("%+v %v", ok, err)
	}
	off := preferIn{Countries: []string{"DE"}, ASNs: []int64{1}}
	if err := off.check(); err != nil || len(off.Countries)+len(off.ASNs) != 0 {
		t.Errorf("everybody: %+v %v", off, err)
	}
	many := make([]int64, maxPreferASNs+1)
	for i := range many {
		many[i] = int64(i + 1)
	}
	for _, in := range []preferIn{{Mode: "never", Countries: []string{"DE"}}, {Mode: PreferOnly}, {Mode: PreferFirst, Countries: []string{"Germany"}},
		{Mode: PreferFirst, ASNs: []int64{0}}, {Mode: PreferFirst, ASNs: []int64{-5}}, {Mode: PreferFirst, ASNs: []int64{1 << 32}}, {Mode: PreferOnly, ASNs: many}} {
		if err := in.check(); !errors.Is(err, errBadServer) {
			t.Errorf("%+v: %v", in, err)
		}
	}
}

// The setting over the API: kept, read by the engine at once, untouched by
// the other settings; a proxy server has none.
func TestPreferAPI(t *testing.T) {
	r := newRig(t)
	id := r.addrServer("prefers", "http://192.0.2.60")
	path := "/api/admin/engine/servers/" + strconv.Itoa(int(id))
	if c := r.call("PUT", path+"/prefer", map[string]any{"mode": "only", "countries": []string{"de"}, "asns": []int64{64500}}, nil); c != http.StatusNoContent {
		t.Fatalf("save: %d", c)
	}
	if c := r.call("PUT", path, map[string]any{"name": "renamed", "play_url": "http://192.0.2.60"}, nil); c != http.StatusNoContent {
		t.Fatalf("the other settings: %d", c)
	}
	r.e.mu.Lock()
	s := r.e.servers[id]
	r.e.mu.Unlock()
	if s.Name != "renamed" || s.PreferMode != PreferOnly || !slices.Equal(s.PreferCountries, []string{"DE"}) || !slices.Equal(s.PreferASNs, []int64{64500}) {
		t.Fatalf("the engine's server: %+v", s)
	}
	var page struct{ Server ServerView }
	if c := r.call("GET", path, nil, &page); c != http.StatusOK || page.Server.PreferMode != PreferOnly || page.Server.Detail == nil || page.Server.Detail.GeoCountry {
		t.Fatalf("the page (no GeoIP here): %d %+v", c, page.Server.Detail)
	}
	if c := r.call("PUT", path+"/prefer", map[string]any{"mode": "only"}, nil); c != http.StatusBadRequest {
		t.Errorf("nobody at all: %d", c)
	}
	if c := r.call("PUT", path+"/prefer", map[string]any{"mode": ""}, nil); c != http.StatusNoContent {
		t.Errorf("everybody: %d", c)
	}
	if s, err := r.e.d.server(r.ctx, id); err != nil || s.PreferMode != "" || len(s.PreferCountries)+len(s.PreferASNs) != 0 {
		t.Errorf("everybody: %+v %v", s, err)
	}
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE engine_servers SET prefer_mode = 'only' WHERE id = $1`, int32(id)); err == nil {
		t.Error("the database took a rule without viewers")
	}
	proxy, err := r.e.d.create(r.ctx, serverIn{Name: "front", PlayURL: "http://192.0.2.61", Role: RoleProxy})
	if err != nil {
		t.Fatal(err)
	}
	if c := r.call("PUT", "/api/admin/engine/servers/"+strconv.Itoa(int(proxy.ID))+"/prefer",
		map[string]any{"mode": "prefer", "countries": []string{"DE"}}, nil); c != http.StatusBadRequest {
		t.Errorf("a proxy server: %d", c)
	}
	if c := r.call("PUT", "/api/admin/engine/servers/99999/prefer", map[string]any{"mode": ""}, nil); c != http.StatusNotFound {
		t.Errorf("no such server: %d", c)
	}
}
