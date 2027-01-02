package streamlink

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Moving a server's channels to another server (the server's page, before it
// is taken away or when it is full):
//
//	GET  /api/admin/engine/servers/{id}/move-channels?to=  what would move, and what stays and why
//	POST /api/admin/engine/servers/{id}/move-channels {to}  → {changed, stay_total, stay}
//
// "Its channels" are those whose server list names it. In each list the
// other server takes its place: the same position (the first holds the
// source), its source flag, its parent, and the servers that pulled from it
// pull from the other one; a timeshift or thumbnail pin follows. A channel
// that has both gets one entry, at the earlier place. What this server has
// recorded is not moved.
//
// A channel stays when the other server cannot run it: a 24/7 channel whose
// files are on this server only, a channel whose sources, fixed times or own
// encoder the other server's agent is too old for, and a channel whose server list would
// not be a valid one with the other server in it (it names a cancelled
// server, say). Each is named with why.
//
// The move is one step: every channel of the list moves, or none does (one
// transaction). A channel whose servers somebody edited between the list and
// the move stops it (409): nothing is written over, the window is read again.
//
// The window also warns when the other server is not connected (nothing
// would run there yet), and counts the channels whose catch-up recordings or
// Minute Delay are on this server: the recordings stay here, the other
// server starts with none. It counts the channels whose own encoder sends to
// this server too: their encoders must be given the other server's address.

const moveListMax = 500 // channels named per list; the totals count all

// Why a channel stays (the UI's words are by these).
const (
	stayFiles  = "files"  // a 24/7 channel: its files are on this server, none on the other
	stayUpdate = "update" // the other server's agent is too old for its sources or its fixed times
	stayList   = "list"   // its server list would not be valid with the other server in it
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
	// ToOffline: the other server is not connected now. Archives, Delays: of
	// the channels that move, those whose catch-up recordings and whose
	// Minute Delay are on this server; they are not moved.
	// Encoders: those whose own encoder sends to this server; it must be
	// given the other server's address.
	ToOffline bool `json:"to_offline"`
	Archives  int  `json:"archives"`
	Delays    int  `json:"delays"`
	Encoders  int  `json:"encoders"`

	confs map[int64]chanConf // the new settings of those that move
	was   map[int64]chanConf // what they were worked out from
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
	out := serverMove{Move: []movedChannel{}, Stay: []movedChannel{}, confs: map[int64]chanConf{}, was: map[int64]chanConf{}}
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
	// channels made of files with fixed times: not on a server whose agent cannot play them
	timed, err := e.d.timedChannels(ctx, ids)
	if err != nil {
		return out, err
	}
	// what the other server can run, as far as it is known now
	e.mu.Lock()
	why := map[int64]string{}
	recorded, delayed := map[int64]bool{}, map[int64]bool{} // what this server holds of them
	encoder := map[int64]bool{}                             // their own encoder sends to this server
	proto := 0
	if l := e.live[to]; l != nil && l.connected && !l.repAt.IsZero() {
		proto = srcProto(&l.rep)
	}
	out.ToOffline = e.live[to] == nil || !e.live[to].connected
	for _, lc := range e.chans {
		id, ok := streamOf(lc.ID)
		if !ok {
			continue
		}
		info := e.chanInfo[lc.ID]
		switch pl := info.Playout; {
		case pl.titles[from] > 0 && pl.titles[to] == 0:
			why[id] = stayFiles
		case proto != 0 && needProtocol(lc) > proto:
			why[id] = stayUpdate
		case isIngest(info.Source) && ingestHome(confs[id]) == from:
			if encoder[id] = true; proto != 0 && e.live[to].rep.Ingest == nil { // the other server's agent takes no encoders
				why[id] = stayUpdate
			}
		}
		if info.Rec.Days > 0 && timeshiftOf(nil, e.planView, lc.ID) == from {
			recorded[id] = true
			delayed[id] = info.Rec.Delay > 0
		}
	}
	e.mu.Unlock()
	stay := func(c movedChannel, why string) {
		c.Why = why
		out.StayTotal++
		if len(out.Stay) < moveListMax {
			out.Stay = append(out.Stay, c)
		}
	}
	for _, c := range named {
		next, ok := moveServer(confs[c.ID], from, to)
		if !ok {
			continue
		}
		if why[c.ID] == "" && timed[c.ID] {
			srv := make([]int, 0, len(next.Servers))
			for _, s := range next.Servers {
				srv = append(srv, int(s.ID))
			}
			old, err := store.OldPlayoutServers(ctx, e.d.pool, srv, timetable.Protocol)
			if err != nil {
				return out, err
			}
			if len(old) > 0 {
				why[c.ID] = stayUpdate
			}
		}
		switch {
		case why[c.ID] != "":
			stay(c, why[c.ID])
		case next.check(known) != nil: // not a list the panel would save: it stays as it is, and is named
			stay(c, stayList)
		default:
			out.confs[c.ID], out.was[c.ID] = next, confs[c.ID]
			out.Total++
			if recorded[c.ID] {
				out.Archives++
			}
			if delayed[c.ID] {
				out.Delays++
			}
			if encoder[c.ID] {
				out.Encoders++
			}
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
	if len(plan.confs) > 0 {
		// one step: every channel of the list, or none
		err := a.e.d.moveChannelConfs(r.Context(), plan.confs, plan.was)
		if errors.Is(err, errConfChanged) {
			httpx.Error(w, r, a.b, http.StatusConflict, "error.move_changed_meanwhile")
			return
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		a.e.Replan(r.Context())
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"changed": len(plan.confs), "stay_total": plan.StayTotal, "stay": plan.Stay})
}
