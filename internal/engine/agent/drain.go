package agent

// Drain (#32): before a restart that cannot hand its sources over (when the
// handover is impossible, or by hand) the agent takes no new
// viewers: it reports draining to Main (which sends new viewers to other
// LBs, one LB at a time), and answers new viewers itself with 503 and
// Retry-After so a balancer or a client goes elsewhere; /healthz says
// "draining" with 503. Viewers already watching go on (their segments,
// playlists with their session, reconnects with an LB session). The admin
// calls live on their own Unix socket (AdminHandler, Config.AdminSocketPath;
// #129), never on the status listener, and only root and the agent's own
// user may call them:
//
//	GET    /admin/drain                       {"draining", "since", "viewers"}
//	POST   /admin/drain?wait=2m&then=restart  drain; with then=restart wait until no viewers (or wait), then restart
//	DELETE /admin/drain                       take viewers again
//	POST   /admin/upgrade                     hand over to the agent binary on disk (OnUpgrade)

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// DrainWait is the longest a drain waits for the viewers to leave (the 2.0
// plan: 2 min).
const DrainWait = 2 * time.Minute

// drainRetryAfter is the Retry-After of a refused new viewer.
const drainRetryAfter = 30

// AdminHeader was on every admin call while they were on the status
// listener (an agent before #129 still wants it; iptv-agent upgrade sends it
// there).
const AdminHeader = "X-IPTV-Admin"

type drainState struct {
	on    atomic.Bool
	mu    sync.Mutex
	since time.Time
	// OnUpgrade, set by the program, hands over to a new process; with
	// stopWorkers the workers are stopped first (worker update).
	onUpgrade func(stopWorkers bool) (upgrade.Result, error)
}

// SetDraining turns drain on or off.
func (a *Agent) SetDraining(on bool) {
	a.drain.mu.Lock()
	defer a.drain.mu.Unlock()
	if on && !a.drain.on.Load() {
		a.drain.since = time.Now()
		a.log.Info("draining: no new viewers")
	}
	if !on && a.drain.on.Load() {
		a.log.Info("drain ended: viewers admitted again")
	}
	a.drain.on.Store(on)
}

// Draining reports whether the agent takes no new viewers, and since when.
func (a *Agent) Draining() (bool, time.Time) {
	a.drain.mu.Lock()
	defer a.drain.mu.Unlock()
	return a.drain.on.Load(), a.drain.since
}

// OnUpgrade sets what POST /admin/upgrade and a drain with then=restart
// call.
func (a *Agent) OnUpgrade(f func(stopWorkers bool) (upgrade.Result, error)) {
	a.drain.mu.Lock()
	a.drain.onUpgrade = f
	a.drain.mu.Unlock()
}

// Viewers counts who is watching: MPEG-TS viewers and HLS sessions of
// running channels, viewers of the recording (catch-up and Minute Delay) and
// of Direct Stream, LB-mode VOD sessions with an open response, and a proxy
// server's forwards in flight.
func (a *Agent) Viewers() int {
	_, n := a.load()
	a.vodConns.mu.Lock()
	n += len(a.vodConns.conns)
	a.vodConns.mu.Unlock()
	n += int(a.recViewers.Load())
	for _, d := range a.direct.snapshot() {
		n += d.viewers
	}
	if l := a.lb; l != nil { // a proxy server's forwards in flight (proxyserver.go)
		n += int(l.fwd.active.Load()) + l.recordingHLS(time.Now())
	}
	return n
}

// WaitDrained waits until nobody watches or max passed; it returns the
// viewers left.
func (a *Agent) WaitDrained(max time.Duration) int {
	deadline := time.Now().Add(max)
	for {
		n := a.Viewers()
		if n == 0 || !time.Now().Before(deadline) {
			return n
		}
		time.Sleep(min(250*time.Millisecond, time.Until(deadline)))
	}
}

// gate refuses new viewers while draining.
func (a *Agent) gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.drain.on.Load() {
			if r.URL.Path == "/healthz" {
				w.Header().Set("Retry-After", strconv.Itoa(drainRetryAfter))
				http.Error(w, "draining", http.StatusServiceUnavailable)
				return
			}
			if a.newViewer(r) {
				w.Header().Set("Retry-After", strconv.Itoa(drainRetryAfter))
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "draining: try another server", http.StatusServiceUnavailable)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// newViewer tells a request that starts watching from one of a viewer
// already here.
func (a *Agent) newViewer(r *http.Request) bool {
	p := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	// a proxy server's forward /x/<lb>/<path>: judged by the path it
	// forwards (proxyserver.go)
	if len(p) >= 3 && p[0] == strings.Trim(proxyPrefix, "/") {
		p = p[2:]
	}
	s := r.URL.Query().Get("s")
	switch {
	case len(p) == 0:
		return false
	case p[0] == "live" && len(p) == 2: // /live/<ch>.ts, .m3u8: an LB session continues
		return s == ""
	case p[0] == "live" && len(p) == 3:
		if _, file := splitQuality(p[2]); file != "index.m3u8" { // segments, the delayed playlist
			return false
		}
		if a.lb != nil {
			return s == ""
		}
		return !validSID(s) || !a.hls.has(p[1], s)
	case p[0] == "live" && len(p) == 4: // line login
		return true
	case p[0] == "timeshift":
		return len(p) == 6 && s == "" // a stream or playlist without a session; segments go on
	case p[0] == "vod":
		if len(p) >= 2 && p[1] == "queue.json" {
			return false
		}
		if a.lb != nil {
			return s == ""
		}
		rg := r.Header.Get("Range")
		return rg == "" || strings.HasPrefix(rg, "bytes=0-") // a seek or a resume goes on
	case p[0] == "relay":
		return true
	}
	return false
}

// has reports a live HLS session of a channel.
func (h *hlsServer) has(id, sid string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.sess[id+"/"+sid]
	return ok
}

// peerKey is the context key of the admin caller's user id
// (AdminConnContext).
type peerKey struct{}

// AdminConnContext notes the user id of the process at the other end of an
// admin socket connection (the kernel's credentials of the peer, SO_PEERCRED
// on Linux) for adminOK; it is the admin server's ConnContext.
func AdminConnContext(ctx context.Context, c net.Conn) context.Context {
	uid := -1
	if uc, ok := c.(*net.UnixConn); ok {
		if u, err := peerUID(uc); err == nil {
			uid = u
		}
	}
	return context.WithValue(ctx, peerKey{}, uid)
}

// agentUID is the agent's user (tests set another).
var agentUID = os.Geteuid

// adminOK allows admin calls from root and the agent's own user only, over
// the admin socket (the caller's credentials, AdminConnContext): another
// user on the machine may not drain or restart the agent.
func adminOK(w http.ResponseWriter, r *http.Request) bool {
	uid, ok := r.Context().Value(peerKey{}).(int)
	if !ok || uid < 0 || (uid != 0 && uid != agentUID()) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// AdminHandler serves the admin calls (drain, upgrade): only on the admin
// socket, whose server sets ConnContext to AdminConnContext.
func (a *Agent) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	a.adminRoutes(mux)
	return mux
}

// ListenAdmin listens on the admin socket path: mode 0600, in a directory
// made 0700 when it is missing (one another user may write to is
// refused). A socket left there by an earlier run is replaced; anything
// else at the path is refused. The socket stays when the listener closes
// (an upgrade hands it to the new process).
func ListenAdmin(path string) (*net.UnixListener, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("admin socket %q: not an absolute path", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// nobody else may put a socket of theirs in its place
	if st, err := os.Lstat(dir); err != nil {
		return nil, err
	} else if sys, ok := st.Sys().(*syscall.Stat_t); !st.IsDir() || st.Mode().Perm()&0o022 != 0 ||
		(ok && sys.Uid != 0 && int(sys.Uid) != os.Geteuid()) {
		return nil, fmt.Errorf("admin socket %s: its folder may be changed by another user: refused", path)
	}
	switch st, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case st.Mode()&fs.ModeSocket == 0:
		return nil, fmt.Errorf("admin socket %s: something else is there: refused", path)
	default:
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	ln.SetUnlinkOnClose(false)
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		os.Remove(path)
		return nil, err
	}
	return ln, nil
}

func loopbackHost(hostport string) bool {
	h, _, err := net.SplitHostPort(hostport)
	if err != nil {
		h = hostport
	}
	if h == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(h, "[]"))
	return err == nil && ip.Unmap().IsLoopback()
}

// DrainView is GET /admin/drain.
type DrainView struct {
	Draining bool       `json:"draining"`
	Since    *time.Time `json:"since,omitempty"`
	Viewers  int        `json:"viewers"`
	Restart  string     `json:"restart,omitempty"` // the result of then=restart
}

func (a *Agent) drainView() DrainView {
	on, since := a.Draining()
	v := DrainView{Draining: on, Viewers: a.Viewers()}
	if on {
		v.Since = &since
	}
	return v
}

func (a *Agent) adminRoutes(mux *http.ServeMux) {
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /admin/drain", func(w http.ResponseWriter, r *http.Request) {
		if adminOK(w, r) {
			writeJSON(w, http.StatusOK, a.drainView())
		}
	})
	mux.HandleFunc("DELETE /admin/drain", func(w http.ResponseWriter, r *http.Request) {
		if adminOK(w, r) {
			a.SetDraining(false)
			writeJSON(w, http.StatusOK, a.drainView())
		}
	})
	mux.HandleFunc("POST /admin/drain", func(w http.ResponseWriter, r *http.Request) {
		if !adminOK(w, r) {
			return
		}
		wait := DrainWait
		if s := r.URL.Query().Get("wait"); s != "" {
			d, err := time.ParseDuration(s)
			if err != nil || d < 0 || d > 30*time.Minute {
				http.Error(w, "bad wait", http.StatusBadRequest)
				return
			}
			wait = d
		}
		then := r.URL.Query().Get("then")
		if then != "" && then != "restart" && then != "none" {
			http.Error(w, "then: restart or none", http.StatusBadRequest)
			return
		}
		a.SetDraining(true)
		if then != "restart" {
			writeJSON(w, http.StatusOK, a.drainView())
			return
		}
		left := a.WaitDrained(wait)
		res, err := a.runUpgrade(true)
		v := a.drainView()
		if err != nil {
			v.Restart = "failed: " + err.Error()
			writeJSON(w, http.StatusInternalServerError, v)
			return
		}
		v.Restart = fmt.Sprintf("restarted: pid %d, version %s, %d viewers were still here", res.PID, res.Version, left)
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("POST /admin/upgrade", func(w http.ResponseWriter, r *http.Request) {
		if !adminOK(w, r) {
			return
		}
		res, err := a.runUpgrade(false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

func (a *Agent) runUpgrade(stopWorkers bool) (upgrade.Result, error) {
	a.drain.mu.Lock()
	f := a.drain.onUpgrade
	a.drain.mu.Unlock()
	if f == nil {
		return upgrade.Result{}, fmt.Errorf("upgrade is not available in this process")
	}
	return f(stopWorkers)
}

// drainReport adds the protocol version, the drain and whether there is room
// to a report.
func (a *Agent) drainReport(rep *uplink.Report) {
	rep.Protocol = uplink.ProtocolVersion
	rep.Full, rep.KeptFull = a.full(false), a.full(true)
	rep.Draining = a.drain.on.Load()
}

// drainMetrics adds the drain to the metrics.
func (a *Agent) drainMetrics(sb *strings.Builder) {
	on := 0
	if a.drain.on.Load() {
		on = 1
	}
	fmt.Fprintf(sb, "# HELP iptv_agent_draining 1 while the agent takes no new viewers\n# TYPE iptv_agent_draining gauge\niptv_agent_draining %d\n", on)
	n := 0
	if o := a.Older(); o != nil {
		n = o.Viewers
	}
	fmt.Fprintf(sb, "# HELP iptv_agent_previous_process_viewers viewers the process from before the last update still serves\n# TYPE iptv_agent_previous_process_viewers gauge\niptv_agent_previous_process_viewers %d\n", n)
}
