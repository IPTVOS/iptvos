# Releases

`scripts/release.sh` builds, signs and checks an IPTV OS 2.0 panel release, and publishes it only with
`--publish`. Releases, tags and publishing happen only when the owner starts them (the `release-deploy` skill).
Every version goes to the **beta** channel first; **stable** is a separate step, again only on the owner's word.
A third channel, **dev** (K-247, #195), is ours: development builds for the panels we put on it on their server
(`sudo iptvos update --channel dev`); the panel never offers it (below, "The dev channel").

**Publishing normally goes through GitHub Actions** (the workflow `release`, below): the owner starts it and
approves it, and the release key stays a GitHub secret. `scripts/release.sh` is the same build, signing and check
run locally: without `--publish` to try a release, with `--publish` as the fallback when Actions cannot be used.

## Publishing with GitHub Actions (the normal way)

`.github/workflows/release.yml` runs only when started by hand: no tag, push or schedule starts it.

### The owner's one-time setup

Done by the owner in the repository's settings (nobody else adds secrets or environments):

1. **Settings › Environments › New environment `release`**: under *Deployment protection rules* tick
   *Required reviewers* and add yourself; optionally *Prevent self-review* off (you start and approve your own
   runs) and *Deployment branches and tags* › *Selected branches* › `main`. Every run of the release job then
   waits until you approve it.
2. **The secret `RELEASE_SIGNING_KEY`**, in that environment (*Environment secrets*, so only an approved release
   job can read it): the whole content of your key file (`-----BEGIN PRIVATE KEY-----` … `-----END PRIVATE KEY-----`,
   unencrypted Ed25519 PEM, the one `panel/deploy/release-signing.pub` belongs to). Paste it yourself, e.g.
   `gh secret set RELEASE_SIGNING_KEY -R IPTVOS/iptvos --env release < ~/.iptvos/release-signing.key`. It is never
   printed; the workflow writes it to a 0600 file in the runner's temp directory and removes it at the end,
   whatever happened.
3. The repository is public — or, while it is private (K-254, owner, 19 Dec 2026), the script publishes there with a
   warning: such a release can be read only with the release token on Main (below).

### Starting a release

1. Merge the PR with the version's section in `panel/CHANGELOG.md`.
2. **Actions › release › Run workflow**, branch `main`, version (`2.0.0-beta.1`), channel `beta`. Or:
   `gh workflow run release.yml -R IPTVOS/iptvos --ref main -f version=2.0.0-beta.1 -f channel=beta`.
3. The jobs: `guard` (started from main, version format) → `ci` (`ci.yml` on this commit: go, panel, the
   packages) → `release`, which waits for your approval (*Review deployments*), then runs
   `scripts/release.sh <version> --publish --yes` with the key from the secret: build, signing, file test, draft
   release, tag, release, beta channel, live check (below). If `main` moved after the start, it stops: start again.
4. Stable, later and only on your word: the same with channel `stable` (no ci job: it builds nothing; it promotes
   the published version).

**The CI gate in Actions** is the workflow's `ci` job (`ci.yml` called on the same commit) instead of
`scripts/ci-local.sh`: the release job runs only when it passed, and `release.sh` accepts it
(`IPTVOS_RELEASE_CI_PASSED`) only inside GitHub Actions and only for the commit that job tested. Once the
repository is public, Actions minutes cost nothing, so the normal CI (`ci.yml` on pull requests and pushes) could
move back to GitHub too; that is a separate decision (K-226), not changed here.

## What a release is

GitHub release assets of `IPTVOS/iptvos`, in the layout the installers read (`panel/deploy/README.md`,
section 11):

| Asset | Content |
|---|---|
| release `v<version>`: `iptvos-panel-<version>-linux-amd64.tar.gz`, `…-arm64.tar.gz` | the package (`panel/scripts/check-package.sh`) |
| release `v<version>`: `SHA256SUMS`, `SHA256SUMS.sig` | the packages' hashes, and their Ed25519 signature |
| release `channels`: `beta`, `beta.sig`, `stable`, `stable.sig`, `dev`, `dev.sig` | each channel's newest version (first line), and its signature |

The release `channels` is created by the first publish; its assets are replaced by every later one. The
signatures are raw Ed25519 signatures (`openssl pkeyutl -sign -rawin`) made with the release key, whose public
half is `panel/deploy/release-signing.pub` (also embedded in `install-panel.sh` and, through the panel, in
`lbinstall.sh`). A file signed with another key, or changed after signing, is refused by every reader.

The readers: `panel/deploy/install-panel.sh` (new servers), the host command `iptvos update`
(`panel/deploy/panel/iptvos`) and the panel's update check (`panel/internal/updates`). The load balancers are no
readers: they get the release from the panel's server (Main), which keeps its files in `/opt/iptvos/dist/<version>/`
and serves them on its control port (`docs/stream-engine.md`, "Release from Main"); `lbinstall.sh` checks the
signature with the release key as the installer does.

### While the repository is private

Until the owner makes `IPTVOS/iptvos` public (his decision), its release assets answer only with a login. The
owner's decision of 19 Dec 2026: **Main holds a read-only release token, and the load balancers get the release from
Main.**

- The token: a fine-grained GitHub token, repository `IPTVOS/iptvos` only, permission *Contents: read* (nothing
  else), made by the owner. On Main it is a root-only file, `/etc/iptvos/release-token` (0600): given to
  `install-panel.sh --release-token-file <file>` or `sudo iptvos release-token set <file>` (never on a command line),
  checked with `sudo iptvos release-token status`, removed with `clear` once the repository is public. It is never
  printed, logged or put into a support bundle (which also redacts anything that looks like a GitHub token).
- With it the installer and `iptvos update` read the release by GitHub's API (`rel_get` in both scripts):
  `GET /repos/IPTVOS/iptvos/releases/tags/<tag>` (`v<version>` or `channels`), the asset by its name,
  `GET /repos/IPTVOS/iptvos/releases/assets/<id>` with `Accept: application/octet-stream` and the token; the
  redirect to GitHub's storage is followed without the token. Everything is verified with the release key as before:
  the token only gets the bytes.
- The panel's update check never sees the token: it asks the host (`iptvos-release-check.path` runs `iptvos
  release-channels`), which writes the channel files and their signatures to `/opt/iptvos/channels`; the panel checks
  the signatures itself.
- The installer itself is copied to the server by hand while the repository is private (`raw.githubusercontent.com`
  needs a login too).
- `release.sh --publish` publishes to the private repository with a warning (K-254) and skips the check that the
  files can be read without a login.

## Running it locally

```sh
scripts/release.sh <version>                               # build, sign and check into dist/<version>/
scripts/release.sh <version> --publish                     # ... and publish to beta (owner's word only)
scripts/release.sh <version> --channel stable              # check a published release, sign the stable channel
scripts/release.sh <version> --channel stable --publish    # ... and point stable to it (owner's word only)
scripts/release.sh <version> --channel dev                 # a development build (X.Y.Z-dev.N) for the dev channel
scripts/release.sh <version> --channel dev --publish       # ... and publish it there (owner's word only)
scripts/release.sh --help
```

The version is `X.Y.Z` or `X.Y.Z-pre` (`2.0.0`, `2.0.0-beta.1`), and `panel/CHANGELOG.md` must have a
`## [<version>] - <date>` section with at least one entry in the release commit (write it by PR first).

Needs: Docker with the CI image (`scripts/ci-local.sh` builds it), git, curl, bash 4.4 or newer, `gh` (signed
in; for reading the channels and for publishing) and OpenSSL 3 or newer. macOS's own `openssl` is LibreSSL and
cannot read Ed25519 keys: the script takes Homebrew's `openssl@4` or `openssl@3`, or `IPTVOS_OPENSSL`, and
stops with a clear message when there is none.

### The signing key

`--key <file>`, else `$IPTVOS_SIGNING_KEY`, else `~/.iptvos/release-signing.key`. Only `openssl` reads it, on
this machine: it is never copied, never put into a container and never printed. The script checks that it is an
Ed25519 key, that its public half is the one the files are checked with (`panel/deploy/release-signing.pub`
unless `--pubkey` names another), refuses a key file inside the repository (the containers mount it), and refuses
one others can read with `--publish` (a warning otherwise).

**The release key signs only what may be published:** a clean `main` equal to `origin/main`, with the CI run and
no refusal listed. Any other run (a branch, `--skip-ci`, a dry run that lists refusals) stops before the build:
it is signed with a throwaway key (`--key`, `--pubkey`, below), so no file signed with the release key exists
that was not meant to be published.

## What happens

### `release.sh <version>` (beta, the default)

1. The CHANGELOG section of the version, in commit `HEAD` (the release commit; uncommitted changes are not part
   of it).
2. `scripts/ci-local.sh HEAD`, the whole CI; it must pass (`--skip-ci` skips it for tests and is refused with
   `--publish`).
3. In a container of the CI image, from a clean clone of `HEAD`: the admin UI (`npm ci`, `npm run build`), then
   `panel/scripts/check-package.sh` for amd64 and arm64 with `IPTVOS_PACKAGE_VERSION=<version>` (the programs get
   `-X main.version=<version>`; the package is owned by root and checked the way the installers read it), and
   `SHA256SUMS`.
4. Here, with the key: `SHA256SUMS.sig`, and the channel file `beta` (`<version>`) with `beta.sig`. Each
   signature is verified at once.
5. `panel/deploy/test/release-test.sh dist/<version> <public key> beta`: every reader takes the files, and refuses
   them changed (below).
6. The list of files and the commands `--publish` would run.

`dist/<version>/` then holds `download/v<version>/…` and `download/channels/beta[.sig]`, the layout below
`UPDATE_URL`: served by any web server it is a mirror (`install-panel.sh --base-url`).

### `--publish` (beta)

Refused unless: the key is the release key, no `--pubkey`, `--skip-ci` or `IPTVOS_RELEASE_URL`; `gh` is signed in;
the repository is public; the checkout is on `main`, clean and equal to `origin/main` after `git fetch`; the tag
`v<version>` exists neither here nor on origin; the GitHub release `v<version>` does not exist; and the version is
newer than the beta channel's. These are checked before the build. After the build it asks to type the version
(`--yes` skips the question; without a terminal and without `--yes` it stops), checks them all again and runs:

1. `gh release create v<version> --draft --target <commit>` with the packages, `SHA256SUMS` and `SHA256SUMS.sig`
   (a pre-release for a version with a suffix; never marked latest here), the CHANGELOG section as notes; a draft
   has no tag and nobody can download it; its `SHA256SUMS` and signature are downloaded and compared with `dist/`;
2. `git tag -a v<version>` on the release commit, `git push origin refs/tags/v<version>`;
3. `gh release edit v<version> --draft=false`: the release is public;
4. `gh release create channels` (only the first time), `gh release upload channels --clobber beta beta.sig`;
5. downloads the channel and `SHA256SUMS` again, through `gh` and without a login, and compares them with
   `dist/`.

Each command is printed before it runs. Nothing is undone when a step fails: the script stops and says where.

### When a publish fails

The script stops at the failed step; tags are never moved or deleted (CLAUDE.md, rule 7). Tell the owner which
step failed, then:

- **at step 1** (draft not created, or not the checked files): nothing is public. Delete the draft on the owner's
  word (`gh release delete v<version> -R IPTVOS/iptvos`; a draft has no tag) and run the script again.
- **at step 2 or 3** (tag or publishing the draft): the version cannot be released again by the script (its tag
  check refuses). Either finish by hand on the owner's word (`git push origin refs/tags/v<version>` if only the
  push failed; `gh release edit v<version> --draft=false`) and upload the channel files from `dist/<version>/`
  (`gh release upload channels --clobber …/beta …/beta.sig`), or leave it and release the next version.
- **at step 4 or 5**: the release is public, the channel may still name the older version. Upload
  `dist/<version>/download/channels/beta` and `beta.sig` with `gh release upload channels --clobber` and compare
  again; while the channel file and its signature do not match, every reader refuses the channel (fails closed).

### `--modules <modules-directory>` (the package with modules)

Also builds the second package of the release, with the paid modules ([modules.md](modules.md), K-111):
`iptvos-panel-modules-<version>-linux-<amd64|arm64>.tar.gz` and its own `SHA256SUMS`, signed with the same key,
into `dist/<version>/modules/v<version>/` (and `dist/<version>/modules/COMMITS`: the two commits it was built from).
The modules clone's committed `iptv-os.ref` must name the release commit; its committed HEAD is built (uncommitted
changes are not; with the release key the clone must be clean, on `main` and at its `origin/main`). Beta builds only. **Nothing of it is
published**, also not with `--publish`: the owner copies the three files to IPTV OS
(`IPTVOS_MODULE_PACKAGES_DIR/<version>/` on the vendor host), which hands them to linked panels with a module
that needs them. The GitHub workflow does not build it (it has no access to the private repository).

### `--channel stable`

Builds nothing. Downloads the published `v<version>` (`SHA256SUMS`, its signature, both packages), verifies
them into `dist/<version>-stable/`, reads the beta and stable channels, signs `stable` and runs
`release-test.sh … stable`. Refused when the
version is not published, is newer than the beta channel's (it was never on beta), is the stable version already
or is older than it. With `--publish` (same refusals as above, except the tag) it uploads `stable` and
`stable.sig` to the release `channels`, marks `v<version>` as the latest GitHub release (not for a version with
a suffix) and compares what is published.

### `--channel dev` (the dev channel)

The development channel (K-247, #195): stable and beta are the customers', dev is ours. The build, the signing
(the same release key), the file test and the refusals are those of a beta release; `--publish` creates the tag
and the GitHub release `v<version>` (a pre-release) and uploads `dev` and `dev.sig` to the release `channels` –
the beta and stable channels are not touched. Publishing is the owner's word as for every release.

- The version is `X.Y.Z-dev.N` (`2.0.1-dev.1`): ordered after the betas and before the release of the same
  `X.Y.Z`. Never `…-dev` (the panel takes that for an unpublished development build and offers nothing for it).
  A dev build never goes to beta or stable: `release.sh` refuses it there.
- `panel/CHANGELOG.md` needs no section for it: the GitHub release then says it is a development build of the
  commit.
- Which panels follow it: only those put on it on their server, `sudo iptvos update --channel dev` (the panel is
  told with its ADMIN_TOKEN; it shows the channel read-only, "Development channel – set on the server").
  `sudo iptvos update --channel beta` takes a panel back; it gets the next beta newer than its dev build (never
  an older version). Choosing dev for a panel from IPTV OS (HQ) comes later.
- The load balancers follow their Main's version from any channel (2.0.1-dev.1 too), as for beta.
- The GitHub workflow `release` offers beta and stable only; a dev build is published with the local script.

### `--dry-run`

Runs every check, the CI, the build, the signing and the file test, lists every refusal instead of stopping at
the first, and prints the publishing commands instead of running them. It exits non-zero when a refusal was
listed.

## The file test

`panel/deploy/test/release-test.sh <dir> <public key> [beta|stable]` (also from
`panel/deploy/test/installer-test.sh` with `IPTVOS_RELEASE_BASE` and `IPTVOS_RELEASE_PUB`) runs in one container
of the CI image, serves `<dir>` and three changed copies over local HTTP and has the readers take them, for
amd64 and arm64 on any machine (`uname -m` is answered for the architecture; no program of the package runs):

- `install-panel.sh` (a copy with the given key) reads the channel or `--version`, downloads, verifies and
  unpacks, and stops at a fake installed newer panel;
- `iptvos update --check` and `iptvos update --version` (the host command, fake installation);
- `lbinstall.sh download` (the key put in as the panel does) from a stand-in of Main's control port (HTTPS with a
  link CA, the files at `/lb/v1/release/<version>/`), and `iptvos release-keep` (the files Main keeps for its load
  balancers);
- the panel: `go test -run TestReleaseFiles ./internal/updates` (update check and upload check).

A changed `SHA256SUMS`, a changed channel file and a changed package must be refused by each, and the unchanged
`install-panel.sh` (the release key) must refuse files signed with a test key. Nothing is installed; apt-get and
systemctl are stubs.

Trying it with a throwaway key:

```sh
k="$(mktemp -d)"
/opt/homebrew/opt/openssl@4/bin/openssl genpkey -algorithm ed25519 -out "$k/test.key"
/opt/homebrew/opt/openssl@4/bin/openssl pkey -in "$k/test.key" -pubout -out "$k/test.pub"
scripts/release.sh 1.2.24 --skip-ci --key "$k/test.key" --pubkey "$k/test.pub"
scripts/release.sh 1.2.24 --publish --dry-run --skip-ci --key "$k/test.key" --pubkey "$k/test.pub"   # lists the refusals
```

## Before the first real release

- The repository is public (the owner's decision); until then publishing refuses.
- The owner's one-time setup above: the environment `release` with himself as required reviewer, and the secret
  `RELEASE_SIGNING_KEY` in it.
- `panel/CHANGELOG.md` has the version's section, merged to `main`.
- Only for the local fallback: the key at `~/.iptvos/release-signing.key` (or `IPTVOS_SIGNING_KEY`) and
  `gh auth status` signed in with the right to create tags and releases.
