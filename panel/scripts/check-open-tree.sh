#!/bin/sh
# The open tree holds no module code (K-111, K-231; docs/modules.md). Paid
# modules live in the private modules repository. Its build lays
# them over this tree (panel/modules/<key>/, panel/ui/src/modules/<key>/ and
# panel/cmd/iptv-core/modules_overlay.go). Checked on the tracked files, so the
# modules repository's CI passes on the same tree with the overlay laid over it.
#
#   panel/scripts/check-open-tree.sh
set -eu
cd "$(dirname "$0")/../.."
bad=0
no() { echo "check-open-tree: $*" >&2; bad=1; }

# the overlay's places hold no tracked file
for f in $(git ls-files -- panel/modules panel/ui/src/modules panel/cmd/iptv-core/modules_overlay.go); do
	no "module code is tracked in the open tree: $f"
done
# no tracked Go file imports a module package; no UI file imports a module folder directly
# (the registry, panel/ui/src/lib/modules.tsx, finds them with import.meta.glob)
hits="$(git grep -lE '"github.com/IPTVOS/iptvos/panel/modules/' -- '*.go' || true)"
[ -z "$hits" ] || no "Go files import a module: $hits"
hits="$(git grep -lE "from ['\"](\./|(\.\./)+)modules/[a-z]" -- 'panel/ui/src/*.ts' 'panel/ui/src/*.tsx' || true)"
[ -z "$hits" ] || no "UI files import a module folder: $hits"
# Keep private repository names out of all tracked content, including docs.
hits="$(git grep -ilE 'iptv[-]os[-]modules' -- . || true)"
[ -z "$hits" ] || no "the open tree refers to the modules repository: $hits"

[ "$bad" = 0 ] || exit 1
echo "check-open-tree: ok (no module code in the open tree)"
