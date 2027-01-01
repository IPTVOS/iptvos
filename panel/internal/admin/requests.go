package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/requests"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

//	GET  /api/admin/requests?status=           staff: all, resellers: their own
//	POST /api/admin/requests                   {kind, tmdb_id, language, note}
//	POST /api/admin/requests/{id}/approve                     (staff; marks it approved, nothing is downloaded)
//	POST /api/admin/requests/{id}/decline      {reply}        (staff)
//	DELETE /api/admin/requests/{id}            own pending request, or staff
//	GET  /api/admin/reports?status=active|…    staff: all, resellers: their own
//	POST /api/admin/reports                    {target_kind, target_id, target_name, reason, message}
//	PATCH /api/admin/reports/{id}              {status, reply, all_same} (staff)
//	GET  /api/admin/lookup?q=&kind=&language=   TMDB search with library / request state
//	GET  /api/admin/inbox                      open requests / reports, titles and files not matched, manual payments to confirm (badges)

func (h *Handler) registerRequests(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/requests", h.guard.ProtectAny(h.listRequests))
	mux.HandleFunc("POST /api/admin/requests", h.guard.ProtectAny(h.createRequest))
	mux.HandleFunc("POST /api/admin/requests/{id}/approve", h.guard.Protect("admin", h.approveRequest)) // owner and admins decide
	mux.HandleFunc("POST /api/admin/requests/{id}/decline", h.guard.Protect("admin", h.declineRequest))
	mux.HandleFunc("DELETE /api/admin/requests/{id}", h.guard.ProtectAny(h.deleteRequest))
	mux.HandleFunc("GET /api/admin/reports", h.guard.ProtectAny(h.listReports))
	mux.HandleFunc("POST /api/admin/reports", h.guard.ProtectAny(h.createReport))
	mux.HandleFunc("PATCH /api/admin/reports/{id}", h.protect(h.updateReport))
	mux.HandleFunc("GET /api/admin/inbox", h.protect(h.inbox))
	mux.HandleFunc("GET /api/admin/lookup", h.guard.ProtectAny(h.lookup))
}

func requester(r *http.Request) requests.Requester {
	p := adminauth.PrincipalFrom(r.Context())
	if p.Admin != nil {
		return requests.Requester{Kind: "account", ID: p.Admin.ID, Name: p.Admin.Username}
	}
	return requests.Requester{Kind: "account", ID: 0, Name: "API"}
}

func (h *Handler) requestFail(w http.ResponseWriter, r *http.Request, err error) {
	key := map[error]string{requests.ErrDisabled: "error.requests_disabled", requests.ErrLimit: "error.requests_limit",
		requests.ErrDuplicate: "error.request_duplicate", requests.ErrAvailable: "error.request_available",
		requests.ErrNoLibrary: "error.request_no_library", requests.ErrBadReason: "error.bad_request", requests.ErrBadMessage: "error.bad_request"}
	for e, k := range key {
		if errors.Is(err, e) {
			status := http.StatusBadRequest
			if e == requests.ErrDuplicate || e == requests.ErrAvailable {
				status = http.StatusConflict
			}
			if e == requests.ErrLimit {
				status = http.StatusTooManyRequests
			}
			httpx.Error(w, r, h.b, status, k, "detail", err.Error())
			return
		}
	}
	h.tmdbFail(w, r, err)
}

// tmdbFail answers an error of a TMDB lookup.
func (h *Handler) tmdbFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, requests.ErrNoTMDB):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.tmdb_key_missing")
	case errors.Is(err, tmdb.ErrNotFound):
		h.fail(w, r, store.ErrNotFound)
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrInvalidRef):
		h.fail(w, r, err)
	default:
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.tmdb_unreachable", "detail", err.Error())
	}
}

// lookup: TMDB search for the request form, with each title's state.
func (h *Handler) lookup(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind != "series" {
		kind = "movie"
	}
	lang := q.Get("language")
	if lang == "" {
		lang, _, _ = strings.Cut(h.metadataLanguage(r.Context(), kind, "en"), "-") // "de-DE" -> "de"
	}
	hits, err := h.req.Lookup(r.Context(), strings.TrimSpace(q.Get("q")), kind, lang)
	if err != nil {
		h.tmdbFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, hits)
}

func (h *Handler) listRequests(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	kind, ids := "", []int64{}
	if !p.IsStaff() {
		kind, ids = "account", []int64{p.ID()}
	}
	h.req.RefreshAvailable(r.Context()) // titles added since: their approved requests are available
	list, err := h.st.ListRequests(r.Context(), r.URL.Query().Get("status"), kind, ids, 500)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) createRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind     string `json:"kind"`
		TMDB     int    `json:"tmdb_id"`
		Language string `json:"language"`
		Note     string `json:"note"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if (in.Kind != "movie" && in.Kind != "series") || in.TMDB <= 0 || len(in.Language) != 2 {
		h.badRequest(w, r, "kind (movie | series), tmdb_id and language (de, en …) are required")
		return
	}
	req, err := h.req.Create(r.Context(), requester(r), in.Kind, in.TMDB, strings.ToLower(in.Language), in.Note)
	if err != nil {
		h.requestFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, req)
}

func (h *Handler) approveRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := id64(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.req.Approve(r.Context(), id, h.guard.PrincipalName(r)); err != nil {
		h.requestFail(w, r, err)
		return
	}
	req, err := h.st.RequestByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, req)
}

func (h *Handler) declineRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := id64(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		Reply string `json:"reply"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.req.Decline(r.Context(), id, strings.TrimSpace(in.Reply), h.guard.PrincipalName(r)); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deleteRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := id64(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	p := adminauth.PrincipalFrom(r.Context())
	req, err := h.st.RequestByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !p.IsStaff() && (req.RequesterKind != "account" || req.RequesterID != p.ID() || req.Status != "pending") {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteRequest(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listReports(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	kind, ids := "", []int64{}
	if !p.IsStaff() {
		kind, ids = "account", []int64{p.ID()}
	}
	list, err := h.st.ListReports(r.Context(), r.URL.Query().Get("status"), kind, ids, 500)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) createReport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TargetKind string `json:"target_kind"`
		TargetID   *int64 `json:"target_id"`
		TargetName string `json:"target_name"`
		Reason     string `json:"reason"`
		Message    string `json:"message"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	rep, err := h.req.Report(r.Context(), requester(r), in.TargetKind, in.TargetID, strings.TrimSpace(in.TargetName), in.Reason, in.Message)
	if err != nil {
		h.requestFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, rep)
}

func (h *Handler) updateReport(w http.ResponseWriter, r *http.Request) {
	id, ok := id64(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		Status  string `json:"status"`
		Reply   string `json:"reply"`
		AllSame bool   `json:"all_same"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	switch in.Status {
	case "open", "in_progress", "resolved", "rejected":
	default:
		h.badRequest(w, r, "status must be open, in_progress, resolved or rejected")
		return
	}
	n, err := h.st.UpdateReport(r.Context(), id, in.Status, strings.TrimSpace(in.Reply), h.guard.PrincipalName(r), in.AllSame)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if n == 0 {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int64{"updated": n})
}

func (h *Handler) inbox(w http.ResponseWriter, r *http.Request) {
	req, rep, err := h.st.OpenCounts(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := map[string]int{"requests": req, "reports": rep}
	if p := principal(r); p != nil && p.IsStaff() { // the library is the operator's: what a scan or TMDB could not match
		if nm, err := h.st.NoMatchCounts(r.Context()); err == nil {
			out["nomatch_movies"], out["nomatch_series"], out["nomatch_files"] = nm.Movies, nm.Series, nm.Files
		}
		// orders waiting (manual payments to confirm, payments in progress): the count beside Customers & Sales › Orders
		if p.Sees("lines") { // the list's filter "Due for renewal"
			if n, err := h.st.LinesDue(r.Context(), 7*24*time.Hour, auth.SuspendedOwner); err == nil {
				out["due"] = n
			}
		}
		if p.Sees("billing") {
			if n, err := h.st.WaitingOrders(r.Context(), nil); err == nil {
				out["orders"] = n
			}
		}
	} else if p != nil && p.Admin != nil { // a reseller: its own sales waiting
		id := p.ID()
		if n, err := h.st.WaitingOrders(r.Context(), &id); err == nil {
			out["orders"] = n
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// id64 reads the {id} path value.
func id64(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}
