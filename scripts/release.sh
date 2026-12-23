#!/usr/bin/env bash
# Builds, signs and checks an IPTV OS 2.0 panel release; publishes it only
# with --publish (docs/release.md, #125):
#
#   scripts/release.sh <version>                          build, sign and check into dist/<version>/
#   scripts/release.sh <version> --publish                ... then tag v<version>, GitHub release, beta channel
#   scripts/release.sh <version> --channel stable         check a published release and sign the stable channel
#   scripts/release.sh <version> --channel stable --publish   ... then point the stable channel to it
#   scripts/release.sh <version> --channel dev [--publish]    a development build: built and signed as beta,
#                                                         published to the dev channel only (K-247, #195)
#
# The normal way to publish is the workflow .github/workflows/release.yml
# (started by hand, approved by the owner in the environment "release"),
# which runs this script with --publish --yes and the key from a GitHub
# secret; a local --publish is the fallback.
#
# Options:
#   --publish        publish (only when the owner starts the release); asks to
#                    type the version unless --yes
#   --channel C      beta (default: build and publish), stable (promote a
#                    version already published to beta; builds nothing) or
#                    dev (build and publish to the dev channel, ours: the
#                    panels an owner put on it with `iptvos update --channel
#                    dev`; the version is X.Y.Z-dev.N, its CHANGELOG
#                    section is optional)
#   --dry-run        run every check, the build, the signing and the
#                    verification, but print the publishing commands instead
#                    of running them; refusals are listed, not fatal
#   --yes            do not ask (with --publish)
#   --skip-ci        do not run scripts/ci-local.sh first (tests; refused with --publish)
#   --key FILE       the signing key (default: $IPTVOS_SIGNING_KEY, else ~/.iptvos/release-signing.key)
#   --pubkey FILE    check the files with this public key instead of
#                    panel/deploy/release-signing.pub (a throwaway key in
#                    tests; refused with --publish)
#   --modules DIR    also build the package with modules (docs/modules.md):
#                    DIR is a clone of the private modules repository whose
#                    committed HEAD pins this release's commit (its file
#                    iptv-os.ref); its overlay is laid over a clean clone of
#                    HEAD and iptvos-panel-modules-<version>-linux-<arch>.tar.gz
#                    is built for amd64 and arm64, with SHA256SUMS signed by the
#                    same key, into dist/<version>/modules/v<version>/. Never
#                    published here: the owner puts these files on IPTV OS
#                    (IPTVOS_MODULE_PACKAGES_DIR/<version>/), which hands them
#                    to linked panels with a module that needs them (beta only)
#
# The release is commit HEAD. Without --publish nothing leaves this machine:
# scripts/ci-local.sh runs on HEAD (it must pass), the admin UI and the
# package for amd64 and arm64 are built in a container of the CI image from a
# clean clone of HEAD (panel/scripts/check-package.sh), SHA256SUMS and the
# channel file are signed here (the key never enters a container and is never
# printed), and panel/deploy/test/release-test.sh reads the files as the
# installers and the panel do, and checks that changed files are refused.
# dist/<version>/ then holds the files in the layout below UPDATE_URL
# (panel/deploy/README.md, section 11).
#
# Reading what is published (the channels, a release for --channel stable)
# goes through gh; IPTVOS_RELEASE_URL reads from a mirror of that layout
# instead (tests; refused with --publish). Signing needs OpenSSL 3 or newer
# (macOS's LibreSSL cannot read Ed25519 keys): Homebrew's openssl@4 or
# openssl@3 is taken when installed, IPTVOS_OPENSSL names another.
set -euo pipefail

((BASH_VERSINFO[0] > 4 || (BASH_VERSINFO[0] == 4 && BASH_VERSINFO[1] >= 4))) || { echo "release.sh needs bash 4.4 or newer (brew install bash)" >&2; exit 1; }
REPO=IPTVOS/iptvos
GH_URL="https://github.com/$REPO/releases"
R="$(cd "$(dirname "$0")/.." && pwd)"
P="$R/panel"
RELEASE_PUB="$P/deploy/release-signing.pub"
KEY="${IPTVOS_SIGNING_KEY:-$HOME/.iptvos/release-signing.key}"
PUB="" READ_URL="${IPTVOS_RELEASE_URL:-}"
VERSION="" PUBLISH=0 CHANNEL=beta DRY=0 YES=0 SKIP_CI=0 MODS="" PRIVATE=0
IMAGE=iptv-os-ci

say() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m!!\033[0m %s\n' "$*" >&2; }
die() { printf '\033[1;31mxx\033[0m %s\n' "$*" >&2; exit 1; }
usage() { sed -n '2,/^set -euo/p' "$0" | sed '$d; s/^# \{0,1\}//'; }

while [ $# -gt 0 ]; do
	case "$1" in --channel | --key | --pubkey | --modules) [ $# -ge 2 ] || die "$1 needs a value" ;; esac
	case "$1" in
	--publish) PUBLISH=1 ;;
	--channel) CHANNEL="${2:-}"; shift ;;
	--dry-run) DRY=1 ;;
	--yes) YES=1 ;;
	--skip-ci) SKIP_CI=1 ;;
	--key) KEY="${2:-}"; shift ;;
	--pubkey) PUB="${2:-}"; shift ;;
	--modules) MODS="${2:-}"; shift ;;
	-h | --help) usage; exit 0 ;;
	-*) die "unknown option: $1 (scripts/release.sh --help)" ;;
	*) [ -z "$VERSION" ] || die "one version only"; VERSION="$1" ;;
	esac
	shift
done
V="$VERSION"
# In .github/workflows/release.yml the CI gate is the workflow's own ci job
# (ci.yml on the same commit, needs: ci) instead of scripts/ci-local.sh. It
# counts only inside GitHub Actions, on the commit that job tested.
ACTIONS_CI=0
if [ "${IPTVOS_RELEASE_CI_PASSED:-}" = 1 ]; then
	[ "${GITHUB_ACTIONS:-}" = true ] || die "IPTVOS_RELEASE_CI_PASSED is set by the release workflow only"
	[ "${GITHUB_SHA:-}" = "$(git -C "$(dirname "$0")/.." rev-parse HEAD)" ] || die "the workflow's ci job tested ${GITHUB_SHA:-?}, not HEAD – start the release again"
	ACTIONS_CI=1
fi
[[ "$V" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || die "usage: scripts/release.sh <version, e.g. 2.0.0-beta.1> [--publish] [--channel beta|stable|dev] (--help)"
[[ "$CHANNEL" =~ ^(beta|stable|dev)$ ]] || die "--channel: beta, stable or dev"
# a dev build is a pre-release named so (X.Y.Z-dev.N): never "…-dev", which
# the panel takes for an unpublished development build (updates.IsDev)
if [ "$CHANNEL" = dev ]; then
	[[ "$V" =~ -dev\.[0-9A-Za-z.]+$ ]] || die "--channel dev: the version is X.Y.Z-dev.N (e.g. 2.0.1-dev.1)"
elif [[ "$V" =~ -dev($|\.) ]]; then
	die "$V is a dev build: --channel dev (it never goes to beta or stable)"
fi
OUT="$R/dist/$V"
[ "$CHANNEL" != stable ] || OUT="$R/dist/$V-stable"
[ -z "$MODS" ] || [ "$CHANNEL" != stable ] || die "--modules builds the package with modules of a new version: with the beta or dev build only"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# ---- refusals ----------------------------------------------------------------------------
# With --dry-run a refusal of the publishing is listed and the run goes on, so
# the whole plan is printed; without it the run stops.
REFUSED=()
refuse() {
	if [ "$DRY" = 1 ]; then warn "would refuse: $*"; REFUSED+=("$*"); else die "$*"; fi
}
# pub CMD…: a command that publishes – printed, and run unless --dry-run
pub() {
	printf '\033[1;35m  +\033[0m'; printf ' %q' "$@"; printf '\n'
	[ "$DRY" = 1 ] || "$@" || die "this step failed (exit $?): the steps above it are done and nothing was undone – tell the owner before going on"
}

# ---- tools -------------------------------------------------------------------------------
OPENSSL=""
for c in "${IPTVOS_OPENSSL:-}" /opt/homebrew/opt/openssl@4/bin/openssl /opt/homebrew/opt/openssl@3/bin/openssl \
	/usr/local/opt/openssl@4/bin/openssl /usr/local/opt/openssl@3/bin/openssl "$(command -v openssl || true)"; do
	[ -n "$c" ] && [ -x "$c" ] || continue
	grep -Eq '^OpenSSL ([3-9]|[1-9][0-9])\.' <<<"$("$c" version 2>/dev/null)" || continue
	grep -q -- '-rawin' <<<"$("$c" pkeyutl -help 2>&1)" || continue
	OPENSSL="$c"; break
done
[ -n "$OPENSSL" ] || die "no OpenSSL 3 or newer (pkeyutl -rawin): macOS's LibreSSL cannot read Ed25519 keys – brew install openssl@4, or set IPTVOS_OPENSSL"
for t in git docker curl; do command -v "$t" >/dev/null || die "$t is needed"; done
GITDIR="$(git -C "$R" rev-parse --path-format=absolute --git-common-dir)"
SHA="$(git -C "$R" rev-parse --verify HEAD)"

# ---- the modules (--modules): a private modules clone pinned to this commit ------------
MOD_GITDIR="" MOD_SHA=""
if [ -n "$MODS" ]; then
	[ -d "$MODS" ] || die "--modules: no directory $MODS"
	MODS="$(cd "$MODS" && pwd -P)"
	MOD_GITDIR="$(git -C "$MODS" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || die "--modules: $MODS is not a clone of the modules repository"
	MOD_SHA="$(git -C "$MODS" rev-parse --verify HEAD)"
	pin="$(git -C "$MODS" show "$MOD_SHA:iptv-os.ref" 2>/dev/null | head -n 1 | tr -d '[:space:]')" || pin=""
	[ -n "$pin" ] || die "--modules: $MODS has no committed iptv-os.ref (the iptv-os commit its modules are built and tested with)"
	[ "$pin" = "$SHA" ] || die "--modules: the modules are pinned to iptv-os $pin, this release is $SHA – the module version is the panel version (K-111): move the pin (by PR in the modules repository) and run its CI first"
	git -C "$MODS" cat-file -e "$MOD_SHA:scripts/overlay.sh" 2>/dev/null || die "--modules: $MODS has no scripts/overlay.sh"
	[ -z "$(git -C "$MODS" status --porcelain)" ] || warn "--modules: uncommitted changes in $MODS are not part of it: the modules are built from its commit $(git -C "$MODS" rev-parse --short HEAD)"
fi

# version order and format: the host command's own newer() (deploy/panel/iptvos)
# shellcheck disable=SC1091 # the host command, its helpers only
newer() { (export IPTVOS_LIB_ONLY=1; . "$P/deploy/panel/iptvos"; newer "$1" "$2"); }
verify() { "$OPENSSL" pkeyutl -verify -pubin -inkey "$PUB" -rawin -in "$1" -sigfile "$2" >/dev/null 2>&1; }
sign() { # FILE: FILE.sig, checked with the public key at once
	"$OPENSSL" pkeyutl -sign -inkey "$KEY" -rawin -in "$1" -out "$1.sig" || die "signing $(basename "$1") failed"
	verify "$1" "$1.sig" || die "the signature of $(basename "$1") does not verify with $PUB"
}
sha256() { "$OPENSSL" dgst -sha256 -r "$1" | cut -c1-64; }

# ---- the signing key (its path only; it is read by openssl alone) --------------------------
[ -n "$KEY" ] && [ -f "$KEY" ] || die "no signing key at ${KEY:-?} (IPTVOS_SIGNING_KEY or --key)"
perm="$(stat -c %a "$KEY" 2>/dev/null || stat -f %Lp "$KEY")" # GNU (Linux), then BSD (macOS)
case "$perm" in *00) ;; *)
	[ "$PUBLISH" = 0 ] || die "the signing key $KEY can be read by others (mode $perm): chmod 600 first"
	warn "the signing key $KEY can be read by others (mode $perm): chmod 600" ;;
esac
# never inside the repository: the containers of the build and the test mount it
case "$(cd "$(dirname "$KEY")" && pwd -P)/" in "$(cd "$R" && pwd -P)/"*) die "the signing key lies inside the repository ($KEY): keep it outside (~/.iptvos/)" ;; esac
KEY_PUB="$("$OPENSSL" pkey -in "$KEY" -pubout 2>/dev/null)" || die "cannot read the signing key $KEY (PEM, unencrypted Ed25519)"
grep -q ED25519 <<<"$("$OPENSSL" pkey -pubin -text_pub -noout 2>/dev/null <<<"$KEY_PUB")" || die "the signing key $KEY is not an Ed25519 key"
[ -n "$PUB" ] || PUB="$RELEASE_PUB"
[ -f "$PUB" ] || die "no public key $PUB"
[ "$KEY_PUB" = "$(cat "$PUB")" ] || die "the signing key $KEY does not belong to $PUB"
REAL_KEY=0
[ "$KEY_PUB" = "$(cat "$RELEASE_PUB")" ] && REAL_KEY=1
[ "$REAL_KEY" = 1 ] || warn "a test key (not panel/deploy/release-signing.pub): installed servers refuse these files"

# ---- the release commit and its CHANGELOG ----------------------------------------------------
notes="$TMP/notes.md"
git -C "$R" show "$SHA:panel/CHANGELOG.md" | awk -v v="$V" '
	index($0, "## [") == 1 { if (on) done = 1; if (!done && index($0, "## [" v "]") == 1) { on = 1; next } }
	on && !done { print }' >"$notes"
if ! grep -q '^- ' "$notes"; then
	# a dev build needs no section of its own (it is ours, not the customers')
	[ "$CHANNEL" = dev ] || die "panel/CHANGELOG.md has no \"## [$V] - $(date +%F)\" section with the changes – write it (by PR) first"
	printf 'A development build for the dev channel (K-247), commit %s. Not for customers: the changes are those of panel/CHANGELOG.md, [Unreleased].\n' "$(git -C "$R" rev-parse --short "$SHA")" >"$notes"
fi
say "IPTV OS $V, commit $(git -C "$R" log -1 --format='%h %s' "$SHA"), channel $CHANNEL$([ "$PUBLISH" = 1 ] && echo ', publish')$([ "$DRY" = 1 ] && echo ' (dry run)')"
if [ -n "$(git -C "$R" status --porcelain)" ] && [ "$PUBLISH" = 0 ]; then
	warn "uncommitted changes are not part of it: the release is built from commit $(git -C "$R" rev-parse --short HEAD)"
fi

# ---- what is published ---------------------------------------------------------------------
# fetch PATH FILE (PATH below download/, e.g. channels/beta): 0, 4 when not
# published, 1 when it cannot be read
fetch() {
	local tag="${1%%/*}" asset="${1#*/}" code err
	if [ -n "$READ_URL" ]; then
		code="$(curl -sSL --max-time 300 -o "$2" -w '%{http_code}' "$READ_URL/download/$1" 2>/dev/null || true)"
		case "$code" in 200) return 0 ;; 404) return 4 ;; *) return 1 ;; esac
	fi
	command -v gh >/dev/null || die "gh is needed to read the published releases (or IPTVOS_RELEASE_URL)"
	if err="$(gh release download "$tag" -R "$REPO" -p "$asset" -O "$2" --clobber 2>&1)"; then return 0; fi
	case "$err" in *"release not found"* | *"no assets match"* | *"HTTP 404"*) return 4 ;; esac
	printf '%s\n' "$err" >&2
	return 1
}
# channel_version CHANNEL: its signed version, empty when not published
channel_version() {
	local rc=0
	fetch "channels/$1" "$TMP/ch-$1" || rc=$?
	[ "$rc" = 4 ] && return 0
	[ "$rc" = 0 ] || die "cannot read the published channel $1"
	fetch "channels/$1.sig" "$TMP/ch-$1.sig" || die "the published channel $1 has no signature"
	verify "$TMP/ch-$1" "$TMP/ch-$1.sig" || die "the published channel $1 is not signed with $PUB"
	head -n 1 "$TMP/ch-$1" | tr -d '[:space:]'
}

# ---- may this be published? ------------------------------------------------------------------
check_publish() {
	[ "$PUBLISH" = 1 ] || return 0
	say "Checking that $V may be published"
	[ "$REAL_KEY" = 1 ] || refuse "the signing key is not the release key (panel/deploy/release-signing.pub)"
	[ "$PUB" = "$RELEASE_PUB" ] || refuse "--pubkey is for tests only"
	[ -z "$READ_URL" ] || refuse "IPTVOS_RELEASE_URL is for tests only"
	[ "$SKIP_CI" = 0 ] || refuse "--skip-ci: a release needs scripts/ci-local.sh"
	if ! command -v gh >/dev/null || ! gh auth status >/dev/null 2>&1; then refuse "gh is not installed or not signed in"; fi
	local vis; vis="$(gh repo view "$REPO" --json visibility -q .visibility 2>/dev/null || echo unknown)"
	# K-254 (owner, 19 Dec 2026): while the repository is private, releases are published there for the test
	# servers; Main reads them with its release token (iptvos release-token), load balancers from Main
	case "$vis" in
		PUBLIC) PRIVATE=0 ;;
		PRIVATE | INTERNAL) PRIVATE=1; warn "$REPO is $vis: only servers with a release token on Main can read this release (K-254)" ;;
		*) refuse "cannot read the visibility of $REPO ($vis)" ;;
	esac
	[ "$(git -C "$R" symbolic-ref -q --short HEAD || true)" = main ] || refuse "not on main"
	[ -z "$(git -C "$R" status --porcelain)" ] || refuse "the working tree has changes"
	git -C "$R" fetch -q origin || refuse "git fetch origin failed"
	[ "$SHA" = "$(git -C "$R" rev-parse --verify -q origin/main || true)" ] || refuse "HEAD is not origin/main (git pull --ff-only first)"
	if [ "$CHANNEL" != stable ]; then
		! git -C "$R" rev-parse -q --verify "refs/tags/v$V" >/dev/null || refuse "the tag v$V exists here"
		local rc=0; git -C "$R" ls-remote --exit-code --tags origin "refs/tags/v$V" >/dev/null 2>&1 || rc=$?
		case "$rc" in 0) refuse "the tag v$V exists on origin" ;; 2) ;; *) refuse "cannot ask origin for the tag v$V" ;; esac
		local err; err="$(gh release view "v$V" -R "$REPO" 2>&1 >/dev/null)" && refuse "the GitHub release v$V exists (a draft left by a failed run: see docs/release.md, \"When a publish fails\")"
		case "$err" in *"release not found"* | *"Not Found"*) ;; "") ;; *) refuse "cannot ask GitHub for the release v$V: $err" ;; esac
		local cur; cur="$(channel_version "$CHANNEL")"
		[ -z "$cur" ] || newer "$V" "$cur" || refuse "$V is not newer than the $CHANNEL channel's $cur"
	fi
}

confirm() {
	if [ "$DRY" = 1 ]; then say "Dry run: here the version would be asked for (\"$V\")"; return 0; fi
	[ "$YES" = 0 ] || return 0
	[ -t 0 ] || die "not a terminal: pass --yes to publish without typing the version"
	local a
	printf '\033[1;33m??\033[0m Publish IPTV OS %s to the %s channel of %s? Type the version to go on: ' "$V" "$CHANNEL" "$REPO"
	read -r a
	[ "$a" = "$V" ] || die "not confirmed – nothing was published"
}

# live: the published channel and SHA256SUMS are the files of dist/
check_live() {
	say "Checking what is published"
	local f ok=1
	for f in "channels/$CHANNEL" "channels/$CHANNEL.sig" "v$V/SHA256SUMS" "v$V/SHA256SUMS.sig"; do
		if fetch "$f" "$TMP/live" && cmp -s "$TMP/live" "$OUT/download/$f"; then echo "  ok   download/$f"
		else echo "  FAIL download/$f differs from dist/"; ok=0; fi
		if [ "${PRIVATE:-0}" = 1 ]; then
			echo "  --   $GH_URL/download/$f: not read without a login (private repository, K-254)"
		elif curl -fsSL --max-time 60 -o "$TMP/live" "$GH_URL/download/$f" 2>/dev/null && cmp -s "$TMP/live" "$OUT/download/$f"; then
			echo "  ok   $GH_URL/download/$f (without a login, as the installers read it)"
		else echo "  FAIL $GH_URL/download/$f cannot be read without a login or differs"; ok=0; fi
	done
	[ "$ok" = 1 ] || die "the published files are not the checked ones – see above (nothing was undone)"
}

# image: the CI image of the release commit's ci/Dockerfile (as ci-local.sh builds it)
image() {
	git -C "$R" show "$SHA:ci/Dockerfile" >"$TMP/Dockerfile"
	local sum; sum="$(git hash-object "$TMP/Dockerfile")"
	[ "$(docker image inspect -f '{{index .Config.Labels "iptv-os-ci.dockerfile"}}' "$IMAGE" 2>/dev/null)" != "$sum" ] || return 0
	say "Building the CI image $IMAGE (ci/Dockerfile of the release commit)"
	docker build -q --label "iptv-os-ci.dockerfile=$sum" -t "$IMAGE" - <"$TMP/Dockerfile" >/dev/null || die "the CI image does not build"
}

print_files() {
	local f
	(cd "$OUT" && find download -type f | sort) | while read -r f; do
		printf '  %-62s %10s  %s\n' "$f" "$(wc -c <"$OUT/$f" | tr -d ' ')" "$(sha256 "$OUT/$f" | cut -c1-16)…"
	done
}

finish() {
	if [ "${#REFUSED[@]}" -gt 0 ]; then
		warn "dry run: the publishing would have been refused:"
		printf '   - %s\n' "${REFUSED[@]}" >&2
		exit 1
	fi
}

# real_key_guard: the release key signs only what may be published – a
# clean main at origin/main after CI, with no refusal listed; anything else
# (a branch, a test run) is signed with a throwaway key (--key, --pubkey)
real_key_guard() {
	[ "$REAL_KEY" = 1 ] || return 0
	local why=""
	[ "$SKIP_CI" = 0 ] || why="--skip-ci"
	[ "$(git -C "$R" symbolic-ref -q --short HEAD || true)" = main ] || why="not on main"
	[ -z "$(git -C "$R" status --porcelain)" ] || why="the working tree has changes"
	git -C "$R" fetch -q origin || why="git fetch origin failed"
	[ "$SHA" = "$(git -C "$R" rev-parse --verify -q origin/main || true)" ] || why="HEAD is not origin/main"
	[ "${#REFUSED[@]}" = 0 ] || why="the publishing would be refused"
	if [ -n "$MODS" ]; then
		[ -z "$(git -C "$MODS" status --porcelain)" ] || why="the modules clone has changes"
		[ "$(git -C "$MODS" symbolic-ref -q --short HEAD || true)" = main ] || why="the modules clone is not on main"
		git -C "$MODS" fetch -q origin || why="git fetch origin failed in the modules clone"
		[ "$MOD_SHA" = "$(git -C "$MODS" rev-parse --verify -q origin/main || true)" ] || why="the modules clone's HEAD is not its origin/main (only reviewed module code is signed)"
	fi
	[ -z "$why" ] || die "the release key signs only a release that may be published ($why) – use a throwaway key for this (--key, --pubkey; docs/release.md)"
}

# ==== the package with modules (--modules) =========================================================
# Built in a container of the CI image like the open packages: a clean clone of
# the release commit, the modules repository's commit laid over it with its
# scripts/overlay.sh, the admin UI built again (with the modules' pages), then
# panel/scripts/check-package.sh with IPTVOS_PACKAGE_EDITION=modules. Its own
# SHA256SUMS lists the two packages and is signed with the same key, so the
# panel needs no other verifier (K-111). Nothing of it goes below download/.
build_modules() {
	local md="$OUT/modules/v$V" a n
	say "Building the package with modules (amd64, arm64): iptv-os $(git -C "$R" rev-parse --short "$SHA") + modules $(git -C "$MODS" rev-parse --short "$MOD_SHA")"
	mkdir -p "$md"
	chmod 0777 "$md"
	docker run --rm --init -v "$GITDIR:/repo.git:ro" -v "$MOD_GITDIR:/modules.git:ro" -v "$md:/out" \
		-e IPTVOS_PACKAGE_VERSION="$V" -e IPTVOS_PACKAGE_UI=1 -e IPTVOS_PACKAGE_EDITION=modules -e IPTVOS_THIRDPARTY_CACHE=/home/ci/thirdparty \
		-v iptv-os-ci-gocache:/home/ci/.cache -v iptv-os-ci-gomod:/home/ci/go \
		-v iptv-os-ci-npm:/home/ci/.npm -v iptv-os-ci-thirdparty:/home/ci/thirdparty \
		"$IMAGE" sh -ec '
			git config --global --add safe.directory "*"
			git clone -q --shared --no-checkout /repo.git /home/ci/src
			cd /home/ci/src && git checkout -q --detach "$1"
			git clone -q --shared --no-checkout /modules.git /home/ci/modules
			git -C /home/ci/modules checkout -q --detach "$2"
			echo "iptv-os $(git log --oneline -1), modules $(git -C /home/ci/modules log --oneline -1)"
			/home/ci/modules/scripts/overlay.sh /home/ci/src
			(cd panel/ui && npm ci --no-audit --no-fund && npm run build)
			for a in amd64 arm64; do panel/scripts/check-package.sh "$a" /out; done
			cd /out && sha256sum iptvos-panel-modules-*.tar.gz > SHA256SUMS
		' build "$SHA" "$MOD_SHA" || die "the build of the package with modules failed"
	chmod 0755 "$md"
	for a in amd64 arm64; do
		n="iptvos-panel-modules-$V-linux-$a.tar.gz"
		[ -f "$md/$n" ] || die "no $n"
		grep -qxF "$(sha256 "$md/$n")  $n" "$md/SHA256SUMS" || die "the modules' SHA256SUMS does not list $n with its hash"
	done
	[ "$(wc -l <"$md/SHA256SUMS" | tr -d ' ')" = 2 ] || die "the modules' SHA256SUMS lists other files"
	sign "$md/SHA256SUMS"
	printf 'iptv-os %s\nmodules %s\n' "$SHA" "$MOD_SHA" >"$OUT/modules/COMMITS"
	[ -z "$(find "$OUT/download" -name 'iptvos-panel-modules-*')" ] || die "a package with modules lies below download/ (published files)"
}

# ==== beta (and dev): build, sign, check, publish ==========================================================
release_beta() {
	check_publish
	real_key_guard
	if [ "$SKIP_CI" = 1 ]; then
		warn "--skip-ci: scripts/ci-local.sh is not run (a release needs it)"
	elif [ "$ACTIONS_CI" = 1 ]; then
		say "CI: the workflow's ci job passed on $(git -C "$R" rev-parse --short "$SHA") (.github/workflows/release.yml)"
	else
		say "CI on $(git -C "$R" rev-parse --short "$SHA") (scripts/ci-local.sh)"
		"$R/scripts/ci-local.sh" "$SHA" || die "scripts/ci-local.sh failed – no release"
	fi

	say "Building the packages (amd64, arm64) from a clean clone of $(git -C "$R" rev-parse --short "$SHA")"
	image
	rm -rf "$OUT"
	mkdir -p "$OUT/download/v$V" "$OUT/download/channels"
	# the CI job's container: the repository's git directory read-only, the
	# commit cloned inside, the Go, npm and download caches of the CI
	# the container's user (ci, uid 1000) writes the packages: on Linux the
	# directory is someone else's (a runner), so it is open for the build only
	chmod 0777 "$OUT/download/v$V"
	docker run --rm --init -v "$GITDIR:/repo.git:ro" -v "$OUT/download/v$V:/out" \
		-e IPTVOS_PACKAGE_VERSION="$V" -e IPTVOS_PACKAGE_UI=1 -e IPTVOS_THIRDPARTY_CACHE=/home/ci/thirdparty \
		-v iptv-os-ci-gocache:/home/ci/.cache -v iptv-os-ci-gomod:/home/ci/go \
		-v iptv-os-ci-npm:/home/ci/.npm -v iptv-os-ci-thirdparty:/home/ci/thirdparty \
		"$IMAGE" sh -ec '
			git config --global --add safe.directory "*"
			git clone -q --shared --no-checkout /repo.git /home/ci/src
			cd /home/ci/src && git checkout -q --detach "$1"
			echo "commit $(git log --oneline -1)"
			(cd panel/ui && npm ci --no-audit --no-fund && npm run build)
			for a in amd64 arm64; do panel/scripts/check-package.sh "$a" /out; done
			cd /out && sha256sum iptvos-panel-*.tar.gz > SHA256SUMS
		' build "$SHA" || die "the build failed"
	chmod 0755 "$OUT/download/v$V"
	local d="$OUT/download/v$V" a n
	for a in amd64 arm64; do
		n="iptvos-panel-$V-linux-$a.tar.gz"
		[ -f "$d/$n" ] || die "no $n"
		grep -qxF "$(sha256 "$d/$n")  $n" "$d/SHA256SUMS" || die "SHA256SUMS does not list $n with its hash"
	done
	[ "$(wc -l <"$d/SHA256SUMS" | tr -d ' ')" = 2 ] || die "SHA256SUMS lists other files"

	say "Signing SHA256SUMS and the $CHANNEL channel with $KEY"
	sign "$d/SHA256SUMS"
	printf '%s\n' "$V" >"$OUT/download/channels/$CHANNEL"
	sign "$OUT/download/channels/$CHANNEL"
	[ -z "$MODS" ] || build_modules

	say "Reading the files as the installers and the panel do (panel/deploy/test/release-test.sh)"
	"$P/deploy/test/release-test.sh" "$OUT" "$PUB" "$CHANNEL" || die "the release files were not taken as they should be – nothing is published"

	say "dist/$V:"
	print_files
	if [ -n "$MODS" ]; then
		(cd "$OUT" && find modules -type f | sort) | while read -r f; do
			printf '  %-62s %10s  %s\n' "$f" "$(wc -c <"$OUT/$f" | tr -d ' ')" "$(sha256 "$OUT/$f" | cut -c1-16)…"
		done
		say "The package with modules is never published here: the owner copies dist/$V/modules/v$V/* to IPTV OS (IPTVOS_MODULE_PACKAGES_DIR/$V/; docs/modules.md)"
	fi
	echo
	if [ "$PUBLISH" = 0 ]; then
		say "Not published. With --publish (only when the owner starts the release) these would run:"
		DRY=1
	else
		confirm
		[ "$DRY" = 1 ] || check_publish # again, after the question: HEAD, tag and channel may have moved
		say "Publishing $V$([ "$DRY" = 1 ] && echo ' (dry run: printed, not run)')"
	fi
	local pre=() files=()
	[[ "$V" == *-* ]] && pre=(--prerelease)
	for f in "$d"/iptvos-panel-*.tar.gz "$d/SHA256SUMS" "$d/SHA256SUMS.sig"; do files+=("$f"); done
	# a draft first (no tag, invisible to the installers), its files compared
	# with dist/; then the tag and the release; the channel last
	pub gh release create "v$V" -R "$REPO" --draft --target "$SHA" --title "IPTV OS $V" --notes-file "$notes" "${pre[@]}" --latest=false "${files[@]}"
	if [ "$DRY" = 0 ]; then
		for f in SHA256SUMS SHA256SUMS.sig; do
			if ! gh release download "v$V" -R "$REPO" -p "$f" -O "$TMP/draft" --clobber || ! cmp -s "$TMP/draft" "$d/$f"; then
				die "the draft release v$V does not hold the checked $f – nothing else was done; see docs/release.md, \"When a publish fails\""
			fi
		done
	fi
	pub git -C "$R" tag -a "v$V" -m "$V" "$SHA"
	pub git -C "$R" push origin "refs/tags/v$V"
	pub gh release edit "v$V" -R "$REPO" --draft=false
	# the channel files are the assets of the release "channels" (created once)
	local have=1 cherr
	if [ "$DRY" = 0 ] && ! cherr="$(gh release view channels -R "$REPO" 2>&1 >/dev/null)"; then
		case "$cherr" in *"release not found"*) have=0 ;; *) die "cannot ask GitHub for the release \"channels\": $cherr – v$V is published, the $CHANNEL channel not yet; see docs/release.md, \"When a publish fails\"" ;; esac
	fi
	if [ "$DRY" = 1 ] || [ "$have" = 0 ]; then
		[ "$DRY" = 0 ] || echo "  (only when the release \"channels\" does not exist yet:)"
		pub gh release create channels -R "$REPO" --target "$SHA" --title "Release channels" --prerelease --latest=false \
			--notes "The newest version of each channel (stable, beta, dev) and its signature, read by the installers and the panel."
	fi
	pub gh release upload channels -R "$REPO" --clobber "$OUT/download/channels/$CHANNEL" "$OUT/download/channels/$CHANNEL.sig"
	if [ "$PUBLISH" = 1 ] && [ "$DRY" = 0 ]; then
		check_live
		if [ "$CHANNEL" = dev ]; then say "IPTV OS $V is on the dev channel (only panels put on it with: sudo iptvos update --channel dev)."
		else say "IPTV OS $V is on the beta channel. Stable only on the owner's word: scripts/release.sh $V --channel stable --publish"; fi
	fi
	finish
}

# ==== stable: promote a published release ===========================================================
release_stable() {
	check_publish
	real_key_guard
	say "Reading the published release v$V"
	rm -rf "$OUT"
	mkdir -p "$OUT/download/v$V" "$OUT/download/channels"
	local d="$OUT/download/v$V" a n f rc
	for f in SHA256SUMS SHA256SUMS.sig "iptvos-panel-$V-linux-amd64.tar.gz" "iptvos-panel-$V-linux-arm64.tar.gz"; do
		rc=0; fetch "v$V/$f" "$d/$f" || rc=$?
		[ "$rc" = 0 ] || { [ "$rc" = 4 ] && die "v$V/$f is not published – a version goes to beta first (scripts/release.sh $V --publish)"; die "cannot read v$V/$f"; }
	done
	verify "$d/SHA256SUMS" "$d/SHA256SUMS.sig" || die "the published SHA256SUMS of v$V is not signed with $PUB"
	for a in amd64 arm64; do
		n="iptvos-panel-$V-linux-$a.tar.gz"
		grep -qxF "$(sha256 "$d/$n")  $n" "$d/SHA256SUMS" || die "the published $n does not match SHA256SUMS"
	done
	local beta stable
	beta="$(channel_version beta)"
	stable="$(channel_version stable)"
	say "Channels now: beta ${beta:-(none)}, stable ${stable:-(none)}"
	[ -n "$beta" ] || refuse "the beta channel is not published: a version goes to beta first"
	[ -z "$beta" ] || [ "$beta" = "$V" ] || newer "$beta" "$V" || refuse "$V is newer than the beta channel's $beta: it was never on beta"
	if [ -n "$stable" ]; then
		[ "$stable" != "$V" ] || refuse "$V is the stable channel's version already"
		[ "$stable" = "$V" ] || newer "$V" "$stable" || refuse "$V is older than the stable channel's $stable"
	fi
	say "Signing the stable channel with $KEY"
	printf '%s\n' "$V" >"$OUT/download/channels/stable"
	sign "$OUT/download/channels/stable"

	say "Reading the files as the installers and the panel do (panel/deploy/test/release-test.sh)"
	"$P/deploy/test/release-test.sh" "$OUT" "$PUB" stable || die "the files were not taken as they should be – nothing is published"
	say "dist/$V:"
	print_files
	echo
	if [ "$PUBLISH" = 0 ]; then
		say "Not published. With --publish (only on the owner's word) these would run:"
		DRY=1
	else
		confirm
		[ "$DRY" = 1 ] || check_publish
		say "Promoting $V to stable$([ "$DRY" = 1 ] && echo ' (dry run: printed, not run)')"
	fi
	pub gh release upload channels -R "$REPO" --clobber "$OUT/download/channels/stable" "$OUT/download/channels/stable.sig"
	[[ "$V" == *-* ]] || pub gh release edit "v$V" -R "$REPO" --latest
	if [ "$PUBLISH" = 1 ] && [ "$DRY" = 0 ]; then
		check_live
		say "IPTV OS $V is on the stable channel."
	fi
	finish
}

# one line with its exit: bash reads no further, so a change to this file
# during a run (a git pull) cannot run a fragment of the new one
if [ "$CHANNEL" = stable ]; then release_stable; else release_beta; fi; exit $?
