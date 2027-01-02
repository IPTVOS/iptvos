package streamlink

// Where the trouble is (Monitor › Reach): the panel and the other stream
// servers look at a server's play addresses – does the name resolve, does the
// port take a connection, is the certificate valid and for this name, does a
// stream server answer (internal/engine/reachcheck) – and the results are put
// into one word. It is done for a server with an open finding (again every
// reachDiagEvery), one server after another, and when the operator asks. It
// only looks. Looked at are the addresses viewers are sent to now: that a
// spare one is dead says nothing about the server.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/reachcheck"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

const (
	reachPlaces    = 10               // servers asked at most
	reachAskWait   = 25 * time.Second // for their answers
	reachCheckKeep = 30 * time.Second // a result is used again this long
)

// Verdicts: what the places saw, in one word (admin.re_where_<verdict>).
const (
	VerdictFine          = "fine"           // everything is fine from every place
	VerdictPart          = "part"           // from some places, not from others
	VerdictNoName        = "no_name"        // the name does not resolve
	VerdictElsewhere     = "elsewhere"      // it resolves to addresses that are not the server's
	VerdictDown          = "down"           // none of its addresses takes a connection
	VerdictAddressDown   = "address_down"   // this one does not, another does
	VerdictCertExpired   = "cert_expired"   // the certificate ran out
	VerdictCertName      = "cert_name"      // it is for another name
	VerdictCertUntrusted = "cert_untrusted" // it is not trusted
	VerdictNoAnswer      = "no_answer"      // the port is open, no stream server answers
	VerdictUnknown       = "unknown"        // nobody could look
)

// ReachPlace is what one place saw of the addresses.
type ReachPlace struct {
	Server  uint32              `json:"server"` // 0: the panel
	Name    string              `json:"name"`
	Results []reachcheck.Result `json:"results"`
}

// ReachChecks is a look at a server's play addresses from all places.
type ReachChecks struct {
	At      time.Time    `json:"at"`
	Verdict string       `json:"verdict"`
	Address string       `json:"address,omitempty"` // the address the verdict is about (none: all are fine)
	Fine    int          `json:"fine"`              // of Places, those from where that address was fine
	Places  []ReachPlace `json:"places"`
	Silent  []string     `json:"silent,omitempty"` // servers that were asked and did not answer in time
	// Differ: names that resolve to different addresses at different places.
	Differ []string `json:"differ,omitempty"`
	// Unknown: addresses a name resolves to that the panel does not know as
	// this server's.
	Unknown []string `json:"unknown,omitempty"`
	// Unused: addresses that were not looked at, because no viewer is sent
	// there now (the panel's own check of the play addresses failed).
	Unused []string `json:"unused,omitempty"`
}

// WithoutAddresses is the result for who may not see the servers' addresses.
func (c *ReachChecks) WithoutAddresses() *ReachChecks {
	if c == nil {
		return nil
	}
	return &ReachChecks{At: c.At, Verdict: c.Verdict, Fine: c.Fine, Places: make([]ReachPlace, len(c.Places)), Silent: c.Silent}
}

// reachAsks are the questions that wait for the servers' answers, and the
// last result per server (its own lock).
type reachAsks struct {
	mu   sync.Mutex
	asks map[string]*reachAsk
	busy map[uint32]*reachRun
	turn sync.Mutex // reachDiagnose asks about one server after another
}

type reachAsk struct {
	n   int // the targets asked for
	got map[uint32]chan []reachcheck.Result
}

type reachRun struct {
	done chan struct{}
	res  *ReachChecks
}

// onReachCheck takes a server's answer (the hub's).
func (e *Engine) onReachCheck(lb uint32, ans uplink.ReachCheckAnswer) {
	a := &e.reachAsks
	a.mu.Lock()
	defer a.mu.Unlock()
	if q := a.asks[ans.Ref]; q != nil && len(ans.Results) == q.n {
		if c := q.got[lb]; c != nil {
			select {
			case c <- ans.Results:
			default:
			}
		}
	}
}

// reachScope is what a look at a server's play addresses needs to know.
type reachScope struct {
	targets []reachcheck.Target
	unused  []string            // addresses nobody is sent to now
	known   map[netip.Addr]bool // the IP addresses the panel knows of these servers
	own     map[netip.Addr]bool // the internal ones of them a connection is allowed to
}

// reachTargets are the addresses viewers of server lb are sent to now: its
// own, and those of its proxies (e.mu held).
func (e *Engine) reachTargets(lb uint32) reachScope {
	sc := reachScope{known: map[netip.Addr]bool{}, own: map[netip.Addr]bool{}}
	add := func(id uint32) {
		for a := range e.serverAddrSet(e.servers[id], e.live[id]) {
			sc.known[a] = true
		}
		// An internal address counts as the server's own when its agent comes
		// from there or the operator wrote it. A reseller's play address does
		// not make it one, and this machine's loopback is another machine's too.
		for _, a := range e.serverOwnInternal(id) {
			sc.own[a] = true
		}
		put := func(host, port string, tls bool) {
			n, err := strconv.Atoi(port)
			t := reachcheck.Target{Host: host, Port: n, TLS: tls}
			if err == nil && t.Valid() && len(sc.targets) < reachcheck.MaxTargets && !slices.Contains(sc.targets, t) {
				sc.targets = append(sc.targets, t)
			}
		}
		// as addressFor chooses: the usable ones, and play_url for whom no
		// general one is usable
		var urls []string
		general := false
		for _, a := range e.addrs[id] {
			if a.usable() {
				urls, general = append(urls, a.URL), general || a.general()
			}
		}
		if u := e.servers[id].PlayURL; !general && u != "" {
			urls = append([]string{u}, urls...)
		}
		for _, a := range e.addrs[id] {
			if name := net.JoinHostPort(a.host(), portOf(a.URL)); a.Enabled && !slices.Contains(urls, a.URL) && !slices.Contains(sc.unused, name) {
				sc.unused = append(sc.unused, name)
			}
		}
		for _, u := range urls {
			host, port := (PlayAddress{URL: u}).host(), portOf(u)
			tls := len(u) > 8 && u[:8] == "https://"
			put(host, port, tls)
			// HTTP and HTTPS are both served on their own ports (playscheme.go)
			if !tls && port == "80" && e.servesHTTPS(id, host, time.Now()) {
				put(host, "443", true)
			}
		}
	}
	if e.mayGoDirect(lb, "") {
		add(lb)
	}
	for _, p := range e.proxies[lb] {
		add(p.Proxy)
	}
	return sc
}

// serverOwnInternal are the internal addresses of server id a check may
// connect to (e.mu held).
func (e *Engine) serverOwnInternal(id uint32) (out []netip.Addr) {
	s := e.servers[id]
	relay, _, _ := net.SplitHostPort(s.RelayAddr)
	at := []string{e.hub.Addr(id), s.SSHHost, relay}
	if s.Role == RoleMain {
		at = append(at, hostOf(e.o.LinkHost), publicHost(e.o.PublicURL))
	}
	for _, v := range at {
		if a, err := netip.ParseAddr(v); err == nil && reachcheck.IsInternal(a) && !a.Unmap().IsLoopback() && !a.Unmap().IsLinkLocalUnicast() && !a.IsUnspecified() {
			out = append(out, a.Unmap())
		}
	}
	for _, a := range e.addrs[id] {
		if ip, err := netip.ParseAddr(a.host()); err == nil && a.ResellerID == nil && reachcheck.IsInternal(ip) {
			out = append(out, ip.Unmap())
		}
	}
	if len(e.addrs[id]) == 0 {
		if ip, err := netip.ParseAddr((PlayAddress{URL: s.PlayURL}).host()); err == nil && reachcheck.IsInternal(ip) {
			out = append(out, ip.Unmap())
		}
	}
	return out
}

// ReachCheck looks at server lb's play addresses from the panel and from the
// other servers. Who asks while it runs, or shortly after, gets the same
// result.
func (e *Engine) ReachCheck(ctx context.Context, lb uint32) (*ReachChecks, error) {
	a := &e.reachAsks
	a.mu.Lock()
	if run := a.busy[lb]; run != nil {
		a.mu.Unlock()
		select {
		case <-run.done:
			return run.res, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	e.mu.Lock()
	s, ok := e.servers[lb]
	var sc reachScope
	type place struct {
		id   uint32
		name string
	}
	var ask []place
	if ok {
		sc = e.reachTargets(lb)
		for id, l := range e.live {
			if id != lb && l.connected && l.rep.ReachCheck && e.servers[id].Status == StatusActive {
				ask = append(ask, place{id, e.servers[id].Name})
			}
		}
	}
	e.mu.Unlock()
	targets := sc.targets
	if !ok {
		a.mu.Unlock()
		return nil, errNotFound
	}
	run := &reachRun{done: make(chan struct{})}
	if a.busy == nil {
		a.busy, a.asks = map[uint32]*reachRun{}, map[string]*reachAsk{}
	}
	a.busy[lb] = run
	slices.SortFunc(ask, func(x, y place) int { return int(x.id) - int(y.id) })
	ask = ask[:min(len(ask), reachPlaces)]
	var b [12]byte
	_, _ = rand.Read(b[:])
	ref := hex.EncodeToString(b[:])
	q := &reachAsk{n: len(targets), got: map[uint32]chan []reachcheck.Result{}}
	for _, p := range ask {
		q.got[p.id] = make(chan []reachcheck.Result, 1)
	}
	a.asks[ref] = q
	a.mu.Unlock()

	// not the asker's context: who closes the page takes nobody's result away
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), reachAskWait)
		defer cancel()
		res := &ReachChecks{At: time.Now(), Places: []ReachPlace{}, Unused: sc.unused}
		if len(targets) > 0 {
			own := make([]string, 0, len(sc.own))
			for a := range sc.own {
				own = append(own, a.String())
			}
			slices.Sort(own)
			for _, p := range ask {
				if !e.hub.Send(p.id, uplink.Message{Type: uplink.MsgReachCheck, ReachCheck: &uplink.ReachCheckRequest{Ref: ref, Targets: targets, Own: own}}) {
					q.got[p.id] <- nil
				}
			}
			here, check := ReachPlace{Results: make([]reachcheck.Result, len(targets))}, e.o.reachChecker(sc.own)
			var wg sync.WaitGroup
			for i, t := range targets {
				wg.Add(1)
				go func() {
					defer wg.Done()
					here.Results[i] = check.Check(ctx, t)
				}()
			}
			wg.Wait()
			// the panel cannot always reach its own server's public address
			// from inside (NAT without hairpin): that it does not says nothing
			if s.Role != RoleMain || !slices.ContainsFunc(here.Results, func(r reachcheck.Result) bool { return !r.Fine() }) {
				res.Places = append(res.Places, here)
			}
			for _, p := range ask {
				var list []reachcheck.Result
				select {
				case list = <-q.got[p.id]:
				case <-ctx.Done():
				}
				if list == nil {
					res.Silent = append(res.Silent, p.name)
					continue
				}
				res.Places = append(res.Places, ReachPlace{Server: p.id, Name: p.name, Results: cleanResults(targets, list)})
			}
		}
		res.judge(targets, sc.known)
		a.mu.Lock()
		delete(a.asks, ref)
		a.mu.Unlock()
		run.res = res
		close(run.done)
		time.AfterFunc(reachCheckKeep, func() {
			a.mu.Lock()
			if a.busy[lb] == run {
				delete(a.busy, lb)
			}
			a.mu.Unlock()
		})
	}()
	select {
	case <-run.done:
		return run.res, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (o Options) reachChecker(own map[netip.Addr]bool) reachcheck.Checker {
	return reachcheck.Checker{Roots: o.AddrRoots, Own: own}
}

// cleanResults bounds what a server sent: it answers for the targets it was
// asked about, and its addresses are addresses.
func cleanResults(targets []reachcheck.Target, list []reachcheck.Result) []reachcheck.Result {
	addrs := func(in []string) (out []string) {
		for _, a := range in {
			if ip, err := netip.ParseAddr(a); err == nil && len(out) < reachcheck.MaxAddrs {
				out = append(out, ip.WithZone("").String())
			}
		}
		return out
	}
	word := func(s string) string {
		switch s {
		case "", reachcheck.OK, reachcheck.NoName, reachcheck.DNSError, reachcheck.Refused, reachcheck.Timeout, reachcheck.Internal, reachcheck.Expired,
			reachcheck.WrongName, reachcheck.Untrusted, reachcheck.NoAnswer, reachcheck.BadCode:
			return s
		}
		return reachcheck.Failed
	}
	out := make([]reachcheck.Result, len(targets))
	for i, r := range list[:min(len(list), len(targets))] {
		out[i] = reachcheck.Result{Target: targets[i], DNS: word(r.DNS), V4: addrs(r.V4), V6: addrs(r.V6), Port: word(r.Port), Cert: word(r.Cert),
			NotAfter: r.NotAfter, HTTP: word(r.HTTP), Status: r.Status, MS: r.MS}
	}
	return out
}

// judge puts what the places saw into one word: of the address that is worst
// off, the one fewest places find fine. That the server is down is said only
// when no place got a connection to any of them.
func (c *ReachChecks) judge(targets []reachcheck.Target, known map[netip.Addr]bool) {
	if len(targets) == 0 || len(c.Places) == 0 {
		c.Verdict = VerdictUnknown
		return
	}
	c.Verdict, c.Fine = VerdictFine, len(c.Places)
	for i, t := range targets {
		fine, why := 0, map[string]int{}
		answers, mine := map[string]bool{}, false
		for _, p := range c.Places {
			r := p.Results[i]
			if r.DNS == reachcheck.OK {
				answers[answerKey(r)] = true
				for _, a := range append(slices.Clone(r.V4), r.V6...) {
					if ip, err := netip.ParseAddr(a); err == nil && known[ip.Unmap()] {
						mine = true
					} else if !slices.Contains(c.Unknown, a) {
						c.Unknown = append(c.Unknown, a)
					}
				}
			}
			if r.Fine() {
				fine++
			} else {
				why[failedStep(r)]++
			}
		}
		if len(answers) > 1 && !slices.Contains(c.Differ, t.Host) {
			c.Differ = append(c.Differ, t.Host)
		}
		if fine >= c.Fine {
			continue
		}
		c.Fine, c.Address = fine, net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
		if fine > 0 {
			c.Verdict = VerdictPart
			continue
		}
		c.Verdict = ""
		for v, n := range why { // what most places say; the word decides a tie
			if n > why[c.Verdict] || n == why[c.Verdict] && v < c.Verdict {
				c.Verdict = v
			}
		}
		if len(answers) > 0 && !mine && c.Verdict != VerdictNoName {
			c.Verdict = VerdictElsewhere
		}
	}
	if c.Verdict == VerdictDown && slices.ContainsFunc(c.Places, func(p ReachPlace) bool {
		return slices.ContainsFunc(p.Results, func(r reachcheck.Result) bool { return r.Port == reachcheck.OK })
	}) {
		c.Verdict = VerdictAddressDown
	}
	slices.Sort(c.Unknown)
}

// answerKey is what a name resolved to at a place. A place without IPv6 gets
// the same records: both families are compared.
func answerKey(r reachcheck.Result) string {
	k := ""
	for _, a := range r.V4 {
		k += a + " "
	}
	for _, a := range r.V6 {
		k += a + " "
	}
	return k
}

// failedStep is the verdict of the first step that failed.
func failedStep(r reachcheck.Result) string {
	switch {
	case r.DNS != reachcheck.OK:
		return VerdictNoName
	case r.Port == reachcheck.Internal:
		return VerdictElsewhere
	case r.Port != reachcheck.OK:
		return VerdictDown
	case r.TLS && r.Cert == reachcheck.Expired:
		return VerdictCertExpired
	case r.TLS && r.Cert == reachcheck.WrongName:
		return VerdictCertName
	case r.TLS && r.Cert == reachcheck.Untrusted:
		return VerdictCertUntrusted
	}
	return VerdictNoAnswer
}

// reachDiagnose has the addresses of the servers with an open finding looked
// at: once when it opened, then every reachDiagEvery. One server after
// another: every other server is asked about each of them.
func (e *Engine) reachDiagnose(ctx context.Context, now time.Time) {
	r := &e.reach
	todo := map[uint32][]*reachOpen{}
	r.mu.Lock()
	for _, f := range r.finds.open {
		if f.id != 0 && !f.checking && (f.checks == nil || now.Sub(f.checks.At) >= reachDiagEvery) {
			f.checking = true
			todo[f.key.lb] = append(todo[f.key.lb], f)
		}
	}
	r.mu.Unlock()
	for lb, list := range todo {
		go func() {
			e.reachAsks.turn.Lock()
			res, err := e.ReachCheck(ctx, lb)
			e.reachAsks.turn.Unlock()
			r.mu.Lock()
			for _, f := range list {
				f.checking = false
				if err == nil {
					f.checks = res
				}
			}
			r.mu.Unlock()
			if err != nil {
				return
			}
			for _, f := range list {
				if err := e.d.saveReachChecks(ctx, f.id, res); err != nil && ctx.Err() == nil {
					e.log.Warn("reach check not saved", "id", f.id, "err", err)
				}
			}
		}()
	}
}
