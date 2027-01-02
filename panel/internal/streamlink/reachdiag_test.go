package streamlink

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"
	"time"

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
	// different answers are told, and addresses that are not the server's
	two := &ReachChecks{Places: []ReachPlace{{Results: []reachcheck.Result{fine(plain)}}, {Server: 2, Results: []reachcheck.Result{change(func(r *reachcheck.Result) { r.V4 = []string{other} })(plain)}}}}
	two.judge([]reachcheck.Target{plain}, known)
	if !slices.Equal(two.Differ, []string{"play.example"}) || !slices.Equal(two.Unknown, []string{other}) || two.Verdict != VerdictFine {
		t.Errorf("different answers: %+v", two)
	}
	// who may not see the addresses gets none of them
	if h := two.WithoutAddresses(); h.Unknown != nil || h.Differ != nil || h.Address != "" || len(h.Places) != 2 || h.Places[1].Results != nil || h.Places[1].Server != 0 {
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

// A server's answer is taken only for what it was asked.
func TestReachCheckAnswers(t *testing.T) {
	target := reachcheck.Target{Host: "play.example", Port: 80}
	got := cleanResults([]reachcheck.Target{target}, []reachcheck.Result{{Target: reachcheck.Target{Host: "other.example", Port: 1}, DNS: "<b>",
		V4: []string{"nonsense", "192.0.2.1"}, Port: reachcheck.OK}})
	if len(got) != 1 || got[0].Target != target || got[0].DNS != reachcheck.Failed || !slices.Equal(got[0].V4, []string{"192.0.2.1"}) || got[0].Fine() {
		t.Fatalf("%+v", got)
	}
}
