#!/bin/sh
# Builds the layout of a 2.0 panel package (deploy/README.md, section 11) for
# one architecture and checks it the way the installers read it
# (install-panel.sh, the host command deploy/panel/iptvos, lbinstall.sh):
#
#   panel/scripts/check-package.sh <amd64|arm64> [output dir]
#
# The package iptvos-panel-<version>-linux-<arch>.tar.gz holds one folder
# with VERSION, ARCH, EDITION, the host command iptvos, release-signing.pub,
# CHANGELOG.md, and bin/: iptv-core, iptv-agent,
# iptv-worker (built here) and the pinned third-party programs of
# deploy/thirdparty.lock (fetched and verified by fetch-thirdparty.sh). Each program must be
# an executable for the architecture. The Dockerfile's thirdparty stage must
# pin the same archives as the lock file.
#
# Nothing is signed or published here: scripts/release.sh (#125, docs/release.md)
# calls this script for both architectures with
#   IPTVOS_PACKAGE_VERSION=<version>  the version in VERSION and in the programs
#                                     (-X main.version; default 0.0.0-check)
#   IPTVOS_PACKAGE_UI=1               the admin UI must be built already
#                                     (panel/internal/web/admin_dist/index.html)
#   IPTVOS_PACKAGE_EDITION=modules    the package with modules (docs/modules.md):
#                                     iptvos-panel-modules-<version>-linux-<arch>.tar.gz,
#                                     EDITION "modules"; the modules repository's
#                                     overlay must be laid over this tree
#                                     (panel/cmd/iptv-core/modules_overlay.go);
#                                     default open: EDITION "open", and no overlay
# and signs what it writes to the output dir. Without an output dir the
# package is removed afterwards. Needs Go, curl, GNU tar, sha256sum and od
# (Linux: the CI image).
set -eu
ARCH="${1:-}" OUT="${2:-}"
case "$ARCH" in amd64 | arm64) ;; *) echo "usage: check-package.sh <amd64|arm64> [output dir]" >&2; exit 2 ;; esac
P="$(cd "$(dirname "$0")/.." && pwd)"
R="$(cd "$P/.." && pwd)"
VERSION="${IPTVOS_PACKAGE_VERSION:-0.0.0-check}"
EDITION="${IPTVOS_PACKAGE_EDITION:-open}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "check-package: $*" >&2; exit 1; }
# the installers' version format (install-panel.sh valid_version)
echo "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' || fail "invalid version: $VERSION"
# the open package is built without module code, the package with modules with it
overlay="$P/cmd/iptv-core/modules_overlay.go"
case "$EDITION" in
open)
	[ ! -e "$overlay" ] || fail "the open package is built with the modules overlay ($overlay): use a clean tree"
	prefix=iptvos-panel ;;
modules)
	[ -f "$overlay" ] || fail "IPTVOS_PACKAGE_EDITION=modules needs the modules overlay ($overlay)"
	prefix=iptvos-panel-modules ;;
*) fail "IPTVOS_PACKAGE_EDITION: open or modules, not $EDITION" ;;
esac
if [ "${IPTVOS_PACKAGE_UI:-0}" = 1 ] && [ ! -f "$P/internal/web/admin_dist/index.html" ]; then
	fail "the admin UI is not built (npm --prefix panel/ui ci && npm --prefix panel/ui run build)"
fi

if [ "${IPTVOS_PACKAGE_UI:-0}" != 1 ]; then
	(cd "$P/ui" && npm ci --no-audit --no-fund && npm run build)
fi

echo "== the Dockerfile's thirdparty stage pins deploy/thirdparty.lock"
grep -v '^[[:space:]]*\(#\|$\)' "$P/deploy/thirdparty.lock" | while read -r name arch _ sum member url; do
	grep -q "get $name $sum $member $url" "$P/Dockerfile" || fail "$name ($arch): the Dockerfile's thirdparty stage does not pin $sum"
done

python3 "$P/scripts/notices.py" --prepare-ui
echo "== every static file the UI names is in it and served"
(cd "$P" && IPTVOS_UI_BUILT=1 go test -count=1 -run '^TestBuiltStaticFiles$' ./internal/web)
echo "== build ($ARCH)"
pkg="$tmp/build/$prefix-$VERSION"
mkdir -p "$pkg/bin"
ldflags="-s -w -X main.version=$VERSION"
(cd "$P" && CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -ldflags="$ldflags" -o "$pkg/bin/iptv-core" ./cmd/iptv-core)
(cd "$R" && CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -ldflags="$ldflags" -o "$pkg/bin/" ./cmd/iptv-agent ./cmd/iptv-worker)
"$P/scripts/fetch-thirdparty.sh" "$P/deploy/thirdparty.lock" "$pkg/bin" "${IPTVOS_THIRDPARTY_CACHE:-}" "$ARCH"
python3 "$P/scripts/notices.py" "$pkg"
echo "$VERSION" >"$pkg/VERSION"
echo "$ARCH" >"$pkg/ARCH"
echo "$EDITION" >"$pkg/EDITION"
install -m 0755 "$P/deploy/panel/iptvos" "$pkg/iptvos"
cp "$R/LICENSE" "$R/NOTICE" "$P/deploy/release-signing.pub" "$P/CHANGELOG.md" "$pkg/"
# The agent updater travels inside the signed package as an unrendered template.
cp "$P/internal/streamlink/lbinstall.sh" "$pkg/lbinstall.sh"
name="$prefix-$VERSION-linux-$ARCH.tar.gz"
# owned by root, not writable by others: the installers unpack it as root and
# keep the owners (a builder's uid 1000 would own /opt/iptvos/releases/…)
tar -C "$tmp/build" --owner=0 --group=0 --numeric-owner --mode=go-w -czf "$tmp/$name" "$prefix-$VERSION"

echo "== $name, read as the installers read it"
mkdir "$tmp/x"
bad="$(tar --numeric-owner -tvzf "$tmp/$name" | awk '$2 != "0/0" || substr($1, 6, 1) == "w" || substr($1, 9, 1) == "w"' | head -n 3)"
[ -z "$bad" ] || fail "files not owned by root or writable by others: $bad"
tar -C "$tmp/x" -xzf "$tmp/$name"
src="$(find "$tmp/x" -maxdepth 2 -name VERSION -exec dirname {} \; | head -n 1)"
[ -n "$src" ] || fail "no VERSION in the package"
[ "$(cat "$src/VERSION")" = "$VERSION" ] || fail "VERSION"
[ "$(cat "$src/ARCH")" = "$ARCH" ] || fail "ARCH is not $ARCH"
[ "$(cat "$src/EDITION")" = "$EDITION" ] || fail "EDITION is not $EDITION"
[ -x "$src/iptvos" ] || fail "no host command (iptvos)"
for f in release-signing.pub CHANGELOG.md; do
	[ -f "$src/$f" ] || fail "no $f"
done
# the ELF machine of a program: 62 x86-64, 183 AArch64
want=62
[ "$ARCH" = arm64 ] && want=183
progs="iptv-core iptv-agent iptv-worker caddy"
for b in $progs; do
	f="$src/bin/$b"
	[ -f "$f" ] && [ -x "$f" ] || fail "bin/$b is missing or not executable"
	[ "$(od -An -tx1 -N4 "$f" | tr -d ' \n')" = 7f454c46 ] || fail "bin/$b is not an ELF program"
	m="$(od -An -tu2 -j18 -N2 "$f" | tr -d ' \n')"
	[ "$m" = "$want" ] || fail "bin/$b is not built for $ARCH (ELF machine $m)"
	echo "ok   bin/$b"
done
cmp "$P/internal/streamlink/lbinstall.sh" "$src/lbinstall.sh" || fail "load balancer updater differs from source"
for legal in LICENSE NOTICE; do
	test -s "$src/$legal"
	cmp "$R/$legal" "$src/$legal" || fail "packaged $legal differs from the source"
done
test -s "$src/THIRD-PARTY-NOTICES.md"
diff -r "$pkg/LICENSES" "$src/LICENSES"
python3 -B "$P/scripts/test-notices.py"
if [ -n "$OUT" ]; then
	mkdir -p "$OUT"
	cp "$tmp/$name" "$OUT/"
	echo "package: $OUT/$name"
fi
echo "check-package: ok ($ARCH, $EDITION package)"
