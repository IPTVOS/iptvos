#!/bin/sh
# Smoke test of the panel: builds iptv-core, starts it on a fresh database,
# seeds the basic and the demo data (seed.sh, seed-demo.sh, made-up names) and
# calls the main endpoints – the admin API, the player API, the playlist, the
# guide, the admin page – then stops it and drops the database.
#
#   IPTVOS_TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable \
#   IPTVOS_TEST_REDIS_ADDR=localhost:6379 scripts/smoke.sh
#
# The database URL is a Postgres server the script may create a database on
# (iptvos_smoke, dropped and made again on every run); the Redis server is the
# panel's cache (its database 15). SMOKE_PORT moves the panel
# off 18480. No stream server is enrolled: the panel carries on. The
# seed checks a few public test streams, so it needs the internet. Needs Go,
# Node, curl, psql and jq. Used by scripts/ci-panel.sh at the top of the repo.
set -eu
cd "$(dirname "$0")/.."
BASE="${IPTVOS_TEST_DATABASE_URL:?set IPTVOS_TEST_DATABASE_URL to a Postgres server the smoke test may create a database on}"
REDIS="${IPTVOS_TEST_REDIS_ADDR:?set IPTVOS_TEST_REDIS_ADDR to a Redis server (host:port)}"
PORT="${SMOKE_PORT:-18480}"
case "$BASE" in *\?*) QUERY="?${BASE#*\?}" ;; *) QUERY="" ;; esac
SERVER="${BASE%%\?*}"; SERVER="${SERVER%/*}"
DB=iptvos_smoke
PANEL="http://127.0.0.1:$PORT"
TOKEN="smoke-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
TMP="$(mktemp -d)"
pid=""
stop() {
  rc=$?
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  if [ "$rc" -ne 0 ] && [ -f "$TMP/core.log" ]; then echo "--- iptv-core log (last 60 lines)"; tail -n 60 "$TMP/core.log"; fi
  PGOPTIONS="-c client_min_messages=warning" psql -q "$BASE" -c "DROP DATABASE IF EXISTS $DB WITH (FORCE)" >/dev/null 2>&1 || true
  rm -rf "$TMP"
  exit "$rc"
}
trap stop EXIT
trap 'exit 1' INT TERM

PGOPTIONS="-c client_min_messages=warning" psql -q -v ON_ERROR_STOP=1 "$BASE" -c "DROP DATABASE IF EXISTS $DB WITH (FORCE)" -c "CREATE DATABASE $DB"
go build -o "$TMP/iptv-core" ./cmd/iptv-core
mkdir -p "$TMP/data"
(
  cd "$TMP"
  DATABASE_URL="$SERVER/$DB$QUERY" REDIS_ADDR="$REDIS" REDIS_DB=15 \
  ADMIN_TOKEN="$TOKEN" SECRET_KEY="$TOKEN-secret" \
  HTTP_ADDR="127.0.0.1:$PORT" DATA_DIR="$TMP/data" \
    exec ./iptv-core
) > "$TMP/core.log" 2>&1 &
pid=$!

i=0
until curl -fsS "$PANEL/healthz" >/dev/null 2>&1; do
  i=$((i + 1))
  kill -0 "$pid" 2>/dev/null || { echo "iptv-core stopped"; exit 1; }
  [ "$i" -lt 60 ] || { echo "iptv-core not up after 60 s"; exit 1; }
  sleep 1
done
echo "iptv-core up after ${i}s"

echo "== seed"
sh scripts/seed.sh "$PANEL" "$TOKEN" > "$TMP/seed.log" 2>&1 || { cat "$TMP/seed.log"; exit 1; }
SEED_START=$(date +%s)
sh scripts/seed-demo.sh "$PANEL" "$TOKEN" > "$TMP/seed-demo.log" 2>&1 || { cat "$TMP/seed-demo.log"; exit 1; }
echo "seed-demo.sh: $(($(date +%s) - SEED_START))s"

fails=0
# check <what> <jq test on the JSON> <curl arguments...>: the answer is 200 and the test is true
check() {
  what="$1" test="$2"; shift 2
  code="$(curl -sS -o "$TMP/body" -w '%{http_code}' "$@" || true)"
  if [ "$code" = 200 ] && jq -e "$test" "$TMP/body" >/dev/null 2>&1; then
    echo "ok   $what"
  else
    echo "FAIL $what: HTTP $code $(head -c 200 "$TMP/body" 2>/dev/null)"
    fails=$((fails + 1))
  fi
}
adm() { check "GET /api/admin/$1" "$2" -H "Authorization: Bearer $TOKEN" "$PANEL/api/admin/$1"; }
PLAYER="$PANEL/player_api.php?username=testuser&password=testpass"

echo "== admin API"
adm streams 'length > 70'
adm categories 'length > 10'
adm bouquets 'length >= 9'
adm packages 'length > 0'
adm lines 'length > 20'
adm accounts 'length >= 5'
adm customers 'length >= 3'
adm tickets '.items | length > 0'
adm dashboard '.total > 0'
adm settings '.values | type == "object"'
adm epg/sources '.stats.live_channels > 0'
echo "== player API"
check "player_api.php" '.user_info.auth == 1' "$PLAYER"
check "player_api.php get_live_categories" 'length > 0' "$PLAYER&action=get_live_categories"
check "player_api.php get_live_streams" 'length > 0' "$PLAYER&action=get_live_streams"
check "player_api.php get_vod_streams" 'length > 0' "$PLAYER&action=get_vod_streams"
echo "== playlist, guide, pages"
code="$(curl -sS -o "$TMP/body" -w '%{http_code}' "$PANEL/get.php?username=testuser&password=testpass&type=m3u_plus&output=ts" || true)"
if [ "$code" = 200 ] && head -1 "$TMP/body" | grep -q '^#EXTM3U' && grep -q '^#EXTINF' "$TMP/body"; then echo "ok   get.php (M3U)"; else echo "FAIL get.php: HTTP $code"; fails=$((fails + 1)); fi
code="$(curl -sS -o "$TMP/body" -w '%{http_code}' "$PANEL/xmltv.php?username=testuser&password=testpass" || true)"
if [ "$code" = 200 ] && grep -q '<tv' "$TMP/body"; then echo "ok   xmltv.php"; else echo "FAIL xmltv.php: HTTP $code"; fails=$((fails + 1)); fi
for p in /admin/ /account /api/status; do
  code="$(curl -sS -o /dev/null -w '%{http_code}' "$PANEL$p" || true)"
  if [ "$code" = 200 ]; then echo "ok   GET $p"; else echo "FAIL GET $p: HTTP $code"; fails=$((fails + 1)); fi
done

if grep -q '"level":"ERROR"' "$TMP/core.log"; then
  echo "== errors in the iptv-core log (not failing the run)"
  grep '"level":"ERROR"' "$TMP/core.log" | jq -r '.msg' 2>/dev/null | sort | uniq -c | head -20
fi
[ "$fails" -eq 0 ] || { echo "smoke: $fails checks failed"; exit 1; }
echo "smoke: ok"
