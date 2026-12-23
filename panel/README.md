# Panel

For local Compose, set independent random values for `ADMIN_TOKEN` and `SECRET_KEY` in your untracked environment before starting. Published ports bind to loopback. To seed from the host, allow its exact Docker gateway address in `ADMIN_TOKEN_FROM`.

[IPTV OS Community License 1.0](../LICENSE) · [Required attribution](../NOTICE)

The IPTV OS panel: the admin and reseller UI, the customer area and shop, and the Main of the 2.0 stream
servers. It is installed on the operator's own server (`deploy/install-panel.sh`, `deploy/README.md`) and
streams through the 2.0 engine only.

- **Layout:** Go module `github.com/IPTVOS/iptvos/panel` (the old `core/`), the UI in `ui/`; `scripts/`,
  `deploy/`, `docs/manual/` and `dev/testvm/`.
- **Checks:** `scripts/ci-panel.sh` from the repository root (Go, the database tests on Postgres, the UI,
  translations, contrast).
- **Paid modules:** not in this tree; the seam is `internal/modules` and `ui/src/lib/modules.tsx`
  (docs/modules.md).
- **Database:** applied migrations are never edited. Tables and columns the 1.x or hosted code used (e.g.
  `license`, `engine_vod_files.replaces_file`) stay in the
  schema, unread, until a migration drops them.

## The panel as Main of the 2.0 stream engine (#45)

`internal/streamlink` makes the panel the Main of the 2.0 stream servers (`iptv-agent` in LB mode): the control
port with mutual TLS (`ENGINE_LINK_ADDR`, default `:8444`; `ENGINE_LINK_HOST`, default the host of `PUBLIC_URL`),
enrollment with one-time codes from the Servers page, channel lists,
revocations (first on every new control stream), the bridge without the panel (K-251), reports and the reconcile, and live viewers sent to a server with a viewer token
(`xtream/engine2.go`). The panel's module requires the root module with `replace github.com/IPTVOS/iptvos => ../`,
so a build needs the whole repository: the image is built from the root (`docker build -f panel/Dockerfile .`;
`docker compose` in `panel/` does this and publishes the control port, `ENGINE_LINK_PORT`, default 8444). The
panel also gets the play domain's certificate with ACME through the stream servers and sends it to them
(`playcert.go`, #51; play domain and CA on the Servers page, `ENGINE_ACME_DIRECTORY` for another
CA). Details: `docs/stream-engine.md` ("the panel as Main"). Live, catch-up, Minute Delay, movies and
series, the preview and the web player all play through the stream servers (#61).
