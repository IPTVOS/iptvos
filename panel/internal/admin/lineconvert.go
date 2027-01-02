package admin

import (
	"context"
	"errors"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// A line turns into a MAG line and back (store/lineconvert.go):
//
//	GET  /api/admin/lines/{id}/convert?to=mag|line   what the change would do: {to, stops, connections, sessions,
//	                                                 refused, message, confirm_package}
//	POST /api/admin/lines/{id}/convert               {to, mac?, confirm_package?} → {line, sessions_ended}
//
// The line keeps its package, expiry, bouquets, owner, customer, rules,
// credits and history; apps paired with it and its allowed apps end with
// the way to MAG. A MAG line is one box with one connection (owner's
// rule), so the way to MAG asks for the MAC and ends with one connection;
// the way back makes a user name and a password, read from the line's access
// data like those of a new line. The line's open sessions end either way.
//
// Refused where money would be lost: a line with extra connections, a line
// an open order buys extra connections for (the order is cancelled or paid
// first), and a restream line. The store decides that again on the locked
// row, so an order paid meanwhile is not lost. A package that is not for the other kind
// stops the change too; the team can confirm it (confirm_package), a reseller
// cannot, and changes only lines whose package is for both kinds. Nothing is
// charged and nothing is paid back.
func (h *Handler) registerLineConvert(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/lines/{id}/convert", h.guard.ProtectAny(h.convertLineCheck))
	mux.HandleFunc("POST /api/admin/lines/{id}/convert", h.guard.ProtectAny(h.convertLine))
}

// convertPlan is what turning a line into the other kind would do.
type convertPlan struct {
	To string `json:"to"` // mag | line
	// Stops: what stops working: login (the user name and password, with them
	// every playlist and app), connections (more than one at a time), box (the
	// box and its portal URL).
	Stops []string `json:"stops"`
	// Connections: what the line has now and afterwards (0 = unlimited).
	Connections [2]int `json:"connections"`
	Sessions    int    `json:"sessions"` // open sessions that end
	// Refused: why it cannot be done (an error code, "" = it can), with its
	// message in the caller's language.
	Refused string `json:"refused"`
	Message string `json:"message"`
	// ConfirmPackage: the line's package is not for the other kind; the
	// change needs confirm_package.
	ConfirmPackage bool `json:"confirm_package"`
}

// planConvert works out the change of line u to kind to for the caller.
func (h *Handler) planConvert(r *http.Request, u *store.User, to string) (*convertPlan, error) {
	p := principal(r)
	plan := &convertPlan{To: to, Stops: []string{}, Connections: [2]int{u.MaxConnections, u.MaxConnections}}
	var pkg *store.Package
	if u.PackageID != nil {
		var err error
		if pkg, err = h.st.PackageByID(r.Context(), *u.PackageID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	switch {
	case u.Kind == "restream":
		plan.Refused = "error.convert_restream"
	case u.Kind == to:
		plan.Refused = "error.convert_same_kind"
	case u.Status == "banned" && !p.IsStaff():
		plan.Refused = "error.line_banned"
	case to == "mag" && u.ExtraConnections > 0: // paid for on top of the package, and a box has one connection
		plan.Refused = "error.convert_extra_connections"
	case to == "mag" && h.lineOrdersExtras(r, u.ID):
		plan.Refused = "error.convert_open_order"
	case !p.IsStaff() && (pkg == nil || pkg.LineKinds != "all"):
		plan.Refused = "error.convert_package_kind"
	case pkg != nil && !pkg.AllowsKind(to):
		plan.ConfirmPackage = true
	}
	// the way to MAG ends the line's allowed apps: a change of its
	// restrictions, which the caller's permissions may not allow
	if plan.Refused == "" && to == "mag" && len(u.AllowedUAs) > 0 && !p.IsStaff() {
		rights, err := h.guard.Rights(r.Context(), p)
		if err != nil {
			return nil, err
		}
		if !rights.EditRestrictions {
			plan.Refused = "error.restrictions_off"
		}
	}
	if to == "mag" {
		plan.Stops = append(plan.Stops, "login")
		plan.Connections[1] = 1
		if u.MaxConnections != 1 {
			plan.Stops = append(plan.Stops, "connections")
		}
	} else {
		plan.Stops = append(plan.Stops, "box")
		plan.Connections[1] = 1
		if pkg != nil {
			if plan.Connections[1] = pkg.MaxConnections; pkg.MaxConnections > 0 {
				plan.Connections[1] += u.ExtraConnections
			}
		}
	}
	if plan.Refused != "" {
		plan.Message = h.b.T(i18n.LangFrom(r.Context()), plan.Refused)
	}
	if conns, err := h.allConnections(r.Context()); err == nil {
		for _, c := range conns {
			if c.UserID == u.ID && !c.Preview {
				plan.Sessions++
			}
		}
	}
	return plan, nil
}

// lineOrdersExtras: an open order buys extra connections for the line. An
// error counts as none: the store asks again before it changes anything.
func (h *Handler) lineOrdersExtras(r *http.Request, id int64) bool {
	ordered, err := h.st.LineOrdersExtras(r.Context(), id)
	return err == nil && ordered
}

func convertTarget(to string) bool { return to == "mag" || to == "line" }

func (h *Handler) convertLineCheck(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	to := r.URL.Query().Get("to")
	if !convertTarget(to) {
		h.badRequest(w, r, "to must be mag or line")
		return
	}
	plan, err := h.planConvert(r, u, to)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, plan)
}

func (h *Handler) convertLine(w http.ResponseWriter, r *http.Request) {
	u0, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	var in struct {
		To             string `json:"to"`
		MAC            string `json:"mac"`             // to mag: the box
		ConfirmPackage bool   `json:"confirm_package"` // the team: although the package is not for that kind
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if !convertTarget(in.To) {
		h.badRequest(w, r, "to must be mag or line")
		return
	}
	plan, err := h.planConvert(r, u0, in.To)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if plan.Refused != "" {
		status := http.StatusConflict
		if plan.Refused == "error.convert_package_kind" || plan.Refused == "error.restrictions_off" {
			status = http.StatusForbidden
		}
		httpx.Error(w, r, h.b, status, plan.Refused)
		return
	}
	if plan.ConfirmPackage && !in.ConfirmPackage {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.convert_package_confirm")
		return
	}
	// A new login either way: the old one must not come back with a later change.
	password := randomLinePassword()
	hash, err := auth.HashPassword(password)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	sealed := h.guard.SealPassword(password)
	var u *store.User
	var boxes []int64
	if in.To == "mag" {
		macs, msg := normalizeMACs([]string{in.MAC})
		if msg == "" && len(macs) == 0 {
			msg = "a MAG line needs its MAC address"
		}
		if msg != "" {
			h.badRequest(w, r, msg)
			return
		}
		u, err = h.st.LineToMAG(r.Context(), u0.ID, macs[0], magUsername(macs[0]), hash, sealed)
		// the box of another line, or a line that has the login made from this MAC
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrUsernameTaken) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.stb_mac_taken")
			return
		}
	} else {
		var name string
		if name, err = h.Lines().FreeUsername(r.Context()); err == nil {
			u, boxes, err = h.st.MAGToLine(r.Context(), u0.ID, name, hash, sealed)
		}
	}
	switch { // changed meanwhile
	case errors.Is(err, store.ErrLineKind):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.convert_same_kind")
		return
	case errors.Is(err, store.ErrLineExtras):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.convert_extra_connections")
		return
	case errors.Is(err, store.ErrLineOrder):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.convert_open_order")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.c.InvalidateUser(r.Context(), u0) // the old login signs in no more
	_ = h.c.InvalidateUser(r.Context(), u)
	h.c.FlushUserAccess(r.Context(), u.ID)
	h.endDeviceSessions(r.Context(), boxes...)
	ended := h.endLineSessions(r.Context(), u.ID)
	h.hooks.Publish(r.Context(), "line.updated", u.OwnerID, webhooks.LineData(u))
	httpx.JSON(w, http.StatusOK, map[string]any{"line": h.viewOne(r, u), "sessions_ended": ended})
}

// endLineSessions closes what a line plays now and says how many it closed.
func (h *Handler) endLineSessions(ctx context.Context, lineID int64) int {
	conns, err := h.allConnections(ctx)
	if err != nil {
		return 0
	}
	n := 0
	for _, c := range conns {
		if c.UserID == lineID && !c.Preview && h.kickConn(ctx, c) == nil {
			n++
		}
	}
	return n
}
