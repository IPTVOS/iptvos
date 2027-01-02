package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Customer accounts of the customer area (staff, area "lines"):
//
//	GET    /api/admin/customers                    list with lines and paid total (the newest 5,000)
//	       ?page=&per_page=&q=&sort=&dir=          {items, page, per_page, total}; sort: email | lines | paid | created | login
//	POST   /api/admin/customers                    {email, name, lang, password} or {…, invite: true}
//	GET    /api/admin/customers/{id}               account, its lines and orders
//	PATCH  /api/admin/customers/{id}               {name, status, notes, email_verified, password}
//	DELETE /api/admin/customers/{id}               lines stay (without account)
//	POST   /api/admin/customers/{id}/lines         {username} add a line
//	DELETE /api/admin/customers/{id}/lines/{line}  take a line out

func (h *Handler) registerCustomers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/customers", h.protect(h.listCustomers))
	mux.HandleFunc("POST /api/admin/customers", h.protect(h.createCustomer))
	mux.HandleFunc("GET /api/admin/customers/{id}", h.protect(h.getCustomer))
	mux.HandleFunc("POST /api/admin/customers/{id}/view-as", h.protect(h.viewAsCustomer))
	mux.HandleFunc("PATCH /api/admin/customers/{id}", h.protect(h.updateCustomer))
	mux.HandleFunc("DELETE /api/admin/customers/{id}", h.protect(h.deleteCustomer))
	mux.HandleFunc("POST /api/admin/customers/{id}/lines", h.protect(h.addCustomerLine))
	mux.HandleFunc("DELETE /api/admin/customers/{id}/lines/{line}", h.protect(h.removeCustomerLine))
}

func (h *Handler) customerFromPath(w http.ResponseWriter, r *http.Request) (*store.Customer, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return nil, false
	}
	c, err := h.st.CustomerByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	return c, true
}

func (h *Handler) listCustomers(w http.ResponseWriter, r *http.Request) {
	if q := r.URL.Query(); q.Has("page") {
		h.customerPage(w, r, q)
		return
	}
	list, err := h.st.ListCustomers(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) customerPage(w http.ResponseWriter, r *http.Request, q url.Values) {
	page, _ := strconv.Atoi(q.Get("page"))
	page = min(max(page, 1), 1_000_000)
	per, _ := strconv.Atoi(q.Get("per_page"))
	if per <= 0 {
		per = 50
	}
	per = min(per, 200)
	cq := store.CustomerQuery{Q: strings.TrimSpace(q.Get("q")), Sort: q.Get("sort"), Desc: q.Get("dir") == "desc" || q.Get("sort") == "" && q.Get("dir") != "asc",
		Limit: per, Offset: (page - 1) * per}
	list, total, err := h.st.CustomerPage(r.Context(), cq)
	if err == nil && len(list) == 0 && total > 0 { // past the end: the last page
		page = (total + per - 1) / per
		cq.Offset = (page - 1) * per
		list, total, err = h.st.CustomerPage(r.Context(), cq)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list, "page": page, "per_page": per, "total": total})
}

// CustomerInviter mails a new customer the link to set the password.
type CustomerInviter func(ctx context.Context, c *store.Customer, base string) error

// SetCustomerInviter enables invitations of customers created in the panel.
func (h *Handler) SetCustomerInviter(f CustomerInviter) { h.inviteCustomer = f }

// CustomerAreaOpener signs the browser in to the customer area as a customer
// ("c:<id>") or a line ("l:<id>"), view only (xtream.Handler.OpenAs).
// noPasswords: the panel account may not read line passwords, so the
// customer area shows it none either.
type CustomerAreaOpener func(w http.ResponseWriter, r *http.Request, value, by string, noPasswords bool) error

// SetCustomerAreaOpener enables "view as customer" for customers and lines.
func (h *Handler) SetCustomerAreaOpener(f CustomerAreaOpener) { h.openAs = f }

// viewAs opens the customer area as the customer or line (value) in the
// caller's browser and answers where it is.
func (h *Handler) viewAs(w http.ResponseWriter, r *http.Request, value string) {
	if h.openAs == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	sees, err := h.seesLinePasswords(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.openAs(w, r, value, h.guard.PrincipalName(r), !sees); err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"url": "/account"})
}

func (h *Handler) viewAsCustomer(w http.ResponseWriter, r *http.Request) {
	c, ok := h.customerFromPath(w, r)
	if !ok {
		return
	}
	h.viewAs(w, r, "c:"+strconv.FormatInt(c.ID, 10))
}

func (h *Handler) viewAsLine(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	h.viewAs(w, r, "l:"+strconv.FormatInt(u.ID, 10))
}

// createCustomer: the panel creates an account for a customer – with a
// password, or with an e-mail in which the customer sets it. The panel
// vouches for the address, so the account counts as confirmed.
func (h *Handler) createCustomer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Lang     string `json:"lang"`
		Password string `json:"password"`
		Invite   bool   `json:"invite"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Email, in.Name = strings.ToLower(strings.TrimSpace(in.Email)), strings.TrimSpace(in.Name)
	if !billing.ValidEmail(in.Email) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.email_invalid")
		return
	}
	if utf8.RuneCountInString(in.Name) > 100 {
		h.badRequest(w, r, "name too long")
		return
	}
	lang := h.b.Default()
	if in.Lang != "" {
		if lang = h.b.Match(in.Lang); lang == "" {
			h.badRequest(w, r, "unsupported language")
			return
		}
	}
	pw := in.Password
	if in.Invite {
		if h.inviteCustomer == nil || !h.mailOK() {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.mail_not_configured")
			return
		}
		pw = randomLinePassword() // unknown to anyone: the customer sets one via the link
	} else if len(pw) < 8 || len(pw) > 72 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.customer_password")
		return
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.st.CreateCustomer(r.Context(), in.Email, in.Name, hash, lang, true, "")
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.email_taken")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if in.Invite {
		if err := h.inviteCustomer(r.Context(), c, httpx.Scheme(r)+"://"+r.Host); err != nil {
			h.log.Warn("log.customer_mail_failed", "email", c.Email, "error", err.Error())
		}
	}
	httpx.JSON(w, http.StatusCreated, c)
}

func (h *Handler) getCustomer(w http.ResponseWriter, r *http.Request) {
	c, ok := h.customerFromPath(w, r)
	if !ok {
		return
	}
	lines, err := h.st.CustomerLines(r.Context(), c.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	views := make([]lineView, len(lines))
	for i := range lines {
		ids, _ := h.st.LineBouquetIDs(r.Context(), lines[i].ID)
		views[i] = h.view(&lines[i], ids, h.auth.ActiveConnections(r.Context(), lines[i].ID))
		views[i].teamOnly(r)
		if seesPins(r) {
			views[i].ParentPin = &lines[i].ParentPin
		}
	}
	orders, err := h.st.ListOrders(r.Context(), store.OrderFilter{CustomerID: &c.ID, Limit: 100})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"customer": c, "lines": views, "orders": orders})
}

func (h *Handler) updateCustomer(w http.ResponseWriter, r *http.Request) {
	c, ok := h.customerFromPath(w, r)
	if !ok {
		return
	}
	var in struct {
		Name          *string `json:"name"`
		Status        *string `json:"status"`
		Notes         *string `json:"notes"`
		EmailVerified *bool   `json:"email_verified"`
		Password      *string `json:"password"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Name != nil {
		if *in.Name = strings.TrimSpace(*in.Name); utf8.RuneCountInString(*in.Name) > 100 { // as in the customer area
			h.badRequest(w, r, "name: at most 100 characters")
			return
		}
	}
	p := store.CustomerPatch{Name: in.Name, Notes: in.Notes, EmailVerified: in.EmailVerified}
	if in.Status != nil {
		if *in.Status != "active" && *in.Status != "disabled" {
			h.badRequest(w, r, "status must be active or disabled")
			return
		}
		p.Status = in.Status
	}
	if in.Password != nil {
		if len(*in.Password) < 8 || len(*in.Password) > 72 {
			h.badRequest(w, r, "password must be 8-72 characters")
			return
		}
		hash, err := auth.HashPassword(*in.Password)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		p.PasswordHash = &hash
	}
	c, err := h.st.UpdateCustomer(r.Context(), c.ID, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, c)
}

func (h *Handler) deleteCustomer(w http.ResponseWriter, r *http.Request) {
	c, ok := h.customerFromPath(w, r)
	if !ok {
		return
	}
	lines, _ := h.st.CustomerLines(r.Context(), c.ID)
	if err := h.st.DeleteCustomer(r.Context(), c.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	for i := range lines {
		_ = h.c.DropUser(r.Context(), &lines[i])
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) addCustomerLine(w http.ResponseWriter, r *http.Request) {
	c, ok := h.customerFromPath(w, r)
	if !ok {
		return
	}
	var in struct {
		Username string `json:"username"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	u, err := h.st.UserByUsername(r.Context(), strings.TrimSpace(in.Username))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.st.SetLineCustomer(r.Context(), u.ID, &c.ID); err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.line_other_account")
			return
		}
		h.fail(w, r, err)
		return
	}
	_ = h.c.DropUser(r.Context(), u)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) removeCustomerLine(w http.ResponseWriter, r *http.Request) {
	c, ok := h.customerFromPath(w, r)
	if !ok {
		return
	}
	lineID, err := strconv.ParseInt(r.PathValue("line"), 10, 64)
	if err != nil {
		h.badRequest(w, r, "invalid line")
		return
	}
	u, err := h.st.UserByID(r.Context(), lineID)
	if err == nil && (u.CustomerID == nil || *u.CustomerID != c.ID) {
		err = store.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.st.SetLineCustomer(r.Context(), u.ID, nil); err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.c.DropUser(r.Context(), u)
	w.WriteHeader(http.StatusNoContent)
}
