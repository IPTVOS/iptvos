package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/backup"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/mainmove"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// Maintenance › Move Main (#147, owner only): moving the panel to another
// server, step by step. The record and the code are package mainmove's, the
// link part (the claim, the load balancers) the stream engine's (streamlink
// move.go).
//
//	GET  /api/admin/move          the move, this panel's part in it, the backup, the load balancers, the managed DNS records
//	POST /api/admin/move          {new_address, passphrase}: prepare (the code, once) and make the move's backup
//	POST /api/admin/move/cancel   drop a prepared move (or the note of an arrived one)
//	POST /api/admin/move/claim    {code}: on the new Main, claim the move from the old one
//	POST /api/admin/move/finish   {panel_url}: on the old Main, mark it moved by hand
//	GET  /api/admin/move/state    {moved, url}: every signed-in user (the banner of a panel that moved)

// MainMover is what the move needs of the stream engine.
type MainMover interface {
	LinkURL() string
	ClaimMove(ctx context.Context, code string) (*streamlink.MoveResult, error)
	MoveFinishByHand(ctx context.Context, panelURL string) (*streamlink.MoveResult, error)
	MoveServers(ctx context.Context, since time.Time) ([]streamlink.MoveServer, error)
	ServersFingerprint(ctx context.Context) (string, error)
}

// SetMainMove plugs in the move of Main; eng is nil while the engine is off.
func (h *Handler) SetMainMove(m *mainmove.Service, eng MainMover) {
	h.move, h.mover = m, eng
}

func (h *Handler) registerMainMove(mux *http.ServeMux) {
	owner := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("owner", f) }
	mux.HandleFunc("GET /api/admin/move", owner(h.moveGet))
	mux.HandleFunc("POST /api/admin/move", owner(h.movePrepare))
	mux.HandleFunc("POST /api/admin/move/cancel", owner(h.moveCancel))
	mux.HandleFunc("POST /api/admin/move/claim", owner(h.moveClaim))
	mux.HandleFunc("POST /api/admin/move/finish", owner(h.moveFinish))
	mux.HandleFunc("GET /api/admin/move/state", h.guard.ProtectAny(h.moveState))
}

func (h *Handler) moveReady(w http.ResponseWriter, r *http.Request) bool {
	if h.move == nil {
		httpx.Error(w, r, h.b, http.StatusServiceUnavailable, "error.move_unavailable")
		return false
	}
	return true
}

// moveView is a move as the page sees it: never the code or its hash.
type moveView struct {
	ID         string     `json:"id"`
	State      string     `json:"state"`
	Created    time.Time  `json:"created_at"`
	Expires    time.Time  `json:"expires_at"`
	NewAddress string     `json:"new_address"`
	SourceURL  string     `json:"source_url"`
	Backup     string     `json:"backup,omitempty"`
	Failures   int        `json:"failures"`
	Voided     bool       `json:"voided"`
	MovedAt    *time.Time `json:"moved_at,omitempty"`
	NewURL     string     `json:"new_url,omitempty"`
	NewPanel   string     `json:"new_panel,omitempty"`
	Told       int        `json:"told"`
	ByHand     bool       `json:"by_hand"`
	ArrivedAt  *time.Time `json:"arrived_at,omitempty"`
}

func viewMove(r *mainmove.Record) *moveView {
	if r == nil {
		return nil
	}
	return &moveView{ID: r.ID, State: r.State, Created: r.Created, Expires: r.Expires, NewAddress: r.NewAddress, SourceURL: r.SourceURL,
		Backup: r.Backup, Failures: r.Failures, Voided: r.Voided, MovedAt: r.MovedAt, NewURL: r.NewURL, NewPanel: r.NewPanel,
		Told: r.Told, ByHand: r.ByHand, ArrivedAt: r.ArrivedAt}
}

func (h *Handler) moveGet(w http.ResponseWriter, r *http.Request) {
	if !h.moveReady(w, r) {
		return
	}
	rec, source, err := h.move.Get(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := map[string]any{"move": viewMove(rec), "source": source, "engine": h.mover != nil, "panel_url": h.cfg.PublicURL,
		"release_token": h.updates != nil && h.updates.ViaHost()}
	if h.mover != nil {
		out["link_url"] = h.mover.LinkURL()
		since := time.Time{}
		if rec != nil && rec.ArrivedAt != nil {
			since = *rec.ArrivedAt
		}
		if list, err := h.mover.MoveServers(r.Context(), since); err == nil {
			out["servers"] = list
		}
	}
	if h.backups != nil {
		v, err := h.backups.Settings(r.Context())
		if err == nil {
			out["has_passphrase"] = v.Passphrase != ""
		}
		out["backup_running"] = h.backups.Running()
		out["backup_dir"] = h.backups.Dir()
		if rec != nil && rec.Backup != "" {
			if files, err := h.backups.List(); err == nil {
				for _, f := range files {
					if f.Name == rec.Backup {
						out["backup_file"] = f
					}
				}
			}
			if last := h.backups.Last(r.Context()); last != nil && last.Name == rec.Backup {
				if !last.OK {
					out["backup_error"] = last.Error
				} else if last.Missing > 0 {
					out["backup_missing"], out["backup_missing_first"] = last.Missing, last.MissingFirst
				}
			}
		}
	}
	h.moveRecords(r.Context(), out)
	httpx.JSON(w, http.StatusOK, out)
}

// moveRecord is a DNS record the panel manages, with the address it has.
type moveRecord struct {
	Host   string `json:"host"`
	Target string `json:"target"`
	Error  string `json:"error,omitempty"`
}

// moveRecords adds the DNS records the panel manages at Cloudflare and the
// address set for Main: both still name the old server after the move, until
// they are changed on the new one.
func (h *Handler) moveRecords(ctx context.Context, out map[string]any) {
	list := []moveRecord{}
	if h.st != nil {
		doms, err := h.st.ListDomains(ctx)
		if err != nil {
			return
		}
		for _, d := range doms {
			if d.DNSManaged {
				list = append(list, moveRecord{Host: d.Host, Target: d.DNSTarget, Error: d.DNSError})
			}
		}
		out["dns_main_ip"], _ = h.st.Setting(ctx, "dns_main_ip", "")
	}
	out["dns_records"] = list
}

func (h *Handler) movePrepare(w http.ResponseWriter, r *http.Request) {
	if !h.moveReady(w, r) || !h.backupsReady(w, r) {
		return
	}
	var in struct {
		NewAddress string `json:"new_address"`
		Passphrase string `json:"passphrase"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	addr, err := mainmove.CleanAddress(in.NewAddress)
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.move_bad_address")
		return
	}
	// the owner must hold the passphrase: without it the backup is useless on the new server
	ok, err := h.backups.CheckPassphrase(r.Context(), in.Passphrase)
	switch {
	case errors.Is(err, backup.ErrNoPassphrase):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.backup_no_passphrase")
		return
	case err != nil:
		h.badRequest(w, r, err.Error())
		return
	case !ok:
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.move_passphrase_wrong")
		return
	}
	if h.backups.Running() {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.backup_running")
		return
	}
	link, fp := "", ""
	if h.mover != nil {
		link = h.mover.LinkURL()
		// the servers as the backup holds them: locked from now on, and a
		// claim is refused should they differ (streamlink move.go)
		if fp, err = h.mover.ServersFingerprint(r.Context()); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	// the record first: the backup carries it to the new server
	code, rec, err := h.move.Prepare(r.Context(), addr, link, fp)
	if errors.Is(err, mainmove.ErrMoved) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.move_moved")
		return
	}
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	name, err := h.backups.StartNamed(r.Context(), false)
	if err != nil {
		_ = h.move.Cancel(context.WithoutCancel(r.Context()))
		if errors.Is(err, backup.ErrBusy) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.backup_running")
			return
		}
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.move.SetBackup(r.Context(), name); err != nil {
		h.fail(w, r, err)
		return
	}
	rec.Backup = name
	h.log.Info("log.move_prepared", "to", addr, "backup", name, "by", h.guard.PrincipalName(r))
	// the code: this answer only, never again
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusCreated, map[string]any{"code": code, "move": viewMove(rec)})
}

func (h *Handler) moveCancel(w http.ResponseWriter, r *http.Request) {
	if !h.moveReady(w, r) {
		return
	}
	switch err := h.move.Cancel(r.Context()); {
	case errors.Is(err, mainmove.ErrMoved):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.move_moved")
	case errors.Is(err, mainmove.ErrNoMove):
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.move_none")
	case err != nil:
		h.fail(w, r, err)
	default:
		h.log.Info("log.move_cancelled", "by", h.guard.PrincipalName(r))
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) moveClaim(w http.ResponseWriter, r *http.Request) {
	if !h.moveReady(w, r) {
		return
	}
	if h.mover == nil {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.move_engine_off")
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(w, r, &in); err != nil || mainmove.NormalizeCode(in.Code) == "" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.move_code_missing")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	res, err := h.mover.ClaimMove(ctx, in.Code)
	switch {
	case errors.Is(err, mainmove.ErrNoMove):
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.move_none")
		return
	case errors.Is(err, mainmove.ErrIsSource):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.move_is_source")
		return
	case err != nil:
		h.log.Warn("log.move_claim_failed", "error", err.Error())
		h.badRequest(w, r, err.Error())
		return
	}
	h.log.Info("log.move_claimed", "told", strconv.Itoa(res.Told), "servers", strconv.Itoa(res.Servers), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) moveFinish(w http.ResponseWriter, r *http.Request) {
	if !h.moveReady(w, r) {
		return
	}
	var in struct {
		PanelURL string `json:"panel_url"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	u, err := url.Parse(in.PanelURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.move_bad_panel_url")
		return
	}
	panel := u.Scheme + "://" + u.Host
	var res *streamlink.MoveResult
	if h.mover != nil {
		res, err = h.mover.MoveFinishByHand(r.Context(), panel)
	} else {
		// no engine: no load balancers to tell
		rec, source, gerr := h.move.Get(r.Context())
		switch {
		case gerr != nil:
			err = gerr
		case rec == nil || !source || rec.State != mainmove.StatePrepared:
			err = mainmove.ErrNoMove
		default:
			_, err = h.move.MarkMoved(r.Context(), rec.ID, "", panel, 0, true)
			res = &streamlink.MoveResult{}
		}
	}
	switch {
	case errors.Is(err, mainmove.ErrNoMove):
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.move_none")
		return
	case errors.Is(err, mainmove.ErrMoved):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.move_moved")
		return
	case err != nil:
		h.badRequest(w, r, err.Error())
		return
	}
	h.log.Info("log.move_finished", "panel", panel, "told", strconv.Itoa(res.Told), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, res)
}

// moveState: has this panel moved, and where to (the banner on every page).
func (h *Handler) moveState(w http.ResponseWriter, r *http.Request) {
	moved, to := false, ""
	if h.move != nil {
		moved, to = h.move.Moved()
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"moved": moved, "url": to})
}
