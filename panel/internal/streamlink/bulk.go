package streamlink

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Many channels' servers at once (#143, Mass Edit › Servers):
//
//	POST /api/admin/engine/channels/servers {ids, mode, servers}
//
// mode set: the channels run on these servers, in this order (the first
// holds the source); add: these servers join each channel's list at its
// end (a channel without a list runs on every server already and stays
// so); remove: these servers leave each list (a channel without a list
// gets every other server). A channel whose list would end up empty is
// left as it is and reported: an empty list means every server.
// Settings that name a server that left (a parent pin, the timeshift or
// thumbnail server) fall back to automatic; the source mode and the
// distribution stay.
//
// set also takes the tree of Mass Edit › Servers (#146): parents (server id
// → the server it pulls from, all of them in servers; a server not named
// pulls from the source server) and source_mode (single or multi). With
// either one the channels get exactly that tree: their own pins and source
// mode go. Without them set keeps a kept server's pin and the source mode.

const bulkMaxChannels = 10_000

type bulkServersIn struct {
	IDs     []int64           `json:"ids"`
	Mode    string            `json:"mode"`
	Servers []uint32          `json:"servers"`
	Parents map[uint32]uint32 `json:"parents,omitempty"`     // set only: the tree's pins
	Source  seed.SourceMode   `json:"source_mode,omitempty"` // set only: single or multi
}

// check: the tree's pins name servers of the list (not themselves), the
// source mode is known, and both come only with set.
func (in bulkServersIn) checkTree() error {
	if in.Mode != "set" && (in.Parents != nil || in.Source != "") {
		return errBadChannel
	}
	switch in.Source {
	case "", seed.Single, seed.Multi:
	default:
		return errBadChannel
	}
	for id, p := range in.Parents {
		if id == p || !slices.Contains(in.Servers, id) || !slices.Contains(in.Servers, p) {
			return errBadChannel
		}
	}
	return nil
}

// withTree gives a channel after a bulk set exactly the tree of the request
// (when it has one): the pins of the request, its source mode, no source
// flag (the order decides). changed tells whether that differs from c.
func withTree(c, next chanConf, changed bool, in bulkServersIn) (chanConf, bool) {
	if in.Parents == nil && in.Source == "" {
		return next, changed
	}
	out := next
	out.Servers = make([]chanServer, len(next.Servers))
	for i, s := range next.Servers {
		out.Servers[i] = chanServer{ID: s.ID, Parent: in.Parents[s.ID]}
	}
	if in.Source != "" {
		out.Mode = in.Source
	}
	return out, changed || !reflect.DeepEqual(out, c)
}

type bulkServersOut struct {
	Changed   int     `json:"changed"`
	Unchanged int     `json:"unchanged"`
	Skipped   []int64 `json:"skipped"` // not live channels, or the list would be empty
}

var errEmptyList = errors.New("streamlink: no server left")

// bulkApply returns a channel's settings after a bulk change; all is every
// server the panel has (not cancelled), in id order. A cancelled server
// still in the channel's list leaves it, as in the channel editor.
func bulkApply(c chanConf, mode string, servers, all []uint32) (chanConf, bool, error) {
	var cur []uint32
	var kept []chanServer
	for _, s := range c.Servers {
		if slices.Contains(all, s.ID) {
			cur = append(cur, s.ID)
			kept = append(kept, s)
		}
	}
	dropped := len(kept) != len(c.Servers)
	c.Servers = kept
	var next []uint32
	switch mode {
	case "set":
		next = slices.Clone(servers)
	case "add": // onto an empty list too: a channel with no server gets these (#188)
		next = slices.Clone(cur)
		for _, id := range servers {
			if !slices.Contains(next, id) {
				next = append(next, id)
			}
		}
	case "remove":
		if len(cur) == 0 {
			return c, false, nil // it has none
		}
		for _, id := range cur {
			if !slices.Contains(servers, id) {
				next = append(next, id)
			}
		}
	default:
		return c, false, errBadChannel
	}
	if len(next) == 0 {
		return c, false, errEmptyList
	}
	if slices.Equal(next, cur) && !dropped {
		return c, false, nil
	}
	old := map[uint32]chanServer{}
	for _, s := range c.Servers {
		old[s.ID] = s
	}
	out := chanConf{Mode: c.Mode, Dist: c.Dist}
	for _, id := range next {
		s := old[id]
		s.ID = id
		if mode == "set" {
			s.Source = false // the order decides: the first holds the source
		}
		out.Servers = append(out.Servers, s)
	}
	keep := func(id uint32) uint32 {
		if slices.Contains(next, id) {
			return id
		}
		return 0
	}
	for i, s := range out.Servers {
		out.Servers[i].Parent = keep(s.Parent)
	}
	out.Timeshift, out.Thumbnail = keep(c.Timeshift), keep(c.Thumbnail)
	return out, true, nil
}

func (a api) bulkServers(w http.ResponseWriter, r *http.Request) {
	var in bulkServersIn
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil || len(in.IDs) == 0 ||
		len(in.IDs) > bulkMaxChannels || len(in.Servers) == 0 || len(in.Servers) > 1000 ||
		(in.Mode != "set" && in.Mode != "add" && in.Mode != "remove") {
		a.fail(w, r, errBadChannel)
		return
	}
	list, err := a.e.d.servers(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var all []uint32
	known := map[uint32]bool{}
	for _, s := range list {
		if s.Status != StatusCancelled {
			all = append(all, s.ID)
			known[s.ID] = true
		}
	}
	slices.Sort(all)
	if err := in.checkTree(); err != nil {
		a.fail(w, r, err)
		return
	}
	seen := map[uint32]bool{}
	for _, id := range in.Servers {
		if !known[id] || seen[id] {
			a.fail(w, r, errBadChannel)
			return
		}
		seen[id] = true
	}
	confs, err := a.e.d.channelConfs(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	live, err := a.e.d.liveStreams(r.Context(), in.IDs)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := bulkServersOut{Skipped: []int64{}}
	defer func() { // also after an error part way: what was written runs at once
		if out.Changed > 0 {
			a.e.Replan(r.Context())
		}
	}()
	done := map[int64]bool{}
	for _, id := range in.IDs {
		if done[id] {
			continue
		}
		done[id] = true
		if !live[id] {
			out.Skipped = append(out.Skipped, id)
			continue
		}
		c := confs[id]
		if c.Mode == "" {
			c.Mode = seed.Single
		}
		next, changed, err := bulkApply(c, in.Mode, in.Servers, all)
		if err == nil && in.Mode == "set" {
			next, changed = withTree(c, next, changed, in)
		}
		switch {
		case errors.Is(err, errEmptyList):
			out.Skipped = append(out.Skipped, id)
			continue
		case err != nil:
			a.fail(w, r, err)
			return
		case !changed:
			out.Unchanged++
			continue
		}
		if err := next.check(known); err != nil {
			a.fail(w, r, err)
			return
		}
		if err := a.e.d.setChannelConf(r.Context(), id, next); err != nil {
			a.fail(w, r, err)
			return
		}
		out.Changed++
	}
	httpx.JSON(w, http.StatusOK, out)
}

// liveStreams tells which of ids are live channels.
func (d db) liveStreams(ctx context.Context, ids []int64) (map[int64]bool, error) {
	rows, err := d.pool.Query(ctx, `SELECT id FROM streams WHERE id = ANY($1) AND stream_type = 'live'`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
