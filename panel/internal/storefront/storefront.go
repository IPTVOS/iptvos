// Package storefront finds the storefront a request belongs to. A panel
// runs several branded shops (storefronts), each on its own domains; the
// host of a request picks one, every other host gets the default storefront
// – the shop of before. The shop API, the checkout and the rendered pages
// read it from the request context.
package storefront

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type ctxKey struct{}

// With puts the storefront of a request into its context.
func With(ctx context.Context, f *store.Storefront) context.Context {
	return context.WithValue(ctx, ctxKey{}, f)
}

// From returns the storefront of a request (nil outside of requests, and
// before the panel has one: the callers then behave as before storefronts).
func From(ctx context.Context) *store.Storefront {
	f, _ := ctx.Value(ctxKey{}).(*store.Storefront)
	return f
}

// ID is the id of the request's storefront (nil without one).
func ID(ctx context.Context) *int64 {
	if f := From(ctx); f != nil {
		return &f.ID
	}
	return nil
}

const ttl = 15 * time.Second

// Resolver maps hosts to storefronts, cached for a few seconds (and dropped
// at once when a storefront or domain changes on this node).
type Resolver struct {
	st *store.Store

	mu     sync.RWMutex
	loaded time.Time
	byHost map[string]int64
	byID   map[int64]*store.Storefront
	def    *store.Storefront
}

func NewResolver(st *store.Store) *Resolver { return &Resolver{st: st} }

// Invalidate drops the cache (after a storefront or its domains changed).
func (r *Resolver) Invalidate() {
	r.mu.Lock()
	r.loaded = time.Time{}
	r.mu.Unlock()
}

func (r *Resolver) load(ctx context.Context) {
	r.mu.RLock()
	fresh := time.Since(r.loaded) < ttl
	r.mu.RUnlock()
	if fresh {
		return
	}
	list, err := r.st.ListStorefronts(ctx, store.StorefrontFilter{})
	if err != nil {
		return // keep what we have
	}
	hosts, err := r.st.StorefrontHosts(ctx)
	if err != nil {
		return
	}
	byID := make(map[int64]*store.Storefront, len(list))
	var def *store.Storefront
	for i := range list {
		f := &list[i]
		byID[f.ID] = f
		if f.IsDefault {
			def = f
		}
	}
	byHost := make(map[string]int64, len(hosts))
	for _, h := range hosts {
		byHost[strings.ToLower(h.Host)] = h.StorefrontID
	}
	r.mu.Lock()
	r.byHost, r.byID, r.def, r.loaded = byHost, byID, def, time.Now()
	r.mu.Unlock()
}

// HostOf is the host of a request without its port, lower case.
func HostOf(req *http.Request) string {
	h := req.Host
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// ForHost returns the storefront of a host and whether the host is one of
// its own domains (false: the default storefront, for any other host).
func (r *Resolver) ForHost(ctx context.Context, host string) (f *store.Storefront, own bool) {
	r.load(ctx)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if id, ok := r.byHost[strings.ToLower(host)]; ok {
		if f := r.byID[id]; f != nil {
			return f, true
		}
	}
	return r.def, false
}

// ByID returns a storefront from the cache (nil when unknown).
func (r *Resolver) ByID(ctx context.Context, id int64) *store.Storefront {
	r.load(ctx)
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byID[id]
}

// Default returns the default storefront (nil before the panel has one).
func (r *Resolver) Default(ctx context.Context) *store.Storefront {
	r.load(ctx)
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.def
}

// OfOwner returns the published storefronts of an account (nil = the
// operator's), the default one first.
func (r *Resolver) OfOwner(ctx context.Context, owner *int64) []*store.Storefront {
	r.load(ctx)
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*store.Storefront
	for _, f := range r.byID {
		if f.Status != "published" || (owner == nil) != (f.OwnerID == nil) || (owner != nil && *owner != *f.OwnerID) {
			continue
		}
		if f.IsDefault {
			out = append([]*store.Storefront{f}, out...)
		} else {
			out = append(out, f)
		}
	}
	// stable order: by id after the default
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && !out[j-1].IsDefault && out[j-1].ID > out[j].ID; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}

// Middleware puts the storefront of the request's host into its context.
func (r *Resolver) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if f, _ := r.ForHost(req.Context(), HostOf(req)); f != nil {
			req = req.WithContext(With(req.Context(), f))
		}
		next.ServeHTTP(w, req)
	})
}

// Open reports whether the storefront takes visitors: published (the
// default storefront always is).
func Open(f *store.Storefront) bool { return f != nil && f.Status == "published" }
