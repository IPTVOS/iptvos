package admin

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A bulk start (Start, Restart of stopped channels, switching to always on)
// runs in the background; the panel follows it to say how many channels came
// up and why the others did not:
//
//	GET /api/admin/start-passes/{id}   {total, done, ok, failed: [StartAttempt], until}
func (h *Handler) registerStartPasses(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/start-passes/{id}", h.protect(h.getStartPass))
}

// startPass is one bulk start: Total channels, Done of them over, OK of
// those running; it is over by Until at the latest.
type startPass struct {
	ID     string               `json:"id"`
	Total  int                  `json:"total"`
	Done   int                  `json:"done"`
	OK     int                  `json:"ok"`
	Failed []store.StartAttempt `json:"failed"`
	Until  time.Time            `json:"until"`
	mu     sync.Mutex
}

// passKeep: how long a pass can be asked for after it is over.
const passKeep = 30 * time.Minute

type startPasses struct {
	mu   sync.Mutex
	list map[string]*startPass
}

// newPass starts following total channels until until.
func (p *startPasses) newPass(total int, until time.Time) *startPass {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	s := &startPass{ID: hex.EncodeToString(b), Total: total, Failed: []store.StartAttempt{}, Until: until}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.list == nil {
		p.list = map[string]*startPass{}
	}
	for id, x := range p.list {
		if time.Since(x.Until) > passKeep {
			delete(p.list, id)
		}
	}
	p.list[s.ID] = s
	return s
}

// passRef names a pass in a bulk result (its counts are read under its lock).
type passRef struct {
	ID    string    `json:"id"`
	Total int       `json:"total"`
	Until time.Time `json:"until"`
}

func (s *startPass) ref() *passRef {
	if s == nil {
		return nil
	}
	return &passRef{ID: s.ID, Total: s.Total, Until: s.Until}
}

func (p *startPasses) get(id string) *startPass {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.list[id]
}

// add counts one channel as over: a, or nil when it was not started (not
// always on any more, disabled …).
func (s *startPass) add(a *store.StartAttempt) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Done++
	switch {
	case a == nil:
	case a.OK:
		s.OK++
	default:
		s.Failed = append(s.Failed, *a)
	}
}

func (h *Handler) getStartPass(w http.ResponseWriter, r *http.Request) {
	s := h.passes.get(r.PathValue("id"))
	if s == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	httpx.JSON(w, http.StatusOK, map[string]any{"id": s.ID, "total": s.Total, "done": s.Done, "ok": s.OK, "failed": s.Failed, "until": s.Until})
}
