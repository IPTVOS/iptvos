package streamlink

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/reachcheck"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The word for what the places saw.
func TestReachVerdict(t *testing.T) {
	plain := reachcheck.Target{Host: "play.example", Port: 80}
	secure := reachcheck.Target{Host: "play.example", Port: 443, TLS: true}
	mine, other := "198.51.100.10", "203.0.113.9"
	known := map[netip.Addr]bool{netip.MustParseAddr(mine): true}
	fine := func(t reachcheck.Target) reachcheck.Result {
		r := reachcheck.Result{Target: t, DNS: reachcheck.OK, V4: []string{mine}, Port: reachcheck.OK, HTTP: reachcheck.OK}
		if t.TLS {
			r.Cert = reachcheck.OK
		}
		return r
	}
	change := func(f func(r *reachcheck.Result)) func(reachcheck.Target) reachcheck.Result {
		return func(t reachcheck.Target) reachcheck.Result { r := fine(t); f(&r); return r }
	}
	down := change(func(r *reachcheck.Result) { r.Port, r.Cert, r.HTTP = reachcheck.Timeout, "", "" })
	gone := func(t reachcheck.Target) reachcheck.Result {
		return reachcheck.Result{Target: t, DNS: reachcheck.NoName}
	}
	cert := func(state string) func(reachcheck.Target) reachcheck.Result {
		return change(func(r *reachcheck.Result) {
			if r.TLS {
				r.Cert, r.HTTP = state, ""
			}
		})
	}
	away := change(func(r *reachcheck.Result) { r.V4, r.Port, r.Cert, r.HTTP = []string{other}, reachcheck.Refused, "", "" })
	type see = func(reachcheck.Target) reachcheck.Result
	for name, c := range map[string]struct {
		places  []see
		verdict string
		fine    int
	}{
		"fine":                 {[]see{fine, fine, fine}, VerdictFine, 3},
		"down":                 {[]see{down, down, down}, VerdictDown, 0},
		"from one place not":   {[]see{fine, down, fine}, VerdictPart, 2},
		"the name is gone":     {[]see{gone, gone}, VerdictNoName, 0},
		"gone at one place":    {[]see{gone, fine}, VerdictPart, 1},
		"certificate ran out":  {[]see{cert(reachcheck.Expired), cert(reachcheck.Expired)}, VerdictCertExpired, 0},
		"for another name":     {[]see{cert(reachcheck.WrongName)}, VerdictCertName, 0},
		"not trusted":          {[]see{cert(reachcheck.Untrusted)}, VerdictCertUntrusted, 0},
		"points somewhere":     {[]see{away, away}, VerdictElsewhere, 0},
		"another web server":   {[]see{change(func(r *reachcheck.Result) { r.HTTP = reachcheck.BadCode })}, VerdictNoAnswer, 0},
		"most places decide":   {[]see{down, down, gone}, VerdictDown, 0},
		"nobody could look":    {nil, VerdictUnknown, 0},
		"a mapped own address": {[]see{change(func(r *reachcheck.Result) { r.V4 = []string{"::ffff:" + mine} })}, VerdictFine, 1},
	} {
		res := &ReachChecks{}
		targets := []reachcheck.Target{plain, secure}
		for i, s := range c.places {
			res.Places = append(res.Places, ReachPlace{Server: uint32(i), Results: []reachcheck.Result{s(plain), s(secure)}})
		}
		res.judge(targets, known)
		if res.Verdict != c.verdict || res.Fine != c.fine {
			t.Errorf("%s: %s %d", name, res.Verdict, res.Fine)
		}
	}
	// one address of several is dead: the server is not down
	spare := reachcheck.Target{Host: "spare.example", Port: 80}
	judged := func(a, b see) *ReachChecks {
		res := &ReachChecks{Places: []ReachPlace{{Results: []reachcheck.Result{a(plain), b(spare)}}, {Server: 2, Results: []reachcheck.Result{a(plain), b(spare)}}}}
		res.judge([]reachcheck.Target{plain, spare}, known)
		return res
	}
	internal := change(func(r *reachcheck.Result) { r.V4, r.Port, r.HTTP = []string{"10.0.0.9"}, reachcheck.Internal, "" })
	noAnswer := change(func(r *reachcheck.Result) { r.HTTP = reachcheck.NoAnswer })
	for name, c := range map[string]struct {
		res              *ReachChecks
		verdict, address string
	}{
		"one is dead":                {judged(fine, down), VerdictAddressDown, "spare.example:80"},
		"both are":                   {judged(down, down), VerdictDown, "play.example:80"},
		"dead, and no name":          {judged(down, gone), VerdictDown, "play.example:80"},
		"dead, and no answer":        {judged(down, noAnswer), VerdictAddressDown, "play.example:80"},
		"one leads inside a network": {judged(fine, internal), VerdictElsewhere, "spare.example:80"},
	} {
		if c.res.Verdict != c.verdict || c.res.Address != c.address {
			t.Errorf("%s: %s about %s", name, c.res.Verdict, c.res.Address)
		}
	}
	// different answers are told, and addresses that are not the server's
	two := &ReachChecks{Places: []ReachPlace{{Results: []reachcheck.Result{fine(plain)}}, {Server: 2, Results: []reachcheck.Result{change(func(r *reachcheck.Result) { r.V4 = []string{other} })(plain)}}}}
	two.judge([]reachcheck.Target{plain}, known)
	two.Unused = []string{"spare.example:80"}
	if !slices.Equal(two.Differ, []string{"play.example"}) || !slices.Equal(two.Unknown, []string{other}) || two.Verdict != VerdictFine {
		t.Errorf("different answers: %+v", two)
	}
	// who may not see the addresses gets none of them
	if h := two.WithoutAddresses(); h.Unknown != nil || h.Differ != nil || h.Unused != nil || h.Address != "" || len(h.Places) != 2 || h.Places[1].Results != nil || h.Places[1].Server != 0 {
		t.Errorf("without addresses: %+v", h)
	}
}

// The panel looks itself and asks the others; one that is away is named.
func TestReachCheckRuns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	e := pickRig(t)
	e.hub = &uplink.Hub{}
	s := e.servers[1]
	s.PlayURL = srv.URL
	e.servers[1] = s
	s = e.servers[2]
	s.Name = "two"
	e.servers[2] = s
	e.live[2].rep.ReachCheck = true // and its control stream is gone
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := e.ReachCheck(ctx, 1)
	if err != nil || res.Verdict != VerdictFine || res.Fine != 1 || len(res.Places) != 1 || !slices.Equal(res.Silent, []string{"two"}) {
		t.Fatalf("%+v %v", res, err)
	}
	// asked again right away: the same look
	if again, err := e.ReachCheck(ctx, 1); err != nil || again != res {
		t.Errorf("again: %+v %v", again, err)
	}
	if _, err := e.ReachCheck(ctx, 9); err == nil {
		t.Error("a server that is not there")
	}
	// an answer nobody asked for, or of another length, is dropped
	e.onReachCheck(2, uplink.ReachCheckAnswer{Ref: "x", Results: make([]reachcheck.Result, 1)})
}

// Looked at are the addresses viewers are sent to now. A spare one that is
// dead is named, and says nothing about the server.
func TestReachCheckUsed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := l.Addr().String()
	l.Close()
	reseller := int64(9)
	good := PlayAddress{ID: 1, ServerID: 1, URL: srv.URL, Enabled: true, State: AddrOK}
	bad := func(a PlayAddress) PlayAddress {
		a.ID, a.ServerID, a.State, a.Enabled = 2, 1, AddrFailed, true
		return a
	}
	for name, c := range map[string]struct {
		list    []PlayAddress
		verdict string
		unused  []string
	}{
		"a spare one is dead":           {[]PlayAddress{good, bad(PlayAddress{URL: "http://" + dead})}, VerdictFine, []string{dead}},
		"a reseller's name is gone":     {[]PlayAddress{good, bad(PlayAddress{URL: "http://gone.invalid", ResellerID: &reseller})}, VerdictFine, []string{"gone.invalid:80"}},
		"dead, and not known to be yet": {[]PlayAddress{good, {ID: 2, ServerID: 1, URL: "http://" + dead, Enabled: true, State: AddrPending}}, VerdictAddressDown, nil},
		"the only one is dead":          {[]PlayAddress{bad(PlayAddress{URL: "http://" + dead})}, VerdictDown, nil}, // viewers are sent there all the same
	} {
		e := pickRig(t)
		e.hub = &uplink.Hub{}
		e.addrs = map[uint32][]PlayAddress{1: c.list}
		s := e.servers[1]
		s.PlayURL = c.list[0].URL // the first enabled general one
		e.servers[1] = s
		res, err := e.ReachCheck(context.Background(), 1)
		if err != nil || res.Verdict != c.verdict || !slices.Equal(res.Unused, c.unused) {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
}

// A play name that leads to an internal address: nobody connects, neither the
// panel nor a server it asks.
func TestReachCheckInternal(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	port := strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port)
	reseller := int64(9)
	e := pickRig(t)
	e.hub = &uplink.Hub{}
	s := e.servers[1]
	s.SSHHost, s.RelayAddr, s.PlayURL = "10.20.30.40", "127.0.0.1:8445", ""
	e.servers[1] = s
	for name, a := range map[string]PlayAddress{
		"a name":               {URL: "http://localhost:" + port},
		"a reseller's address": {URL: "http://127.0.0.1:" + port, ResellerID: &reseller},
	} {
		a.ID, a.ServerID, a.Enabled, a.State = 1, 1, true, AddrOK
		e.addrs, e.reachAsks.busy = map[uint32][]PlayAddress{1: {a}}, nil
		res, err := e.ReachCheck(context.Background(), 1)
		if err != nil || hits.Load() != 0 || res.Verdict != VerdictElsewhere {
			t.Errorf("%s: %+v %v, %d connections", name, res, err, hits.Load())
		}
		if own := e.reachTargets(1).own; len(own) != 1 || !own[netip.MustParseAddr("10.20.30.40")] {
			t.Errorf("%s: a connection is allowed to %v", name, own)
		}
	}
}

// Several servers have a finding at once: one is looked at after another, and
// each of them is.
func TestReachDiagnoseTurns(t *testing.T) {
	var now, most atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		most.Store(max(most.Load(), now.Add(1)))
		time.Sleep(100 * time.Millisecond)
		now.Add(-1)
	}))
	defer srv.Close()
	e := pickRig(t)
	pool, err := pgxpool.New(context.Background(), "postgres://nobody@127.0.0.1:1/none") // nothing is saved here
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	e.hub, e.d = &uplink.Hub{}, db{pool: pool}
	e.reach.finds.open = map[reachPairKey]*reachOpen{}
	for lb := uint32(1); lb <= 2; lb++ {
		s := e.servers[lb]
		s.PlayURL = srv.URL
		e.servers[lb] = s
		k := reachPairKey{lb, netKey{64500, "ES"}}
		e.reach.finds.open[k] = &reachOpen{id: int64(lb), key: k}
	}
	e.reachDiagnose(context.Background(), time.Now())
	done := func() (n int) {
		e.reach.mu.Lock()
		defer e.reach.mu.Unlock()
		for _, f := range e.reach.finds.open {
			if f.checks != nil && f.checks.Verdict == VerdictFine {
				n++
			}
		}
		return n
	}
	for end := time.Now().Add(10 * time.Second); done() < 2 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if done() != 2 || most.Load() != 1 {
		t.Errorf("looked at %d of 2 servers, %d at once", done(), most.Load())
	}
}

// A server's answer is taken only for what it was asked.
func TestReachCheckAnswers(t *testing.T) {
	target := reachcheck.Target{Host: "play.example", Port: 80}
	got := cleanResults([]reachcheck.Target{target}, []reachcheck.Result{{Target: reachcheck.Target{Host: "other.example", Port: 1}, DNS: "<b>",
		V4: []string{"nonsense", "192.0.2.1"}, Port: reachcheck.OK}})
	if len(got) != 1 || got[0].Target != target || got[0].DNS != reachcheck.Failed || !slices.Equal(got[0].V4, []string{"192.0.2.1"}) || got[0].Fine() {
		t.Fatalf("%+v", got)
	}
}
