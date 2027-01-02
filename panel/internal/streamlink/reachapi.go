package streamlink

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Monitor › Reach: which networks' viewers arrive at which servers. The team
// only; a Viewer gets no server addresses. The lines of a finding are in
// GET /api/admin/lines?reach=<id> (who may see lines, admin/linepage.go).
//
//	GET  /api/admin/engine/reach                     ReachSettings; PUT saves them (all fields)
//	GET  /api/admin/engine/reach/overview            the findings and the servers
//	GET  /api/admin/engine/reach/networks?hours=&server=&country=&q=
//	GET  /api/admin/engine/reach/history?hours=&server=&asn=&country=
//	POST /api/admin/engine/reach/servers/{id}/check  a look at the server's play addresses
func (a api) registerReach(mux *http.ServeMux, protect, view func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/engine/reach", protect(a.reachSettings))
	mux.HandleFunc("PUT /api/admin/engine/reach", protect(a.setReachSettings))
	mux.HandleFunc("GET /api/admin/engine/reach/overview", view(a.reachOverview))
	mux.HandleFunc("GET /api/admin/engine/reach/networks", view(a.reachNetworks))
	mux.HandleFunc("GET /api/admin/engine/reach/history", view(a.reachHistory))
	mux.HandleFunc("POST /api/admin/engine/reach/servers/{id}/check", protect(a.reachCheck))
}

func (a api) reachSettings(w http.ResponseWriter, r *http.Request) {
	c, err := a.e.ReachSettings(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, c)
}

func (a api) setReachSettings(w http.ResponseWriter, r *http.Request) {
	var in ReachSettings
	err := decode(r, &in)
	if err == nil {
		err = a.e.SetReachSettings(r.Context(), in)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, in)
}

const (
	reachMaxHours    = 30 * 24
	reachNetworkRows = 200
	reachFindingRows = 100 // that are over
)

// ReachFindingView is a finding on the page.
type ReachFindingView struct {
	ID       int64        `json:"id"`
	ServerID uint32       `json:"server_id"`
	Server   string       `json:"server"`
	ASN      int64        `json:"asn"`
	Country  string       `json:"country"`
	Network  string       `json:"network"`
	State    string       `json:"state"`
	Since    time.Time    `json:"since"`
	EndedAt  *time.Time   `json:"ended_at"`
	EndedWhy string       `json:"ended_why,omitempty"`
	Sent     int          `json:"sent"` // the lines of the last ten minutes it was judged by
	Arrived  int          `json:"arrived"`
	Lines    int          `json:"lines"` // whose last start did not arrive
	More     bool         `json:"more"`  // … and more than these
	Others   []ReachOther `json:"others"`
	Checks   *ReachChecks `json:"checks"`
}

// ReachServer is a server on the page: its last hour over all networks.
type ReachServer struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	// Follows: it is connected and its agent says which viewers came.
	Follows      bool   `json:"follows"`
	Connected    bool   `json:"connected"`
	Sent         int    `json:"sent"`
	Arrived      int    `json:"arrived"`
	UsualSent    int64  `json:"usual_sent"` // seven days
	UsualArrived int64  `json:"usual_arrived"`
	State        string `json:"state"` // of all its viewers together; "" too few to tell
}

func (a api) reachOverview(w http.ResponseWriter, r *http.Request) {
	ctx, e := r.Context(), a.e
	conf, err := e.ReachSettings(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	list, err := e.d.findings(ctx, `WHERE f.ended_at IS NULL ORDER BY f.line_count DESC, f.id`)
	if err == nil {
		var over []ReachFindingRow
		over, err = e.d.findings(ctx, `WHERE f.ended_at IS NOT NULL ORDER BY f.ended_at DESC LIMIT $1`, reachFindingRows)
		list = append(list, over...)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	now := time.Now()
	since := now.Add(-time.Hour)
	sums, err := e.reachSum(ctx, since, 0)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	servers := []ReachServer{}
	names := map[uint32]string{}
	e.mu.Lock()
	for id, s := range e.servers {
		names[id] = s.Name
		if s.Status != StatusActive || s.Role == RoleProxy || (s.Role == RoleMain && !e.mainServes(id)) {
			continue
		}
		l := e.live[id]
		on := l != nil && l.connected
		servers = append(servers, ReachServer{ID: id, Name: s.Name, Connected: on, Follows: on && l.rep.TellsArrivals})
	}
	e.mu.Unlock()
	e.reach.mu.Lock()
	usual := map[uint32]reachBase{}
	for k, b := range e.reach.base {
		u := usual[k.lb]
		usual[k.lb] = reachBase{u.sent + b.sent, u.arrived + b.arrived}
	}
	e.reach.mu.Unlock()
	for i := range servers {
		s := &servers[i]
		for k, x := range sums {
			if k.lb == s.ID {
				s.Sent += x.Sent
				s.Arrived += x.Arrived
			}
		}
		s.UsualSent, s.UsualArrived = usual[s.ID].sent, usual[s.ID].arrived
		if s.Follows { // what was counted before its connection ended says nothing about now
			s.State = serverState(*s, conf)
		}
	}
	slices.SortFunc(servers, func(x, y ReachServer) int { return cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)) })
	out := make([]ReachFindingView, 0, len(list))
	for _, f := range list {
		v := ReachFindingView{ID: f.ID, ServerID: f.Server, Server: names[f.Server], ASN: f.ASN, Country: f.Country, Network: f.Network, State: f.State,
			Since: f.Since, EndedAt: f.EndedAt, EndedWhy: f.EndedWhy, Sent: f.Sent, Arrived: f.Arrived, Lines: len(f.Lines), More: f.LineCount > len(f.Lines),
			Others: f.Others, Checks: f.Checks}
		if v.Others == nil {
			v.Others = []ReachOther{}
		}
		if hidesAddresses(ctx) {
			v.Checks = v.Checks.WithoutAddresses()
		}
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"findings": out, "servers": servers, "on": conf.On, "judged_from": conf.MinStarts,
		"networks_known": e.networksKnown()})
}

// networksKnown: the database that tells an address's network is loaded.
func (e *Engine) networksKnown() bool {
	if e.o.ASN == nil {
		return false
	}
	if e.o.GeoReady == nil {
		return true
	}
	_, network := e.o.GeoReady()
	return network
}

// serverState is how a server's viewers arrive, all networks together.
func serverState(s ReachServer, conf ReachSettings) string {
	c := reachCase{sent: s.Sent, failed: s.Sent - s.Arrived}
	if c.sent < conf.MinStarts {
		return ""
	}
	usual := 0.0
	if s.UsualSent > 0 {
		usual = 1 - float64(s.UsualArrived)/float64(s.UsualSent)
	}
	if usual*200 >= float64(conf.FailPct) || float64(c.failed) < chance(c.sent, usual) {
		return ReachFine
	}
	return c.share(conf)
}

// reachSum sums the quarters since per server and network: what the
// database has and what is not written yet.
func (e *Engine) reachSum(ctx context.Context, since time.Time, server uint32) (map[reachPairKey]reachRow, error) {
	sums, err := e.d.reachSums(ctx, since, server)
	if err != nil {
		return nil, err
	}
	e.reach.mu.Lock()
	open := e.reach.openRows()
	e.reach.mu.Unlock()
	for _, r := range open {
		if r.Quarter.Before(since) || server != 0 && r.Server != server {
			continue
		}
		k := reachPairKey{r.Server, netKey{r.ASN, r.Country}}
		s := sums[k]
		s.Server, s.ASN, s.Country = r.Server, r.ASN, r.Country
		s.Sent, s.Arrived, s.DelayMS = s.Sent+r.Sent, s.Arrived+r.Arrived, s.DelayMS+r.DelayMS
		sums[k] = s
	}
	return sums, nil
}

// ReachNetwork is a network at a server over the time asked for.
type ReachNetwork struct {
	ServerID uint32 `json:"server_id"`
	Server   string `json:"server"`
	ASN      int64  `json:"asn"`
	Country  string `json:"country"`
	Network  string `json:"network"`
	Sent     int    `json:"sent"`
	Arrived  int    `json:"arrived"`
	DelayMS  int64  `json:"delay_ms"` // the mean of the arrived
	// Its own seven days (0 sent: nothing to compare with yet).
	UsualSent    int64  `json:"usual_sent"`
	UsualArrived int64  `json:"usual_arrived"`
	State        string `json:"state"` // of its open finding; "" none
}

func reachHours(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if n <= 0 || n > reachMaxHours {
		return 24
	}
	return n
}

func (a api) reachNetworks(w http.ResponseWriter, r *http.Request) {
	ctx, e, q := r.Context(), a.e, r.URL.Query()
	hours := reachHours(r)
	srv, _ := strconv.ParseUint(q.Get("server"), 10, 31)
	cc, text := strings.ToUpper(q.Get("country")), strings.ToLower(strings.TrimSpace(q.Get("q")))
	sums, err := e.reachSum(ctx, time.Now().Add(-time.Duration(hours)*time.Hour), uint32(srv))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	names, err := e.d.reachNames(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	e.mu.Lock()
	servers := map[uint32]string{}
	for id, s := range e.servers {
		servers[id] = s.Name
	}
	e.mu.Unlock()
	rows, countries := []ReachNetwork{}, map[string]bool{}
	e.reach.mu.Lock()
	for a, n := range e.reach.names {
		names[a] = n
	}
	for k, x := range sums {
		if _, ok := servers[k.lb]; !ok {
			continue
		}
		if k.net.cc != "" {
			countries[k.net.cc] = true
		}
		v := ReachNetwork{ServerID: k.lb, Server: servers[k.lb], ASN: k.net.asn, Country: k.net.cc, Network: names[k.net.asn], Sent: x.Sent, Arrived: x.Arrived}
		if cc != "" && v.Country != cc || text != "" && !strings.Contains(strings.ToLower(v.Network+" as"+strconv.FormatInt(v.ASN, 10)), text) {
			continue
		}
		if x.Arrived > 0 {
			v.DelayMS = x.DelayMS / int64(x.Arrived)
		}
		b := e.reach.base[k]
		v.UsualSent, v.UsualArrived = b.sent, b.arrived
		if f := e.reach.finds.open[k]; f != nil {
			v.State = f.state
		}
		rows = append(rows, v)
	}
	e.reach.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { // the findings first, then the most lines
		x, y := rows[i], rows[j]
		if (x.State != "") != (y.State != "") {
			return x.State != ""
		}
		if x.Sent != y.Sent {
			return x.Sent > y.Sent
		}
		return x.ASN < y.ASN || x.ASN == y.ASN && (x.Country < y.Country || x.Country == y.Country && x.ServerID < y.ServerID)
	})
	more := len(rows) > reachNetworkRows
	rows = rows[:min(len(rows), reachNetworkRows)]
	list := make([]string, 0, len(countries))
	for c := range countries {
		list = append(list, c)
	}
	slices.Sort(list)
	httpx.JSON(w, http.StatusOK, map[string]any{"rows": rows, "more": more, "countries": list})
}

// reachStep is the length of a part of a history of so many hours, in seconds.
func reachStep(hours int) int {
	switch {
	case hours <= 24:
		return reachQuarterSec
	case hours <= 7*24:
		return 3600
	}
	return 6 * 3600
}

func (a api) reachHistory(w http.ResponseWriter, r *http.Request) {
	ctx, e, q := r.Context(), a.e, r.URL.Query()
	hours := reachHours(r)
	step := reachStep(hours)
	srv, _ := strconv.ParseUint(q.Get("server"), 10, 31)
	asn, _ := strconv.ParseInt(q.Get("asn"), 10, 64)
	net := netKey{asn, strings.ToUpper(q.Get("country"))}
	since := time.Now().Add(-time.Duration(hours) * time.Hour)
	have, err := e.d.reachHistory(ctx, since, step, uint32(srv), net)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	at := map[int64]*ReachPoint{}
	for i := range have {
		at[have[i].T.Unix()] = &have[i]
	}
	e.reach.mu.Lock()
	open := e.reach.openRows()
	e.reach.mu.Unlock()
	for _, x := range open {
		if x.Quarter.Before(since) || (netKey{x.ASN, x.Country}) != net || srv != 0 && x.Server != uint32(srv) {
			continue
		}
		t := x.Quarter.Unix() / int64(step) * int64(step)
		p := at[t]
		if p == nil {
			p = &ReachPoint{T: time.Unix(t, 0).UTC()}
			at[t] = p
		}
		p.Sent += x.Sent
		p.Arrived += x.Arrived
	}
	out := []ReachPoint{} // every part of the time, also those nobody was sent in
	for t, end := since.Unix()/int64(step)*int64(step), time.Now().Unix(); t <= end; t += int64(step) {
		if p := at[t]; p != nil {
			out = append(out, *p)
		} else {
			out = append(out, ReachPoint{T: time.Unix(t, 0).UTC()})
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"step": step, "points": out})
}

func (a api) reachCheck(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	res, err := a.e.ReachCheck(r.Context(), id)
	if err != nil {
		if r.Context().Err() == nil {
			a.fail(w, r, err)
		}
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

// ReachFindingLines are the lines of finding id: whose last start did not
// arrive (more: there are more than these).
func (e *Engine) ReachFindingLines(ctx context.Context, id int64) (lines []int64, more, found bool, err error) {
	list, err := e.d.findings(ctx, `WHERE f.id = $1`, id)
	if err != nil || len(list) == 0 {
		return nil, false, false, err
	}
	return list[0].Lines, list[0].LineCount > len(list[0].Lines), true, nil
}
