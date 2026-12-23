package streamlink

import (
	"context"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// The host command's way to a load balancer's update and the certificates
// (#186: `iptvos lb update <name>|--all`, `iptvos cert renew`): through the
// panel, never over SSH from the host.
//
//	POST /api/admin/engine/servers/{id}/self-update  202 {version}; 409 {reason} when it cannot now
//	POST /api/admin/engine/certificate/check         202: the certificates are checked now (renewed when due or failed)

func (a api) registerSelfUpdate(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /api/admin/engine/servers/{id}/self-update", protect(a.selfUpdate))
	mux.HandleFunc("POST /api/admin/engine/certificate/check", protect(func(w http.ResponseWriter, r *http.Request) {
		a.e.kickCert()
		w.WriteHeader(http.StatusAccepted)
	}))
}

func (a api) selfUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	version, reason := a.e.UpdateAgentNow(id)
	if reason != "" {
		httpx.JSON(w, http.StatusConflict, map[string]string{"reason": reason, "version": version})
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]string{"version": version})
}

// UpdateAgentNow asks one load balancer to update itself to the panel's
// version now (the rollout's step, also for one that failed before for this
// version). reason when it cannot: dev (the panel is a development build),
// current (it is on the version), not_found, main (Main follows the panel's
// own update), away, no_updater (an Update agent over SSH sets it up once),
// busy (an update runs).
func (e *Engine) UpdateAgentNow(id uint32) (version, reason string) {
	target := e.releaseTarget()
	if target == "" {
		return "", "dev"
	}
	n, ok := e.lbOne(id)
	if !ok {
		e.mu.Lock()
		s, known := e.servers[id]
		e.mu.Unlock()
		switch {
		case !known:
			return target, "not_found"
		case s.Role == RoleMain:
			return target, "main"
		}
		return target, ReasonAway
	}
	switch {
	case n.s.Role == RoleMain:
		return target, "main"
	case !n.fresh:
		return target, ReasonAway
	case n.version() != "" && !versionLess(n.version(), target):
		return target, "current"
	case n.rep.Protocol < updateProtocol || n.rep.Update == nil:
		return target, ReasonNoUpdater
	case e.installBusy(n.s.SSHHost):
		return target, ReasonBusy
	}
	u := &e.upd
	u.mu.Lock()
	if u.target != target {
		u.target, u.started, u.order, u.rec = target, time.Now(), nil, map[uint32]*AgentUpdate{}
	}
	if r := u.rec[id]; r != nil && r.State == UpdUpdating {
		u.mu.Unlock()
		return target, ReasonBusy
	}
	u.record(n)
	u.mu.Unlock()
	go e.updateOne(context.Background(), id, target) // waits for the outcome (updateTimeout)
	return target, ""
}
