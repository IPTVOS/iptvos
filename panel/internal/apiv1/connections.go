package apiv1

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// The viewers' live connections and a line's recent addresses:
//
//	GET    /api/v1/connections?line_id=   who watches now (the caller's lines; the team: all)
//	DELETE /api/v1/connections/{id}       end one (the player may connect again)
//	GET    /api/v1/lines/{id}/activity    the addresses a line was used from, most recent first
//
// Both connection endpoints run through the panel's own handlers
// (Lines.Connections, Lines.Kick), so a reseller sees and ends only the
// connections of its own lines and of the accounts below it.

func (a *API) registerConnections(mux Router) {
	mux.HandleFunc("GET /api/v1/connections", a.read(a.connections))
	mux.HandleFunc("DELETE /api/v1/connections/{id}", a.write(a.kick))
}

// connectionView is a viewer's connection in v1.
type connectionView struct {
	ID         string    `json:"id"`
	LineID     int64     `json:"line_id"`
	Username   string    `json:"username"`
	Kind       string    `json:"kind"`        // live | movie | episode
	Stream     string    `json:"stream"`      // a channel's slug, or a title
	StreamName string    `json:"stream_name"` // a channel's name ("" for titles)
	IP         string    `json:"ip"`
	Country    string    `json:"country"` // ISO code ("" = unknown)
	ISP        string    `json:"isp"`
	UserAgent  string    `json:"user_agent"`
	Server     string    `json:"server"` // the stream server ("" = the panel itself)
	StartedAt  time.Time `json:"started_at"`
	Bytes      int64     `json:"bytes"`
}

func (a *API) connections(w http.ResponseWriter, r *http.Request) {
	lineID, ok := a.number(w, r, "line_id", 1, 1<<63-1)
	if !ok {
		return
	}
	answer, ok := a.panelAt(w, r, a.lines.Connections, http.MethodGet, "", nil)
	if !ok {
		return
	}
	var list []struct {
		ID         string `json:"id"`
		UserID     int64  `json:"user_id"`
		Username   string `json:"username"`
		Stream     string `json:"stream"`
		StreamName string `json:"stream_name"`
		IP         string `json:"ip"`
		UserAgent  string `json:"user_agent"`
		Created    string `json:"created"`
		Bytes      int64  `json:"bytes"`
		Preview    bool   `json:"preview"`
		Country    string `json:"country"`
		ISP        string `json:"isp"`
		Server     string `json:"server"`
		Kind       string `json:"kind"`
	}
	if err := json.Unmarshal(answer, &list); err != nil {
		a.internal(w, r, err)
		return
	}
	out := []connectionView{}
	for _, c := range list {
		if c.Preview || c.UserID == 0 || (lineID > 0 && c.UserID != lineID) {
			continue // the team's previews are no line's connection
		}
		started, _ := time.Parse(time.RFC3339, c.Created)
		out = append(out, connectionView{ID: c.ID, LineID: c.UserID, Username: c.Username, Kind: c.Kind, Stream: c.Stream,
			StreamName: c.StreamName, IP: c.IP, Country: c.Country, ISP: c.ISP, UserAgent: c.UserAgent, Server: c.Server,
			StartedAt: started, Bytes: c.Bytes})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"connections": out})
}

// kick ends a connection; one that ended meanwhile, or of a line the caller
// may not see, is not_found.
func (a *API) kick(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || len(id) > 200 {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid connection id")
		return
	}
	if _, ok := a.panelAt(w, r, a.lines.Kick, http.MethodPost, id, nil); ok {
		httpx.JSON(w, http.StatusOK, map[string]any{"id": id, "closed": true})
	}
}

// activityLimit: the addresses a line's activity lists at most.
const activityLimit = 200

// addressView is an address a line was used from.
type addressView struct {
	IP        string    `json:"ip"`
	Country   string    `json:"country"`
	UserAgent string    `json:"user_agent"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Hits      int       `json:"hits"` // uses from it, counted at most once per 10 minutes
}

func (a *API) lineActivity(w http.ResponseWriter, r *http.Request) {
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	list, err := a.st.LineIPs(r.Context(), u.ID, activityLimit)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]addressView, 0, len(list))
	for _, ip := range list {
		out = append(out, addressView{IP: ip.IP, Country: ip.Country, UserAgent: ip.UserAgent, FirstSeen: ip.FirstSeen, LastSeen: ip.LastSeen, Hits: ip.Hits})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"line_id": u.ID, "addresses": out})
}
