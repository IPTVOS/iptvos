#!/bin/sh
# Runs the Go tests (go test ./... in panel/) with the database tests switched
# on: each package whose tests use IPTVOS_TEST_DATABASE_URL gets a fresh
# database of its own (packages run in parallel), migrated by the tests.
#
#   IPTVOS_TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable \
#     scripts/go-test-db.sh
#
# The URL is a server the script may create databases on (iptvos_test_<package>,
# dropped and made again on every run). Prints the skipped tests at the end;
# a database test skipped fails the run, any other skip is a warning (in CI
# a ::warning:: annotation). Needs psql and jq. Used by the CI (scripts/ci-panel.sh at the top of the repo, .github/workflows/ci.yml).
set -eu
cd "$(dirname "$0")/.."
BASE="${IPTVOS_TEST_DATABASE_URL:?set IPTVOS_TEST_DATABASE_URL to a Postgres server the tests may create databases on}"
case "$BASE" in *\?*) QUERY="?${BASE#*\?}" ;; *) QUERY="" ;; esac
SERVER="${BASE%%\?*}"; SERVER="${SERVER%/*}"
OUT="$(mktemp -d)"
trap 'rm -rf "$OUT"' EXIT

DBPKGS="$(grep -rl IPTVOS_TEST_DATABASE_URL --include='*_test.go' ./internal ./cmd | xargs -n1 dirname | sort -u)"
OTHER="$(go list ./... | grep -vxF "$(for p in $DBPKGS; do go list "$p"; done)")"

pids=""
for p in $DBPKGS; do
  db="iptvos_test_$(echo "${p#./}" | tr '/-' '__')"
  PGOPTIONS="-c client_min_messages=warning" psql -q -v ON_ERROR_STOP=1 "$BASE" -c "DROP DATABASE IF EXISTS $db" -c "CREATE DATABASE $db"
  IPTVOS_TEST_DATABASE_URL="$SERVER/$db$QUERY" go test -count=1 -json "$p" > "$OUT/$db.json" 2>"$OUT/$db.err" &
  pids="$pids $!"
done
# shellcheck disable=SC2086 # one argument per package
go test -json $OTHER > "$OUT/other.json" 2>"$OUT/other.err" &
pids="$pids $!"
rc=0
for pid in $pids; do wait "$pid" || rc=1; done
cat "$OUT"/*.err >&2

# the results: one line per package, the output of the failed tests, the skips
jq -rs '
  map(select(.Action == "output" and .Test != null)) | group_by(.Package + " " + .Test) | .[]
  | {k: (.[0].Package + " " + .[0].Test), out: (map(.Output) | join(""))}
  | "\(.k)\t\(.out | @json)"' "$OUT"/*.json > "$OUT/outputs.tsv"
jq -r 'select(.Test == null and (.Action == "pass" or .Action == "fail"))
  | "\(.Action)\t\(.Package)\t\(.Elapsed // 0)s"' "$OUT"/*.json | sort -k2
for f in "$OUT"/iptvos_test_*.json; do
  jq -rs '"database tests: \(map(select(.Test != null and .Action == "pass")) | length) passed, \(map(select(.Test != null and .Action == "skip")) | length) skipped in \(map(.Package) | first)"' "$f"
done
jq -rj 'select(.Action == "build-output") | .Output' "$OUT"/*.json
failed="$(jq -r 'select(.Test != null and .Action == "fail") | "\(.Package) \(.Test)"' "$OUT"/*.json)"
if [ -n "$failed" ]; then
  echo; echo "FAILED:"
  echo "$failed" | while read -r k; do
    echo "--- $k"; grep -F "$k	" "$OUT/outputs.tsv" | head -1 | cut -f2 | jq -r .
  done
  rc=1
fi
skips="$(jq -r 'select(.Test != null and .Action == "skip") | "\(.Package) \(.Test)"' "$OUT"/*.json | sort)"
if [ -n "$skips" ]; then
  echo; echo "SKIPPED ($(echo "$skips" | wc -l)):"
  echo "$skips" | while read -r k; do
    why="$(grep -F "$k	" "$OUT/outputs.tsv" | head -1 | cut -f2 | jq -r . | grep -E '^ +[^ ]+_test\.go:[0-9]+:' | tail -1 | sed 's/^ *//')"
    echo "  $k: $why"
    case "$why" in
      *IPTVOS_TEST_DATABASE_URL*) echo "::error::database test skipped: $k ($why)"; echo dbskip >> "$OUT/dbskip" ;;
      *) [ -z "${GITHUB_ACTIONS:-}" ] || echo "::warning::test skipped: $k ($why)" ;;
    esac
  done
  [ ! -f "$OUT/dbskip" ] || rc=1
fi
exit "$rc"
