package adminauth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// RegisterAdmins mounts account management (the team and the reseller tree).
//
//	GET    /api/admin/accounts                 staff: all · reseller: every account below it
//	POST   /api/admin/accounts                 create (password) or invite (no password → e-mail)
//	PATCH  /api/admin/accounts/{id}            role / disabled / dns / company / notes
//	DELETE /api/admin/accounts/{id}
//	POST   /api/admin/accounts/{id}/reset-2fa  remove 2FA (lost device)
//	POST   /api/admin/accounts/{id}/invite     (re)send a set-password e-mail
//	GET    /api/admin/accounts/{id}/credits    credit history
//	POST   /api/admin/accounts/{id}/credits    staff: top up / correct · reseller: transfer to an account directly below
//
// Rules: the owner manages everyone; admins manage every reseller account;
// a reseller manages only the accounts directly below it and sees its whole
// tree (K-246).
func (s *Service) RegisterAdmins(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/accounts", s.ProtectAny(s.listAccounts))
	mux.HandleFunc("GET /api/admin/accounts/health", s.ProtectAny(s.accountsHealth))
	mux.HandleFunc("POST /api/admin/accounts", s.ProtectAny(s.addAccount))
	mux.HandleFunc("PATCH /api/admin/accounts/{id}", s.ProtectAny(s.patchAccount))
	mux.HandleFunc("POST /api/admin/accounts/{id}/brand-logo", s.ProtectAny(s.accountBrandLogo))
	mux.HandleFunc("GET /api/admin/accounts/{id}/brand", s.ProtectAny(s.accountBrand))
	mux.HandleFunc("DELETE /api/admin/accounts/{id}", s.ProtectAny(s.deleteAccount))
	mux.HandleFunc("POST /api/admin/accounts/{id}/reset-2fa", s.ProtectAny(s.resetAccount2FA))
	s.registerRecovery(mux)
	mux.HandleFunc("POST /api/admin/accounts/{id}/invite", s.ProtectAny(s.reinvite))
	mux.HandleFunc("GET /api/admin/accounts/{id}/credits", s.ProtectAny(s.accountCredits))
	mux.HandleFunc("POST /api/admin/accounts/{id}/credits", s.ProtectAny(s.changeAccountCredits))
	s.registerResellerGroups(mux)
}

// canManage reports whether p may change the target account.
func canManage(p *Principal, t *store.Admin) bool {
	switch {
	case p.APIKey || p.Role == "owner":
		return true
	case p.Role == "admin" || p.Role == "staff": // staff: only with accounts rights (checked per area)
		return !t.IsStaff()
	case store.IsResellerRole(p.Role):
		// A reseller account manages the accounts directly below it.
		return t.ParentID != nil && *t.ParentID == p.ID()
	}
	return false
}

// canView: staff see everyone; a reseller account sees itself and every
// account below it, at any depth.
func (s *Service) canView(ctx context.Context, p *Principal, t *store.Admin) bool {
	if p.IsStaff() || t.ID == p.ID() || canManage(p, t) {
		return true
	}
	if !store.IsResellerRole(p.Role) || p.Admin == nil {
		return false
	}
	ok, err := s.st.IsAncestor(ctx, p.ID(), t.ID)
	return err == nil && ok
}

func (s *Service) listAccounts(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	if !p.IsStaff() && !store.IsResellerRole(p.Role) {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	var parent *int64
	if !p.IsStaff() {
		id := p.ID()
		parent = &id
	}
	list, err := s.st.ListAdmins(r.Context(), parent)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	counts, err := s.st.LineCountsByOwner(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := make([]AdminView, 0, len(list))
	for i := range list {
		v := view(p, &list[i])
		v.LineCount = counts[list[i].ID]
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, out)
}

func inviterName(p *Principal) string {
	if p.Admin != nil {
		return p.Admin.Username
	}
	return "API"
}

func (s *Service) addAccount(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var in struct {
		Username    string            `json:"username"`
		Email       string            `json:"email"`
		Password    string            `json:"password"` // empty = send invitation e-mail
		Role        string            `json:"role"`
		ParentID    *int64            `json:"parent_id"` // staff: the reseller above a reseller (none: top level)
		GroupID     *int              `json:"group_id"`  // reseller: its group (a reseller: one of its sub_groups)
		Company     string            `json:"company"`
		DNS         string            `json:"dns"`
		Notes       string            `json:"notes"`        // the team's
		ParentNotes string            `json:"parent_notes"` // a reseller's own
		Permissions map[string]string `json:"permissions"`  // role "staff"
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	if !s.placeAccount(w, r, p, &in.Role, &in.ParentID, &in.GroupID, &in.DNS) {
		return
	}
	var perms map[string]string
	if in.Role == "staff" {
		var msg string
		if perms, msg = cleanPermissions(in.Permissions); msg != "" {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", msg)
			return
		}
	}
	if in.Password == "" && !s.mail.Enabled() {
		s.fail(w, r, http.StatusBadRequest, "error.email_disabled")
		return
	}
	// A reseller pays its group's fee for a sub-reseller: booked with the
	// account, both or neither. The team and the API token pay nothing, and
	// neither does the account a team member is signed in as.
	var fee credit.Amount
	if !p.IsStaff() && !p.ByTeam() && store.IsResellerRole(in.Role) {
		rights, err := s.Rights(r.Context(), p)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		fee = rights.SubFee
	}
	a, ok := s.createAdmin(w, r, accountInput{
		Username: in.Username, Email: in.Email, Password: in.Password, Role: in.Role,
		ParentID: in.ParentID, GroupID: in.GroupID, Company: in.Company, DNS: in.DNS, Verified: true, Fee: fee,
	})
	if !ok {
		return
	}
	if in.Role == "staff" && len(perms) > 0 && s.st.SetAdminPermissions(r.Context(), a.ID, perms) == nil {
		a.Permissions = perms
	}
	notes, parentNotes := strings.TrimSpace(in.Notes), strings.TrimSpace(in.ParentNotes)
	if notes != "" || parentNotes != "" {
		var patch store.AdminPatch
		patch.SetNotes(p.IsStaff(), p.ID(), &notes, &parentNotes)
		if updated, err := s.st.UpdateAdmin(r.Context(), a.ID, patch); err == nil {
			a = updated
		}
	}
	invited := false
	if in.Password == "" {
		if err := s.sendReset(r, a, true, inviterName(p)); err != nil {
			s.log.Error("log.mail_failed", "to", a.Email, "error", err.Error())
		} else {
			invited = true
		}
	}
	s.log.Info("log.admin_created", "user", a.Username, "role", a.Role)
	httpx.JSON(w, http.StatusCreated, map[string]any{"admin": view(p, a), "invited": invited, "charged": fee})
}

// target loads the account in the path and checks the caller may manage it.
func (s *Service) target(w http.ResponseWriter, r *http.Request, readOnly bool) (*store.Admin, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "id")
		return nil, false
	}
	a, err := s.st.AdminByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return nil, false
	}
	if err != nil {
		s.internal(w, r, err)
		return nil, false
	}
	p := PrincipalFrom(r.Context())
	allowed := canManage(p, a)
	if readOnly {
		allowed = s.canView(r.Context(), p, a)
	}
	if !allowed {
		s.fail(w, r, http.StatusNotFound, "error.not_found") // do not reveal other accounts
		return nil, false
	}
	return a, true
}

// keepsAnOwner rejects changes that would leave the panel without an active owner.
func (s *Service) keepsAnOwner(w http.ResponseWriter, r *http.Request, target *store.Admin) bool {
	if target.Role != "owner" || target.Disabled {
		return true
	}
	n, err := s.st.CountActiveOwners(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return false
	}
	if n <= 1 {
		s.fail(w, r, http.StatusConflict, "error.last_owner")
		return false
	}
	return true
}

func isSelf(r *http.Request, a *store.Admin) bool {
	return PrincipalFrom(r.Context()).ID() == a.ID
}

// refuseSelf: one's own password and second factor are changed under My
// Account, which asks for them.
func (s *Service) refuseSelf(w http.ResponseWriter, r *http.Request, a *store.Admin) bool {
	if isSelf(r, a) {
		s.fail(w, r, http.StatusConflict, "error.cannot_change_self")
		return true
	}
	return false
}

func (s *Service) patchAccount(w http.ResponseWriter, r *http.Request) {
	a, ok := s.target(w, r, false)
	if !ok {
		return
	}
	p := PrincipalFrom(r.Context())
	var in struct {
		Role        *string            `json:"role"`
		Disabled    *bool              `json:"disabled"`
		DNS         *string            `json:"dns"`
		Company     *string            `json:"company"`
		Notes       *string            `json:"notes"`        // the team's
		ParentNotes *string            `json:"parent_notes"` // a reseller's own
		Permissions *map[string]string `json:"permissions"`
		// Branding of a reseller (team only).
		BrandName    *string `json:"brand_name"`
		BrandLogo    *string `json:"brand_logo"`
		BrandColor   *string `json:"brand_color"`
		BrandSupport *string `json:"brand_support"`
		// No line of the account or of any account below it plays (team or the account above).
		LinesPaused *bool `json:"lines_paused"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	if in.Role != nil {
		// Only the owner changes roles, only within the team: a reseller's
		// group is changed on its rights (PUT …/rights).
		if !(p.APIKey || p.Role == "owner") || !validRoles[*in.Role] || store.IsResellerRole(*in.Role) || store.IsResellerRole(a.Role) ||
			(roleLevel[*in.Role] > 0) != a.IsStaff() {
			s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
			return
		}
	}
	var pausedByStaff *bool
	if in.LinesPaused != nil {
		if !store.IsResellerRole(a.Role) || isSelf(r, a) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "lines_paused is for reseller accounts below you")
			return
		}
		// A pause the team set is lifted (or changed) by the team only.
		if a.LinesPaused && a.LinesPausedByStaff && !p.IsStaff() {
			s.fail(w, r, http.StatusForbidden, "error.lines_paused_by_team")
			return
		}
		by := *in.LinesPaused && p.IsStaff()
		pausedByStaff = &by
	}
	// Brand and domain of an account: the team, for accounts that may brand
	// themselves (the permission "brand", PUT …/permissions).
	mayBrand := a.MayBrand()
	if in.DNS != nil {
		d := strings.TrimRight(strings.TrimSpace(*in.DNS), "/")
		if !store.IsResellerRole(a.Role) || !mayBrand || !p.IsStaff() {
			s.fail(w, r, http.StatusForbidden, "error.dns_inherited")
			return
		}
		if d != "" && !validDNS(d) {
			s.fail(w, r, http.StatusBadRequest, "error.invalid_dns")
			return
		}
		if taken, err := s.dnsTaken(r.Context(), d, a.ID); err != nil || taken {
			s.dnsConflict(w, r, err)
			return
		}
		in.DNS = &d
	}
	demote := in.Role != nil && *in.Role != "owner"
	disable := in.Disabled != nil && *in.Disabled
	if (demote || disable) && isSelf(r, a) {
		s.fail(w, r, http.StatusConflict, "error.cannot_change_self")
		return
	}
	if (demote || disable) && !s.keepsAnOwner(w, r, a) {
		return
	}
	if in.Permissions != nil {
		if !(p.APIKey || p.Role == "owner") {
			s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
			return
		}
		perms, msg := cleanPermissions(*in.Permissions)
		if msg != "" {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", msg)
			return
		}
		if err := s.st.SetAdminPermissions(r.Context(), a.ID, perms); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "error.internal")
			return
		}
	}
	branded := in.BrandName != nil || in.BrandLogo != nil || in.BrandColor != nil || in.BrandSupport != nil
	if branded {
		if !p.IsStaff() || !store.IsResellerRole(a.Role) || !mayBrand {
			s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
			return
		}
		if msg := branding.Validate(in.BrandName, in.BrandLogo, in.BrandColor, in.BrandSupport); msg != "" {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", msg)
			return
		}
	}
	patch := store.AdminPatch{
		Role: in.Role, Disabled: in.Disabled, DNS: in.DNS, Company: in.Company,
		BrandName: trimPtr(in.BrandName), BrandLogo: in.BrandLogo, BrandColor: in.BrandColor, BrandSupport: trimPtr(in.BrandSupport),
		LinesPaused: in.LinesPaused, LinesPausedByStaff: pausedByStaff,
	}
	patch.SetNotes(p.IsStaff(), p.ID(), in.Notes, in.ParentNotes)
	updated, err := s.st.UpdateAdmin(r.Context(), a.ID, patch)
	if in.DNS != nil || in.Disabled != nil || branded {
		s.brands.Invalidate()
	}
	if errors.Is(err, store.ErrInvalid) { // the role does not fit the tree
		s.fail(w, r, http.StatusConflict, "error.tier_mismatch")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if disable {
		s.RevokeSessions(r.Context(), a.ID, "")
	}
	if in.LinesPaused != nil && s.linesPaused != nil {
		s.linesPaused(r.Context())
	}
	if in.LinesPaused != nil {
		s.log.Info("log.lines_paused", "user", a.Username, "paused", strconv.FormatBool(*in.LinesPaused))
	}
	httpx.JSON(w, http.StatusOK, view(p, updated))
}

func (s *Service) deleteAccount(w http.ResponseWriter, r *http.Request) {
	a, ok := s.target(w, r, false)
	if !ok {
		return
	}
	if s.refuseSelf(w, r, a) {
		return
	}
	if !s.keepsAnOwner(w, r, a) {
		return
	}
	counts, err := s.st.LineCountsByOwner(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if counts[a.ID] > 0 {
		s.fail(w, r, http.StatusConflict, "error.account_has_lines", "n", strconv.Itoa(counts[a.ID]))
		return
	}
	var actor *int64
	if pa := PrincipalFrom(r.Context()); pa.Admin != nil {
		id := pa.ID()
		actor = &id
	}
	if err := s.st.DeleteAdmin(r.Context(), a.ID, actor); err != nil {
		if errors.Is(err, store.ErrInvalidRef) {
			s.fail(w, r, http.StatusConflict, "error.account_has_children")
			return
		}
		s.internal(w, r, err)
		return
	}
	s.RevokeSessions(r.Context(), a.ID, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) resetAccount2FA(w http.ResponseWriter, r *http.Request) {
	a, ok := s.target(w, r, false)
	if !ok || s.refuseSelf(w, r, a) {
		return
	}
	if err := s.st.SetAdminTOTP(r.Context(), a.ID, nil, false, nil); err != nil {
		s.internal(w, r, err)
		return
	}
	if err := s.st.DeletePasskeysOf(r.Context(), a.ID); err != nil { // the passkeys are a second factor too
		s.internal(w, r, err)
		return
	}
	s.RevokeSessions(r.Context(), a.ID, "")
	s.log.Info("log.admin_2fa_disabled", "user", a.Username)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) reinvite(w http.ResponseWriter, r *http.Request) {
	a, ok := s.target(w, r, false)
	if !ok {
		return
	}
	if !s.mail.Enabled() {
		s.fail(w, r, http.StatusBadRequest, "error.email_disabled")
		return
	}
	if err := s.sendReset(r, a, true, inviterName(PrincipalFrom(r.Context()))); err != nil {
		s.log.Error("log.mail_failed", "to", a.Email, "error", err.Error())
		s.fail(w, r, http.StatusBadGateway, "error.mail_failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) accountCredits(w http.ResponseWriter, r *http.Request) {
	a, ok := s.target(w, r, true)
	if !ok {
		return
	}
	log, err := s.st.CreditLog(r.Context(), a.ID, 200)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// the currency of "money received" when the caller books credits here
	currency, err := s.moneyCurrency(r.Context(), PrincipalFrom(r.Context()))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"credits": a.Credits, "log": log, "currency": currency})
}

// moneyCurrency is the currency p takes money in: a reseller's own, the
// operator's for the team.
func (s *Service) moneyCurrency(ctx context.Context, p *Principal) (string, error) {
	if p.IsStaff() || p.Admin == nil {
		return s.st.MoneyCurrency(ctx, nil)
	}
	id := p.ID()
	return s.st.MoneyCurrency(ctx, &id)
}

func (s *Service) changeAccountCredits(w http.ResponseWriter, r *http.Request) {
	a, ok := s.target(w, r, false)
	if !ok {
		return
	}
	p := PrincipalFrom(r.Context())
	var in struct {
		Amount credit.Amount `json:"amount"`
		Note   string        `json:"note"`
		// Manual payment: the money received for the credits (optional).
		ValueCents *int64 `json:"value_cents"`
	}
	if !decode(w, r, &in) || in.Amount == 0 || in.Amount > credit.Whole(1_000_000) || in.Amount < -credit.Whole(1_000_000) ||
		(in.ValueCents != nil && (*in.ValueCents < 0 || *in.ValueCents > 100_000_000 || in.Amount < 0)) {
		s.fail(w, r, http.StatusBadRequest, "error.invalid_amount")
		return
	}
	if a.IsStaff() {
		s.fail(w, r, http.StatusBadRequest, "error.credits_staff")
		return
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > 500 {
		note = string([]rune(note)[:500])
	}
	g := store.Grant{Amount: in.Amount, Note: note, ValueCents: in.ValueCents}
	if p.Admin != nil {
		id := p.ID()
		g.ActorID = &id
	}
	if in.ValueCents != nil {
		cur, err := s.moneyCurrency(r.Context(), p)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		g.Currency = cur
	}
	var balance credit.Amount
	var err error
	if p.IsStaff() {
		balance, err = s.st.AdjustCredits(r.Context(), a.ID, g)
	} else {
		// A reseller hands its own credits down to an account directly below
		// it (s.target: canManage), or takes some of that account's credits
		// back (a negative amount, at most its balance).
		if in.Amount > 0 {
			balance, err = s.st.TransferCredits(r.Context(), p.ID(), a.ID, g)
		} else {
			g.Amount = -in.Amount
			balance, err = s.st.TakeBackCredits(r.Context(), p.ID(), a.ID, g)
		}
	}
	if errors.Is(err, store.ErrInsufficientCredits) {
		s.fail(w, r, http.StatusConflict, "error.insufficient_credits")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.log.Info("log.credits_changed", "user", a.Username, "amount", in.Amount.String(), "by", inviterName(p))
	httpx.JSON(w, http.StatusOK, map[string]credit.Amount{"credits": balance})
}

// PrincipalName is the signed-in account's name for log lines.
func (s *Service) PrincipalName(r *http.Request) string {
	return inviterName(PrincipalFrom(r.Context()))
}

// accountsHealth: the traffic light of every reseller account the caller
// sees (staff: all; a reseller account: the accounts below it and itself).
func (s *Service) accountsHealth(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	var ids []int64
	if !p.IsStaff() {
		if !store.IsResellerRole(p.Role) {
			s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
			return
		}
		kids, err := s.st.SubtreeIDs(r.Context(), p.ID())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		ids = append(kids, p.ID())
	}
	health, err := s.st.AccountHealthOf(r.Context(), ids)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, health)
}

// pausedTreeGrew reloads the paused accounts when a new account sits below
// another: if that tree's lines are paused, the new account's lines are too,
// at once (not only at the next reload).
func (s *Service) pausedTreeGrew(ctx context.Context, a *store.Admin) {
	if a != nil && a.ParentID != nil && s.linesPaused != nil {
		s.linesPaused(ctx)
	}
}
