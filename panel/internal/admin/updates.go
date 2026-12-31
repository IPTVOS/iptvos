package admin

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/hostops"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/updates"
)

// Updates from the public release channel (owner only; Maintenance ›
// Updates). The panel reads the signed channel file (updates.Checker) and
// the owner starts the update: the host (deploy/panel/iptvos, `iptvos jobs`)
// downloads the release, checks its signature, installs the panel and hands
// the stream agent over to its new program (viewers stay), and switches back
// when the new panel does not come up.
//
//	GET  /api/admin/updates?check=1   installed and newest version (check=1 reads the channel now), the last update job
//	POST /api/admin/updates/install   {version} queues the update to that version (the newest of the channel, or the one
//	                                  that runs while GET says "unfinished": its update was interrupted before its last steps)
//	PUT  /api/admin/updates/channel   {channel} stable | beta | dev (the update_channel setting), checked at once
//	POST /api/admin/updates/switch    {edition} open | modules: the same version as the other package (what "package" offers)
func (h *Handler) registerUpdates(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/updates/switch", h.guard.Protect("owner", h.switchPackage))
	mux.HandleFunc("GET /api/admin/updates", h.guard.Protect("owner", h.updateStatus))
	mux.HandleFunc("POST /api/admin/updates/install", h.guard.Protect("owner", h.installUpdate))
	mux.HandleFunc("PUT /api/admin/updates/channel", h.guard.Protect("owner", h.setUpdateChannel))
	mux.HandleFunc("GET /api/admin/docs/{name}", h.guard.Protect("viewer", h.releaseDoc))
}

// releaseDoc serves CHANGELOG.md / ROADMAP.md of the installed release
// (GET /api/admin/docs/changelog | roadmap, markdown).
func (h *Handler) releaseDoc(w http.ResponseWriter, r *http.Request) {
	file := map[string]string{"changelog": "CHANGELOG.md", "roadmap": "ROADMAP.md"}[r.PathValue("name")]
	if file == "" {
		http.NotFound(w, r)
		return
	}
	raw, err := os.ReadFile(filepath.Join(h.releaseDir(), file))
	if err != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"version": h.cfg.Version, "text": ""})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"version": h.cfg.Version, "text": string(raw)})
}

// releaseDir is the installed release's directory (CHANGELOG.md, the WHMCS
// module): DOCS_DIR, else (native) /opt/iptvos/releases/<version>/bin/iptv-core
// -> /opt/iptvos/releases/<version>.
func (h *Handler) releaseDir() string {
	if h.cfg.DocsDir != "" {
		return h.cfg.DocsDir
	}
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			return filepath.Dir(filepath.Dir(exe))
		}
	}
	return ""
}

// SetUpdates gives the handler the release channel checker.
func (h *Handler) SetUpdates(u *updates.Checker) { h.updates = u }

// SetHostOps gives the handler the host's job queue (updates of this server).
func (h *Handler) SetHostOps(o *hostops.Service) { h.hostops = o }

// updateJob: the newest update job of this server (nil: none).
func (h *Handler) updateJob() *hostops.Job {
	if h.hostops == nil {
		return nil
	}
	for _, j := range h.hostops.List(10) {
		if j.Kind == hostops.KindUpdate {
			return &j
		}
	}
	return nil
}

// unfinished tells that this version was switched to, but the host never came
// to the last step of its update (it writes its version for the panel there):
// the session or the server went away. While a job runs it is just not done yet.
func (h *Handler) unfinished(job *hostops.Job) bool {
	if h.hostops == nil || updates.IsDev(h.cfg.Version) || job != nil && (job.Status == "queued" || job.Status == "running") {
		return false
	}
	a := h.hostops.AgentInfo()
	return a.Installed && a.Version != "" && a.Version != h.cfg.Version
}

func (h *Handler) updateStatus(w http.ResponseWriter, r *http.Request) {
	st := updates.Status{Current: h.cfg.Version, Dev: updates.IsDev(h.cfg.Version)}
	if h.updates != nil {
		st = h.updates.Status()
		if r.URL.Query().Get("check") == "1" && st.Configured {
			st = h.updates.Check(r.Context())
		}
	}
	host := h.hostops != nil && h.hostops.AgentInfo().Installed // installed by the installer: it can update itself
	job := h.updateJob()
	out := map[string]any{"status": st, "host": host, "job": job, "package": h.packageState(), "unfinished": h.unfinished(job)}
	// the servers' versions and the load balancers' own updates after the
	// panel's (#181): their steps continue the update's log
	if e, ok := h.engine2.(agentRollout); ok {
		if ro, err := e.AgentRollout(r.Context()); err == nil {
			out["servers"] = ro
			if job != nil && job.Status == "done" && job.Params["version"] != "" && strings.TrimPrefix(job.Params["version"], "v") == ro.Target {
				if lines := ro.LogLines(); len(lines) > 0 {
					job.Log = strings.TrimRight(job.Log, "\n") + "\n" + strings.Join(lines, "\n") + "\n"
				}
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// agentRollout is the stream engine's view of the servers' versions
// (streamlink.Engine).
type agentRollout interface {
	AgentRollout(ctx context.Context) (streamlink.Rollout, error)
}

// switchPackage: the owner switches to the package with modules (a module that
// needs it runs now) or back to the open one (none does any more). The host
// installs the same version of the other package: it fetches the package with
// modules through this panel's link (iptv-core module-package) or the open one
// from the release channel, checks its signature, and keeps the data.
func (h *Handler) switchPackage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Edition string `json:"edition"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if h.hostops == nil || updates.IsDev(h.cfg.Version) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.update_no_host")
		return
	}
	if p := h.packageState(); in.Edition == "" || in.Edition != p.Offer {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.update_not_offered")
		return
	}
	j, err := h.hostops.Submit(hostops.KindUpdate, map[string]string{"version": h.cfg.Version, "edition": in.Edition}, h.guard.PrincipalName(r))
	switch {
	case errors.Is(err, hostops.ErrNoAgent):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.update_no_host")
		return
	case errors.Is(err, hostops.ErrBusy):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.update_running")
		return
	case err != nil:
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.update_package", "edition", in.Edition, "version", h.cfg.Version, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusAccepted, map[string]any{"job": j})
}

func (h *Handler) installUpdate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string `json:"version"`
	}
	if r.ContentLength != 0 {
		if err := decode(w, r, &in); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
	}
	if h.updates == nil || h.hostops == nil {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.update_no_host")
		return
	}
	st := h.updates.Status()
	if in.Version == "" {
		in.Version = st.Latest
	}
	finish := in.Version == h.cfg.Version && h.unfinished(h.updateJob())
	// only what the signed channel offers, and never older than what runs
	if !finish && (in.Version == "" || in.Version != st.Latest || !updates.Newer(in.Version, h.cfg.Version)) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.update_not_offered")
		return
	}
	params := map[string]string{"version": in.Version, "channel": st.Channel}
	if finish {
		delete(params, "channel") // nothing is read from it
	}
	j, err := h.hostops.Submit(hostops.KindUpdate, params, h.guard.PrincipalName(r))
	switch {
	case errors.Is(err, hostops.ErrNoAgent):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.update_no_host")
		return
	case errors.Is(err, hostops.ErrBusy):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.update_running")
		return
	case err != nil:
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.update_started", "from", h.cfg.Version, "to", in.Version, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusAccepted, map[string]any{"job": j})
}

// setUpdateChannel: the owner chose the release channel (stable or beta);
// the panel reads the new channel's file at once. A switch to stable never
// takes the panel back: an older version is not an update. The dev channel
// is set on the server only (channelChange).
func (h *Handler) setUpdateChannel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Channel string `json:"channel"`
	}
	if err := decode(w, r, &in); err != nil || !updates.ValidChannel(in.Channel) {
		h.badRequest(w, r, "channel: stable, beta or dev")
		return
	}
	if status, key := h.channelChange(r, in.Channel); key != "" {
		httpx.Error(w, r, h.b, status, key)
		return
	}
	if _, err := h.set.Update(r.Context(), map[string]any{"update_channel": in.Channel}); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.update_channel", "channel", in.Channel, "by", h.guard.PrincipalName(r))
	st := updates.Status{Current: h.cfg.Version, Channel: in.Channel, Dev: updates.IsDev(h.cfg.Version)}
	if h.updates != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), h.updates.CheckTimeout())
		defer cancel()
		st = h.updates.Status()
		if st.Configured {
			st = h.updates.Check(ctx)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"status": st, "job": h.updateJob()})
}

// channelChange checks a change of the release channel (#195, K-247) and
// says why it is refused (status and message key; "" when allowed):
//
//   - dev is ours: it is set, and left, only on the server (`iptvos update
//     --channel …`, which calls the panel with its ADMIN_TOKEN), never from
//     a session or a personal API key;
//   - stable only once a stable release is published (the panel reads the
//     channels now if no check told yet; when that read cannot tell, it says
//     so: error.update_stable_unknown, try again); a panel on beta is never moved.
func (h *Handler) channelChange(r *http.Request, to string) (int, string) {
	from := h.set.Get().UpdateChannel
	if to == from {
		return 0, ""
	}
	if p := principal(r); (to == updates.ChannelDev || from == updates.ChannelDev) && (p == nil || !p.APIKey || p.Admin != nil) {
		return http.StatusForbidden, "error.update_channel_server"
	}
	if to == updates.ChannelStable {
		state := ""
		if h.updates != nil {
			// StableState bounds its read with the host's wait (CheckTimeout); a
			// read that could not tell is not "no stable release"
			var err error
			if state, err = h.updates.StableState(context.WithoutCancel(r.Context())); err != nil {
				return http.StatusServiceUnavailable, "error.update_stable_unknown"
			}
		}
		if state != updates.StablePublished {
			return http.StatusConflict, "error.update_no_stable"
		}
	}
	return 0, ""
}
