package admin

import (
	"errors"
	"net/http"
	"os"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/backup"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// The panel's own backups (owner only; Maintenance › Backups): encrypted
// with the owner's passphrase, kept on this server (DATA_DIR/backups), made
// on request or on a schedule, downloaded from here and restored on a new
// server by the installer (--restore). They leave the server only for the
// second place the owner sets (backup/remote.go), encrypted as they are.
//
//	GET    /api/admin/backups                 {settings, backups, running, last, remote, remote_state}
//	PUT    /api/admin/backups/settings        {schedule?, hour?, keep?, passphrase?, check?}
//	POST   /api/admin/backups                 back up now (202; runs in the background)
//	GET    /api/admin/backups/{name}/download the file
//	POST   /api/admin/backups/{name}/check    test that it can be restored (202; runs in the background, backup/check.go)
//	DELETE /api/admin/backups/{name}
//	PUT    /api/admin/backups/remote          backup.Remote: tried, then stored (409 + host_key: accept the server's key first)
//	POST   /api/admin/backups/remote/retry    copy what is missing now
func (h *Handler) registerMaintenance(mux *http.ServeMux) {
	owner := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("owner", f) }
	mux.HandleFunc("GET /api/admin/backups", owner(h.listBackups))
	mux.HandleFunc("PUT /api/admin/backups/settings", owner(h.setBackupSettings))
	mux.HandleFunc("POST /api/admin/backups", owner(h.backupNow))
	mux.HandleFunc("GET /api/admin/backups/{name}/download", owner(h.downloadBackup))
	mux.HandleFunc("POST /api/admin/backups/{name}/check", owner(h.checkBackup))
	mux.HandleFunc("DELETE /api/admin/backups/{name}", owner(h.deleteBackup))
	mux.HandleFunc("PUT /api/admin/backups/remote", owner(h.setBackupRemote))
	mux.HandleFunc("POST /api/admin/backups/remote/retry", owner(h.retryBackupRemote))
}

// SetBackups gives the handler the panel's backup service.
func (h *Handler) SetBackups(b *backup.Service) { h.backups = b }

// backupSettingsView: the settings as the page sees them (never the passphrase).
type backupSettingsView struct {
	Schedule      string `json:"schedule"`
	Hour          int    `json:"hour"`
	Keep          int    `json:"keep"`
	HasPassphrase bool   `json:"has_passphrase"`
	Check         bool   `json:"check"`
}

func viewBackupSettings(v backup.Settings) backupSettingsView {
	return backupSettingsView{Schedule: v.Schedule, Hour: v.Hour, Keep: v.Keep, HasPassphrase: v.Passphrase != "", Check: v.Check}
}

func (h *Handler) backupsReady(w http.ResponseWriter, r *http.Request) bool {
	if h.backups == nil {
		httpx.Error(w, r, h.b, http.StatusServiceUnavailable, "error.backups_unavailable")
		return false
	}
	return true
}

func (h *Handler) listBackups(w http.ResponseWriter, r *http.Request) {
	if !h.backupsReady(w, r) {
		return
	}
	v, err := h.backups.Settings(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	files, err := h.backups.List()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rem, err := h.backups.Remote(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"settings": viewBackupSettings(v), "backups": files, "running": h.backups.Running(),
		"checking": h.backups.Checking(), "last_check": h.backups.LastCheck(r.Context()),
		"last": h.backups.Last(r.Context()), "dir": h.backups.Dir(),
		"remote": viewBackupRemote(rem), "remote_state": h.backups.RemoteState(r.Context()), "remote_running": h.backups.RemoteRunning(),
	})
}

func (h *Handler) setBackupSettings(w http.ResponseWriter, r *http.Request) {
	if !h.backupsReady(w, r) {
		return
	}
	var in backup.Update
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	v, err := h.backups.SetSettings(r.Context(), in)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	h.log.Info("log.backup_settings", "schedule", v.Schedule, "keep", strconv.Itoa(v.Keep), "passphrase", strconv.FormatBool(in.Passphrase != nil), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": viewBackupSettings(v)})
}

func (h *Handler) backupNow(w http.ResponseWriter, r *http.Request) {
	if !h.backupsReady(w, r) {
		return
	}
	switch err := h.backups.Start(r.Context(), false); {
	case errors.Is(err, backup.ErrBusy):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.backup_running")
	case errors.Is(err, backup.ErrNoPassphrase):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.backup_no_passphrase")
	case err != nil:
		h.badRequest(w, r, err.Error())
	default:
		h.log.Info("log.backup_started", "by", h.guard.PrincipalName(r))
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h *Handler) checkBackup(w http.ResponseWriter, r *http.Request) {
	if !h.backupsReady(w, r) {
		return
	}
	name := r.PathValue("name")
	switch err := h.backups.StartCheck(r.Context(), name, false); {
	case errors.Is(err, backup.ErrBusy):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.backup_running")
	case errors.Is(err, backup.ErrNoPassphrase):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.backup_no_passphrase")
	case errors.Is(err, os.ErrNotExist):
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
	case err != nil:
		h.badRequest(w, r, err.Error())
	default:
		h.log.Info("log.backup_check_started", "name", name, "by", h.guard.PrincipalName(r))
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h *Handler) downloadBackup(w http.ResponseWriter, r *http.Request) {
	if !h.backupsReady(w, r) {
		return
	}
	name := r.PathValue("name")
	f, err := h.backups.Open(name)
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.backup_downloaded", "name", name, "by", h.guard.PrincipalName(r))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

func (h *Handler) deleteBackup(w http.ResponseWriter, r *http.Request) {
	if !h.backupsReady(w, r) {
		return
	}
	name := r.PathValue("name")
	if err := h.backups.Delete(name); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
			return
		}
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.backup_deleted", "name", name, "by", h.guard.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}

// backupRemoteView: the second place as the page sees it (never the secret).
type backupRemoteView struct {
	backup.Remote
	HasSecret bool `json:"has_secret"`
}

func viewBackupRemote(v backup.Remote) backupRemoteView {
	has := v.Secret != ""
	v.Secret = ""
	return backupRemoteView{Remote: v, HasSecret: has}
}

func (h *Handler) setBackupRemote(w http.ResponseWriter, r *http.Request) {
	if !h.backupsReady(w, r) {
		return
	}
	var in backup.Remote
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	v, err := h.backups.SetRemote(r.Context(), in)
	var hk *backup.HostKeyError
	switch {
	case errors.As(err, &hk): // the page shows the fingerprint and sends the key back when the owner accepts it
		httpx.JSON(w, http.StatusConflict, map[string]any{"error": map[string]any{"code": "error.backup_host_key",
			"message":  h.b.T(i18n.LangFrom(r.Context()), "error.backup_host_key"),
			"host_key": hk.Key, "fingerprint": hk.Fingerprint, "changed": hk.Was != ""}})
		return
	case errors.Is(err, backup.ErrSecretNeeded):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.backup_secret_needed")
		return
	case err != nil:
		h.badRequest(w, r, err.Error())
		return
	}
	h.log.Info("log.backup_remote_set", "kind", v.Kind, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"remote": viewBackupRemote(v)})
}

func (h *Handler) retryBackupRemote(w http.ResponseWriter, r *http.Request) {
	if !h.backupsReady(w, r) {
		return
	}
	h.backups.RetryRemote()
	w.WriteHeader(http.StatusAccepted)
}
