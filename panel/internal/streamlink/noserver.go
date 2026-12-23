package streamlink

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// No server (#188, the owner's correction of 19 Dec 2026): a live channel
// runs only on the stream servers its list names; there is no default and
// no fallback. A channel cannot be saved without one (the Servers card and
// PUT /api/admin/engine/channels/{id}, the bulk "set", the panel's create
// and import), and one left without a server – older data, an import from
// before, a removed server – is "No server": it does not run, the
// dashboard, the health page (an incident) and the Live Streams list say so,
// and the bulk servers action assigns them.
//
//	GET /api/admin/engine/channels/no-server          {ids}: the channels without a server
//	GET /api/admin/engine/servers/{id}/sole-channels  {channels}: those that would be left without one

// errNoChannelServer: a channel list without a server.
var errNoChannelServer = errors.New("streamlink: a channel needs at least one stream server")

// NoServerChannels lists the enabled live channels without a server in
// their list (the last plan's view; sorted).
func (e *Engine) NoServerChannels() []int64 {
	e.routeMu.Lock()
	defer e.routeMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := slices.Clone(e.noServer)
	slices.Sort(out)
	return out
}

// noServerProblem is the dashboard's line for them.
func noServerProblem(ids []int64) []Problem {
	if len(ids) == 0 {
		return nil
	}
	return []Problem{{Level: "critical", Key: "admin.dash_p_no_server", Link: "/channels?issue=no_server",
		Args: map[string]string{"n": strconv.Itoa(len(ids))}}}
}

// SoleChannels lists the live channels whose only server is id (removing
// it would leave them without one): id and name.
func (e *Engine) SoleChannels(ctx context.Context, id uint32) ([]ChannelRef, error) {
	rows, err := e.d.pool.Query(ctx, `SELECT s.id, s.name FROM streams s
		WHERE s.stream_type = 'live' AND EXISTS (SELECT 1 FROM engine_channel_servers c WHERE c.stream_id = s.id AND c.server_id = $1)
		AND NOT EXISTS (SELECT 1 FROM engine_channel_servers c JOIN engine_servers v ON v.id = c.server_id
			WHERE c.stream_id = s.id AND c.server_id <> $1 AND v.status <> 'cancelled')
		ORDER BY s.name, s.id`, int32(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChannelRef{}
	for rows.Next() {
		var c ChannelRef
		if err := rows.Scan(&c.ID, &c.Name); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChannelRef names a channel.
type ChannelRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (a api) registerNoServer(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/engine/channels/no-server", protect(func(w http.ResponseWriter, r *http.Request) {
		ids := a.e.NoServerChannels()
		if ids == nil {
			ids = []int64{}
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"ids": ids})
	}))
	mux.HandleFunc("GET /api/admin/engine/servers/{id}/sole-channels", protect(func(w http.ResponseWriter, r *http.Request) {
		id, err := serverID(r)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		list, err := a.e.SoleChannels(r.Context(), id)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"channels": list})
	}))
}
