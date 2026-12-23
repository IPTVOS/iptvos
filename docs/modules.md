# Paid modules: the seam and the package with modules

Paid code (Apps, the own VPN server; plan 22 WP3, K-111, K-231) is not part of this repository. It lives in the
private modules repository and reaches a panel as a **second package of the same release**,
built from the same commit with the modules laid over it and signed with the same release key. A panel built from
source has no module code and cannot get any; a module runs only in our signed package and only while IPTV OS's
signed entitlement lists it (`panel/internal/hqlink`, WP2).

Modules whose code is in the open core (the EPG client, K-232) do not need this: they check the entitlement and
run in the open package.

## How a module plugs in

The open tree has the seam, never a module:

| Part | Open tree (this repository) | Modules build (laid over it) |
|---|---|---|
| Go | `panel/internal/modules`: `Register`, `Built`, `Edition`, `Mount` | `panel/modules/<key>/` – a package whose `init` calls `modules.Register` |
| Wiring | nothing | `panel/cmd/iptv-core/modules_overlay.go` – blank imports of the module packages |
| Admin API | `panel/internal/admin/modules.go` mounts every built module below `/api/admin/m/<key>/` | the module's `Routes` |
| Admin UI | `panel/ui/src/lib/modules.tsx` finds `../modules/*/index.tsx` with `import.meta.glob`; the menu section *Modules* and the routes come from there | `panel/ui/src/modules/<key>/index.tsx` (default export: a `PanelModule`) |

No open file is replaced: the overlay only adds files at these three places. `panel/.gitignore` keeps them out of
the open tree, and `panel/scripts/check-open-tree.sh` (a step of `scripts/ci-panel.sh`) fails when a tracked file
lies there, a Go file imports `…/panel/modules/…`, a UI file imports a module folder, or the build refers to the
modules repository. It looks at tracked files only, so the modules repository runs the same CI on the tree with its
overlay.

### What the panel enforces

- **Every request** to `/api/admin/m/<key>/…` needs a signed-in team member (role viewer for GET and HEAD, admin for
  every other method; a route that needs the owner wraps itself in `Host.Protect`) and then the entitlement: `hqlink.Module(key)` must list the module now, else
  `403 module_not_entitled`. When the document runs out (14 days without IPTV OS, K-112) or the module ends, the
  next request is refused – no restart needed.
- **Background work** (`Module.Start`) gets `Host.Entitled` and must ask it before each run.
- `GET /api/admin/modules` lists the built modules and whether each runs now; the UI's `ModuleGate` shows *This
  module is not active* instead of a module page that is not entitled. A module's data stays (K-112: 30 days at
  IPTV OS's side; the panel deletes nothing).

### A module in Go

```go
package hello // panel/modules/hello, added by the modules build

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/modules"
)

func init() {
	modules.Register(modules.Module{Key: "hello", Title: "Hello",
		Routes: func(h modules.Host, mux *http.ServeMux) {
			mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) { … })
		}})
}
```

Keys are the HQ catalogue's `module_key` (`^[a-z][a-z0-9-]{1,30}$`). A module may import any package of
`panel/internal` (it is built inside the `panel` module).

### More seams (WP6, the first real module)

All optional fields of `modules.Module`; a module that does not set them behaves as above.

| Field | What the panel does |
|---|---|
| `Public` | mounts the module's routes **without a sign-in** below `/api/m/<key>/` (its own clients, e.g. a branded app). Only the entitlement is checked (`403 module_not_entitled`); the module authenticates every request itself. |
| `Accounts` | the admin routes take every signed-in account – **resellers too** – with `ProtectAny` (a viewer cannot write) instead of team members only; the module decides what each account may see (`adminauth.PrincipalFrom`, the reseller tree). In the UI a route with `accounts: true` is not wrapped in `StaffOnly`, and `PanelModule.resellerNav` adds entries to the reseller menu. `GET /api/admin/modules` answers every signed-in account. |
| `Migrations` | an `fs.FS` of SQL files named `<key>_….sql`, run after the panel's own migrations at start (same runner, same `schema_migrations` table). Another name stops the start. |
| `Locales` | an `fs.FS` with one `<lang>.json` per language of the panel (de, en, es, fr, tr); every key starts with `m.<key>.`. Merged into the panel's texts at start; `/api/i18n` serves `m.*`, so the UI's `t('m.<key>.…')`, e-mails and notifications use them. `scripts/check-i18n.mjs` checks `panel/modules/*/locales` like the panel's files when the overlay is there. |

`modules.Host` also carries `Services`: the store (`Store.Pool()` for the module's own tables), the cache, the
configuration, the i18n bundle and logger, the lines' sign-in (`Auth`), `MailAccount` (mail a reseller in its
language), `Quota(key)` (the module's quotas in the signed entitlement), `PanelID()`, `Content` and `HQ`:

- **`HQ(ctx, key, path, body, out)`** = `hqlink.Service.ModuleCall`: `POST <HQ>/api/panel/v1/m/<key>/<path>` with the
  panel's link token, JSON both ways. Nothing is sent while the panel is not linked or its entitlement does not list
  the module (`ErrModuleOff`); a refusal comes back as `*hqlink.ModuleError{Status, Code}`; a 401 unlinks the panel
  as the daily report does.
- **A line's content:** `Content` (`modules.LineContent`, implemented by the player API, `internal/xtream/content.go`)
  serves a module's own app what every other player gets for a line the module has signed in itself
  (`Auth.Authenticate`, `CheckClient`): `LineCatalog` (live channels with `archive_days` and `has_epg`, films of VOD
  streams and the library, series; the player API's shapes, no play links), `LineVODInfo` / `LineSeriesInfo`
  (`get_vod_info` / `get_series_info`), `LineAdultUnlock` (the adult PIN of a line in mode `pin`, for the app's
  parental lock), `LinePlayURL` (a sealed `/play/` link of kind live, vod or series; refused for
  what the line does not see), the guide (`LineLiveStreams`, `LiveChannels`, `GuideProgrammes`, `ArchiveSince`) and
  `CatchupURL`, a sealed link to a range of a channel's archive (play token kind 5, `secure.PlayCatchup`; MPEG-TS, at
  most a day, the archive window and the channel's recording checked again when it is opened). `GuideProgrammes` and
  `LiveChannels` are the panel's own data: the module limits what its app may ask and never hands `LiveChannels`
  (source addresses) to an app. Links carry no credentials and die with the line's
  password like every `/play/` link.
- **Credits:** `Store.BookFees(ctx, []store.Fee, then)` books a module's charges – from an account to the account
  above it, or to the operator (consumption) – all or none in one transaction, and runs `then` in the same
  transaction for the module's own write. Reasons start with `module_` (the payee's row: `<reason>_in`).
  Amounts are `credit.Amount` (`panel/internal/credit`): tenths of a credit in an int64 (25 = 2.5 credits), as are
  `Admin.Credits` and every other credit field of the store since migration 0216; a module's own credit columns
  follow the same unit.

## The package with modules

| | Open package | Package with modules |
|---|---|---|
| File | `iptvos-panel-<v>-linux-<arch>.tar.gz` | `iptvos-panel-modules-<v>-linux-<arch>.tar.gz` |
| Folder, `EDITION` | `iptvos-panel-<v>/`, `open` | `iptvos-panel-modules-<v>/`, `modules` |
| Built by | `panel/scripts/check-package.sh` | the same, `IPTVOS_PACKAGE_EDITION=modules`, on the tree with the overlay |
| Signed | `SHA256SUMS` + `.sig`, release key | its own `SHA256SUMS` + `.sig`, **the same release key** |
| Where | GitHub release (public) | IPTV OS only (`IPTVOS_MODULE_PACKAGES_DIR/<v>/`), handed to entitled panels |

The module version is the panel version: the modules repository pins the iptv-os commit it is built and tested with
(`iptv-os.ref`), and `scripts/release.sh <v> --modules <modules-directory>` refuses a pin that is not the
release commit. It builds both packages from clean clones in the CI container, signs both `SHA256SUMS`, and writes
the package with modules to `dist/<v>/modules/v<v>/` – never below `download/`, never published. The owner copies
those three files to IPTV OS (`IPTVOS_MODULE_PACKAGES_DIR/<v>/` on the vendor host).

### How a panel gets it (IPTV OS side, `IPTVOS/iptvos`)

Behind `IPTVOS_PANEL_LINKS` like the rest of the linking, with the panel's link token:

- `POST /api/panel/v1/package` `{version, arch}` → `{name, sha256sums, sha256sums_sig, size}`, only when the
  panel's entitlement holds a **paid** module (never a trial: the code would stay with the panel) whose product is
  marked *ships in the package with modules* (`services.module_package`), else `403 not_entitled`; `404
  no_package` when IPTV OS has no such version. Every handed-out file is in IPTV OS's audit log.
- `POST /api/panel/v1/package/file` `{version, arch}` → the package itself, after the same check.

The entitlement document marks those modules with `"pkg": true`; the panel shows them as `package` in its status.

### Switching

- **Maintenance › Updates** shows the running package. When a module that needs the package with modules runs and
  the open package is installed, it offers **Switch to the package with modules**; when the package with modules
  runs and no module needs it any more, **Switch back to the open package**. Either queues a host job
  (`edition=modules|open`, the running version).
- **`iptvos update --modules` / `--open`** do the same on the server. A plain `iptvos update` keeps the running
  package – and installs the open one once no module needs the package with modules (the plan's "the package does
  not change when a module ends" holds until the next update or switch; the module itself stops at once).
- The host gets the package with modules through the panel: `iptv-core module-package fetch` runs as the panel's
  user with the panel's settings (`systemd-run`), asks IPTV OS with the link token, and checks the signature; the
  host reads the files as that user, checks the signature again with `/opt/iptvos/release-signing.pub`, checks
  that the file name, `EDITION` and `VERSION` say the same package, and installs it like any update (database
  dump, own host command, health check, switch back when unhealthy). The data stays in both directions.
- Never older: the version rules of `iptvos update` stay (the same version may be installed as the other package).
  Releases are kept as `releases/<v>` (open) and `releases/<v>+modules` (`+` is no part of a version).
- When IPTV OS says the panel's modules do not need the package any more (a module ended before the panel's
  document says), a plain update goes on with the open package; an explicit `--modules` stops. When IPTV OS has
  no package with modules of the new version yet, the update stops and the panel keeps running: **the owner puts
  the package with modules on IPTV OS before the channel moves to that version.**
- The helper runs sandboxed like the panel's unit (it may write the jobs folder only); the host reads at most
  2 GiB per file.

## What is not done here

- The production entitlement key, the module packages on the vendor host and marking the Apps products
  *ships in the package with modules* live: the owner's steps.
