package account

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// Self service in the customer area (customers and line logins):
//
//	POST /api/account/lines/{id}/password      {password?} new line password ("" = generated); old links stop
//	POST /api/account/lines/{id}/disconnect    end every session of the line now
//	PUT  /api/account/lines/{id}/device        {mac} MAG line: replace the box (new MAC, new device code)
//	POST /api/account/lines/{id}/device/reset  MAG line: release the box binding (new device code)
//	PUT  /api/account/lines/{id}/ips           {ips} restream line: the server IPs / networks it plays from (empty = any)
//	GET  /api/account/lines/{id}/whitelist     restream line: those entries with their last use
//	GET  /api/account/lines/{id}/bouquet-order the line's bouquets in the order its apps show them
//	PUT  /api/account/lines/{id}/bouquet-order {ids} own order ([] = the provider's order)
//	PUT  /api/account/lines/{id}/age-lock      {age_pin, age_unrated, age_leave_out, pin, new_pin} the age lock; pin: the current PIN, when one is set
//	PUT  /api/account/lines/{id}/language      {vod_language} the line's content language ("" = from the provider)
//	POST /api/shop/trial                       {kind, mac} the customer's one free trial line
func (h *Handler) registerSelfService(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/account/lines/{id}/password", h.accountLine(h.selfPassword))
	mux.HandleFunc("POST /api/account/lines/{id}/disconnect", h.accountLine(h.selfDisconnect))
	mux.HandleFunc("PUT /api/account/lines/{id}/device", h.accountLine(h.selfDevice))
	mux.HandleFunc("POST /api/account/lines/{id}/device/reset", h.accountLine(h.selfDeviceReset))
	mux.HandleFunc("PUT /api/account/lines/{id}/ips", h.accountLine(h.selfIPs))
	mux.HandleFunc("GET /api/account/lines/{id}/whitelist", h.accountLine(h.selfWhitelist))
	mux.HandleFunc("GET /api/account/lines/{id}/bouquet-order", h.accountLine(h.selfBouquetOrder))
	mux.HandleFunc("PUT /api/account/lines/{id}/bouquet-order", h.accountLine(h.selfSetBouquetOrder))
	mux.HandleFunc("PUT /api/account/lines/{id}/age-lock", h.accountLine(h.selfAgeLock))
	mux.HandleFunc("PUT /api/account/lines/{id}/language", h.accountLine(h.selfLanguage))
	mux.HandleFunc("POST /api/shop/trial", h.account(h.shopTrial))
}

// selfLimit allows n self-service changes of one kind per line and day.
func (h *Handler) selfLimit(w http.ResponseWriter, r *http.Request, what string, u *store.User, n int64) bool {
	if c, err := h.c.Hit(r.Context(), "self:"+what+":"+strconv.FormatInt(u.ID, 10), 24*time.Hour); err == nil && c > n {
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.rate_limited")
		return false
	}
	return true
}

func (h *Handler) selfPassword(w http.ResponseWriter, r *http.Request, s *session, u *store.User) {
	if u.Kind == "mag" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.mag_no_password")
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	pw := in.Password
	if pw == "" {
		pw = randomPassword()
	}
	if n := utf8.RuneCountInString(pw); n < 8 || n > 64 || !auth.ValidLinePassword(pw) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.password_length")
		return
	}
	if !h.selfLimit(w, r, "pw", u, 5) {
		return
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	enc := h.box.Seal(pw)
	nu, err := h.st.UpdateUser(r.Context(), u.ID, store.UserPatch{PasswordHash: &hash, PasswordEnc: &enc})
	if err != nil {
		h.authError(w, r, err)
		return
	}
	_ = h.c.InvalidateUser(r.Context(), nu) // old playlists, links and sessions stop
	h.endWatching(r.Context(), u.ID)
	if s.Line != nil { // signed in with the old password: this session goes on
		if err := h.startSession(w, r, lineValue(nu)); err != nil {
			h.authError(w, r, err)
			return
		}
	}
	h.log.Info("log.self_password", "line", u.Username, "ip", httpx.ClientIP(r))
	out := map[string]any{"password": pw}
	if h.bill != nil {
		if a, err := h.bill.Access(r.Context(), nu, h.customerBase(r, nu)); err == nil {
			out["access"] = a
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// selfAgeLock sets the line's age lock (xtream/agelock.go). Whoever has the
// line's login can sign in here, so a line with a PIN changes nothing
// without it; a lock that is switched on needs a PIN, the one there or a
// new one. new_pin also changes the PIN.
func (h *Handler) selfAgeLock(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	var in struct {
		AgePin      *int   `json:"age_pin"`
		AgeUnrated  *bool  `json:"age_unrated"`
		AgeLeaveOut *bool  `json:"age_leave_out"`
		Pin         string `json:"pin"`
		NewPin      string `json:"new_pin"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || in.AgePin != nil && (*in.AgePin < 0 || *in.AgePin > 21) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	if in.NewPin != "" && !auth.ValidAdultPin(in.NewPin) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.adult_pin_format")
		return
	}
	u, err := h.st.UserByID(r.Context(), u.ID) // with its PIN, as it is now
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if !h.selfLimit(w, r, "age", u, 20) {
		return
	}
	if u.AdultPinHash != "" && !h.xc.CheckLinePin(w, r, u, in.Pin) {
		return
	}
	age := u.AgePin
	if in.AgePin != nil {
		age = *in.AgePin
	}
	if age > 0 && u.AdultPinHash == "" && in.NewPin == "" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.age_lock_needs_pin")
		return
	}
	patch := store.UserPatch{AgePin: in.AgePin, AgeUnrated: in.AgeUnrated, AgeLeaveOut: in.AgeLeaveOut}
	if in.NewPin != "" {
		hash, err := auth.HashPassword(in.NewPin)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		patch.AdultPinHash = &hash
	}
	nu, err := h.st.UpdateUser(r.Context(), u.ID, patch)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	_ = h.c.DropUser(r.Context(), nu) // its players read the lock with their next list
	h.log.Info("log.self_age_lock", "line", u.Username, "age", strconv.Itoa(nu.AgePin), "ip", httpx.ClientIP(r))
	httpx.JSON(w, http.StatusOK, ageLockOf(nu))
}

// ageLockOf is a line's age lock as the customer area shows it.
func ageLockOf(u *store.User) map[string]any {
	return map[string]any{"age_pin": u.AgePin, "age_unrated": u.AgeUnrated, "age_leave_out": u.AgeLeaveOut, "pin_set": u.AdultPinHash != "",
		// the box asks for its own PIN, which nobody has set yet
		"box_pin_default": u.Kind == "mag" && (u.ParentPin == "" || u.ParentPin == "0000")}
}

func (h *Handler) selfDisconnect(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	if !h.selfLimit(w, r, "kick", u, 20) {
		return
	}
	// Apps that still know the login get a new token on their next request.
	_ = h.c.InvalidateUser(r.Context(), u)
	h.endWatching(r.Context(), u.ID)
	w.WriteHeader(http.StatusNoContent)
}

// endWatching ends what the line plays now: its sessions on the stream
// servers and the titles the panel passes on.
func (h *Handler) endWatching(ctx context.Context, line int64) {
	if h.engine != nil {
		h.engine.EndLine(line)
	}
	list, _ := h.c.WatchingVOD(ctx)
	for _, s := range list {
		if s.UserID == line {
			_ = h.c.EndVODSession(ctx, s.Tag)
		}
	}
}

func (h *Handler) selfDevice(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	if u.Kind != "mag" {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	var in struct {
		MAC string `json:"mac"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	mac := xtream.NormalizeMAC(in.MAC)
	if mac == "" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.stb_mac")
		return
	}
	if d, err := h.st.DeviceByMAC(r.Context(), mac); err == nil && d.UserID != u.ID {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.stb_mac_taken")
		return
	}
	if !h.selfLimit(w, r, "dev", u, 3) {
		return
	}
	_, removed, err := h.st.SetLineDevices(r.Context(), u.ID, []string{mac})
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.stb_mac_taken")
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	h.endSTBSessions(r, removed)
	if len(removed) > 0 {
		h.endWatching(r.Context(), u.ID) // the old box stops
	}
	h.log.Info("log.self_device", "line", u.Username, "mac", mac)
	h.selfAccess(w, r, u)
}

func (h *Handler) selfDeviceReset(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	if u.Kind != "mag" {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if !h.selfLimit(w, r, "dev", u, 3) {
		return
	}
	list, err := h.st.LineDevices(r.Context(), u.ID)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	ids := make([]int64, 0, len(list))
	for _, d := range list {
		if err := h.st.ResetDevice(r.Context(), u.ID, d.ID); err == nil {
			ids = append(ids, d.ID)
		}
	}
	h.endSTBSessions(r, ids)
	h.selfAccess(w, r, u)
}

// endSTBSessions signs the boxes out (they need the new device code).
func (h *Handler) endSTBSessions(r *http.Request, ids []int64) {
	if len(ids) == 0 {
		return
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = xtream.STBDeviceKey(id)
	}
	_ = h.c.KVDel(r.Context(), keys...)
}

// selfAccess answers with the line's current access data.
func (h *Handler) selfAccess(w http.ResponseWriter, r *http.Request, u *store.User) {
	if h.bill == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	a, err := h.bill.Access(r.Context(), u, h.customerBase(r, u))
	if err != nil {
		h.authError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"access": a})
}

func (h *Handler) shopTrial(w http.ResponseWriter, r *http.Request, s *session) {
	if h.bill == nil || s.Customer == nil {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	if !s.Customer.EmailVerified {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.email_unverified")
		return
	}
	var in struct {
		Kind      string `json:"kind"`
		MAC       string `json:"mac"`
		PackageID int    `json:"package_id"` // which of the storefront's trials (0 = the first)
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	mac := ""
	if in.Kind == "mag" {
		if mac = xtream.NormalizeMAC(in.MAC); mac == "" {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.stb_mac")
			return
		}
	}
	u, err := h.bill.Trial(r.Context(), s.Customer, in.Kind, mac, httpx.ClientIP(r), in.PackageID)
	if err != nil {
		h.bill.Fail(w, r, err)
		return
	}
	a, err := h.bill.Access(r.Context(), u, h.customerBase(r, u))
	if err != nil {
		h.authError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"line_id": u.ID, "access": a})
}

// randomPassword is a new line password chosen by the panel.
func randomPassword() string {
	const chars = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b)
}

// selfIPs: a restream customer sets the IPs / networks of its servers; the
// line then plays only from there (empty = from anywhere).
func (h *Handler) selfIPs(w http.ResponseWriter, r *http.Request, s *session, u *store.User) {
	if u.Kind != "restream" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.restream_only")
		return
	}
	var in struct {
		IPs []string `json:"ips"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	max := h.set.Get().RestreamMaxIPs
	out, key, bad := auth.CleanServerIPs(in.IPs, max)
	if key != "" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, key, "ip", bad, "n", strconv.Itoa(max))
		return
	}
	if !h.selfLimit(w, r, "ips", u, 50) {
		return
	}
	nu, err := h.st.UpdateUser(r.Context(), u.ID, store.UserPatch{AllowedIPs: &out})
	if err != nil {
		h.authError(w, r, err)
		return
	}
	_ = h.c.DropUser(r.Context(), nu)
	h.auditWhitelist(r, s, u, u.AllowedIPs, out)
	httpx.JSON(w, http.StatusOK, map[string]any{"allowed_ips": nonNilStrings(nu.AllowedIPs)})
}

// auditWhitelist records a customer's change of a restream whitelist.
func (h *Handler) auditWhitelist(r *http.Request, s *session, u *store.User, before, after []string) {
	in := func(l []string, v string) bool {
		for _, x := range l {
			if x == v {
				return true
			}
		}
		return false
	}
	added, removed := []string{}, []string{}
	for _, v := range after {
		if !in(before, v) {
			added = append(added, v)
		}
	}
	for _, v := range before {
		if !in(after, v) {
			removed = append(removed, v)
		}
	}
	h.auditSelf(r, s, u, "lines.whitelist", map[string]any{"added": added, "removed": removed, "count": len(after)})
}

// auditSelf records what a customer changed on a line.
func (h *Handler) auditSelf(r *http.Request, s *session, u *store.User, action string, what map[string]any) {
	actor := "line:" + u.Username
	if s != nil && s.Customer != nil {
		actor = s.Customer.Email
	}
	details, _ := json.Marshal(what)
	e := store.AuditEntry{Actor: actor, Role: "customer", IP: httpx.ClientIP(r), Action: action, TargetType: "lines",
		TargetID: strconv.FormatInt(u.ID, 10), TargetName: u.Username, Status: http.StatusOK, Details: details}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = h.st.InsertAudit(ctx, e)
	}()
}

// selfWhitelist lists the whitelist of a restream line with the use of each entry.
func (h *Handler) selfWhitelist(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	if u.Kind != "restream" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.restream_only")
		return
	}
	list, err := h.st.WhitelistUsage(r.Context(), u.ID, u.AllowedIPs)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"entries": list, "max": h.set.Get().RestreamMaxIPs})
}

// selfBouquetOrder: the customer orders the bouquets of the line (what comes
// first in the apps); without an own order the provider's order applies.
func (h *Handler) selfBouquetOrder(w http.ResponseWriter, r *http.Request, _ *session, u *store.User) {
	ids, err := h.st.LineOwnBouquetOrder(r.Context(), u.ID)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	own, _ := h.st.LineHasOwnOrder(r.Context(), u.ID)
	names := map[int]string{}
	if all, err := h.st.ListBouquets(r.Context()); err == nil {
		for _, b := range all {
			names[b.ID] = b.Name
		}
	}
	type item struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	out := make([]item, 0, len(ids))
	for _, id := range ids {
		out = append(out, item{id, names[id]})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"own": own, "bouquets": out})
}

func (h *Handler) selfSetBouquetOrder(w http.ResponseWriter, r *http.Request, s *session, u *store.User) {
	if !h.selfLimit(w, r, "bqorder", u, 60) {
		return
	}
	var in struct {
		IDs []int `json:"ids"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	if len(in.IDs) > 500 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	if err := h.st.SetLineBouquetOrder(r.Context(), u.ID, in.IDs); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	h.selfBouquetOrder(w, r, s, u)
}

// selfLanguage: the customer chooses the content language of the line, the
// same value the provider sets (users.vod_language): the language a film or
// series that is there in several is listed and opened in. "" gives the
// choice back to the provider: the languages of the line's bouquets count.
func (h *Handler) selfLanguage(w http.ResponseWriter, r *http.Request, s *session, u *store.User) {
	var in struct {
		VODLanguage *string `json:"vod_language"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	if in.VODLanguage == nil || !vodparse.ValidLanguage(*in.VODLanguage) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	// where it decides nothing it is not taken: a value nobody sees would come into force the day the line's lists change
	if u.Kind == "restream" || h.vodListing(u) != "work" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.vod_language_no_effect")
		return
	}
	if *in.VODLanguage != u.VODLanguage {
		if !h.selfLimit(w, r, "vodlang", u, 20) {
			return
		}
		nu, err := h.st.UpdateUser(r.Context(), u.ID, store.UserPatch{VODLanguage: in.VODLanguage})
		if err != nil {
			h.authError(w, r, err)
			return
		}
		_ = h.c.DropUser(r.Context(), nu)
		h.auditSelf(r, s, u, "lines.vod_language", map[string]any{"from": u.VODLanguage, "to": nu.VODLanguage})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"vod_language": *in.VODLanguage})
}
