// Package modules is the seam between the open panel and the paid modules
// (K-111, K-231; docs/modules.md).
//
// The open tree holds no module code. A paid module lives in the private
// modules repository. Its build lays the module folders over
// this tree at the same commit (panel/modules/<key>/ for Go,
// panel/ui/src/modules/<key>/ for the admin pages) and adds one file,
// panel/cmd/iptv-core/modules_overlay.go, whose blank imports make each module
// call Register from its init. That build is the second package,
// iptvos-panel-modules-<version>-linux-<arch>.tar.gz, signed with the same
// release key; IPTV OS hands it to linked panels with a module that needs it.
//
// Without the overlay nothing registers and Built is empty: the panel is the
// open edition. With it, a module still runs only while the panel's signed
// entitlement lists it (internal/hqlink): every request to its routes is
// checked, and a module's own background work asks Host.Entitled before each
// run.
package modules

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Edition names: the open package and the package with modules.
const (
	EditionOpen    = "open"
	EditionModules = "modules"
)

// Module is one paid module of the modules build.
type Module struct {
	// Key is the entitlement key the module runs under (the HQ catalogue's module_key).
	Key string
	// Title: the module's name in English (the menu label comes from its UI part).
	Title string
	// Routes mounts the module's admin API on mux. Patterns are below
	// /api/admin/m/<key> (e.g. "GET /hello" → GET /api/admin/m/<key>/hello).
	// The panel checks the sign-in first – a team member (role viewer) for
	// GET and HEAD, an admin for every other method – and then the
	// entitlement; a route that needs more wraps itself in h.Protect("owner", …).
	Routes func(h Host, mux *http.ServeMux)
	// Start runs the module's background work once at start (optional). It
	// must check h.Entitled itself before each run.
	Start func(h Host)

	// Public mounts routes without a sign-in below /api/m/<key>/ (optional):
	// for clients that are not team members, e.g. a module's own app. The
	// panel checks only the entitlement (403 module_not_entitled); the module
	// authenticates every request itself.
	Public func(h Host, mux *http.ServeMux)
	// Accounts: the admin routes are open to every signed-in account of the
	// panel – resellers too – instead of team members only (GET for every
	// role, other methods for every role but viewer). The module then decides
	// itself what an account may see and do (adminauth.PrincipalFrom, the
	// reseller tree).
	Accounts bool
	// Migrations: the module's own SQL migrations (optional), run after the
	// panel's at start. File names start with "<key>_" (e.g. apps_0001_x.sql)
	// so they never collide with the panel's; they are recorded in the same
	// schema_migrations table and run once each, in name order.
	Migrations fs.FS
	// Locales: the module's own texts (optional), one <lang>.json for every
	// language of the panel; every key starts with "m.<key>.". The panel
	// merges them at start; the UI gets them with the panel's own (/api/i18n),
	// e-mails and notifications use them like any key.
	Locales fs.FS
}

// Host is what the open panel gives a module.
type Host struct {
	// Entitled: whether the module key runs now (the signed entitlement, hqlink.Module).
	Entitled func(key string) bool
	// Protect: the admin sign-in check for a role (owner, admin, viewer …), as the panel's own routes use it.
	Protect func(role string, next http.HandlerFunc) http.HandlerFunc
	// ProtectAny: the sign-in check for every account of the panel, resellers
	// included (a viewer cannot write) – Module.Accounts uses it.
	ProtectAny func(next http.HandlerFunc) http.HandlerFunc
	// DataDir: the panel's data directory; a module keeps its files in DataDir/modules/<key>/.
	DataDir string
	// Services: the panel's running services a module works with (the store,
	// the configuration, the IPTV OS link …). Filled by the panel; the field
	// set is in services.go.
	Services
}

var (
	mu       sync.Mutex
	registry = map[string]Module{}
	keyRe    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
)

// Register adds a module (from its package's init). A bad or a second key panics: the build is wrong.
func Register(m Module) {
	mu.Lock()
	defer mu.Unlock()
	if !keyRe.MatchString(m.Key) {
		panic("modules: bad key " + m.Key)
	}
	if _, dup := registry[m.Key]; dup {
		panic("modules: registered twice: " + m.Key)
	}
	registry[m.Key] = m
}

// Built: the modules of this build, by key (none in the open edition).
func Built() []Module {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Module, 0, len(registry))
	for _, m := range registry {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Keys: the keys of Built.
func Keys() []string {
	out := []string{}
	for _, m := range Built() {
		out = append(out, m.Key)
	}
	return out
}

// Edition: "modules" when this build has modules, else "open".
func Edition() string {
	if len(Built()) > 0 {
		return EditionModules
	}
	return EditionOpen
}

// Prefix is where a module's admin API lives: /api/admin/m/<key>/.
func Prefix(key string) string { return "/api/admin/m/" + key + "/" }

// Mount registers every built module's routes on mux behind the sign-in and
// the entitlement check, and starts its background work. A request to a
// module that is built but not entitled gets 403 {"error":{"code":"module_not_entitled"}}.
// Without Host.Protect nothing is mounted (never a module route without a sign-in).
func Mount(mux *http.ServeMux, h Host) {
	if h.Protect == nil || h.Entitled == nil {
		return
	}
	for _, m := range Built() {
		if m.Routes != nil && (!m.Accounts || h.ProtectAny != nil) { // never a module route without a sign-in
			sub := http.NewServeMux()
			m.Routes(h, sub)
			prefix := Prefix(m.Key)
			// signed in first, then entitled: who is not signed in learns nothing about the modules
			inner := gate(m.Key, h, http.StripPrefix(strings.TrimSuffix(prefix, "/"), sub)).ServeHTTP
			read, write := h.Protect("viewer", inner), h.Protect("admin", inner)
			if m.Accounts { // every signed-in account; the module scopes itself
				read, write = h.ProtectAny(inner), h.ProtectAny(inner)
			}
			mux.HandleFunc(prefix, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet || r.Method == http.MethodHead {
					read(w, r)
				} else {
					write(w, r)
				}
			})
		}
		if m.Start != nil {
			go m.Start(h)
		}
	}
}

// MountPublic registers every built module's public routes on mux below
// /api/m/<key>/, behind the entitlement check only.
func MountPublic(mux *http.ServeMux, h Host) {
	if h.Entitled == nil {
		return
	}
	for _, m := range Built() {
		if m.Public == nil {
			continue
		}
		sub := http.NewServeMux()
		m.Public(h, sub)
		prefix := PublicPrefix(m.Key)
		mux.Handle(prefix, gate(m.Key, h, http.StripPrefix(strings.TrimSuffix(prefix, "/"), sub)))
	}
}

// PublicPrefix is where a module's public routes live: /api/m/<key>/.
func PublicPrefix(key string) string { return "/api/m/" + key + "/" }

// Migrator runs one set of migrations (db.MigrateFS bound to the pool).
type Migrator func(ctx context.Context, fsys fs.FS) (int, error)

// Migrate runs every built module's migrations (after the panel's own). A
// file whose name does not start with "<key>_" stops the start: it could
// collide with a migration of the panel.
func Migrate(ctx context.Context, run Migrator) (int, error) {
	total := 0
	for _, m := range Built() {
		if m.Migrations == nil {
			continue
		}
		files, err := fs.ReadDir(m.Migrations, ".")
		if err != nil {
			return total, err
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasPrefix(f.Name(), m.Key+"_") || !strings.HasSuffix(f.Name(), ".sql") {
				return total, fmt.Errorf("modules: migration %s of %s is not %s_….sql", f.Name(), m.Key, m.Key)
			}
		}
		n, err := run(ctx, m.Migrations)
		total += n
		if err != nil {
			return total, fmt.Errorf("modules: migrations of %s: %w", m.Key, err)
		}
	}
	return total, nil
}

// Localizer merges one module's texts (i18n.Bundle.AddModule).
type Localizer interface {
	AddModule(key string, fsys fs.FS) error
}

// AddLocales merges every built module's texts into the panel's.
func AddLocales(b Localizer) error {
	for _, m := range Built() {
		if m.Locales == nil {
			continue
		}
		if err := b.AddModule(m.Key, m.Locales); err != nil {
			return err
		}
	}
	return nil
}

func gate(key string, h Host, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.Entitled(key) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"module_not_entitled","message":"this module is not active on this panel"}}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
