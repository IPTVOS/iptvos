package streamlink

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// Register serves the admin API of the stream servers (the "Stream servers"
// page). protect guards each handler (the panel passes adminauth's
// Protect("admin", …)).
//
//	GET    /api/admin/engine                     settings and servers
//	PUT    /api/admin/engine/settings            {mode, distribution}
//	PUT    /api/admin/engine/certificate         {domains, ca}: the play certificate (playcert.go)
//	…      /api/admin/engine/reach…              the reach watch (reachapi.go, #193)
//	POST   /api/admin/engine/servers             {name, play_url, capacity} → server, code, command
//	PUT    /api/admin/engine/servers/{id}        {name, play_url, relay_addr, capacity, max_mbps?, nic_mbps?}
//	POST   /api/admin/engine/servers/{id}/code   a new enrollment code (also to enroll again)
//	POST   /api/admin/engine/servers/{id}/cancel "cancel server": stops at once, its certificate is refused
//	POST   /api/admin/engine/servers/{id}/restart the agent restarts (protocol 17; 409 when away or older)
//	GET    /api/admin/engine/servers/{id}        one server (the server page, #145)
//	PUT    /api/admin/engine/servers/{id}/drain  {drain}: it takes no new viewers (its viewers stay)
//	PUT    /api/admin/engine/servers/{id}/prefer {mode, countries, asns}: the viewers it prefers (prefer.go)
//	GET    /api/admin/engine/servers/{id}/load   its load per minute over the last 24 h (serverload.go)
//	GET    /api/admin/engine/servers/{id}/move-channels?to=  what moving its channels to another server would do (servermove.go)
//	POST   /api/admin/engine/servers/{id}/move-channels {to}: moves them
//	GET    /api/admin/engine/load?minutes=60     every server's load per minute (the list's sparklines, #156)
//	PUT    /api/admin/engine/servers/order       {ids}: the Servers list's order, first to last (#156)
//	DELETE /api/admin/engine/servers/{id}
//	GET    /api/admin/engine/channels            the plans in force: per channel its source node; lists: every channel's server list
//	GET    /api/admin/engine/channels/{id}       a channel's servers and its plan
//	PUT    /api/admin/engine/channels/{id}       {servers: [{id, is_source, parent}], source_mode, distribution,
//	                                              timeshift_server, thumbnail_server}; no servers: every server
//	POST   /api/admin/engine/channels/servers    {ids, mode: set|add|remove, servers, parents?, source_mode?}: many channels' servers (bulk.go)
//
// view admits the Viewer role as well, whose requests carry WithoutAddresses.
func (e *Engine) Register(mux *http.ServeMux, protect, view func(http.HandlerFunc) http.HandlerFunc, b *i18n.Bundle) {
	a := api{e: e, b: b}
	mux.HandleFunc("GET /api/admin/engine", view(a.overview))
	mux.HandleFunc("GET /api/admin/engine/metrics", view(a.metrics)) // Prometheus (metrics.go)
	mux.HandleFunc("PUT /api/admin/engine/settings", protect(a.settings))
	mux.HandleFunc("PUT /api/admin/engine/certificate", protect(a.certificate))
	a.registerSelfUpdate(mux, protect)
	a.registerNoServer(mux, protect)
	a.registerReach(mux, protect, view) // the reach watch: its settings and Monitor › Reach (reachapi.go, #193)
	mux.HandleFunc("POST /api/admin/engine/servers", protect(a.unlessMoving(a.create)))
	mux.HandleFunc("PUT /api/admin/engine/servers/{id}", protect(a.update))
	mux.HandleFunc("POST /api/admin/engine/servers/{id}/code", protect(a.unlessMoving(a.code)))
	mux.HandleFunc("POST /api/admin/engine/servers/{id}/cancel", protect(a.unlessMoving(a.cancel)))
	mux.HandleFunc("POST /api/admin/engine/servers/{id}/restart", protect(a.restart))
	mux.HandleFunc("GET /api/admin/engine/servers/{id}", protect(a.server))
	mux.HandleFunc("PUT /api/admin/engine/servers/{id}/drain", protect(a.drain))
	mux.HandleFunc("PUT /api/admin/engine/servers/{id}/prefer", protect(a.prefer))
	mux.HandleFunc("GET /api/admin/engine/servers/{id}/transcoding", protect(a.transcoding))
	mux.HandleFunc("PUT /api/admin/engine/servers/{id}/transcoding", protect(a.setTranscoding))
	mux.HandleFunc("GET /api/admin/engine/servers/{id}/load", protect(a.load))
	mux.HandleFunc("GET /api/admin/engine/servers/{id}/move-channels", protect(a.moveChannels))
	mux.HandleFunc("POST /api/admin/engine/servers/{id}/move-channels", protect(a.moveChannels))
	mux.HandleFunc("GET /api/admin/engine/load", view(a.loadAll))
	mux.HandleFunc("PUT /api/admin/engine/servers/order", protect(a.order))
	mux.HandleFunc("DELETE /api/admin/engine/servers/{id}", protect(a.unlessMoving(a.remove)))
	mux.HandleFunc("GET /api/admin/engine/channels", protect(a.plans))
	mux.HandleFunc("GET /api/admin/engine/channels/{id}", protect(a.channel))
	mux.HandleFunc("PUT /api/admin/engine/channels/{id}", protect(a.setChannel))
	mux.HandleFunc("POST /api/admin/engine/channels/servers", protect(a.bulkServers))
	e.registerVOD(mux, protect, b) // VOD on the stream servers (vod_api.go)
	e.registerWatch(mux, protect, b)
	mux.HandleFunc("GET /api/admin/engine/channels/{id}/delay", protect(a.delay))
	mux.HandleFunc("PUT /api/admin/engine/channels/{id}/delay", protect(a.setDelay))
	a.registerPushes(mux, protect)    // push.go: channels sent to other platforms
	a.registerIngest(mux, protect)    // ingest.go: channels from an own encoder
	a.registerInstall(mux, protect)   // install.go: load balancers over SSH (#65)
	a.registerAddresses(mux, protect) // addrapi.go: play addresses (#190) and proxy servers (#191)
	a.registerDashboard(mux, protect) // dashboard.go: the 2.0 dashboard and process view (#73)
}

type api struct {
	e *Engine
	b *i18n.Bundle
}

func (a api) fail(w http.ResponseWriter, r *http.Request, err error) {
	var old oldServers
	switch {
	case errors.As(err, &old):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.playout_old_server", "servers", string(old))
	case errors.Is(err, errNotFound):
		httpx.Error(w, r, a.b, http.StatusNotFound, "error.not_found")
	case errors.Is(err, errNoChannelServer):
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.channel_no_server")
	case errors.Is(err, errCancelled), errors.Is(err, errNotConnected):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.conflict")
	case errors.Is(err, errBadSetting), errors.Is(err, errBadServer), errors.Is(err, errBadDomain), errors.Is(err, errBadChannel), errors.Is(err, errBadVOD):
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.bad_request")
	default:
		a.e.log.Error("stream servers API", "path", r.URL.Path, "err", err)
		httpx.Error(w, r, a.b, http.StatusInternalServerError, "error.internal")
	}
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(v); err != nil {
		return errBadServer
	}
	return nil
}

func serverID(r *http.Request) (uint32, error) {
	n, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil || n == 0 {
		return 0, errNotFound
	}
	return uint32(n), nil
}

func (a api) overview(w http.ResponseWriter, r *http.Request) {
	list, err := a.e.Servers(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if hidesAddresses(r.Context()) {
		for i := range list {
			list[i] = list[i].withoutAddresses()
		}
		set := a.e.GetSettings()
		set.LinkURL = ""
		httpx.JSON(w, http.StatusOK, map[string]any{"settings": set, "servers": list, "protocol": uplink.ProtocolVersion})
		return
	}
	cert, err := a.e.CertStatus(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": a.e.GetSettings(), "servers": list,
		"protocol": uplink.ProtocolVersion, "certificate": cert})
}

func (a api) settings(w http.ResponseWriter, r *http.Request) {
	var in SettingsIn
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.SetSettings(r.Context(), in); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, a.e.GetSettings())
}

var errBadServer = errors.New("streamlink: bad server")

type serverIn struct {
	Name    string `json:"name"`
	PlayURL string `json:"play_url"`
	// Host (create only, play_url left empty): the play address is made from
	// it as for a load balancer installed over SSH (lbPlayURL)
	Host      string `json:"host"`
	RelayAddr string `json:"relay_addr"` // optional host:port of its relay listener
	Capacity  int    `json:"capacity"`
	// #145: Mbit/s, 0 none; nil (left out): unchanged. nic_mbps -1
	// (NICIgnore, #189): the card speed is unknown, the detected one is
	// not used
	MaxMbps *int `json:"max_mbps"`
	NICMbps *int `json:"nic_mbps"`
	// Role (create only): "lb" (default) or "proxy" (#191)
	Role string `json:"role"`
}

// check: a name, an http(s) play address without a path (Main's may be
// empty: the panel's address, withDefaults), an optional relay address
// (host:port), a capacity.
func (in *serverIn) check(main bool) error {
	in.Name, in.PlayURL = strings.TrimSpace(in.Name), strings.TrimRight(strings.TrimSpace(in.PlayURL), "/")
	in.RelayAddr = strings.TrimSpace(in.RelayAddr)
	if in.Name == "" || len(in.Name) > 100 || in.Capacity < 0 || in.Capacity > 1_000_000 {
		return errBadServer
	}
	if in.Role == "" {
		in.Role = RoleLB
	}
	if in.Role != RoleLB && in.Role != RoleProxy {
		return errBadServer
	}
	for _, v := range []*int{in.MaxMbps, in.NICMbps} {
		if v != nil && (*v < 0 || *v > 10_000_000) && !(v == in.NICMbps && *v == NICIgnore) { // up to 10 Tbit/s
			return errBadServer
		}
	}
	if u, err := url.Parse(in.PlayURL); !(main && in.PlayURL == "") && (err != nil || (u.Scheme != "https" && u.Scheme != "http") ||
		u.Host == "" || u.Path != "" || u.RawQuery != "" || u.User != nil) {
		return errBadServer
	}
	if in.RelayAddr != "" {
		h, p, err := net.SplitHostPort(in.RelayAddr)
		if n, perr := strconv.Atoi(p); err != nil || h == "" || perr != nil || n < 1 || n > 65535 || len(in.RelayAddr) > 300 {
			return errBadServer
		}
	}
	return nil
}

type codeOut struct {
	Code    string    `json:"code"`
	Command string    `json:"command"`
	Expires time.Time `json:"expires_at"`
}

func (a api) newCode(r *http.Request, id uint32) (codeOut, error) {
	code, err := a.e.NewCode(r.Context(), id)
	if err != nil {
		return codeOut{}, err
	}
	return codeOut{Code: code, Command: a.e.InstallCommand(id, code), Expires: time.Now().Add(uplink.CodeTTL)}, nil
}

func (a api) create(w http.ResponseWriter, r *http.Request) {
	var in serverIn
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	if h := strings.Trim(strings.TrimSpace(in.Host), "[]"); strings.TrimSpace(in.PlayURL) == "" && h != "" {
		play, err := a.e.lbPlayURL(r.Context(), h)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		in.PlayURL = play
	}
	if err := in.check(false); err != nil {
		a.fail(w, r, err)
		return
	}
	s, err := a.e.d.create(r.Context(), in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.newCode(r, s.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	_ = a.e.refresh(r.Context())
	httpx.JSON(w, http.StatusCreated, map[string]any{"server": s, "code": c.Code, "command": c.Command, "expires_at": c.Expires})
}

func (a api) update(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in serverIn
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	old, err := a.e.d.server(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := in.check(old.Role == RoleMain); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.d.update(r.Context(), id, in); err != nil {
		a.fail(w, r, err)
		return
	}
	if in.PlayURL != old.PlayURL { // the list's first address (#190; Main's as http://name, maindomains.go)
		u := in.PlayURL
		if old.Role == RoleMain && u != "" {
			u = "http://" + strings.SplitN(u, "://", 2)[1]
		}
		if err := a.e.d.replaceFirstAddress(r.Context(), id, u); err != nil {
			a.addrFail(w, r, err)
			return
		}
		a.e.kickAddrs()
	}
	_ = a.e.refresh(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func (a api) code(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.newCode(r, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, c)
}

func (a api) cancel(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.Cancel(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a api) restart(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.RestartAgent(id); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a api) server(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	v, err := a.e.Server(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"server": v, "protocol": uplink.ProtocolVersion})
}

func (a api) drain(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		Drain *bool `json:"drain"`
	}
	if err := decode(r, &in); err != nil || in.Drain == nil {
		a.fail(w, r, errBadServer)
		return
	}
	if err := a.e.d.setDrain(r.Context(), id, *in.Drain); err != nil {
		a.fail(w, r, err)
		return
	}
	_ = a.e.refresh(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func (a api) load(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.e.d.server(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	pts, err := a.e.LoadHistory(r.Context(), id, time.Now().Add(-24*time.Hour))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"points": pts})
}

// loadMax is the most minutes the Servers list's sparklines ask for.
const loadMax = 180

// loadAll is every server's load over the last minutes (?minutes=, default
// 60, at most loadMax): the Servers list's sparklines (#156).
func (a api) loadAll(w http.ResponseWriter, r *http.Request) {
	minutes := 60
	if v := r.URL.Query().Get("minutes"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > loadMax {
			a.fail(w, r, errBadServer)
			return
		}
		minutes = n
	}
	pts, err := a.e.d.loadSince(r.Context(), time.Now().Add(-time.Duration(minutes)*time.Minute))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"minutes": minutes, "servers": pts})
}

// order puts the Servers list in the operator's order (#156): every
// server's id, first to last.
func (a api) order(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []int32 `json:"ids"`
	}
	if err := decode(r, &in); err != nil || len(in.IDs) == 0 || len(in.IDs) > 10000 {
		a.fail(w, r, errBadServer)
		return
	}
	seen := map[int32]bool{}
	for _, id := range in.IDs {
		if id <= 0 || seen[id] {
			a.fail(w, r, errBadServer)
			return
		}
		seen[id] = true
	}
	if err := a.e.d.setOrder(r.Context(), in.IDs); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a api) remove(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.Remove(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a api) certificate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domains []string `json:"domains"`
		CA      string   `json:"ca"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.SetCertSettings(r.Context(), in.Domains, in.CA); err != nil {
		a.fail(w, r, err)
		return
	}
	st, err := a.e.CertStatus(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, st)
}

// ---- a channel's servers (#52) -------------------------------------------------

var errBadChannel = errors.New("streamlink: bad channel servers")

func streamID(r *http.Request) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || n <= 0 {
		return 0, errNotFound
	}
	return n, nil
}

func (a api) plans(w http.ResponseWriter, r *http.Request) {
	// lists: the servers each channel names, in its order (Mass edit's Server filter)
	lists := map[int64][]uint32{}
	if confs, err := a.e.d.channelConfs(r.Context()); err == nil {
		for id, c := range confs {
			for _, s := range c.Servers {
				lists[id] = append(lists[id], s.ID)
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"plans": a.e.Plans(), "lists": lists})
}

// channelOut is a channel's servers: its settings (no servers: every
// server) and the plan in force (nil: none).
type channelOut struct {
	Config chanConf     `json:"config"`
	Plan   *ChannelPlan `json:"plan"`
}

func (a api) channel(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if ok, err := a.e.d.liveStream(r.Context(), id); err != nil || !ok {
		a.fail(w, r, cmpErr(err, errNotFound))
		return
	}
	confs, err := a.e.d.channelConfs(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := channelOut{Config: confs[id]}
	if out.Config.Mode == "" {
		out.Config.Mode = seed.Single
	}
	if out.Config.Servers == nil {
		out.Config.Servers = []chanServer{}
	}
	if p, ok := a.e.Plans()[id]; ok {
		out.Plan = &p
	}
	httpx.JSON(w, http.StatusOK, out)
}

func cmpErr(err, def error) error {
	if err != nil {
		return err
	}
	return def
}

// check: known servers, each once; at most one is_source; a parent pin
// names another server of the list; the role servers are in the list.
func (c *chanConf) check(known map[uint32]bool) error {
	switch c.Mode {
	case "":
		c.Mode = seed.Single
	case seed.Single, seed.Multi:
	default:
		return errBadChannel
	}
	switch c.Dist {
	case "", seed.Weighted, seed.StrictRR:
	default:
		return errBadChannel
	}
	if len(c.Servers) > 1000 {
		return errBadChannel
	}
	listed := map[uint32]bool{}
	sources := 0
	for _, s := range c.Servers {
		if !known[s.ID] || listed[s.ID] {
			return errBadChannel
		}
		listed[s.ID] = true
		if s.Source {
			sources++
		}
	}
	if sources > 1 {
		return errBadChannel
	}
	for _, s := range c.Servers {
		if s.Parent != 0 && (s.Parent == s.ID || !listed[s.Parent]) {
			return errBadChannel
		}
	}
	if (c.Timeshift != 0 && !listed[c.Timeshift]) || (c.Thumbnail != 0 && !listed[c.Thumbnail]) {
		return errBadChannel
	}
	return nil
}

func (a api) setChannel(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in chanConf
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&in); err != nil {
		a.fail(w, r, errBadChannel)
		return
	}
	if ok, err := a.e.d.liveStream(r.Context(), id); err != nil || !ok {
		a.fail(w, r, cmpErr(err, errNotFound))
		return
	}
	list, err := a.e.d.servers(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	known := map[uint32]bool{}
	for _, s := range list {
		if s.Status != StatusCancelled { // Main too (#69)
			known[s.ID] = true
		}
	}
	if err := in.check(known); err != nil {
		a.fail(w, r, err)
		return
	}
	if len(in.Servers) == 0 { // no default: a channel names its servers (#188)
		a.fail(w, r, errNoChannelServer)
		return
	}
	if err := a.e.d.setChannelConf(r.Context(), id, in); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.Replan(r.Context())
	a.channel(w, r)
}
