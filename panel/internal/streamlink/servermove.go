package streamlink

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Moving a server's channels to another server (the server's page, before it
// is taken away or when it is full):
//
//	GET  /api/admin/engine/servers/{id}/move-channels?to=  what would move, and what stays and why
//	POST /api/admin/engine/servers/{id}/move-channels {to}  → {changed, stay_total}
//
// "Its channels" are those whose server list names it. In each list the
// other server takes its place: the same position (the first holds the
// source), its source flag, its parent, and the servers that pulled from it
// pull from the other one; a timeshift or thumbnail pin follows. A channel
// that has both gets one entry, at the earlier place. What this server has
// recorded is not moved.
//
// A channel stays when the other server cannot run it: a 24/7 channel whose
// files are on this server only, and a channel whose sources the other
// server's agent is too old to read.

const moveListMax = 500 // channels named per list; the totals count all

// Why a channel stays (the UI's words are by these).
const (
	stayFiles  = "files"  // a 24/7 channel: its files are on this server, none on the other
	stayUpdate = "update" // the other server's agent is too old for its sources
)

// movedChannel is a channel in the preview of a move.
type movedChannel struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Why  string `json:"why,omitempty"`
}

type serverMove struct {
	Move      []movedChannel `json:"move"`
	Total     int            `json:"total"`
	Stay      []movedChannel `json:"stay"`
	StayTotal int            `json:"stay_total"`

	confs map[int64]chanConf // the new settings of those that move
}

// moveServer is c with server to in the place of from; false: c does not
// name from.
func moveServer(c chanConf, from, to uint32) (chanConf, bool) {
	at := slices.IndexFunc(c.Servers, func(s chanServer) bool { return s.ID == from })
	if at < 0 || from == to {
		return c, false
	}
	old := c.Servers[at]
	next := chanServer{ID: to, Source: old.Source, Parent: old.Parent}
	had := slices.IndexFunc(c.Servers, func(s chanServer) bool { return s.ID == to })
	if had >= 0 { // it is in the list already: one entry, with its own pin
		next.Source = next.Source || c.Servers[had].Source
		if p := c.Servers[had].Parent; p != from {
			next.Parent = p
		}
	}
	if next.Parent == to {
		next.Parent = 0
	}
	out := chanConf{Mode: c.Mode, Dist: c.Dist, Timeshift: c.Timeshift, Thumbnail: c.Thumbnail}
	place := at
	if had >= 0 {
		place = min(at, had)
	}
	for i, s := range c.Servers {
		switch {
		case i == place:
			out.Servers = append(out.Servers, next)
		case s.ID == from || s.ID == to:
		default:
			if s.Parent == from {
				s.Parent = to
			}
			out.Servers = append(out.Servers, s)
		}
	}
	// two trees joined into one may close a ring: then the server pulls from the source
	parent := map[uint32]uint32{}
	for _, s := range out.Servers {
		parent[s.ID] = s.Parent
	}
	for p, n := parent[to], 0; p != 0; p, n = parent[p], n+1 {
		if p == to || n > len(out.Servers) {
			out.Servers[place].Parent = 0
			break
		}
	}
	if out.Timeshift == from {
		out.Timeshift = to
	}
	if out.Thumbnail == from {
		out.Thumbnail = to
	}
	return out, true
}

// planServerMove is what moving the channels of server from to server to
// would do.
func (e *Engine) planServerMove(ctx context.Context, from, to uint32) (serverMove, error) {
	out := serverMove{Move: []movedChannel{}, Stay: []movedChannel{}, confs: map[int64]chanConf{}}
	list, err := e.d.servers(ctx)
	if err != nil {
		return out, err
	}
	known := map[uint32]bool{}
	var src, dst *Server
	for i, s := range list {
		if s.Status != StatusCancelled {
			known[s.ID] = true
		}
		switch s.ID {
		case from:
			src = &list[i]
		case to:
			dst = &list[i]
		}
	}
	if src == nil {
		return out, errNotFound
	}
	if dst == nil || from == to || !known[to] || dst.Role == RoleProxy { // a proxy server carries no channels
		return out, errBadServer
	}
	confs, err := e.d.channelConfs(ctx)
	if err != nil {
		return out, err
	}
	var ids []int64
	for id, c := range confs {
		if slices.ContainsFunc(c.Servers, func(s chanServer) bool { return s.ID == from }) {
			ids = append(ids, id)
		}
	}
	rows, err := e.d.pool.Query(ctx, `SELECT id, name FROM streams WHERE id = ANY($1) ORDER BY sort_order, id`, ids)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var named []movedChannel
	for rows.Next() {
		var c movedChannel
		if err := rows.Scan(&c.ID, &c.Name); err != nil {
			return out, err
		}
		named = append(named, c)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	// what the other server can run, as far as it is known now
	e.mu.Lock()
	why := map[int64]string{}
	proto := 0
	if l := e.live[to]; l != nil && l.connected && !l.repAt.IsZero() {
		proto = l.rep.Protocol
	}
	for _, lc := range e.chans {
		id, ok := streamOf(lc.ID)
		if !ok {
			continue
		}
		switch pl := e.chanInfo[lc.ID].Playout; {
		case pl.titles[from] > 0 && pl.titles[to] == 0:
			why[id] = stayFiles
		case proto != 0 && needProtocol(lc) > proto:
			why[id] = stayUpdate
		}
	}
	e.mu.Unlock()
	for _, c := range named {
		next, ok := moveServer(confs[c.ID], from, to)
		if ok && why[c.ID] == "" && next.check(known) != nil {
			ok = false // a list that was broken before: left as it is
		}
		switch {
		case !ok:
		case why[c.ID] != "":
			c.Why = why[c.ID]
			out.StayTotal++
			if len(out.Stay) < moveListMax {
				out.Stay = append(out.Stay, c)
			}
		default:
			out.confs[c.ID] = next
			out.Total++
			if len(out.Move) < moveListMax {
				out.Move = append(out.Move, c)
			}
		}
	}
	return out, nil
}

func (a api) moveChannels(w http.ResponseWriter, r *http.Request) {
	from, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		To uint32 `json:"to"`
	}
	if r.Method == http.MethodGet {
		n, _ := strconv.ParseUint(r.URL.Query().Get("to"), 10, 32)
		in.To = uint32(n)
	} else if err := decode(r, &in); err != nil {
		a.fail(w, r, errBadServer)
		return
	}
	plan, err := a.e.planServerMove(r.Context(), from, in.To)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if r.Method == http.MethodGet {
		httpx.JSON(w, http.StatusOK, plan)
		return
	}
	changed := 0
	defer func() { // also after an error part way: what was written runs at once
		if changed > 0 {
			a.e.Replan(r.Context())
		}
	}()
	for id, c := range plan.confs {
		if err := a.e.d.setChannelConf(r.Context(), id, c); err != nil {
			a.fail(w, r, err)
			return
		}
		changed++
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"changed": changed, "stay_total": plan.StayTotal})
}
