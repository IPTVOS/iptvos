#!/bin/sh
# Checks of the panel (panel/): gofmt, vet, shellcheck, go test with the
# database tests, no private keys, no file names that differ only in case, no
# module code in the open tree (docs/modules.md), the UI (npm ci, typecheck, node tests,
# build), the translations, the themes' contrast and a smoke test (iptv-core on
# a fresh database with the demo data, the main endpoints called).
#
#   IPTVOS_TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable \
#   IPTVOS_TEST_REDIS_ADDR=localhost:6379 scripts/ci-panel.sh
#
# The URL is a Postgres server the tests may create databases on
# (panel/scripts/go-test-db.sh, panel/scripts/smoke.sh). Without it the
# database tests and the smoke test are skipped and the run says so; the smoke
# test also needs the Redis server. Needs Go (panel/go.mod), Node 22.18 or newer
# (the node tests import .ts files), npm, shellcheck, and for the database
# tests and the smoke test psql, jq and curl. Without shellcheck the step is
# skipped, except in CI (CI=true). The engine's checks are scripts/ci.sh.
set -eu
cd "$(dirname "$0")/../panel"

step() { printf '\n== %s\n' "$*"; }

step gofmt
out="$(gofmt -l ./internal ./cmd)"
[ -z "$out" ] || { echo "not formatted (run gofmt -w):"; echo "$out"; exit 1; }

step "go vet"
go vet ./...

step shellcheck
# every tracked shell script: *.sh and files that start with a sh shebang
scripts="$(git ls-files -- . ../scripts | while read -r f; do
	case "$f" in
	(*.sh) echo "$f" ;;
	(*) if [ -f "$f" ] && head -n1 "$f" | grep -qE '^#! ?(/usr)?/bin/(env )?(ba|da)?sh'; then echo "$f"; fi ;;
	esac
done)"
if command -v shellcheck >/dev/null; then
	# shellcheck disable=SC2086 # one argument per file
	shellcheck -S warning $scripts
	echo "$(echo "$scripts" | wc -l | tr -d ' ') scripts"
elif [ "${CI:-}" = true ]; then
	echo "shellcheck is not installed"; exit 1
else
	echo "shellcheck is not installed: skipped"
fi

step "go test"
if [ -n "${IPTVOS_TEST_DATABASE_URL:-}" ]; then
	scripts/go-test-db.sh
else
	echo "IPTVOS_TEST_DATABASE_URL is not set: the database tests are skipped"
	go test -count=1 ./...
fi

step "no private keys"
if git grep -lE "^-----BEGIN (OPENSSH |EC |RSA )?PRIVATE KEY-----$" -- .; then echo "private key files above"; exit 1; fi

step "file names"
scripts/check-names.sh

step "open tree"
scripts/check-open-tree.sh

step "ui"
ui_rc=0
(cd ui && npm ci --no-audit --no-fund && npx tsc -b --noEmit && npm test && npx vite build) || ui_rc=$?
# the build rewrites a tracked file (the .gitkeep file); put it back
# whatever the result (tsc's build info is not tracked)
git checkout -- internal/web/admin_dist/.gitkeep 2>/dev/null || true
[ "$ui_rc" -eq 0 ] || exit "$ui_rc"

step "translations"
node scripts/check-i18n.mjs

step "contrast"
node scripts/check-contrast.mjs

step "smoke test"
if [ -n "${IPTVOS_TEST_DATABASE_URL:-}" ] && [ -n "${IPTVOS_TEST_REDIS_ADDR:-}" ]; then
	scripts/smoke.sh
elif [ "${CI:-}" = true ]; then
	echo "IPTVOS_TEST_DATABASE_URL and IPTVOS_TEST_REDIS_ADDR are needed in CI"; exit 1
else
	echo "IPTVOS_TEST_DATABASE_URL or IPTVOS_TEST_REDIS_ADDR is not set: the smoke test is skipped"
fi

echo
echo "ci-panel: ok"
