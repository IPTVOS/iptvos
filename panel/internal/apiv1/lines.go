package apiv1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Lines are the panel's line handlers (admin.Handler.Lines()). The v1 line
// writes run through them, so a line a billing system makes or changes gets
// the panel's checks, credit charges, plan limits, audit entries and
// webhooks; v1 only translates the request and the answer. Each handler
// takes the panel's JSON body and the path value "id".
type Lines interface {
	Create(w http.ResponseWriter, r *http.Request)  // POST /api/admin/lines
	Update(w http.ResponseWriter, r *http.Request)  // PATCH /api/admin/lines/{id}
	Extend(w http.ResponseWriter, r *http.Request)  // POST /api/admin/lines/{id}/extend
	Delete(w http.ResponseWriter, r *http.Request)  // DELETE /api/admin/lines/{id}
	Access(w http.ResponseWriter, r *http.Request)  // GET /api/admin/lines/{id}/access
	Package(w http.ResponseWriter, r *http.Request) // change-package: {package_id} → {line, charged}
	// A line's add-ons (addons.go): GET, POST {addon_ids} and DELETE (path value "addon") of /api/admin/lines/{id}/addons.
	Addons(w http.ResponseWriter, r *http.Request)
	AddAddons(w http.ResponseWriter, r *http.Request)
	RemoveAddon(w http.ResponseWriter, r *http.Request)
	// The viewers' connections (connections.go).
	Connections(w http.ResponseWriter, r *http.Request) // GET /api/admin/connections
	Kick(w http.ResponseWriter, r *http.Request)        // POST /api/admin/connections/{id}/kick
	FreeUsername(ctx context.Context) (string, error)
	Password() string
}

// SetLines mounts the line endpoints (without them only ping, packages and
// credits answer).
func (a *API) SetLines(l Lines) { a.lines = l }

func (a *API) registerLines(mux Router) {
	mux.HandleFunc("GET /api/v1/lines", a.read(a.findLines))
	mux.HandleFunc("POST /api/v1/lines", a.write(a.createLine))
	mux.HandleFunc("GET /api/v1/lines/{id}", a.read(a.getLine))
	mux.HandleFunc("DELETE /api/v1/lines/{id}", a.write(a.deleteLine))
	mux.HandleFunc("POST /api/v1/lines/{id}/suspend", a.write(a.setStatus("disabled")))
	mux.HandleFunc("POST /api/v1/lines/{id}/unsuspend", a.write(a.setStatus("active")))
	mux.HandleFunc("POST /api/v1/lines/{id}/renew", a.write(a.renewLine))
	mux.HandleFunc("POST /api/v1/lines/{id}/extend", a.write(a.extendLine))
	mux.HandleFunc("POST /api/v1/lines/{id}/change-package", a.write(a.changePackage))
	mux.HandleFunc("POST /api/v1/lines/{id}/password", a.write(a.setPassword))
	mux.HandleFunc("GET /api/v1/lines/{id}/access", a.read(a.lineAccess))
	mux.HandleFunc("POST /api/v1/lines/{id}/external-ref", a.write(a.setExternalRef))
	mux.HandleFunc("GET /api/v1/lines/panel-orders", a.read(a.panelOrders))
	mux.HandleFunc("GET /api/v1/lines/{id}/activity", a.read(a.lineActivity))
	a.registerAddons(mux)
	a.registerConnections(mux)
}

// lineView is a line in v1. status: active | suspended | banned (a ban is
// the team's; v1 cannot lift it); expired tells whether exp_date passed.
type lineView struct {
	ID             int64      `json:"id"`
	Username       string     `json:"username"`
	Kind           string     `json:"kind"` // line | mag | restream
	Status         string     `json:"status"`
	Expired        bool       `json:"expired"`
	ExpDate        *time.Time `json:"exp_date"`    // null = never expires
	StartHours     *int       `json:"start_hours"` // an activation code nobody has played yet: the time it gets then; exp_date is the last day for that
	PackageID      *int       `json:"package_id"`
	PackageName    string     `json:"package_name"`
	AddonIDs       []int      `json:"addon_ids"`       // the add-ons it has now (GET /addons)
	MaxConnections int        `json:"max_connections"` // 0 = unlimited
	IsTrial        bool       `json:"is_trial"`
	MACs           []string   `json:"macs"` // MAG lines: their set-top boxes
	ExternalRef    string     `json:"external_ref"`
	Own            bool       `json:"own"`            // the caller's own line, not one of an account below it (the team: the operator's)
	CustomerEmail  string     `json:"customer_email"` // the customer account's e-mail ("" = none): an import matches its client by it
	Notes          string     `json:"notes"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"` // the last change of the fields above
	// The line's access rules: the countries and apps (user agents) it may
	// be used from (empty = any), the ISP lock and the exemption from the VPN
	// block. A new line starts with its package's.
	AllowedCountries []string `json:"allowed_countries"`
	AllowedUAs       []string `json:"allowed_uas"`
	ISPLock          bool     `json:"isp_lock"`
	AllowVPN         bool     `json:"allow_vpn"`
	// How the line is served: the stream server its viewers go to first
	// (0 = none), the output formats its players may ask for (ts, hls,
	// player; empty = all) and the rule when all connections are in use.
	// for the team's keys only
	PreferServer *int      `json:"prefer_server,omitempty"`
	OutFormats   *[]string `json:"out_formats,omitempty"`
	ConnRule     *string   `json:"conn_rule,omitempty"`
	// NewPassword: only in the answer of the call that set the password,
	// and only for an account that may not read line passwords (access
	// gives it none): the one time it sees it.
	NewPassword string `json:"new_password,omitempty"`
}

func v1Status(s string) string {
	if s == "disabled" {
		return "suspended"
	}
	return s
}

func (a *API) view(ctx context.Context, u *store.User) lineView {
	addons, _ := a.st.AddonIDs(ctx, []int64{u.ID})
	return a.viewNamed(ctx, u, nil, nil, addons)
}

// viewNamed is view with the package names and customer e-mails already
// looked up (a list passes the same maps for all its lines; nil = none), and
// the add-ons of the lines.
func (a *API) viewNamed(ctx context.Context, u *store.User, names map[int]string, emails map[int64]string, addons map[int64][]int) lineView {
	v := lineView{ID: u.ID, Username: u.Username, Kind: u.Kind, Status: v1Status(u.Status), ExpDate: u.ExpDate,
		Expired: u.ExpDate != nil && u.ExpDate.Before(time.Now()), StartHours: u.StartHours, PackageID: u.PackageID, MaxConnections: u.MaxConnections,
		IsTrial: u.IsTrial, MACs: []string{}, ExternalRef: u.ExternalRef, Own: ownLine(adminauth.PrincipalFrom(ctx), u),
		Notes: u.Notes, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
		AllowedCountries: nonNil(u.AllowedCountries), AllowedUAs: nonNil(u.AllowedUAs), ISPLock: u.ISPLock, AllowVPN: u.AllowVPN, AddonIDs: []int{}}
	if p := adminauth.PrincipalFrom(ctx); p != nil && p.IsStaff() {
		v.PreferServer, v.OutFormats, v.ConnRule = &u.PreferServer, new(nonNil(u.OutFormats)), &u.ConnRule
	}
	if l := addons[u.ID]; l != nil {
		v.AddonIDs = l
	}
	if id := u.PackageID; id != nil {
		name, ok := names[*id]
		if !ok {
			if p, err := a.st.PackageByID(ctx, *id); err == nil {
				name = p.Name
			}
			if names != nil {
				names[*id] = name
			}
		}
		v.PackageName = name
	}
	if id := u.CustomerID; id != nil {
		email, ok := emails[*id]
		if !ok {
			if c, err := a.st.CustomerByID(ctx, *id); err == nil {
				email = c.Email
			}
			if emails != nil {
				emails[*id] = email
			}
		}
		v.CustomerEmail = email
	}
	if u.Kind == "mag" {
		if list, err := a.st.LineDevices(ctx, u.ID); err == nil {
			for _, d := range list {
				v.MACs = append(v.MACs, d.MAC)
			}
		}
	}
	return v
}

// ownLine: the line is the caller's own – a reseller's, not of an account
// below it; the team's (staff, ADMIN_TOKEN): the operator's, no reseller's.
// An external_ref is unique only per owner, so a billing system matches its
// services to own lines only.
func ownLine(p *adminauth.Principal, u *store.User) bool {
	if p == nil {
		return false
	}
	if p.IsStaff() {
		return u.OwnerID == nil
	}
	return p.Admin != nil && u.OwnerID != nil && *u.OwnerID == p.Admin.ID
}

// inScope: the line belongs to the caller (scope nil = the team: every line).
func inScope(scope []int64, u *store.User) bool {
	if scope == nil {
		return true
	}
	if u.OwnerID == nil {
		return false
	}
	for _, id := range scope {
		if id == *u.OwnerID {
			return true
		}
	}
	return false
}

// line loads the line of the path within the caller's scope; another
// account's line is not_found, like one that does not exist.
func (a *API) line(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid line id")
		return nil, false
	}
	return a.lineByID(w, r, id)
}

// lineByID is line for an id from elsewhere (a body).
func (a *API) lineByID(w http.ResponseWriter, r *http.Request, id int64) (*store.User, bool) {
	scope, err := a.guard.Scope(r.Context(), adminauth.PrincipalFrom(r.Context()))
	if err != nil {
		a.internal(w, r, err)
		return nil, false
	}
	u, err := a.st.UserByID(r.Context(), id)
	if err == nil && !inScope(scope, u) {
		err = store.ErrNotFound
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		a.fail(w, r, http.StatusNotFound, "error.not_found")
		return nil, false
	case err != nil:
		a.internal(w, r, err)
		return nil, false
	}
	return u, true
}

// reply answers with the line as it is now.
func (a *API) reply(w http.ResponseWriter, r *http.Request, status int, id int64) {
	a.replyPassword(w, r, status, id, "")
}

// replyPassword is reply after a call that set the line's password: an
// account whose permissions hide line passwords reads it here, once.
func (a *API) replyPassword(w http.ResponseWriter, r *http.Request, status int, id int64, password string) {
	u, err := a.st.UserByID(r.Context(), id)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	v := a.view(r.Context(), u)
	if password != "" && u.Kind != "mag" {
		rights, err := a.guard.Rights(r.Context(), adminauth.PrincipalFrom(r.Context()))
		if err != nil {
			a.internal(w, r, err)
			return
		}
		if !rights.SeePasswords {
			v.NewPassword = password
		}
	}
	httpx.JSON(w, status, v)
}

// capture keeps a panel handler's answer.
type capture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capture) Header() http.Header { return c.header }
func (c *capture) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.body.Write(b)
}
func (c *capture) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
}

// panel runs a panel line handler with body (JSON, nil = none) for line id
// (0 = none). A 2xx answer is returned; an error is passed on to the caller
// as it is (under /api/v1/ it already carries its v1 code) and ok is false.
func (a *API) panel(w http.ResponseWriter, r *http.Request, h http.HandlerFunc, method string, id int64, body any) (answer []byte, ok bool) {
	pv := ""
	if id > 0 {
		pv = strconv.FormatInt(id, 10)
	}
	return a.panelAt(w, r, h, method, pv, body)
}

// panelAt is panel with the path value "id" as it is ("" = none): a
// connection's id is no number.
func (a *API) panelAt(w http.ResponseWriter, r *http.Request, h http.HandlerFunc, method, id string, body any) (answer []byte, ok bool) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			a.internal(w, r, err)
			return nil, false
		}
	}
	req := r.Clone(r.Context())
	req.Method = method
	req.Body = io.NopCloser(bytes.NewReader(payload))
	req.ContentLength = int64(len(payload))
	req.Header.Set("Content-Type", "application/json")
	if id != "" {
		req.SetPathValue("id", id)
	}
	c := &capture{header: http.Header{}}
	h(c, req)
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if c.status < 200 || c.status > 299 {
		for k, v := range c.header {
			w.Header()[k] = v
		}
		w.WriteHeader(c.status)
		_, _ = w.Write(c.body.Bytes())
		return nil, false
	}
	return c.body.Bytes(), true
}

// findLines: GET /api/v1/lines – the caller's lines by id, a page at a
// time (limit 1-500, default 100; after = the last id of the page before,
// next_after in the answer, null on the last page), filtered by
// external_ref, username, status (active | suspended | banned) and
// updated_since (RFC 3339: changed at or after).
func (a *API) findLines(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.LineFilter{ExternalRef: strings.TrimSpace(q.Get("external_ref")), Username: strings.TrimSpace(q.Get("username"))}
	switch s := q.Get("status"); s {
	case "":
	case "active", "banned":
		f.Status = s
	case "suspended":
		f.Status = "disabled"
	default:
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "status must be active, suspended or banned")
		return
	}
	if v := q.Get("updated_since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "updated_since must be an RFC 3339 time (2026-11-28T12:00:00Z)")
			return
		}
		f.UpdatedSince = &t
	}
	after, ok := a.number(w, r, "after", 0, 1<<63-1)
	if !ok {
		return
	}
	limit, ok := a.number(w, r, "limit", 1, 500)
	if !ok {
		return
	}
	f.AfterID, f.Limit = after, int(limit)
	scope, err := a.guard.Scope(r.Context(), adminauth.PrincipalFrom(r.Context()))
	if err != nil {
		a.internal(w, r, err)
		return
	}
	list, more, err := a.st.PageLines(r.Context(), scope, f)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]lineView, 0, len(list))
	names, emails := map[int]string{}, map[int64]string{}
	ids := make([]int64, len(list))
	for i := range list {
		ids[i] = list[i].ID
	}
	addons, err := a.st.AddonIDs(r.Context(), ids)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	for i := range list {
		out = append(out, a.viewNamed(r.Context(), &list[i], names, emails, addons))
	}
	var next *int64
	if more {
		next = &list[len(list)-1].ID
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"lines": out, "next_after": next})
}

// number reads the query parameter name, a number from lo to hi (0 when it
// is left out). false: a bad_request error was written.
func (a *API) number(w http.ResponseWriter, r *http.Request, name string, lo, hi int64) (int64, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < lo || n > hi {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", fmt.Sprintf("%s must be a number from %d to %d", name, lo, hi))
		return 0, false
	}
	return n, true
}

func (a *API) getLine(w http.ResponseWriter, r *http.Request) {
	if u, ok := a.line(w, r); ok {
		httpx.JSON(w, http.StatusOK, a.view(r.Context(), u))
	}
}

// createLine: POST /api/v1/lines. Without a username (kind line) the panel
// picks a free one, without a password a random one; read both from access.
func (a *API) createLine(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PackageID   *int   `json:"package_id"`
		Kind        string `json:"kind"` // line (default) | mag
		Username    string `json:"username"`
		Password    string `json:"password"`
		MAC         string `json:"mac"` // MAG lines
		Notes       string `json:"notes"`
		ExternalRef string `json:"external_ref"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	body := map[string]any{"package_id": in.PackageID, "notes": in.Notes, "external_ref": in.ExternalRef}
	switch in.Kind {
	case "", "line":
		if strings.TrimSpace(in.MAC) != "" {
			a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "mac is only for MAG lines (kind: mag)")
			return
		}
		if in.Username == "" {
			name, err := a.lines.FreeUsername(r.Context())
			if err != nil {
				a.internal(w, r, err)
				return
			}
			in.Username = name
		}
		if in.Password == "" {
			in.Password = a.lines.Password()
		}
		body["kind"] = "line"
	case "mag":
		if strings.TrimSpace(in.MAC) == "" {
			a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "a MAG line needs its mac")
			return
		}
		body["kind"], body["macs"] = "mag", []string{in.MAC}
	default:
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "kind must be line or mag")
		return
	}
	if in.Username != "" {
		body["username"] = in.Username
	}
	if in.Password != "" {
		body["password"] = in.Password
	}
	answer, ok := a.panel(w, r, a.lines.Create, http.MethodPost, 0, body)
	if !ok {
		return
	}
	booked(w)
	var made struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(answer, &made); err != nil || made.ID == 0 {
		a.internal(w, r, errBadAnswer)
		return
	}
	a.replyPassword(w, r, http.StatusCreated, made.ID, in.Password)
}

var errBadAnswer = errors.New("the panel's line handler gave no line id")

// setStatus: suspend (disabled) and unsuspend (active). The expiry stays,
// nothing is charged; a line already in the state answers as it is. A
// banned line stays banned (line_banned). An optional {reason} is kept in
// the audit log with the request.
func (a *API) setStatus(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Reason string `json:"reason"`
		}
		if !a.Decode(w, r, &in) {
			return
		}
		u, ok := a.line(w, r)
		if !ok {
			return
		}
		switch u.Status {
		case "banned":
			a.fail(w, r, http.StatusConflict, "error.line_banned")
			return
		case status:
			httpx.JSON(w, http.StatusOK, a.view(r.Context(), u))
			return
		}
		if _, ok := a.panel(w, r, a.lines.Update, http.MethodPatch, u.ID, map[string]any{"status": status}); ok {
			a.reply(w, r, http.StatusOK, u.ID)
		}
	}
}

// renewLine: the package's days on top of the expiry (from now when it
// passed), charged like a renewal in the panel: with a bigger package also
// its difference for the time left. {package_id?}: the line's own package
// when left out. Answers the line and the credits charged.
func (a *API) renewLine(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PackageID *int `json:"package_id"`
		// AddonIDs: the line's add-ons to renew with it (absent: all of them).
		AddonIDs *[]int `json:"addon_ids"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	if u.Status == "banned" {
		a.fail(w, r, http.StatusConflict, "error.line_banned")
		return
	}
	if in.PackageID == nil {
		in.PackageID = u.PackageID
	}
	if in.PackageID == nil {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "the line has no package: package_id is required")
		return
	}
	a.extended(w, r, u, withAddons(map[string]any{"package_id": *in.PackageID}, in.AddonIDs))
}

// extendLine: {days}, any length without a package: the team, and accounts
// on an unlimited plan (the panel's rule for them). Others pay per package:
// renew.
func (a *API) extendLine(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Days     int    `json:"days"`
		AddonIDs *[]int `json:"addon_ids"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	if in.Days < 1 || in.Days > 3660 {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "days must be a number from 1 to 3660")
		return
	}
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	if u.Status == "banned" {
		a.fail(w, r, http.StatusConflict, "error.line_banned")
		return
	}
	if p := adminauth.PrincipalFrom(r.Context()); !p.IsStaff() {
		plan, err := a.st.PlanAccess(r.Context(), p.ID(), false)
		if err == nil && plan == nil {
			a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "only accounts on an unlimited plan extend by days; renew the line with a package")
			return
		} // an unpaid plan: the panel says so
	}
	a.extended(w, r, u, withAddons(map[string]any{"days": in.Days}, in.AddonIDs))
}

// withAddons names the add-ons a renewal takes along. nil: all the line has
// to its end – and, as the client may not know add-ons at all, the line
// alone when the credits do not cover them too (they then end with the old
// term, addons_ended with reason "credits").
func withAddons(body map[string]any, ids *[]int) map[string]any {
	if ids != nil {
		body["addon_ids"] = *ids
	} else {
		body["addons_if_paid"] = true
	}
	return body
}

// extended runs the panel's extension and answers the line and the credits
// charged: for the line (charged) and, on their own, for its add-ons.
func (a *API) extended(w http.ResponseWriter, r *http.Request, u *store.User, body map[string]any) {
	answer, ok := a.panel(w, r, a.lines.Extend, http.MethodPost, u.ID, body)
	if !ok {
		return
	}
	booked(w)
	var cost renewalCost
	if err := json.Unmarshal(answer, &cost); err != nil {
		a.internal(w, r, err)
		return
	}
	now, err := a.st.UserByID(r.Context(), u.ID)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, struct {
		lineView
		renewalCost
	}{a.view(r.Context(), now), cost})
}

// renewalCost is what a renewal cost: charged for the line, addons_charged
// for the add-ons renewed with it (addons), charged_total for both, and the
// add-ons that were not renewed (addons_ended, with the day they end).
type renewalCost struct {
	Charged       credit.Amount      `json:"charged"`
	AddonsCharged credit.Amount      `json:"addons_charged"`
	ChargedTotal  credit.Amount      `json:"charged_total"`
	Addons        []store.PaidAddon  `json:"addons"`
	AddonsEnded   []store.EndedAddon `json:"addons_ended"`
}

// changePackage: {package_id}; the expiry stays. Answers the line and the
// credits charged.
func (a *API) changePackage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PackageID *int `json:"package_id"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	if in.PackageID == nil {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "package_id is required")
		return
	}
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	if u.Status == "banned" {
		a.fail(w, r, http.StatusConflict, "error.line_banned")
		return
	}
	answer, ok := a.panel(w, r, a.lines.Package, http.MethodPost, u.ID, map[string]any{"package_id": *in.PackageID})
	if !ok {
		return
	}
	booked(w)
	var out struct {
		Charged     credit.Amount      `json:"charged"`
		AddonsEnded []store.EndedAddon `json:"addons_ended"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		a.internal(w, r, err)
		return
	}
	now, err := a.st.UserByID(r.Context(), u.ID)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"line": a.view(r.Context(), now), "charged": out.Charged, "addons_ended": out.AddonsEnded})
}

// setPassword: {password?} – a random one when left out. Old playlists stop
// working; the new password is in access.
func (a *API) setPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	if in.Password == "" {
		in.Password = a.lines.Password()
	}
	if _, ok := a.panel(w, r, a.lines.Update, http.MethodPatch, u.ID, map[string]any{"password": in.Password}); ok {
		a.replyPassword(w, r, http.StatusOK, u.ID, in.Password)
	}
}

// deleteLine: the line is gone; charges inside the panel's refund window
// (Settings, default 30 minutes) go back to the account.
func (a *API) deleteLine(w http.ResponseWriter, r *http.Request) {
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	answer, ok := a.panel(w, r, a.lines.Delete, http.MethodDelete, u.ID, nil)
	if !ok {
		return
	}
	var out struct {
		Refunded credit.Amount `json:"refunded"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		a.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": u.ID, "deleted": true, "refunded": out.Refunded})
}

// accessView: what the customer enters in a player. The fields the account
// may not see (the viewer role: no password) are empty / null.
type accessView struct {
	Kind          string  `json:"kind"` // line | mag
	Server        string  `json:"server"`
	Username      string  `json:"username,omitempty"`
	Password      *string `json:"password"` // null: the line has no stored password or the role may not see it
	M3U           string  `json:"m3u,omitempty"`
	M3UPlus       string  `json:"m3u_plus,omitempty"`
	Enigma2       string  `json:"enigma2,omitempty"`
	Enigma2Script string  `json:"enigma2_script,omitempty"`
	PlayerAPI     string  `json:"player_api,omitempty"`
	Portal        *string `json:"portal,omitempty"`        // MAG: the line's own portal URL
	PortalShared  string  `json:"portal_shared,omitempty"` // MAG: the shared portal, when lines have no own one
}

func (a *API) lineAccess(w http.ResponseWriter, r *http.Request) {
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	answer, ok := a.panel(w, r, a.lines.Access, http.MethodGet, u.ID, nil)
	if !ok {
		return
	}
	var v accessView
	if err := json.Unmarshal(answer, &v); err != nil {
		a.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}
