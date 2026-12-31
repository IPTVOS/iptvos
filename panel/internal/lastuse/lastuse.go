// Package lastuse remembers how the last use of an external service (e-mail,
// TMDB, Cloudflare, proxycheck.io) went, for Settings › Integrations. It
// survives a restart (settings table), without a write per use.
package lastuse

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// The services.
const (
	Mail       = "mail"
	TMDB       = "tmdb"
	Cloudflare = "cloudflare"
	Proxycheck = "proxycheck"
)

// Use is the last use of a service.
type Use struct {
	OKAt    *time.Time `json:"ok_at,omitempty"` // it worked last (to about ten minutes)
	ErrorAt *time.Time `json:"error_at,omitempty"`
	Error   string     `json:"error,omitempty"`   // "" = the last use worked
	Problem string     `json:"problem,omitempty"` // what is missing, a key the page has a text for
}

// Store keeps them (store.Store).
type Store interface {
	Setting(ctx context.Context, key, def string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// writeEvery: a use like the one before is written down this often.
const writeEvery = 10 * time.Minute

type Tracker struct {
	st  Store
	now func() time.Time

	mu    sync.Mutex
	uses  map[string]*Use
	wrote map[string]time.Time
}

func New(st Store) *Tracker {
	return &Tracker{st: st, now: time.Now, uses: map[string]*Use{}, wrote: map[string]time.Time{}}
}

func key(service string) string { return "last_use_" + service }

// get is the service's last use (t.mu held).
func (t *Tracker) get(ctx context.Context, service string) *Use {
	if u := t.uses[service]; u != nil {
		return u
	}
	u := &Use{}
	raw, err := t.st.Setting(ctx, key(service), "")
	if err != nil {
		return u // asked again next time
	}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), u)
	}
	t.uses[service] = u
	return u
}

// Last returns the service's last use.
func (t *Tracker) Last(ctx context.Context, service string) Use {
	if t == nil {
		return Use{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return *t.get(ctx, service)
}

// Note keeps how a use went; a use the caller gave up says nothing.
func (t *Tracker) Note(service string, err error, problem string) {
	if t == nil || errors.Is(err, context.Canceled) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	t.mu.Lock()
	defer t.mu.Unlock()
	u, now := *t.get(ctx, service), t.now().UTC()
	before := u
	if err == nil {
		u.OKAt, u.Error, u.Problem = &now, "", ""
	} else {
		u.ErrorAt, u.Error, u.Problem = &now, clip(err.Error()), problem
	}
	t.uses[service] = &u
	if u.Error == before.Error && u.Problem == before.Problem && now.Sub(t.wrote[service]) < writeEvery {
		return
	}
	t.wrote[service] = now
	b, _ := json.Marshal(u)
	_ = t.st.SetSetting(ctx, key(service), string(b))
}

// Forget drops what is known: the service was set up anew.
func (t *Tracker) Forget(ctx context.Context, service string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.uses[service] = &Use{}
	delete(t.wrote, service)
	_ = t.st.SetSetting(ctx, key(service), "")
}

func clip(s string) string {
	if r := []rune(s); len(r) > 300 {
		return string(r[:299]) + "…"
	}
	return s
}
