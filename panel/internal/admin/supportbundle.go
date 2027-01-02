package admin

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/supportbundle"
)

// The support bundle (Settings › Maintenance › Support bundle), the owner only:
//
//	POST /api/admin/support-bundle                  makes one and returns every file of it to look at
//	GET  /api/admin/support-bundle/{id}/download    that very bundle as a zip
//
// Making one is a change the audit log records by itself; the download is
// recorded here. The panel sends the file nowhere.
func (h *Handler) registerSupportBundle(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/support-bundle", h.guard.Protect("owner", h.makeBundle))
	mux.HandleFunc("GET /api/admin/support-bundle/{id}/download", h.guard.Protect("owner", h.downloadBundle))
}

const (
	bundleKeeps    = 15 * time.Minute // how long a bundle that was looked at can be downloaded
	bundleLogLines = 500
	bundleEvents   = 500
)

// madeBundle is the bundle last made: what was shown is what is downloaded.
type madeBundle struct {
	mu  sync.Mutex
	id  string
	zip []byte
	at  time.Time
}

// supportServers is what the bundle needs of the stream engine.
type supportServers interface {
	SupportServers(ctx context.Context) ([]streamlink.ServerView, error)
}

func (h *Handler) bundleSource() supportbundle.Source {
	key := sha256.Sum256([]byte("support-bundle|" + h.cfg.SecretKey))
	src := supportbundle.Source{Pool: h.st.Pool(), Key: key[:], Version: h.cfg.Version}
	if h.secretBox != nil {
		src.Box = h.secretBox
	}
	if e, ok := h.engine2.(supportServers); ok {
		src.Servers = func(ctx context.Context) (any, error) { return e.SupportServers(ctx) }
	}
	src.Events = func(ctx context.Context) (any, error) {
		return h.st.StreamEvents(ctx, store.StreamEventFilter{}, bundleEvents)
	}
	if h.logRing != nil {
		src.PanelLog = func() []supportbundle.LogLine {
			lines, _ := h.logLines(context.Background(), "panel", "", "")
			return bundleLines(lines)
		}
	}
	if e, ok := h.engine2.(LogEngine); ok {
		src.ServerLogs = func(ctx context.Context) map[string][]supportbundle.LogLine {
			out := map[string][]supportbundle.LogLine{}
			var wg sync.WaitGroup
			var mu sync.Mutex
			for _, s := range e.LogServers() {
				if !s.Connected || !s.Logs {
					continue
				}
				wg.Add(1)
				go func() { // every server at once: one that does not answer costs its own wait only
					defer wg.Done()
					lines, err := h.logLines(ctx, strconv.FormatUint(uint64(s.ID), 10), "", "")
					if err != nil {
						return
					}
					mu.Lock()
					out[s.Name] = bundleLines(lines)
					mu.Unlock()
				}()
			}
			wg.Wait()
			return out
		}
	}
	return src
}

func bundleLines(lines []logLineView) []supportbundle.LogLine {
	if len(lines) > bundleLogLines {
		lines = lines[len(lines)-bundleLogLines:]
	}
	out := make([]supportbundle.LogLine, len(lines))
	for i, l := range lines {
		out[i] = supportbundle.LogLine{At: l.At, Level: l.Level, Text: l.Text}
	}
	return out
}

func (h *Handler) makeBundle(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	src := h.bundleSource()
	src.Now = now
	files, san, err := supportbundle.Build(r.Context(), src)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	zip, err := supportbundle.Zip(files, now)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	b := &h.bundle
	b.mu.Lock()
	b.id, b.zip, b.at = secure.RandomToken(16), zip, now
	id := b.id
	b.mu.Unlock()
	httpx.JSON(w, http.StatusOK, map[string]any{"id": id, "files": files, "bytes": len(zip), "made_at": now, "replaced_values": san.Known,
		"keeps_minutes": int(bundleKeeps / time.Minute)})
}

func (h *Handler) downloadBundle(w http.ResponseWriter, r *http.Request) {
	b := &h.bundle
	b.mu.Lock()
	ok := b.id != "" && secure.Equal(b.id, r.PathValue("id")) && time.Since(b.at) < bundleKeeps
	zip, at := b.zip, b.at
	b.mu.Unlock()
	if !ok {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	name := "iptvos-support-" + at.UTC().Format("20060102-150405") + ".zip"
	h.guard.Audit(r, store.AuditEntry{Action: "support_bundle.download", TargetType: "support_bundle", TargetName: name, Status: http.StatusOK})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(zip)
}
