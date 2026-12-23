package admin

import (
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/modules"
)

// The paid modules of the package with modules (internal/modules,
// docs/modules.md). The open edition has none: GET answers an empty list and
// no module route exists.
//
//	GET /api/admin/modules     the edition and the modules of this build, each with whether it runs now
//	*   /api/admin/m/<key>/…   a module's own API (signed in, and only while the entitlement lists it)
//	*   /api/m/<key>/…         a module's public API (its own clients; only while the entitlement lists it)
func (h *Handler) registerModules(mux *http.ServeMux) {
	// every signed-in account: a module may have pages for resellers (Module.Accounts), whose ModuleGate asks here
	mux.HandleFunc("GET /api/admin/modules", h.guard.ProtectAny(h.modulesStatus))
	host := modules.Host{Entitled: h.moduleEntitled,
		Protect:    func(role string, next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect(role, next) },
		ProtectAny: func(next http.HandlerFunc) http.HandlerFunc { return h.guard.ProtectAny(next) },
		Services:   modules.Services{Store: h.st, Cache: h.c, Config: h.cfg, Bundle: h.b, Log: h.log, Auth: h.auth, Content: h.content}}
	if h.cfg != nil {
		host.DataDir = h.cfg.DataDir
	}
	if h.hqLink != nil {
		link := h.hqLink
		host.HQ, host.PanelID = link.ModuleCall, link.PanelID
		host.Quota = func(key string) map[string]int {
			if m, ok := link.Module(key); ok {
				return m.Quota
			}
			return nil
		}
	}
	if h.notify != nil {
		host.MailAccount = h.notify.MailAccount
	}
	modules.Mount(mux, host)
	modules.MountPublic(mux, host)
}

// SetModuleContent gives the modules the player API's content of a line (modules.LineContent); before Register.
func (h *Handler) SetModuleContent(c modules.LineContent) { h.content = c }

// moduleEntitled: the signed entitlement lists the module now (asked on every request of a module).
func (h *Handler) moduleEntitled(key string) bool {
	if h.hqLink == nil {
		return false
	}
	_, ok := h.hqLink.Module(key)
	return ok
}

type builtModule struct {
	Key    string     `json:"key"`
	Title  string     `json:"title"`
	Active bool       `json:"active"`
	Until  *time.Time `json:"until,omitempty"`
}

func (h *Handler) modulesStatus(w http.ResponseWriter, r *http.Request) {
	out := []builtModule{}
	for _, m := range modules.Built() {
		b := builtModule{Key: m.Key, Title: m.Title}
		if h.hqLink != nil {
			if a, ok := h.hqLink.Module(m.Key); ok {
				b.Active, b.Until = true, &a.Until
			}
		}
		out = append(out, b)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"edition": modules.Edition(), "modules": out})
}

// packageState: which package runs and which one the entitlement asks for
// (Maintenance › Updates offers the switch; the host installs it).
type packageState struct {
	Edition string   `json:"edition"` // open | modules
	Built   []string `json:"built"`   // the modules of this build
	Needs   []string `json:"needs"`   // modules running now whose code is in the package with modules
	Offer   string   `json:"offer,omitempty"`
}

func (h *Handler) packageState() packageState {
	st := packageState{Edition: modules.Edition(), Built: modules.Keys(), Needs: []string{}}
	switch {
	case h.packageNeeds != nil: // tests
		st.Needs = h.packageNeeds()
	case h.hqLink != nil:
		st.Needs = h.hqLink.PackageModules()
	}
	switch {
	case st.Edition == modules.EditionOpen && len(st.Needs) > 0:
		st.Offer = modules.EditionModules
	case st.Edition == modules.EditionModules && len(st.Needs) == 0:
		st.Offer = modules.EditionOpen // nothing needs it any more: back to the open package (the data stays)
	}
	return st
}
