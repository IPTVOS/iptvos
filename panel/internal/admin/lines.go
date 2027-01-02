package admin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/listformat"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"github.com/IPTVOS/iptvos/panel/internal/words"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// Lines are IPTV subscriptions (table "users"). Staff manage every line;
// resellers manage their own and their sub-resellers' lines and create or
// extend them through packages, paying with credits.
//
//	GET    /api/admin/lines                 list (scoped)
//	                                        ?page=&per_page=&q=&sort=&dir=&state=&type=&owner=: {items, page, per_page, total, counts};
//	                                        state: due | active | expired | disabled, type: line | mag, owner: an account's id | none,
//	                                        sort: username | status | expires | conns | owner
//	GET    /api/admin/lines/ids             {ids}: every line of the same filter
//	POST   /api/admin/lines                 create (resellers: package required, credits charged);
//	                                        {kind: "mag", macs: [...]} creates a MAG line (boxes only)
//	PATCH  /api/admin/lines/{id}            update
//	DELETE /api/admin/lines/{id}
//	GET    /api/admin/lines/username        {username}: a free generated username ("harbor42") for a new line;
//	                                        ?name=… checks a typed one instead: {username, valid, taken}
//	POST   /api/admin/lines/{id}/extend     {package_id} (resellers pay) or {days} (staff)
//	GET    /api/admin/lines/{id}/access     M3U / Xtream login data for copy & download (MAG: the line's portal URL)
//	POST   /api/admin/lines/{id}/portal-token/rotate   MAG: new portal URL, every box on the old one is signed out
//	GET    /api/admin/packages              resellers: enabled packages only
//	POST/PATCH/DELETE /api/admin/packages…  staff
//	GET    /api/admin/dashboard             numbers for the signed-in account
//
// /api/admin/users… are kept as aliases of /api/admin/lines… for older scripts.
func (h *Handler) registerLines(mux *http.ServeMux) {
	for _, base := range []string{"/api/admin/lines", "/api/admin/users"} {
		mux.HandleFunc("GET "+base, h.guard.ProtectAny(h.listLines))
		mux.HandleFunc("POST "+base, h.guard.ProtectAny(h.createLine))
		mux.HandleFunc("GET "+base+"/{id}", h.guard.ProtectAny(h.getLine))
		mux.HandleFunc("PATCH "+base+"/{id}", h.guard.ProtectAny(h.updateLine))
		mux.HandleFunc("DELETE "+base+"/{id}", h.guard.ProtectAny(h.deleteLine))
		mux.HandleFunc("GET "+base+"/{id}/refund", h.guard.ProtectAny(h.lineRefund))
	}
	mux.HandleFunc("GET /api/admin/lines/ids", h.guard.ProtectAny(h.lineIDs))
	mux.HandleFunc("GET /api/admin/lines/username", h.guard.ProtectAny(h.lineUsername))
	mux.HandleFunc("POST /api/admin/lines/{id}/extend", h.guard.ProtectAny(h.extendLine))
	mux.HandleFunc("POST /api/admin/lines/{id}/package", h.guard.ProtectAny(h.changeLinePackage))
	mux.HandleFunc("POST /api/admin/lines/codes", h.guard.ProtectAny(h.createLineCodes))
	mux.HandleFunc("POST /api/admin/lines/quote", h.guard.ProtectAny(h.quoteLines))
	mux.HandleFunc("POST /api/admin/lines/bulk", h.guard.ProtectAny(h.bulkLines))
	mux.HandleFunc("POST /api/admin/lines/bulk/jobs", h.guard.ProtectAny(h.bulkJob("lines", h.bulkLines)))
	mux.HandleFunc("GET /api/admin/lines/bulk/jobs", h.guard.ProtectAny(h.bulkJobsOf("lines")))
	mux.HandleFunc("GET /api/admin/lines/bulk/jobs/{id}", h.guard.ProtectAny(h.bulkJobStatus("lines")))
	mux.HandleFunc("GET /api/admin/lines/{id}/access", h.guard.ProtectAny(h.lineAccess))
	mux.HandleFunc("POST /api/admin/lines/{id}/portal-token/rotate", h.guard.ProtectAny(h.rotatePortalToken))
	mux.HandleFunc("POST /api/admin/lines/{id}/view-as", h.guard.ProtectAny(h.viewAsLine))
	mux.HandleFunc("GET /api/admin/lines/{id}/ips", h.guard.ProtectAny(h.lineIPs))
	mux.HandleFunc("GET /api/admin/lines/{id}/history", h.guard.ProtectAny(h.lineHistory))
	mux.HandleFunc("GET /api/admin/lines/{id}/whitelist", h.guard.ProtectAny(h.lineWhitelist))
	mux.HandleFunc("PUT /api/admin/lines/{id}/whitelist", h.guard.ProtectAny(h.setLineWhitelist))
	mux.HandleFunc("POST /api/admin/lines/decode-link", h.guard.ProtectAny(h.decodeLink))
	mux.HandleFunc("GET /api/admin/lines/{id}/devices", h.guard.ProtectAny(h.lineDevices))
	mux.HandleFunc("PUT /api/admin/lines/{id}/devices", h.guard.ProtectAny(h.setLineDevices))
	mux.HandleFunc("POST /api/admin/lines/{id}/devices/{device}/reset", h.guard.ProtectAny(h.resetLineDevice))
	mux.HandleFunc("GET /api/admin/lines/{id}/messages", h.guard.ProtectAny(h.lineMessages))
	mux.HandleFunc("POST /api/admin/lines/{id}/messages", h.guard.ProtectAny(h.sendLineMessage))
	mux.HandleFunc("GET /api/admin/lines/{id}/box-commands", h.guard.ProtectAny(h.lineCommands))
	mux.HandleFunc("POST /api/admin/lines/{id}/box-commands", h.guard.ProtectAny(h.sendLineCommand))
	mux.HandleFunc("DELETE /api/admin/lines/{id}/box-commands/{cid}", h.guard.ProtectAny(h.cancelLineCommand))
	mux.HandleFunc("POST /api/admin/lines/bulk/jobs/{id}/withdraw", h.guard.ProtectAny(h.withdrawBulkCommands))
	mux.HandleFunc("POST /api/admin/lines/box-count", h.guard.ProtectAny(h.lineBoxCount))
	mux.HandleFunc("GET /api/admin/lines/{id}/box-channels", h.guard.ProtectAny(h.lineBoxChannels))
	mux.HandleFunc("GET /api/admin/packages", h.guard.ProtectAny(h.listPackages))
	mux.HandleFunc("POST /api/admin/packages", h.guard.Protect("admin", h.createPackage))
	mux.HandleFunc("PATCH /api/admin/packages/{id}", h.guard.Protect("admin", h.updatePackage))
	mux.HandleFunc("DELETE /api/admin/packages/{id}", h.guard.Protect("admin", h.deletePackage))
	mux.HandleFunc("GET /api/admin/dashboard", h.guard.ProtectAny(h.dashboard))
}

func principal(r *http.Request) *adminauth.Principal { return adminauth.PrincipalFrom(r.Context()) }

// ---- views & scope -------------------------------------------------------------

type lineView struct {
	ID                int64      `json:"id"`
	Username          string     `json:"username"`
	Status            string     `json:"status"`
	ExpDate           *time.Time `json:"exp_date"`
	MaxConnections    int        `json:"max_connections"`
	ActiveConnections int        `json:"active_connections"`
	LangPreference    string     `json:"lang_preference"`
	IsTrial           bool       `json:"is_trial"`
	RestreamPackageID *int       `json:"restream_package_id"` // restream lines
	CreatedAt         time.Time  `json:"created_at"`
	BouquetIDs        []int      `json:"bouquet_ids"` // empty = every channel
	OwnerID           *int64     `json:"owner_id"`
	PackageID         *int       `json:"package_id"`
	Notes             string     `json:"notes"`
	AdminNotes        *string    `json:"admin_notes,omitempty"` // the team's notes: staff only, never a reseller
	VODMode           string     `json:"vod_mode,omitempty"`    // movies and series on the stream servers (store.VODModes): staff only
	HasPassword       bool       `json:"has_password"`          // false = set a new password to enable M3U links
	AdultMode         string     `json:"adult_mode"`            // allow | pin | hide
	AdultPinSet       bool       `json:"adult_pin_set"`
	AllowedIPs        []string   `json:"allowed_ips"`
	AllowedCountries  []string   `json:"allowed_countries"`
	AllowedUAs        []string   `json:"allowed_uas"`
	Sharing           *[2]int    `json:"sharing,omitempty"` // [IPs, countries] in 24 h when over the sharing limits
	Kind              string     `json:"kind"`              // line | mag
	MACs              []string   `json:"macs"`              // set-top boxes of a MAG line
	CustomerID        *int64     `json:"customer_id"`       // customer account (customer area)
	CustomerEmail     string     `json:"customer_email"`
	ISPLock           bool       `json:"isp_lock"`
	ISPASN            int64      `json:"isp_asn"`
	ISPName           string     `json:"isp_name"`
	AllowVPN          bool       `json:"allow_vpn"`
	PlayScheme        string     `json:"play_scheme"`  // #192: auto | https | http
	VODLanguage       string     `json:"vod_language"` // content language ("" = its bouquets', then the player's)
	VODListing        string     `json:"vod_listing"`  // "" (the panel's setting) | each | work
	// The age lock: the PIN is asked from this age (0 = off), also for titles
	// without a rating, and players that cannot ask do not list those titles.
	AgePin       int     `json:"age_pin"`
	AgeUnrated   bool    `json:"age_unrated"`
	AgeLeaveOut  bool    `json:"age_leave_out"`
	ParentPin    *string `json:"parent_pin"` // MAG lines: the box's parental PIN ("" = 0000); null for who may not change it (seesPins)
	ParentPinSet bool    `json:"parent_pin_set"`
	ExternalRef  string  `json:"external_ref"` // the billing system's id (WHMCS service id)
	// Paused: the line does not play because an account above paused its
	// lines or its unlimited plan is suspended (auth.SuspendedOwner).
	Paused bool `json:"paused,omitempty"`
	// StartHours: an activation code nobody has played yet: its time, which
	// starts then; exp_date is the last day for that.
	StartHours *int `json:"start_hours,omitempty"`
	// PackageRules: the access rules the line has from its package, not set
	// on the line itself (countries, apps, isp_lock, vpn; store/linerules.go).
	PackageRules []string `json:"package_rules"`
	// AddonIDs: the add-ons the line has now (addons.go); their bouquets are
	// not among bouquet_ids, which are the line's own.
	AddonIDs []int `json:"addon_ids"`
	// How the line is served (store/linedelivery.go).
	// The team's to see and to set: a reseller's answer leaves them out
	// (teamOnly).
	PreferServer *int      `json:"prefer_server,omitempty"` // a stream server (0 = none)
	OutFormats   *[]string `json:"out_formats,omitempty"`   // ts, hls, player (empty = all)
	ConnRule     *string   `json:"conn_rule,omitempty"`
}

// view shows a line with its bouquets and open connections.
func (h *Handler) view(u *store.User, ids []int, active int) lineView {
	if ids == nil {
		ids = []int{}
	}
	return lineView{
		ID: u.ID, Username: u.Username, Status: u.Status, ExpDate: u.ExpDate,
		MaxConnections: u.MaxConnections, ActiveConnections: active,
		LangPreference: u.LangPreference, IsTrial: u.IsTrial, CreatedAt: u.CreatedAt, BouquetIDs: ids,
		OwnerID: u.OwnerID, PackageID: u.PackageID, RestreamPackageID: u.RestreamPackageID, Notes: u.Notes, HasPassword: u.PasswordEnc != nil,
		AdultMode: u.AdultMode, AdultPinSet: u.AdultPinHash != "",
		AllowedIPs: nonNil(u.AllowedIPs), AllowedCountries: nonNil(u.AllowedCountries), AllowedUAs: nonNil(u.AllowedUAs),
		Kind: u.Kind, MACs: []string{}, CustomerID: u.CustomerID,
		ISPLock: u.ISPLock, ISPASN: u.ISPASN, ISPName: u.ISPName, AllowVPN: u.AllowVPN, PlayScheme: u.PlayScheme, ParentPinSet: u.ParentPin != "",
		VODLanguage: u.VODLanguage, VODListing: u.VODListing, AgePin: u.AgePin, AgeUnrated: u.AgeUnrated, AgeLeaveOut: u.AgeLeaveOut,
		ExternalRef: u.ExternalRef, StartHours: u.StartHours, PackageRules: nonNil(u.PackageRules), AddonIDs: []int{},
		PreferServer: &u.PreferServer, OutFormats: new(nonNil(u.OutFormats)), ConnRule: &u.ConnRule,
		Paused: u.OwnerID != nil && auth.SuspendedOwner != nil && auth.SuspendedOwner(*u.OwnerID),
	}
}

// seesPins: may the caller read the parental PINs of boxes? Like line
// passwords not the viewer role, nor an account or key that only reads lines.
func seesPins(r *http.Request) bool {
	p := principal(r)
	return canSeeSources(r) && p.Writes("lines") && p.KeyMay(adminauth.ScopeLinesWrite)
}

// teamOnly takes out of a reseller's answer what only the team sees: how the
// line is served (store/linedelivery.go).
func (v *lineView) teamOnly(r *http.Request) {
	if principal(r).IsStaff() {
		return
	}
	v.PreferServer, v.OutFormats, v.ConnRule = nil, nil, nil
	v.PackageRules = slices.DeleteFunc(v.PackageRules, func(k string) bool {
		return k == store.RuleServer || k == store.RuleFormats || k == store.RuleConn
	})
}

func (h *Handler) viewOne(r *http.Request, u *store.User) lineView {
	ids, _ := h.st.LineBouquetIDs(r.Context(), u.ID)
	v := h.view(u, ids, h.auth.ActiveConnections(r.Context(), u.ID))
	if addons, err := h.st.AddonIDs(r.Context(), []int64{u.ID}); err == nil && addons[u.ID] != nil {
		v.AddonIDs = addons[u.ID]
	}
	v.teamOnly(r)
	if seesPins(r) {
		v.ParentPin = &u.ParentPin
	}
	if principal(r).IsStaff() {
		an, _ := h.st.LineAdminNotes(r.Context(), []int64{u.ID})
		n := an[u.ID]
		v.AdminNotes = &n
		v.VODMode, _ = h.st.LineVODMode(r.Context(), u.ID)
	}
	if u.CustomerID != nil {
		if c, err := h.st.CustomerByID(r.Context(), *u.CustomerID); err == nil {
			v.CustomerEmail = c.Email
		}
	}
	if u.Kind == "mag" {
		if list, err := h.st.LineDevices(r.Context(), u.ID); err == nil {
			for _, d := range list {
				v.MACs = append(v.MACs, d.MAC)
			}
		}
	}
	return v
}

// inScope reports whether a line belongs to the caller's scope.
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

// scopedLine loads the line in the path and checks it is in scope.
func (h *Handler) scopedLine(w http.ResponseWriter, r *http.Request) (*store.User, []int64, bool) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return nil, nil, false
	}
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		h.fail(w, r, err)
		return nil, nil, false
	}
	u, err := h.st.UserByID(r.Context(), id)
	if err == nil && !inScope(scope, u) {
		err = store.ErrNotFound // never reveal other resellers' lines
	}
	if err != nil {
		h.fail(w, r, err)
		return nil, nil, false
	}
	return u, scope, true
}

func (h *Handler) listLines(w http.ResponseWriter, r *http.Request) {
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if r.URL.Query().Has("page") {
		h.linePage(w, r, scope)
		return
	}
	users, err := h.st.ListUsers(r.Context(), scope)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	bouquets, err := h.st.UserBouquets(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	macs, err := h.st.LineMACs(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	emails, err := h.st.CustomerEmails(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	addons, err := h.st.AddonIDs(r.Context(), nil)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	active := h.activeCounts(r.Context())
	pins := seesPins(r)
	out := make([]lineView, 0, len(users))
	spreads := h.sharingSpreads(r.Context())
	var adminNotes, vodModes map[int64]string // the team's notes, the VOD modes: staff only
	if principal(r).IsStaff() {
		if adminNotes, err = h.st.LineAdminNotes(r.Context(), nil); err != nil {
			h.fail(w, r, err)
			return
		}
		if vodModes, err = h.st.LineVODModes(r.Context()); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	for i := range users {
		v := h.view(&users[i], bouquets[users[i].ID], active[users[i].ID])
		v.teamOnly(r)
		if pins {
			v.ParentPin = &users[i].ParentPin
		}
		if adminNotes != nil {
			n := adminNotes[users[i].ID]
			v.AdminNotes = &n
			v.VODMode = "auto"
			if m, ok := vodModes[users[i].ID]; ok {
				v.VODMode = m
			}
		}
		if m := macs[users[i].ID]; m != nil {
			v.MACs = m
		}
		if a := addons[users[i].ID]; a != nil {
			v.AddonIDs = a
		}
		if users[i].CustomerID != nil {
			v.CustomerEmail = emails[*users[i].CustomerID]
		}
		if sp, ok := spreads[users[i].ID]; ok {
			v.Sharing = &sp
		}
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// getLine is one line as in the list (GET /api/admin/lines/{id}).
func (h *Handler) getLine(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	httpx.JSON(w, http.StatusOK, h.viewOne(r, u))
}

// activeCounts are the open connections of every line that has any, read
// together (a list asks once, not once per line).
func (h *Handler) activeCounts(ctx context.Context) map[int64]int {
	m, err := h.auth.AllActiveConnections(ctx)
	if err != nil {
		h.log.Warn("log.request_failed", "method", "", "path", "connections", "error", err.Error())
	}
	return m
}

// sharingSpreads returns the lines over the account sharing limits.
func (h *Handler) sharingSpreads(ctx context.Context) map[int64][2]int {
	v := h.set.Get()
	if v.ShareMaxIPs <= 0 && v.ShareMaxCountries <= 0 {
		return nil
	}
	minIPs, minCountries := v.ShareMaxIPs+1, v.ShareMaxCountries+1
	if v.ShareMaxIPs <= 0 {
		minIPs = 1 << 30
	}
	if v.ShareMaxCountries <= 0 {
		minCountries = 1 << 30
	}
	m, err := h.st.LineSpreads(ctx, time.Now().Add(-24*time.Hour), minIPs, minCountries)
	if err != nil {
		return nil
	}
	return m
}

// lineIPs: where a line was used from (last 30 days by default retention).
func (h *Handler) lineIPs(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	list, err := h.st.LineIPs(r.Context(), u.ID, 200)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ips, countries, _ := h.st.LineSpread(r.Context(), u.ID, time.Now().Add(-24*time.Hour))
	v := h.set.Get()
	httpx.JSON(w, http.StatusOK, map[string]any{"ips": list, "denials": h.c.Denials(r.Context(), u.ID), "day_ips": ips, "day_countries": countries,
		"max_ips": v.ShareMaxIPs, "max_countries": v.ShareMaxCountries})
}

// lineHistory: GET …/lines/{id}/history, what the line watched (newest
// first); on: whether it is being kept, for how many days.
func (h *Handler) lineHistory(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	list, err := h.st.LineHistory(r.Context(), u.ID, 300)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.set.Get()
	httpx.JSON(w, http.StatusOK, map[string]any{"on": v.WatchHistory, "days": v.RetainWatchHistoryDays, "entries": list})
}

// ---- create / update / delete ------------------------------------------------------

// Usernames and passwords appear in XC URL paths, so keep them path-safe.
var lineNameRe = regexp.MustCompile(`^[a-zA-Z0-9_.@-]{1,64}$`)

// externalRefRe: the billing system's id of a line (a WHMCS service id, "" = none).
var externalRefRe = regexp.MustCompile(`^[\x21-\x7e]{0,100}$`)

const externalRefRule = "external_ref: up to 100 printable characters without spaces"

// lineUsernameAttempts: generated names tried before giving up; with a few
// hundred words and their digits a collision is already rare.
const lineUsernameAttempts = 20

// lineUsername suggests the username of a new line: a word and digits that
// no line (MAG and restream included) uses yet. With ?name= it tells whether
// a typed name is well-formed and still free, so the form can say so before save.
func (h *Handler) lineUsername(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("name") {
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		valid, taken := lineNameRe.MatchString(name), false
		if valid {
			var err error
			if taken, err = h.st.UsernameTaken(r.Context(), name); err != nil {
				h.fail(w, r, err)
				return
			}
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"username": name, "valid": valid, "taken": taken})
		return
	}
	name, err := words.FreeName(lineUsernameAttempts, func(n string) (bool, error) {
		return h.st.UsernameTaken(r.Context(), n)
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"username": name})
}

// packageBouquetChoice checks a reseller's choice of bouquets for a line of
// a package with the bouquets pkg: only the package's own, at least one when
// it has any, none to choose from when it has none. Returns the choice in the
// package's order, or the status and error key of a refusal.
func packageBouquetChoice(pkg, chosen []int) ([]int, int, string) {
	if len(pkg) == 0 {
		if len(chosen) > 0 {
			return nil, http.StatusForbidden, "error.line_bouquet_not_in_package"
		}
		return []int{}, 0, ""
	}
	for _, b := range chosen {
		if !slices.Contains(pkg, b) {
			return nil, http.StatusForbidden, "error.line_bouquet_not_in_package"
		}
	}
	out := []int{}
	for _, b := range pkg {
		if slices.Contains(chosen, b) {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return nil, http.StatusBadRequest, "error.line_bouquet_required"
	}
	return out, 0, ""
}

const linePasswordRule = "password must be 4-72 characters (letters such as ü count as two) and must not contain / ? # & or spaces"

// chargeFor is what the acting reseller account pays for a line of pkg: its
// price (set by the account above it, else the package's credits; K-245).
// Free on an unlimited plan; the team pays nothing (nil).
func (h *Handler) chargeFor(r *http.Request, p *adminauth.Principal, pkg *store.Package, onPlan bool, reason string) (*store.LineCharge, error) {
	if p.IsStaff() {
		return nil, nil
	}
	actor := p.ID()
	c := &store.LineCharge{AccountID: p.ID(), Reason: reason, ActorID: &actor}
	if pkg != nil && !onPlan {
		var err error
		if c.Credits, err = h.st.PriceFor(r.Context(), p.ID(), pkg); err != nil {
			return nil, err
		}
	}
	c.Free = c.Credits <= 0
	return c, nil
}

func (h *Handler) loadPackage(w http.ResponseWriter, r *http.Request, id *int, p *adminauth.Principal) (*store.Package, bool) {
	if id == nil {
		if !p.IsStaff() {
			h.badRequest(w, r, "package_id is required")
			return nil, false
		}
		return nil, true
	}
	pkg, err := h.st.PackageByID(r.Context(), *id)
	if err != nil {
		h.badRequest(w, r, "unknown package")
		return nil, false
	}
	if !pkg.Enabled && !p.IsStaff() {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.package_disabled")
		return nil, false
	}
	if !p.IsStaff() { // the packages the reseller may sell (its permissions)
		rights, err := h.guard.Rights(r.Context(), p)
		if err != nil {
			h.fail(w, r, err)
			return nil, false
		}
		if !rights.MayPackage(pkg.ID) {
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.package_not_allowed")
			return nil, false
		}
	}
	return pkg, true
}

func (h *Handler) failCredits(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrInsufficientCredits) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.insufficient_credits")
		return
	}
	if errors.Is(err, store.ErrNeverExpires) {
		httpx.Error(w, r, h.b, http.StatusConflict, errNeverExpires)
		return
	}
	h.fail(w, r, err)
}

func (h *Handler) createLine(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var in struct {
		Kind           string   `json:"kind"` // line (default) | mag | restream (team)
		MACs           []string `json:"macs"` // MAG line: its set-top boxes (at least one)
		Username       string   `json:"username"`
		Password       string   `json:"password"`
		PackageID      *int     `json:"package_id"`
		Notes          string   `json:"notes"`
		AdminNotes     string   `json:"admin_notes"`  // the team's notes (staff only)
		ExternalRef    string   `json:"external_ref"` // the billing system's id of the line
		LangPreference string   `json:"lang_preference"`
		AdultMode      string   `json:"adult_mode"` // "" = panel default
		ParentPin      string   `json:"parent_pin"` // MAG line: four digits
		AdultPin       string   `json:"adult_pin"`
		AgeLock
		VODMode string `json:"vod_mode"` // "" = auto (staff only)
		Restrictions
		// Staff only (resellers get these from the package):
		Status         string     `json:"status"`
		ExpDate        *time.Time `json:"exp_date"`
		ExpDays        int        `json:"exp_days"`
		MaxConnections *int       `json:"max_connections"`
		IsTrial        bool       `json:"is_trial"`
		BouquetIDs     *[]int     `json:"bouquet_ids"`
		OwnerID        *int64     `json:"owner_id"`
		CustomerID     *int64     `json:"customer_id"` // the customer account the line belongs to (staff)
		// Restream lines: their restream package (connections and channels).
		RestreamPackageID *int `json:"restream_package_id"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	var macs []string
	magName := false // the MAG line's login comes from its MAC
	switch in.Kind {
	case "restream":
		// Restream lines (connections to relay to the customer's servers): the team creates them.
		if !p.IsStaff() {
			h.badRequest(w, r, "restream lines are created by the team or bought in the shop")
			return
		}
		if len(in.MACs) > 0 || in.PackageID != nil {
			h.badRequest(w, r, "a restream line takes a restream_package_id, no package_id or macs")
			return
		}
	case "", "line":
		in.Kind = "line"
		if len(in.MACs) > 0 {
			h.badRequest(w, r, "macs are only for MAG lines (kind: mag)")
			return
		}
	case "mag":
		var msg string
		if macs, msg = normalizeMACs(in.MACs); msg != "" {
			h.badRequest(w, r, msg)
			return
		}
		if len(macs) == 0 {
			h.badRequest(w, r, "a MAG line needs its MAC address")
			return
		}
		// Customers never use the login of a MAG line: generate it.
		if in.Username == "" {
			in.Username, magName = magUsername(macs[0]), true
		}
		if in.Password == "" {
			in.Password = randomLinePassword()
		}
	default:
		h.badRequest(w, r, "kind must be line or mag")
		return
	}
	if !lineNameRe.MatchString(in.Username) {
		h.badRequest(w, r, "username must match "+lineNameRe.String())
		return
	}
	if !auth.ValidLinePassword(in.Password) {
		h.badRequest(w, r, linePasswordRule)
		return
	}
	lang := h.b.Default()
	if in.LangPreference != "" {
		if lang = h.b.Match(in.LangPreference); lang == "" {
			h.badRequest(w, r, "unsupported lang_preference; supported: "+strings.Join(h.b.Supported(), ", "))
			return
		}
	}
	pkg, ok := h.loadPackage(w, r, in.PackageID, p)
	if !ok {
		return
	}
	if pkg != nil && !pkg.AllowsKind(in.Kind) { // a package for the other kind of line only
		httpx.Error(w, r, h.b, http.StatusConflict, "error.package_line_kind")
		return
	}
	// Unlimited plan: free, of any length, up to the plan's line limit.
	var plan *store.AccountPlan
	if !p.IsStaff() {
		if plan, ok = h.planAccess(w, r, p.ID(), true); !ok {
			return
		}
	}

	nu := store.NewUser{
		Username: in.Username, Status: "active", LangPreference: lang, Notes: strings.TrimSpace(in.Notes),
		PasswordEnc: h.guard.SealPassword(in.Password), MaxConnections: 1, AdultMode: h.set.Get().DefaultAdultMode,
		Kind: in.Kind, MACs: macs, ExternalRef: strings.TrimSpace(in.ExternalRef), AdminNotes: strings.TrimSpace(in.AdminNotes),
	}
	// admin notes, the VOD mode and the exemption from the VPN block are the team's
	if (nu.AdminNotes != "" || in.VODMode != "" || in.AllowVPN != nil || in.Restrictions.delivery()) && !p.IsStaff() {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.reseller_line_fields")
		return
	}
	if in.VODMode != "" && !slices.Contains(store.VODModes, in.VODMode) {
		h.badRequest(w, r, "vod_mode must be auto, direct or variant")
		return
	}
	if !externalRefRe.MatchString(nu.ExternalRef) {
		h.badRequest(w, r, externalRefRule)
		return
	}
	if in.AdultMode != "" {
		if !auth.ValidAdultMode(in.AdultMode) {
			h.badRequest(w, r, "adult_mode must be allow, pin or hide")
			return
		}
		nu.AdultMode = in.AdultMode
	}
	if in.ParentPin != "" && (in.Kind != "mag" || !auth.ValidParentPin(in.ParentPin)) {
		h.badRequest(w, r, "parent_pin: four digits, for MAG lines only")
		return
	}
	if in.AdultPin != "" && !auth.ValidAdultPin(in.AdultPin) {
		h.badRequest(w, r, "adult_pin must be 4-8 digits")
		return
	}
	if msg := in.Restrictions.normalize(); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if !h.mayRestrict(w, r, &in.Restrictions, nil) {
		return
	}
	if in.AllowedIPs != nil {
		nu.AllowedIPs = *in.AllowedIPs
	}
	if in.AllowedCountries != nil {
		nu.AllowedCountries = *in.AllowedCountries
	}
	if in.AllowedUAs != nil && in.Kind != "mag" { // a box is no app: its user agent is in no list of apps
		nu.AllowedUAs = *in.AllowedUAs
	}
	if pkg != nil && pkg.IsTrial && !p.IsStaff() && !h.trialAllowed(w, r, p.ID()) {
		return
	}
	if pkg != nil {
		exp := time.Now().Add(time.Duration(pkg.DurationDays) * 24 * time.Hour)
		if pkg.IsTrial && pkg.TrialHours != nil {
			exp = time.Now().Add(time.Duration(*pkg.TrialHours) * time.Hour)
		}
		nu.ExpDate, nu.MaxConnections, nu.IsTrial, nu.PackageID, nu.BouquetIDs = &exp, pkg.MaxConnections, pkg.IsTrial, &pkg.ID, pkg.BouquetIDs
	}
	if in.Kind == "restream" && in.RestreamPackageID != nil {
		rp, err := h.st.RestreamPackageByID(r.Context(), *in.RestreamPackageID)
		if err != nil {
			h.badRequest(w, r, "unknown restream package")
			return
		}
		nu.RestreamPackageID, nu.MaxConnections, nu.BouquetIDs = &rp.ID, rp.MaxConnections, rp.BouquetIDs
		exp := time.Now().AddDate(0, 1, 0)
		nu.ExpDate = &exp
	}
	if in.Kind != "restream" && in.RestreamPackageID != nil {
		h.badRequest(w, r, "restream_package_id is only for restream lines")
		return
	}
	if p.IsStaff() {
		// Staff can override everything and assign the line to an account.
		if in.Status != "" {
			if in.Status != "active" && in.Status != "disabled" && in.Status != "banned" {
				h.badRequest(w, r, "status must be active, disabled or banned")
				return
			}
			nu.Status = in.Status
		}
		if in.ExpDate != nil {
			nu.ExpDate = in.ExpDate
		} else if in.ExpDays > 0 {
			t := time.Now().Add(time.Duration(in.ExpDays) * 24 * time.Hour)
			nu.ExpDate = &t
		}
		if in.MaxConnections != nil {
			if *in.MaxConnections < 0 {
				h.badRequest(w, r, "max_connections must be >= 0 (0 = unlimited)")
				return
			}
			nu.MaxConnections = *in.MaxConnections
		}
		if in.IsTrial {
			nu.IsTrial = true
		}
		if in.BouquetIDs != nil {
			nu.BouquetIDs = *in.BouquetIDs
		}
		nu.OwnerID = in.OwnerID
		if nu.OwnerID != nil && *nu.OwnerID == 0 {
			nu.OwnerID = nil
		}
		if in.CustomerID != nil && *in.CustomerID > 0 {
			nu.CustomerID = in.CustomerID
		}
	} else {
		id := p.ID()
		nu.OwnerID = &id
		// A reseller chooses among its package's bouquets (all of them when it sends none).
		if in.BouquetIDs != nil {
			var pkgBouquets []int
			if pkg != nil {
				pkgBouquets = pkg.BouquetIDs
			}
			chosen, status, key := packageBouquetChoice(pkgBouquets, *in.BouquetIDs)
			if key != "" {
				httpx.Error(w, r, h.b, status, key)
				return
			}
			nu.BouquetIDs = chosen
		}
		if plan != nil {
			if exp, msg := planExpiry(in.ExpDate, in.ExpDays); msg != "" {
				h.badRequest(w, r, msg)
				return
			} else if exp != nil {
				nu.ExpDate = exp
			}
		}
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	nu.PasswordHash = hash
	if !h.ageLockOK(w, r, &in.AgeLock, nil, in.AdultPin != "") {
		return
	}
	if in.AgePin != nil || in.AdultPin != "" || in.ISPLock != nil || in.AllowVPN != nil || in.VODMode != "" || in.PlayScheme != nil || in.ParentPin != "" || in.VODLanguage != nil || in.VODListing != nil || in.Restrictions.delivery() {
		also := store.UserPatch{ISPLock: in.ISPLock, AllowVPN: in.AllowVPN, PlayScheme: in.PlayScheme, VODLanguage: in.VODLanguage, VODListing: in.VODListing,
			PreferServer: in.PreferServer, OutFormats: in.OutFormats, ConnRule: in.ConnRule,
			AgePin: in.AgePin, AgeUnrated: in.AgeUnrated, AgeLeaveOut: in.AgeLeaveOut}
		if in.AdultPin != "" {
			ph, err := auth.HashPassword(in.AdultPin)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			also.AdultPinHash = &ph
		}
		if in.ParentPin != "" {
			also.ParentPin = &in.ParentPin
		}
		if in.VODMode != "" {
			also.VODMode = &in.VODMode
		}
		nu.Also = &also // with the line and its charge: all or nothing
	}
	charge, err := h.chargeFor(r, p, pkg, plan != nil, "line_create")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	u, err := h.st.CreateUser(r.Context(), nu, charge)
	// A box of another line: its MAC (or the login made from it) is taken.
	if len(macs) > 0 && (errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrUsernameTaken) && !errors.Is(err, store.ErrExternalRefTaken) ||
		magName && errors.Is(err, store.ErrUsernameTaken)) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.stb_mac_taken")
		return
	}
	if err != nil {
		h.failCredits(w, r, err)
		return
	}
	h.creditsCharged(r.Context(), charge)
	h.hooks.Publish(r.Context(), "line.created", u.OwnerID, webhooks.LineData(u))
	httpx.JSON(w, http.StatusCreated, h.viewOne(r, u))
}

// updateLine applies a partial update. Resellers may change username,
// password, status (active/disabled), notes and language; staff may change everything.
func (h *Handler) updateLine(w http.ResponseWriter, r *http.Request) {
	u0, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	p := principal(r)
	var raw map[string]json.RawMessage
	if err := decode(w, r, &raw); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	var in struct {
		Username       *string    `json:"username"`
		Password       *string    `json:"password"`
		Status         *string    `json:"status"`
		Notes          *string    `json:"notes"`
		AdminNotes     *string    `json:"admin_notes"`  // the team's notes (staff only)
		ExternalRef    *string    `json:"external_ref"` // "" clears it
		LangPreference *string    `json:"lang_preference"`
		ExpDate        *time.Time `json:"exp_date"`
		ExpDays        *int       `json:"exp_days"`
		MaxConnections *int       `json:"max_connections"`
		IsTrial        *bool      `json:"is_trial"`
		BouquetIDs     *[]int     `json:"bouquet_ids"`
		OwnerID        *int64     `json:"owner_id"`
		CustomerID     *int64     `json:"customer_id"` // 0 = none
		AdultMode      *string    `json:"adult_mode"`
		ParentPin      *string    `json:"parent_pin"` // MAG line: four digits, "" = 0000
		AdultPin       *string    `json:"adult_pin"`  // "" removes the PIN
		AgeLock
		VODMode *string `json:"vod_mode"` // staff only
		Restrictions
	}
	b, _ := json.Marshal(raw)
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if !p.IsStaff() {
		_, expSet := raw["exp_date"]
		if expSet || in.AdminNotes != nil || in.VODMode != nil || in.AllowVPN != nil || in.Restrictions.delivery() || in.ExpDays != nil || in.MaxConnections != nil || in.IsTrial != nil || in.OwnerID != nil || in.CustomerID != nil ||
			(in.Status != nil && (*in.Status == "banned" || u0.Status == "banned")) { // a ban is the staff's to lift
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.reseller_line_fields")
			return
		}
		// A reseller chooses among the bouquets of the line's package; what
		// the team gave the line besides stays.
		if in.BouquetIDs != nil {
			var pkgBouquets []int
			if u0.PackageID != nil {
				pkg, err := h.st.PackageByID(r.Context(), *u0.PackageID)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					h.fail(w, r, err)
					return
				}
				if pkg != nil {
					pkgBouquets = pkg.BouquetIDs
				}
			}
			chosen, status, key := packageBouquetChoice(pkgBouquets, *in.BouquetIDs)
			if key != "" {
				httpx.Error(w, r, h.b, status, key)
				return
			}
			cur, err := h.st.LineBouquetIDs(r.Context(), u0.ID)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			for _, b := range cur {
				if !slices.Contains(pkgBouquets, b) {
					chosen = append(chosen, b)
				}
			}
			*in.BouquetIDs = chosen
		}
	}

	var patch store.UserPatch
	if in.Username != nil {
		if name := strings.TrimSpace(*in.Username); name != u0.Username {
			if !lineNameRe.MatchString(name) {
				h.badRequest(w, r, "username must match "+lineNameRe.String())
				return
			}
			patch.Username = &name
		}
	}
	if in.ExternalRef != nil {
		ref := strings.TrimSpace(*in.ExternalRef)
		if !externalRefRe.MatchString(ref) {
			h.badRequest(w, r, externalRefRule)
			return
		}
		patch.ExternalRef = &ref
	}
	if in.Password != nil {
		if !auth.ValidLinePassword(*in.Password) {
			h.badRequest(w, r, linePasswordRule)
			return
		}
		hash, err := auth.HashPassword(*in.Password)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		sealed := h.guard.SealPassword(*in.Password)
		patch.PasswordHash, patch.PasswordEnc = &hash, &sealed
	}
	if in.Status != nil && *in.Status == "active" && u0.Status != "active" && !p.IsStaff() {
		if _, ok := h.planAccess(w, r, p.ID(), true); !ok {
			return
		}
	}
	if in.Status != nil {
		if s := *in.Status; s != "active" && s != "disabled" && s != "banned" {
			h.badRequest(w, r, "status must be active, disabled or banned")
			return
		}
		patch.Status = in.Status
	}
	if _, present := raw["exp_date"]; present {
		patch.SetExpDate, patch.ExpDate = true, in.ExpDate
	}
	if in.ExpDays != nil {
		t := time.Now().Add(time.Duration(*in.ExpDays) * 24 * time.Hour)
		patch.SetExpDate, patch.ExpDate = true, &t
	}
	if in.MaxConnections != nil {
		if *in.MaxConnections < 0 {
			h.badRequest(w, r, "max_connections must be >= 0 (0 = unlimited)")
			return
		}
		patch.MaxConnections = in.MaxConnections
	}
	if in.LangPreference != nil {
		lang := h.b.Match(*in.LangPreference)
		if lang == "" {
			h.badRequest(w, r, "unsupported lang_preference; supported: "+strings.Join(h.b.Supported(), ", "))
			return
		}
		patch.LangPreference = &lang
	}
	if in.Notes != nil {
		n := strings.TrimSpace(*in.Notes)
		patch.Notes = &n
	}
	if in.AdminNotes != nil {
		n := strings.TrimSpace(*in.AdminNotes)
		patch.AdminNotes = &n
	}
	if in.VODMode != nil {
		if !slices.Contains(store.VODModes, *in.VODMode) {
			h.badRequest(w, r, "vod_mode must be auto, direct or variant")
			return
		}
		patch.VODMode = in.VODMode
	}
	if in.AdultMode != nil {
		if !auth.ValidAdultMode(*in.AdultMode) {
			h.badRequest(w, r, "adult_mode must be allow, pin or hide")
			return
		}
		patch.AdultMode = in.AdultMode
	}
	if in.ParentPin != nil {
		if *in.ParentPin != "" && (u0.Kind != "mag" || !auth.ValidParentPin(*in.ParentPin)) {
			h.badRequest(w, r, "parent_pin: four digits, for MAG lines only")
			return
		}
		patch.ParentPin = in.ParentPin
	}
	if in.AdultPin != nil {
		ph := ""
		if *in.AdultPin != "" {
			if !auth.ValidAdultPin(*in.AdultPin) {
				h.badRequest(w, r, "adult_pin must be 4-8 digits")
				return
			}
			var err error
			if ph, err = auth.HashPassword(*in.AdultPin); err != nil {
				h.fail(w, r, err)
				return
			}
		}
		patch.AdultPinHash = &ph
	}
	pinSet := u0.AdultPinHash != ""
	if in.AdultPin != nil {
		pinSet = *in.AdultPin != ""
	}
	if !h.ageLockOK(w, r, &in.AgeLock, u0, pinSet) {
		return
	}
	patch.AgePin, patch.AgeUnrated, patch.AgeLeaveOut = in.AgePin, in.AgeUnrated, in.AgeLeaveOut
	if msg := in.Restrictions.normalize(); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if !h.mayRestrict(w, r, &in.Restrictions, u0) {
		return
	}
	patch.AllowedIPs, patch.AllowedCountries, patch.AllowedUAs = in.AllowedIPs, in.AllowedCountries, in.AllowedUAs
	patch.ISPLock, patch.ResetISP, patch.AllowVPN, patch.PlayScheme = in.ISPLock, in.ResetISP, in.AllowVPN, in.PlayScheme
	patch.VODLanguage, patch.VODListing = in.VODLanguage, in.VODListing
	patch.PreferServer, patch.OutFormats, patch.ConnRule = in.PreferServer, in.OutFormats, in.ConnRule
	patch.IsTrial = in.IsTrial
	// Owner: a reseller account (owner_id), a customer account (customer_id) or
	// nobody = the operator. 0 clears; the two are exclusive when one is set.
	if in.OwnerID != nil {
		patch.SetOwner = true
		if *in.OwnerID > 0 {
			patch.OwnerID = in.OwnerID
		}
	}
	if in.CustomerID != nil {
		patch.SetCustomer = true
		if *in.CustomerID > 0 {
			if _, err := h.st.CustomerByID(r.Context(), *in.CustomerID); err != nil {
				h.fail(w, r, err)
				return
			}
			patch.CustomerID = in.CustomerID
		}
	}

	patch.BouquetIDs = in.BouquetIDs // saved together: all or nothing
	u, err := h.st.UpdateUser(r.Context(), u0.ID, patch)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if in.BouquetIDs != nil {
		h.c.FlushAccessCache(r.Context())
	}
	if patch.AdultMode != nil {
		h.c.FlushUserAccess(r.Context(), u.ID) // hide mode changes which channels play
	}
	if patch.Username != nil {
		_ = h.c.InvalidateUser(r.Context(), u0) // the old name signs in no more
	}
	if patch.PasswordHash != nil || patch.Status != nil || patch.Username != nil {
		_ = h.c.InvalidateUser(r.Context(), u) // old playlists stop working
	} else {
		_ = h.c.DropUser(r.Context(), u)
	}
	h.addonsMoved(r, u0, u, patch.SetExpDate)
	h.hooks.Publish(r.Context(), "line.updated", u.OwnerID, webhooks.LineData(u))
	if ev := statusEvent(u0.Status, u.Status); ev != "" {
		h.hooks.Publish(r.Context(), ev, u.OwnerID, webhooks.LineData(u))
	}
	httpx.JSON(w, http.StatusOK, h.viewOne(r, u))
}

func (h *Handler) deleteLine(w http.ResponseWriter, r *http.Request) {
	u0, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	if p := principal(r); !p.IsStaff() { // the permission delete_lines
		rights, err := h.guard.Rights(r.Context(), p)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if !rights.DeleteLines {
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.delete_lines_off")
			return
		}
	}
	// Charges of the last minutes (refund window) go back to the account.
	u, refunded, err := h.st.DeleteUserRefund(r.Context(), u0.ID, h.set.Get().CreditRefundMinutes, principalID(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.c.InvalidateUser(r.Context(), u) // revokes tokens immediately
	h.hooks.Publish(r.Context(), "line.deleted", u.OwnerID, webhooks.LineData(u))
	httpx.JSON(w, http.StatusOK, map[string]credit.Amount{"refunded": refunded})
}

// addonsMoved writes down that an end set by hand took the line's add-ons
// along: they end with the line, as its package does, and nobody paid for the
// difference. (Only the team sets an end.)
func (h *Handler) addonsMoved(r *http.Request, before, after *store.User, set bool) {
	if !set || h.guard == nil || before.ExpDate == after.ExpDate || before.ExpDate != nil && after.ExpDate != nil && before.ExpDate.Equal(*after.ExpDate) {
		return
	}
	ids, err := h.st.AddonsToLineEnd(r.Context(), after.ID)
	if err != nil || len(ids) == 0 {
		return
	}
	details, _ := json.Marshal(map[string]any{"addon_ids": ids, "exp_date_before": before.ExpDate, "exp_date": after.ExpDate, "charged": 0})
	h.guard.Audit(r, store.AuditEntry{Action: "line.addons_end_moved", TargetType: "line", TargetID: strconv.FormatInt(after.ID, 10), TargetName: after.Username,
		Status: http.StatusOK, Details: details})
}

// errNeverExpires: a line without an end date is not extended.
const errNeverExpires = "error.line_never_expires"

// extendedLine is the line after a renewal and the credits it cost: Charged
// for the line itself, AddonsCharged for its add-ons renewed with it
// (Addons); AddonsEnded are those that were not renewed and when they end.
type extendedLine struct {
	lineView
	Charged       credit.Amount      `json:"charged"`
	AddonsCharged credit.Amount      `json:"addons_charged"`
	ChargedTotal  credit.Amount      `json:"charged_total"` // Charged + AddonsCharged
	Addons        []store.PaidAddon  `json:"addons"`
	AddonsEnded   []store.EndedAddon `json:"addons_ended"`
}

// extendLine adds the days of a package (staff and unlimited plans: any
// number of days). A bigger package applies at once: besides its price it
// costs the difference for the time the line still has (store.Renewal).
// The line's add-ons are renewed with it for the same time and charged in the
// same step; addon_ids names those to renew instead (an empty list: none),
// the others run to the old end. Too few credits for all of it: nothing
// happens – except for a caller that names no add-ons and says so
// (addons_if_paid, the reseller API for clients that do not know add-ons):
// the line is renewed alone when the credits cover only it.
func (h *Handler) extendLine(w http.ResponseWriter, r *http.Request) {
	u0, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	p := principal(r)
	var in struct {
		PackageID *int `json:"package_id"`
		Days      int  `json:"days"` // staff and unlimited plans: any length (without package, or instead of its duration)
		// AddonIDs: the add-ons to renew with the line (absent: all it has).
		AddonIDs *[]int `json:"addon_ids"`
		// AddonsIfPaid (without addon_ids): see above.
		AddonsIfPaid bool `json:"addons_if_paid"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if u0.Status == "banned" && !p.IsStaff() { // it would be paid for and stay banned
		httpx.Error(w, r, h.b, http.StatusConflict, "error.line_banned")
		return
	}
	if u0.Kind == "restream" && in.PackageID != nil {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.restream_extend_package")
		return
	}
	var plan *store.AccountPlan
	if !p.IsStaff() {
		var ok bool
		// an expired line that runs again takes a place in the plan like a new one
		back := u0.Status == "active" && u0.ExpDate != nil && !u0.ExpDate.After(time.Now())
		if plan, ok = h.planAccess(w, r, p.ID(), back); !ok {
			return
		}
	}
	var pkg *store.Package
	if plan == nil || in.PackageID != nil {
		var ok bool
		if pkg, ok = h.loadPackage(w, r, in.PackageID, p); !ok {
			return
		}
	}
	days := in.Days
	if pkg != nil {
		// another package has to be for the line's kind; its own always renews it
		if (u0.PackageID == nil || *u0.PackageID != pkg.ID) && !pkg.AllowsKind(u0.Kind) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.package_line_kind")
			return
		}
		if pkg.IsTrial && !p.IsStaff() {
			h.badRequest(w, r, "trial packages cannot be used to extend a line")
			return
		}
		if plan == nil || in.Days <= 0 {
			days = pkg.DurationDays
		}
	}
	if days <= 0 || days > 3660 {
		h.badRequest(w, r, "days must be 1-3660")
		return
	}
	charge, err := h.chargeFor(r, p, pkg, plan != nil, "line_extend")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	addons, ok := h.addonRenewal(w, r, p, plan != nil, in.AddonIDs)
	if !ok {
		return
	}
	addons.IfPaid = in.AddonsIfPaid && in.AddonIDs == nil
	u, err := h.st.ExtendUserWith(r.Context(), u0.ID, days, pkg, charge, addons)
	if err != nil {
		h.failCredits(w, r, err)
		return
	}
	if addons.Charged > 0 && charge != nil && charge.Credits > 0 {
		// one notice for the whole renewal: the balance after the add-ons
		charge.Credits, charge.Balance = charge.Credits+addons.Charged, addons.Balance
		h.creditsCharged(r.Context(), charge)
		charge.Credits -= addons.Charged
	} else {
		h.creditsCharged(r.Context(), charge)
		h.addonsCharged(r, &addons.AddonPayer, addons.Charged)
	}
	_ = h.c.DropUser(r.Context(), u)
	h.c.FlushAccessCache(r.Context())
	ld := h.lineData(r, u)
	ld["days"] = days
	h.hooks.Publish(r.Context(), "line.extended", u.OwnerID, ld)
	out := extendedLine{lineView: h.viewOne(r, u), AddonsCharged: addons.Charged, Addons: nonNilAddons(addons.Renewed), AddonsEnded: addons.Ended}
	if out.AddonsEnded == nil {
		out.AddonsEnded = []store.EndedAddon{}
	}
	if charge != nil {
		out.Charged = charge.Credits
	}
	out.ChargedTotal = out.Charged + out.AddonsCharged
	httpx.JSON(w, http.StatusOK, out)
}

// lineAccess returns the data a customer needs: M3U links and Xtream login,
// on the line owner's DNS (an account that may not brand itself uses the DNS above it).
func (h *Handler) lineAccess(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	base, err := h.lineBase(r, u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.set.Get()
	if u.Kind == "mag" {
		// No login for apps: the boxes sign in on the line's own portal with
		// their MAC. The portal URL is the line's secret, like a password.
		out := map[string]any{"server": base, "kind": "mag", "portal": nil}
		if canSeeSources(r) {
			tok, err := h.st.EnsurePortalToken(r.Context(), u)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			out["portal"], out["token"] = store.PortalURL(v.MagPortalBase(base), tok), tok
		}
		if !v.StbPortalPerLine {
			out["portal_shared"] = v.MagPortalBase(base) + "/c/"
		}
		if portal, _ := out["portal"].(string); portal != "" { // who reads the portal URL gets the text to pass on
			if out["text"], err = h.lineAccessText(r, u, map[string]string{"server": base, "portal": portal}); err != nil {
				h.fail(w, r, err)
				return
			}
		}
		httpx.JSON(w, http.StatusOK, out)
		return
	}
	out := map[string]any{"server": base, "username": u.Username, "password": nil, "kind": "line"}
	sees, err := h.seesLinePasswords(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !sees && canSeeSources(r) {
		out["password_hidden"] = true // the reseller's permissions: neither the password nor a link that carries it
	}
	if u.PasswordEnc != nil && sees { // the viewer role gets no line passwords
		pw, err := h.guard.OpenPassword(*u.PasswordEnc)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		output := "ts"
		if u.Kind == "line" && !store.Plays(u.OutFormats, store.FormatTS) { // the line's output formats (store/linedelivery.go)
			output = "m3u8"
		}
		q := func(typ string) string { return v.PlaylistURL(base, u.Username, pw, typ, output) }
		out["password"] = pw
		out["m3u_plus"] = q("m3u_plus")
		out["m3u"] = q("m3u")
		out["enigma2"] = q("enigma2")
		out["enigma2_script"] = q("enigma22_script")
		out["player_api"] = base + "/player_api.php?" + url.Values{"username": {u.Username}, "password": {pw}}.Encode()
		// "More devices": the lists of receivers. With playlists switched off
		// none of them is answered; links_plain: the files themselves carry the login.
		out["playlist_enabled"] = v.PlaylistEnabled
		out["links_plain"] = v.PlaylistLinks == "legacy" // a stored password means SECRET_KEY is set: the links can be sealed
		out["devices"] = listformat.DeviceLinks(listformat.Vars{Server: v.ServerName, User: u.Username}, q)
		// the text to pass on carries the password: only here
		vals := map[string]string{"server": base, "username": u.Username, "password": pw}
		if v.PlaylistEnabled {
			vals["m3u"] = q("m3u_plus")
		}
		if out["text"], err = h.lineAccessText(r, u, vals); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// rotatePortalToken gives a MAG line a new portal URL. Every box that still
// uses the old one is signed out at once and cannot sign in again.
func (h *Handler) rotatePortalToken(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	if u.Kind != "mag" {
		h.badRequest(w, r, "not a MAG line")
		return
	}
	base, err := h.lineBase(r, u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	old := u.PortalToken
	tok, err := h.st.RotatePortalToken(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ctx := r.Context()
	_ = h.c.DropUser(ctx, u) // the cached profile carries the token
	if old != "" {
		_ = h.c.KVDel(ctx, xtream.PortalTokenKey(old))
	}
	if list, err := h.st.LineDevices(ctx, u.ID); err == nil {
		ids := make([]int64, 0, len(list))
		for _, d := range list {
			ids = append(ids, d.ID)
		}
		if len(ids) > 0 {
			h.endDeviceSessions(ctx, ids...)
		}
	}
	h.log.Info("log.portal_token_rotated", "user", u.Username)
	httpx.JSON(w, http.StatusOK, map[string]any{"portal": store.PortalURL(h.set.Get().MagPortalBase(base), tok), "token": tok})
}

// lineBase is the panel address the line's customer uses: the owner's DNS
// (or the nearest one above it), else the operator's login DNS, the public
// URL or the request's host.
func (h *Handler) lineBase(r *http.Request, u *store.User) (string, error) {
	base := ""
	if u.OwnerID != nil {
		dns, err := h.st.EffectiveDNS(r.Context(), *u.OwnerID)
		if err != nil {
			return "", err
		}
		base = dns
	}
	if base == "" && h.doms != nil {
		base = h.doms.LoginURL() // the operator's login DNS
	}
	if base == "" {
		base = h.cfg.PublicURL
	}
	if base == "" {
		base = httpx.Scheme(r) + "://" + r.Host
	}
	return base, nil
}

// ---- packages ------------------------------------------------------------------------

// packageView is a package with the names of its bouquets: a reseller (who
// cannot list the bouquets) chooses among them on a line.
type packageView struct {
	packageRules
	Bouquets []packageBouquet `json:"bouquets"`
}

// packageRules is a package with the defaults of its lines' access rules
// (store/linerules.go), which the package's own JSON leaves out.
type packageRules struct {
	store.Package
	AllowedCountries []string `json:"allowed_countries"`
	AllowedUAs       []string `json:"allowed_uas"`
	ISPLock          bool     `json:"isp_lock"`
	AllowVPN         bool     `json:"allow_vpn"`
	// the team's to see (listPackages leaves them out for a reseller)
	PreferServer *int      `json:"prefer_server,omitempty"`
	OutFormats   *[]string `json:"out_formats,omitempty"`
	ConnRule     *string   `json:"conn_rule,omitempty"`
}

func withRules(p store.Package) packageRules {
	return packageRules{Package: p, AllowedCountries: nonNil(p.Rules.AllowedCountries),
		AllowedUAs: nonNil(p.Rules.AllowedUAs), ISPLock: p.Rules.ISPLock, AllowVPN: p.Rules.AllowVPN,
		PreferServer: &p.Rules.PreferServer, OutFormats: new(nonNil(p.Rules.OutFormats)), ConnRule: &p.Rules.ConnRule}
}

type packageBouquet struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// listPackages: the team sees every package, a reseller the enabled ones it
// may sell, each at its own price (credits).
func (h *Handler) listPackages(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var list []store.Package
	var err error
	if p.IsStaff() {
		list, err = h.st.ListPackages(r.Context(), false)
	} else {
		list, err = h.st.PackagesFor(r.Context(), p.Admin, h.guard.TrialDefaults())
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	names, err := h.st.BouquetNames(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]packageView, len(list))
	staff := p.IsStaff()
	for i, p := range list {
		out[i] = packageView{packageRules: withRules(p), Bouquets: []packageBouquet{}}
		if !staff {
			out[i].PreferServer, out[i].OutFormats, out[i].ConnRule = nil, nil, nil
		}
		for _, id := range p.BouquetIDs {
			if name, ok := names[id]; ok {
				out[i].Bouquets = append(out[i].Bouquets, packageBouquet{ID: id, Name: name})
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

type packageInput struct {
	// Prices in further currencies and the lowest price a reseller may ask
	// in its storefront ({"USD": 1600}; nil = unchanged).
	Prices         map[string]int `json:"prices"`
	MinPrices      map[string]int `json:"min_prices"`
	Name           *string        `json:"name"`
	DurationDays   *int           `json:"duration_days"`
	MaxConnections *int           `json:"max_connections"`
	Credits        *credit.Amount `json:"credits"` // 0 = free (no charge); one decimal place
	IsTrial        *bool          `json:"is_trial"`
	Enabled        *bool          `json:"enabled"`
	BouquetIDs     *[]int         `json:"bouquet_ids"`
	PriceCents     *int           `json:"price_cents"`
	InShop         *bool          `json:"in_shop"`
	// Shop: category (0 = none), "most popular", feature points (one per line).
	ShopCategoryID *int    `json:"shop_category_id"`
	Featured       *bool   `json:"featured"`
	Features       *string `json:"features"`
	// Checkout: extra connections (price each for the duration; 0 = none, max 20) and translations.
	ExtraConnCents *int               `json:"extra_conn_cents"`
	ExtraConnMax   *int               `json:"extra_conn_max"`
	Translations   store.Translations `json:"translations"`
	TrialHours     *int               `json:"trial_hours"` // trial packages: runtime in hours (0 = days)
	// Presentation and who may buy.
	Badge        *string `json:"badge"`
	Tagline      *string `json:"tagline"`
	CompareCents *int    `json:"compare_cents"`
	FirstOnly    *bool   `json:"first_only"`
	RenewOnly    *bool   `json:"renew_only"`
	// The defaults of its lines' access rules and the kinds of line it is
	// for (all | line | mag).
	AllowedCountries *[]string `json:"allowed_countries"`
	AllowedUAs       *[]string `json:"allowed_uas"`
	ISPLock          *bool     `json:"isp_lock"`
	AllowVPN         *bool     `json:"allow_vpn"`
	LineKinds        *string   `json:"line_kinds"`
	// … and of how they are served (store/linedelivery.go).
	PreferServer *int      `json:"prefer_server"`
	OutFormats   *[]string `json:"out_formats"`
	ConnRule     *string   `json:"conn_rule"`
}

func (h *Handler) savePackage(w http.ResponseWriter, r *http.Request, id int) {
	var in packageInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Name != nil {
		n, ok := cleanName(*in.Name)
		if !ok {
			h.badRequest(w, r, "name is required (max 100 characters)")
			return
		}
		in.Name = &n
	}
	if (in.ExtraConnCents != nil && (*in.ExtraConnCents < 0 || *in.ExtraConnCents > 1_000_000)) || (in.ExtraConnMax != nil && (*in.ExtraConnMax < 0 || *in.ExtraConnMax > 20)) {
		h.badRequest(w, r, "extra_conn_cents 0-1000000, extra_conn_max 0-20")
		return
	}
	if !validTranslations(in.Translations) {
		h.badRequest(w, r, "translations: too long")
		return
	}
	if (in.Badge != nil && utf8.RuneCountInString(*in.Badge) > 40) || (in.Tagline != nil && utf8.RuneCountInString(*in.Tagline) > 160) || (in.CompareCents != nil && (*in.CompareCents < 0 || *in.CompareCents > 1_000_000)) {
		h.badRequest(w, r, "badge: at most 40 characters, tagline 160, compare price 0-10000")
		return
	}
	if in.FirstOnly != nil && in.RenewOnly != nil && *in.FirstOnly && *in.RenewOnly {
		h.badRequest(w, r, "a package is for first orders or for renewals, not both")
		return
	}
	if in.Features != nil && utf8.RuneCountInString(*in.Features) > 2000 {
		h.badRequest(w, r, "features: max 2000 characters")
		return
	}
	if id == 0 && (in.Name == nil || in.DurationDays == nil) {
		h.badRequest(w, r, "name and duration_days are required")
		return
	}
	if in.DurationDays != nil && (*in.DurationDays < 1 || *in.DurationDays > 3660) {
		h.badRequest(w, r, "duration_days must be 1-3660")
		return
	}
	if in.PriceCents != nil && (*in.PriceCents < 0 || *in.PriceCents > 100_000_00) {
		h.badRequest(w, r, "price_cents must be 0-10000000")
		return
	}
	if (in.Credits != nil && (*in.Credits < 0 || *in.Credits > credit.Whole(1_000_000))) || (in.MaxConnections != nil && *in.MaxConnections < 0) {
		h.badRequest(w, r, "credits and max_connections must be >= 0")
		return
	}
	if in.TrialHours != nil && (*in.TrialHours < 0 || *in.TrialHours > 720) {
		h.badRequest(w, r, "trial_hours must be 0-720")
		return
	}
	rules := Restrictions{AllowedCountries: in.AllowedCountries, AllowedUAs: in.AllowedUAs,
		PreferServer: in.PreferServer, OutFormats: in.OutFormats, ConnRule: in.ConnRule}
	if msg := rules.normalize(); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if in.LineKinds != nil && !slices.Contains(store.PackageLineKinds, *in.LineKinds) {
		h.badRequest(w, r, "line_kinds must be all, line or mag")
		return
	}
	// A package is one kind or the other: a trial package has no shop sale and
	// no shop-only options, an official package has no runtime in hours.
	if in.IsTrial != nil {
		if *in.IsTrial {
			no, zero := false, 0
			in.InShop, in.PriceCents, in.FirstOnly, in.RenewOnly = &no, &zero, &no, &no
			in.ExtraConnCents, in.ExtraConnMax = &zero, &zero
		} else {
			zero := 0
			in.TrialHours = &zero
		}
	}
	if in.Prices != nil || in.MinPrices != nil {
		base := "EUR"
		if cfg, err := h.st.BillingConfig(r.Context()); err == nil {
			base = cfg.Currencies().Base
		}
		var err error
		if in.Prices != nil {
			if in.Prices, err = billing.ValidPrices(in.Prices, base); err != nil {
				h.badRequest(w, r, "prices: "+err.Error())
				return
			}
		}
		if in.MinPrices != nil {
			min, own := in.MinPrices, in.MinPrices[base]
			if in.MinPrices, err = billing.ValidPrices(min, base); err != nil || own < 0 || own > 100_000_00 {
				h.badRequest(w, r, "min_prices: out of range")
				return
			}
			if own > 0 {
				in.MinPrices[base] = own // the minimum in the base currency counts too
			}
		}
	}
	pkg, err := h.st.SavePackage(r.Context(), id, store.PackageInput{
		Prices: in.Prices, MinPrices: in.MinPrices,
		Name: in.Name, DurationDays: in.DurationDays, MaxConnections: in.MaxConnections, Credits: in.Credits,
		IsTrial: in.IsTrial, Enabled: in.Enabled, BouquetIDs: in.BouquetIDs, PriceCents: in.PriceCents, InShop: in.InShop,
		ShopCategoryID: in.ShopCategoryID, Featured: in.Featured, Features: in.Features,
		ExtraConnCents: in.ExtraConnCents, ExtraConnMax: in.ExtraConnMax, Translations: in.Translations, TrialHours: in.TrialHours,
		Badge: in.Badge, Tagline: in.Tagline, CompareCents: in.CompareCents, FirstOnly: in.FirstOnly, RenewOnly: in.RenewOnly,
		AllowedCountries: in.AllowedCountries, AllowedUAs: in.AllowedUAs, ISPLock: in.ISPLock, AllowVPN: in.AllowVPN, LineKinds: in.LineKinds,
		PreferServer: in.PreferServer, OutFormats: in.OutFormats, ConnRule: in.ConnRule,
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if in.BouquetIDs != nil {
		h.c.FlushAccessCache(r.Context()) // the package's lines follow its bouquets (store/pkgfollow.go)
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, withRules(*pkg))
}

func (h *Handler) createPackage(w http.ResponseWriter, r *http.Request) { h.savePackage(w, r, 0) }

func (h *Handler) updatePackage(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	h.savePackage(w, r, id)
}

func (h *Handler) deletePackage(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	if err := h.st.DeletePackage(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- dashboard -------------------------------------------------------------------------

type expiringLine struct {
	ID       int64     `json:"id"`
	Username string    `json:"username"`
	ExpDate  time.Time `json:"exp_date"`
}

// dashboard returns the numbers for the signed-in account's scope (staff: all lines).
func (h *Handler) dashboard(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	scope, err := h.guard.Scope(r.Context(), p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	counts, err := h.st.CountLines(r.Context(), scope, auth.SuspendedOwner)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ending, err := h.st.LinesEnding(r.Context(), scope, time.Now().Add(7*24*time.Hour), auth.SuspendedOwner)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	open := h.activeCounts(r.Context())
	watching, err := h.st.RunningLines(r.Context(), scope, slices.Collect(maps.Keys(open)), auth.SuspendedOwner)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var d struct {
		Credits     credit.Amount  `json:"credits"`
		Total       int            `json:"total"`
		Active      int            `json:"active"`
		Expired     int            `json:"expired"`
		Disabled    int            `json:"disabled"`
		Trial       int            `json:"trial"`
		Online      int            `json:"online"`
		SubAccounts int            `json:"sub_accounts"`
		Expiring    []expiringLine `json:"expiring"`
	}
	if p.Admin != nil {
		d.Credits = p.Admin.Credits
	}
	d.Total, d.Active, d.Expired, d.Disabled, d.Trial = counts.Total, counts.Active, counts.Expired, counts.Off, counts.Trial
	for _, l := range watching {
		d.Online += open[l.ID]
	}
	d.Expiring = []expiringLine{}
	for _, l := range ending {
		d.Expiring = append(d.Expiring, expiringLine{l.ID, l.Username, *l.ExpDate})
	}
	if store.IsResellerRole(p.Role) {
		kids, _ := h.st.SubtreeIDs(r.Context(), p.ID())
		d.SubAccounts = len(kids)
	}
	httpx.JSON(w, http.StatusOK, d)
}

// allowedLineIDs is the set of those lines of the connections that are in the
// caller's scope (nil = all).
func (h *Handler) allowedLineIDs(r *http.Request, conns []connectionView) (map[int64]bool, error) {
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil || scope == nil {
		return nil, err
	}
	ids := make([]int64, 0, len(conns))
	for _, c := range conns {
		ids = append(ids, c.UserID)
	}
	lines, err := h.st.LinesOf(r.Context(), scope, ids)
	if err != nil {
		return nil, err
	}
	allowed := make(map[int64]bool, len(lines))
	for _, l := range lines {
		allowed[l.ID] = true
	}
	return allowed, nil
}

// Restrictions are the optional access rules of a line (nil = unchanged,
// empty list = no restriction).
type Restrictions struct {
	AllowedIPs       *[]string `json:"allowed_ips"`
	AllowedCountries *[]string `json:"allowed_countries"`
	AllowedUAs       *[]string `json:"allowed_uas"`
	// Network rules: ISP lock (reset_isp forgets the stored provider) and the
	// exemption from the VPN block.
	ISPLock  *bool `json:"isp_lock"`
	ResetISP bool  `json:"reset_isp"`
	AllowVPN *bool `json:"allow_vpn"`
	// PlayScheme (#192): the playback address its players get – auto,
	// https or http (package playscheme).
	PlayScheme *string `json:"play_scheme"`
	// One film in several languages (store/titleworks.go): the line's content
	// language ("" = its bouquets', then the player's) and how its players
	// list such films ("" = the panel's setting, each, work).
	VODLanguage *string `json:"vod_language"`
	VODListing  *string `json:"vod_listing"`
	// How the line is served (store/linedelivery.go), the team's to set: the
	// stream server its viewers go to first (0 = none), the output formats
	// its players may ask for (empty = all) and the rule when all its
	// connections are in use.
	PreferServer *int      `json:"prefer_server"`
	OutFormats   *[]string `json:"out_formats"`
	ConnRule     *string   `json:"conn_rule"`
}

// delivery: the rules name how the line is served.
func (rs *Restrictions) delivery() bool {
	return rs.PreferServer != nil || rs.OutFormats != nil || rs.ConnRule != nil
}

const maxRules = 50

// changesLine reports whether the rules would change line u (nil: a new line,
// which starts without any). The playback address is no restriction.
func (rs *Restrictions) changesLine(u *store.User) bool {
	var cur store.User
	if u != nil {
		cur = *u
	}
	differs := func(l *[]string, have []string) bool { return l != nil && !slices.Equal(*l, nonNil(have)) }
	return differs(rs.AllowedIPs, cur.AllowedIPs) || differs(rs.AllowedCountries, cur.AllowedCountries) || differs(rs.AllowedUAs, cur.AllowedUAs) ||
		(rs.ISPLock != nil && *rs.ISPLock != cur.ISPLock) || (rs.AllowVPN != nil && *rs.AllowVPN != cur.AllowVPN) || rs.ResetISP
}

// mayRestrict: the caller may change line u's restrictions to rs (call it
// after normalize). The team always; a reseller with the permission
// "edit_restrictions" (it and every account above). It writes the refusal.
func (h *Handler) mayRestrict(w http.ResponseWriter, r *http.Request, rs *Restrictions, u *store.User) bool {
	p := principal(r)
	if p.IsStaff() || !rs.changesLine(u) {
		return true
	}
	rights, err := h.guard.Rights(r.Context(), p)
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	if !rights.EditRestrictions {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.restrictions_off")
		return false
	}
	return true
}

// seesLinePasswords: the caller may read line passwords: not the viewer
// role, and a reseller only with the permission "see_passwords".
func (h *Handler) seesLinePasswords(r *http.Request) (bool, error) {
	if !canSeeSources(r) {
		return false, nil
	}
	rights, err := h.guard.Rights(r.Context(), principal(r))
	return rights.SeePasswords, err
}

// normalize cleans the lists in place and returns an error message.
func (rs *Restrictions) normalize() string {
	clean := func(l *[]string, f func(string) (string, bool), what string) string {
		if l == nil {
			return ""
		}
		out := []string{}
		seen := map[string]bool{}
		for _, v := range *l {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			n, ok := f(v)
			if !ok {
				return "invalid " + what + ": " + v
			}
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
		if len(out) > maxRules {
			return "at most 50 entries per list"
		}
		*l = out
		return ""
	}
	if m := clean(rs.AllowedIPs, func(v string) (string, bool) {
		if p, err := netip.ParsePrefix(v); err == nil {
			return p.Masked().String(), true
		}
		a, err := netip.ParseAddr(v)
		return a.Unmap().String(), err == nil
	}, "IP or network"); m != "" {
		return m
	}
	if m := clean(rs.AllowedCountries, func(v string) (string, bool) {
		v = strings.ToUpper(v)
		return v, len(v) == 2 && v[0] >= 'A' && v[0] <= 'Z' && v[1] >= 'A' && v[1] <= 'Z'
	}, "country code"); m != "" {
		return m
	}
	if rs.PlayScheme != nil && !playscheme.Valid(*rs.PlayScheme) {
		return "play_scheme must be auto, https or http"
	}
	if rs.VODLanguage != nil && !vodparse.ValidLanguage(*rs.VODLanguage) {
		return "vod_language must be empty or a content language"
	}
	if rs.VODListing != nil && !slices.Contains(store.VODListings, *rs.VODListing) {
		return "vod_listing must be empty, each or work"
	}
	if rs.PreferServer != nil && *rs.PreferServer < 0 {
		return "prefer_server must be a stream server or 0"
	}
	if rs.OutFormats != nil {
		clean, ok := store.CleanFormats(*rs.OutFormats)
		if !ok {
			return "out_formats: ts, hls, player"
		}
		*rs.OutFormats = clean
	}
	if rs.ConnRule != nil && !slices.Contains(store.ConnRules, *rs.ConnRule) {
		return "conn_rule must be refuse, newest, longest, home or home_move"
	}
	return clean(rs.AllowedUAs, func(v string) (string, bool) { return v, len(v) <= 100 }, "user agent")
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// ---- set-top boxes (MAG) ------------------------------------------------------------

func (h *Handler) lineDevices(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	list, err := h.st.LineDevices(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// setLineDevices replaces the MAC addresses of a line ({macs: [...]}).
func (h *Handler) setLineDevices(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	var in struct {
		MACs []string `json:"macs"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if u.Kind != "mag" {
		h.badRequest(w, r, "set-top boxes belong to MAG lines")
		return
	}
	macs, msg := normalizeMACs(in.MACs)
	if msg == "" && len(macs) == 0 {
		msg = "a MAG line needs its MAC address"
	}
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	list, removed, err := h.st.SetLineDevices(r.Context(), u.ID, macs)
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.stb_mac_taken")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.endDeviceSessions(r.Context(), removed...)
	// The generated name follows the box (mag<mac>); a name chosen by hand stays.
	if magNameRe.MatchString(u.Username) {
		if name := magUsername(macs[0]); name != u.Username {
			if err := h.st.RenameLine(r.Context(), u.ID, name); err == nil {
				_ = h.c.InvalidateUser(r.Context(), u)
			} else if !errors.Is(err, store.ErrConflict) {
				h.fail(w, r, err)
				return
			}
		}
	}
	httpx.JSON(w, http.StatusOK, list)
}

var magNameRe = regexp.MustCompile(`^mag[0-9a-f]{12}$`)

// magUsername is the generated login of a MAG line: "mag" + the MAC without colons.
func magUsername(mac string) string {
	return "mag" + strings.ToLower(strings.ReplaceAll(mac, ":", ""))
}

// normalizeMACs validates and de-duplicates MAC addresses; a MAG line is one
// box, so one address at most.
func normalizeMACs(in []string) ([]string, string) {
	macs := []string{}
	seen := map[string]bool{}
	for _, m := range in {
		if strings.TrimSpace(m) == "" {
			continue
		}
		n := xtream.NormalizeMAC(m)
		if n == "" {
			return nil, "invalid MAC address: " + m
		}
		if !seen[n] {
			seen[n] = true
			macs = append(macs, n)
		}
	}
	if len(macs) > 1 {
		return nil, "a MAG line is one box: one MAC address (create one line per box)"
	}
	return macs, ""
}

// endDeviceSessions signs boxes out of the portal at once.
func (h *Handler) endDeviceSessions(ctx context.Context, ids ...int64) {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = xtream.STBDeviceKey(id)
	}
	_ = h.c.KVDel(ctx, keys...)
}

// randomLinePassword is the never-used password of a MAG line.
func randomLinePassword() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// resetLineDevice unbinds the box (it was replaced): the next box on the
// line's portal URL binds itself.
func (h *Handler) resetLineDevice(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("device"), 10, 64)
	if err != nil {
		h.badRequest(w, r, "invalid device")
		return
	}
	if err := h.st.ResetDevice(r.Context(), u.ID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.endDeviceSessions(r.Context(), id)
	w.WriteHeader(http.StatusNoContent)
}

// principalID is the signed-in account (nil for API keys without one).
func principalID(r *http.Request) *int64 {
	p := principal(r)
	if p == nil || p.Admin == nil {
		return nil
	}
	id := p.ID()
	return &id
}

// lineRefund tells what deleting the line now would give back (refund window).
func (h *Handler) lineRefund(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	minutes := h.set.Get().CreditRefundMinutes
	n, err := h.st.RefundableCredits(r.Context(), u.ID, minutes)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"credits": n, "minutes": minutes})
}

// lineWhitelist lists the server IPs of a restream line with their last use.
func (h *Handler) lineWhitelist(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	if u.Kind != "restream" {
		h.badRequest(w, r, "the whitelist belongs to restream lines")
		return
	}
	list, err := h.st.WhitelistUsage(r.Context(), u.ID, u.AllowedIPs)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"entries": list, "max": h.set.Get().RestreamMaxIPs})
}

// setLineWhitelist replaces the server IPs of a restream line (same rules as the customer's self service).
func (h *Handler) setLineWhitelist(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	var in struct {
		IPs []string `json:"ips"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if u.Kind != "restream" {
		h.badRequest(w, r, "the whitelist belongs to restream lines")
		return
	}
	max := h.set.Get().RestreamMaxIPs
	out, key, bad := auth.CleanServerIPs(in.IPs, max)
	if key != "" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, key, "ip", bad, "n", strconv.Itoa(max))
		return
	}
	if !h.mayRestrict(w, r, &Restrictions{AllowedIPs: &out}, u) { // the addresses are a restriction of the line
		return
	}
	nu, err := h.st.UpdateUser(r.Context(), u.ID, store.UserPatch{AllowedIPs: &out})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.c.DropUser(r.Context(), nu)
	h.lineWhitelist(w, r)
}

// AgeLock: a line's age lock in a request (nil: as it is).
type AgeLock struct {
	AgePin      *int  `json:"age_pin"` // the PIN is asked from this age; 0 = off
	AgeUnrated  *bool `json:"age_unrated"`
	AgeLeaveOut *bool `json:"age_leave_out"`
}

// ageLockOK checks the age lock of a request for line u (nil: a new one):
// an age from 0 to 21, and a PIN for a lock that is on (pinSet: the line has
// one after this request). Without a PIN whoever opens a locked title first
// would be asked to choose it. It writes the answer when it says no.
func (h *Handler) ageLockOK(w http.ResponseWriter, r *http.Request, in *AgeLock, u *store.User, pinSet bool) bool {
	age := 0
	if u != nil {
		age = u.AgePin
	}
	if in.AgePin != nil {
		if age = *in.AgePin; age < 0 || age > 21 {
			h.badRequest(w, r, "age_pin: 0 (off) to 21")
			return false
		}
	}
	if age > 0 && !pinSet {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.age_lock_needs_pin")
		return false
	}
	return true
}
