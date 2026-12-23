package admin

import (
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The provider account pool (2.0 engine, #119): more logins of a provider
// besides its own line. A channel start takes a connection of an account
// with room; the stream servers open the source with that account's login.
// User names are part of the login: admins only, like the entries.
//
//	GET    /api/admin/providers/{id}/logins             {accounts, pool}: the extra accounts and, per account (0 = the line), connections in use and allowed
//	POST   /api/admin/providers/{id}/logins             {username, password, max_connections, enabled}
//	PATCH  /api/admin/providers/{id}/logins/{login}     {max_connections, enabled, password?} (password only when sent)
//	DELETE /api/admin/providers/{id}/logins/{login}

func (h *Handler) registerProviderLogins(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/providers/{id}/logins", h.guard.Protect("admin", h.providerLogins))
	mux.HandleFunc("POST /api/admin/providers/{id}/logins", h.guard.Protect("admin", h.addProviderLogin))
	mux.HandleFunc("PATCH /api/admin/providers/{id}/logins/{login}", h.guard.Protect("admin", h.updateProviderLogin))
	mux.HandleFunc("DELETE /api/admin/providers/{id}/logins/{login}", h.guard.Protect("admin", h.deleteProviderLogin))
}

// poolEngine is the part of the 2.0 engine the accounts card reads.
type poolEngine interface {
	ProviderPool(id int64) []streamlink.PoolUse
}

type providerLoginInput struct {
	Username       string  `json:"username"`
	Password       *string `json:"password"`
	MaxConnections int     `json:"max_connections"`
	Enabled        *bool   `json:"enabled"`
}

// check validates an account; add: a new one (user name and password needed).
func (in *providerLoginInput) check(add bool) string {
	in.Username = strings.TrimSpace(in.Username)
	if add && (in.Username == "" || len(in.Username) > 200 || strings.IndexFunc(in.Username, unicode.IsSpace) >= 0) {
		return "username: 1 to 200 characters, no spaces"
	}
	if add && (in.Password == nil || *in.Password == "") {
		return "password required"
	}
	if in.Password != nil && (len(*in.Password) > 200 || strings.IndexFunc(*in.Password, unicode.IsSpace) >= 0) {
		return "password: at most 200 characters, no spaces"
	}
	if in.MaxConnections < 1 || in.MaxConnections > 10000 {
		return "max_connections: 1 to 10000"
	}
	return ""
}

func loginID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("login"), 10, 64)
	return id, err == nil && id > 0
}

func (h *Handler) providerLogins(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	list, err := h.st.ProviderLogins(r.Context(), p.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var pool []streamlink.PoolUse
	if pe, ok := h.engine2.(poolEngine); ok {
		pool = pe.ProviderPool(p.ID)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"accounts": list, "pool": pool})
}

func (h *Handler) addProviderLogin(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	var in providerLoginInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if msg := in.check(true); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	enabled := in.Enabled == nil || *in.Enabled
	l, err := h.st.AddProviderLogin(r.Context(), store.ProviderLogin{ProviderID: p.ID, Username: in.Username,
		PasswordEnc: h.prov.Seal(*in.Password), MaxConnections: in.MaxConnections, Enabled: enabled})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.provider_saved", "provider", p.Name, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusCreated, l)
}

func (h *Handler) updateProviderLogin(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	id, ok := loginID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in providerLoginInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if msg := in.check(false); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	sealed := ""
	if in.Password != nil && *in.Password != "" {
		sealed = h.prov.Seal(*in.Password)
	}
	if err := h.st.UpdateProviderLogin(r.Context(), p.ID, id, in.MaxConnections, in.Enabled == nil || *in.Enabled, sealed); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.provider_saved", "provider", p.Name, "by", h.guard.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deleteProviderLogin(w http.ResponseWriter, r *http.Request) {
	p, ok := h.providerFromPath(w, r)
	if !ok {
		return
	}
	id, ok := loginID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteProviderLogin(r.Context(), p.ID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.provider_saved", "provider", p.Name, "by", h.guard.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}
