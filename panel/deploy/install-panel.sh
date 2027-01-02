#!/usr/bin/env bash
# IPTV OS one-line installer: the panel, its database (PostgreSQL), cache
# (Redis), the stream agent and HTTPS (Caddy) on one Ubuntu server, as native
# systemd services (no Docker).
#
#   curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash
#   curl -fsSL …/install-panel.sh | sudo bash -s -- --domain panel.example.com --email you@example.com
#
# Ubuntu 26.04 LTS (recommended) or 24.04 LTS, amd64 or arm64. It asks for
# nothing it can choose itself and never for a password of the server. The
# release is downloaded from GitHub (or --base-url, a mirror with the same
# layout) and verified with the release signing key below; a changed or
# unsigned file is refused. While the repository is private,
# --release-token-file gives a GitHub token that can read its releases (kept
# root-only in /etc/iptvos/release-token; docs/release.md). Running it again is safe: secrets, data and the
# database are kept; a newer release is installed as an update.
#
# On a fresh install the stream engine starts automatically and the agent of this server
# ("Main" on the Servers page) enrolls by itself; nothing is edited by hand
# (later: sudo iptvos engine on <address>). The run goes through numbered
# steps; one that fails names itself and the next step to take. At the end
# the panel and the stream engine are checked separately. Exit codes: 0 both
# ready (or the engine left off), 3 the panel is ready and the stream engine
# is not, 2 an unknown option, anything else: a step failed.
#
# Options: see usage below. deploy/README.md describes what is installed where.
set -euo pipefail

DEFAULT_BASE="https://github.com/IPTVOS/iptvos/releases"
BASE_URL="" CHANNEL="" VERSION="" PACKAGE="" TOKEN_FILE="" DOMAIN="" EMAIL="" IP="" RESTORE="" NO_FIREWALL=0 DRY=0
APP=/opt/iptvos
DATA=/var/lib/iptvos
# The release signing key (Ed25519). Must equal deploy/release-signing.pub
# (deploy/test/installer-test.sh checks it).
PUBKEY='-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEA+IeKGXhGwG6yYBZf4kBLrF10csqHoZ0iw4mc7n95O+Y=
-----END PUBLIC KEY-----'

usage() {
  cat <<'EOF'
Usage: install-panel.sh [options]   (as root)
  --channel stable|beta   release channel (default: stable; beta while no stable release exists)
  --version <x.y.z>       install this version instead of the channel's newest
  --package <file>        install a downloaded package (SHA256SUMS and SHA256SUMS.sig next to it)
  --base-url <url>        a mirror of the releases (same layout as GitHub's)
  --release-token-file <file>
                          a GitHub token (fine-grained, Contents: read) for the releases while the
                          repository is private; kept in /etc/iptvos/release-token (root only)
  --domain <name>         the panel's domain, with HTTPS (the DNS record must point here)
  --email <address>       e-mail for the certificate's expiry notices
  --ip <address>          override the address detected for load balancers (e.g. behind NAT)
  --restore <file>        restore a backup made in the panel (asks for its passphrase)
  --no-firewall           leave ufw alone
  --dry-run               check the server and show what would be done; change nothing
  -h, --help              this text
EOF
}
while [ $# -gt 0 ]; do
  case "$1" in
    --channel) CHANNEL="${2:-}"; shift 2 ;;
    --version) VERSION="${2:-}"; shift 2 ;;
    --package) PACKAGE="${2:-}"; shift 2 ;;
    --base-url) BASE_URL="${2%/}"; shift 2 ;;
    --release-token-file) TOKEN_FILE="${2:-}"; shift 2 ;;
    --domain) DOMAIN="${2:-}"; shift 2 ;;
    --email) EMAIL="${2:-}"; shift 2 ;;
    --ip) IP="${2:-}"; [ -n "$IP" ] || { echo "--ip needs an address" >&2; exit 2; }; shift 2 ;;
    --restore) RESTORE="${2:-}"; shift 2 ;;
    --no-firewall) NO_FIREWALL=1; shift ;;
    --dry-run) DRY=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

say() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m!!\033[0m %s\n' "$*" >&2; }
plan() { printf '  - %s\n' "$*"; }
# The run's steps: a failure names the step and the one next step to take.
# Nothing secret goes into these lines.
STEP=0 STEPS=7 STAGE="" NEXT="" TOLD=0 TMP=""
stage() { # stage TITLE NEXT-STEP-IF-IT-FAILS
  STEP=$((STEP + 1)); STAGE="$1"; NEXT="$2"
  printf '\033[1;34m==>\033[0m [%d/%d] %s\n' "$STEP" "$STEPS" "$STAGE"
}
failed_step() {
  TOLD=1
  [ -n "$STAGE" ] || return 0
  printf '   Failed in step %d/%d: %s\n' "$STEP" "$STEPS" "$STAGE" >&2
  [ -z "$NEXT" ] || printf '   Next step: %s\n' "$NEXT" >&2
}
die() { printf '\033[1;31mxx\033[0m %s\n' "$*" >&2; failed_step; exit 1; }
# a command that fails on its own (set -e) gets the same two lines
# shellcheck disable=SC2317,SC2329 # run by the EXIT trap
finish() {
  local rc=$?
  [ -z "$TMP" ] || rm -rf "$TMP"
  if [ "$rc" != 0 ] && [ "$TOLD" = 0 ] && [ -n "$STAGE" ]; then
    printf '\033[1;31mxx\033[0m a command of this step failed (exit %d)\n' "$rc" >&2
    failed_step
  fi
}
trap finish EXIT
valid_ipv4() {
  local IFS=. o n=0
  [[ "$1" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]] || return 1
  for o in $1; do
    [ "$((10#$o))" -le 255 ] || return 1
    [ "${#o}" = 1 ] || [ "${o#0}" = "$o" ] || return 1   # no leading zero (read as octal elsewhere)
    n=$((n + 1))
  done
  [ "$n" = 4 ]
}
# an IPv4 or IPv6 address or a DNS name (as `iptvos engine on` takes it)
valid_address() {
  if [[ "$1" =~ ^[0-9.]+$ ]]; then valid_ipv4 "$1"; return; fi
  if [[ "$1" == *:* ]]; then # IPv6: hex groups, at most 8, "::" at most once
    local c="${1//[^:]/}"
    [[ "$1" =~ ^[0-9A-Fa-f:]{2,39}$ ]] && [[ "$1" =~ [0-9A-Fa-f] ]] && [[ "$1" != *:::* ]] && [[ "$1" != *::*::* ]] &&
      ! [[ "$1" =~ [0-9A-Fa-f]{5} ]] && [[ "$1" != :[!:]* ]] && [[ "$1" != *[!:]: ]] &&
      [ "${#c}" -ge 2 ] && [ "${#c}" -le 7 ] && { [[ "$1" == *::* ]] || [ "${#c}" = 7 ]; }
    return
  fi
  [ "${#1}" -le 253 ] && [[ "$1" =~ ^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*\.[A-Za-z]{2,}$ ]]
}
valid_version() { [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; }

# ---- the release source (the same lines in install-panel.sh and panel/iptvos) ----
# rel_get BASE PATH FILE: BASE/download/PATH (v<version>/<file> or
# channels/<channel>[.sig]) into FILE. Returns 0; 4 when it is not published;
# 1 when it cannot be read (the reason on stderr). Without the release token
# it is the public address, as always. With it ($RELEASE_TOKEN, root only:
# the repository is private until the owner makes it public) and a GitHub
# address (https://github.com/<owner>/<repo>/releases) the file comes through
# GitHub's API: the release by its tag, the asset by its name, the asset's
# bytes with the token; the redirect to GitHub's storage is followed without
# the token. The token goes from its file into a header file (0600) that only
# curl reads: never on a command line, never printed. The signatures are
# checked as without it: the token only gets the bytes.
# (TestReleaseSourceSame keeps both copies equal.)
RELEASE_TOKEN="${IPTVOS_RELEASE_TOKEN:-/etc/iptvos/release-token}"
GITHUB_API="${IPTVOS_GITHUB_API:-https://api.github.com}"
# HTTPS only; plain HTTP only for a test's stand-ins (IPTVOS_TEST_ALLOW_HTTP=1)
REL_PROTO='=https'
if [ "${IPTVOS_TEST_ALLOW_HTTP:-}" = 1 ]; then REL_PROTO='=https,http'; fi
rel_repo() { # BASE -> owner/repo of a GitHub releases address
  [[ "$1" =~ ^https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/releases$ ]] && echo "${BASH_REMATCH[1]}"
}
rel_private() { [ -s "$RELEASE_TOKEN" ] && [ -n "$(rel_repo "$1")" ]; }
# rel_token_ok FILE: one GitHub token (github_pat_…, ghp_…), nothing else
rel_token_ok() { local v; v="$(tr -d '[:space:]' < "$1")"; [[ "$v" =~ ^[A-Za-z0-9_]{20,255}$ ]]; }
# rel_token_put FILE: keep the token as $RELEASE_TOKEN (root, 0600)
rel_token_put() {
  install -d -m 755 "$(dirname "$RELEASE_TOKEN")"
  ( umask 077; tr -d '[:space:]' < "$1" > "$RELEASE_TOKEN.new" )
  chown root:root "$RELEASE_TOKEN.new" 2>/dev/null || true
  chmod 600 "$RELEASE_TOKEN.new" && mv -f "$RELEASE_TOKEN.new" "$RELEASE_TOKEN"
}
# rel_auth DIR: DIR/auth, the header with the token (0600)
rel_auth() { ( umask 077; { printf 'Authorization: Bearer '; tr -d '[:space:]' < "$RELEASE_TOKEN"; printf '\n'; } > "$1/auth" ); }
# rel_api DIR URL OUT: a GET of GitHub's API with the token; the HTTP status on stdout
rel_api() { curl -sS --proto "$REL_PROTO" --max-time 60 -H @"$1/auth" -H 'Accept: application/vnd.github+json' -H 'X-GitHub-Api-Version: 2022-11-28' -o "$3" -w '%{http_code}' "$2" 2>/dev/null || true; }
rel_why() { # HTTP status of GitHub's API -> the reason
  case "$1" in
    401) echo "GitHub refused the release token (expired or revoked?): sudo iptvos release-token set <file>" ;;
    403|429) echo "GitHub refused the request (HTTP $1: the token lacks Contents: read, or the rate limit)" ;;
    000) echo "GitHub's API cannot be reached ($GITHUB_API)" ;;
    *) echo "GitHub's API answered HTTP $1" ;;
  esac
}
rel_get() (
  set +e
  base="$1" path="$2" out="$3"
  if ! rel_private "$base"; then
    code="$(curl -sS -L --proto "$REL_PROTO" --proto-redir "$REL_PROTO" --max-time 900 -o "$out" -w '%{http_code}' "$base/download/$path" 2>/dev/null)" || code="cut off ($code)" # the answer may be 200 and the file half there
    case "$code" in 200) exit 0 ;; 404) exit 4 ;; *) exit 1 ;; esac
  fi
  command -v jq >/dev/null || { echo "jq is needed to read the releases with the release token (apt-get install jq)" >&2; exit 1; }
  repo="$(rel_repo "$base")" tag="${path%%/*}" asset="${path#*/}"
  d="$(mktemp -d)" || exit 1
  trap 'rm -rf "$d"' EXIT
  rel_auth "$d" || exit 1
  code="$(rel_api "$d" "$GITHUB_API/repos/$repo/releases/tags/$tag" "$d/release.json")"
  case "$code" in
    200) ;;
    404) exit 4 ;; # no such release (or, the same answer, the token cannot read the repository: iptvos release-token status)
    *) rel_why "$code" >&2; exit 1 ;;
  esac
  id="$(jq -r --arg n "$asset" 'first(.assets[]? | select(.name == $n) | .id) // empty' "$d/release.json" 2>/dev/null)"
  [[ "$id" =~ ^[0-9]+$ ]] || exit 4
  # the asset: GitHub answers with a redirect to its storage, which gets no token
  res="$(curl -sS --proto "$REL_PROTO" --max-time 900 -H @"$d/auth" -H 'Accept: application/octet-stream' -H 'X-GitHub-Api-Version: 2022-11-28' \
    -o "$out" -w '%{http_code} %{redirect_url}' "$GITHUB_API/repos/$repo/releases/assets/$id" 2>/dev/null)" || { echo "the download of $asset was cut off" >&2; exit 1; }
  case "${res%% *}" in
    200) exit 0 ;;
    301|302|303|307|308) ;;
    404) exit 4 ;;
    *) rel_why "${res%% *}" >&2; exit 1 ;;
  esac
  loc="${res#* }"
  { [ -n "$loc" ] && [ "$loc" != "${res%% *}" ]; } || { echo "GitHub's API sent a redirect without an address" >&2; exit 1; }
  code="$(curl -sS -L --proto "$REL_PROTO" --proto-redir "$REL_PROTO" --max-time 900 -o "$out" -w '%{http_code}' "$loc" 2>/dev/null)" || { echo "the download of $asset was cut off" >&2; exit 1; }
  [ "$code" = 200 ] && exit 0
  echo "GitHub's storage answered HTTP $code for $asset" >&2
  exit 1
)
# ---- end of the release source ----

# ---- options -----------------------------------------------------------------------------
# an installed panel: a release and its database. A first install that ended
# before the database is still a first install.
EXISTING=""
[ -f "$APP/current/VERSION" ] && [ -x "$APP/current/bin/iptv-core" ] && [ -f "$DATA/db/PG_VERSION" ] && EXISTING="$(cat "$APP/current/VERSION")"
# what an earlier run was told stays unless told otherwise (its release
# channel, its mirror), also one that did not reach its end
kept() { { grep "^$1=" "$APP/.env" 2>/dev/null || true; } | head -1 | cut -d= -f2-; }
# a panel whose release is gone (an installer killed while it put it in place
# once more): its settings and database are there, current names the version
MISSING=""
if [ -L "$APP/current" ] && [ ! -x "$APP/current/bin/iptv-core" ] && [ -n "$(kept ADMIN_TOKEN)" ] && [ -f "$DATA/db/PG_VERSION" ]; then
  MISSING="$(basename "$(readlink "$APP/current")")"; MISSING="${MISSING%.previous}"
  if valid_version "${MISSING%+modules}"; then EXISTING="${MISSING%+modules}"; else MISSING=""; fi
fi
[ -n "$CHANNEL" ] || CHANNEL="$(kept UPDATE_CHANNEL)"
[ -n "$BASE_URL" ] || BASE_URL="$(kept UPDATE_URL)"
[ -n "$BASE_URL" ] || BASE_URL="$DEFAULT_BASE"
# dev (K-247, #195): our development channel, for our own test servers
[ -z "$CHANNEL" ] || [[ "$CHANNEL" =~ ^(stable|beta|dev)$ ]] || die "--channel: stable, beta or dev"
[ -z "$VERSION" ] || valid_version "$VERSION" || die "--version: a version like 2.0.0 or 2.0.0-beta.1"
[ -z "$DOMAIN" ] || [[ "$DOMAIN" =~ ^[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]] || die "invalid domain: $DOMAIN"
[ -z "$EMAIL" ] || [[ "$EMAIL" =~ ^[^@[:space:]]+@[^@[:space:]]+\.[A-Za-z0-9-]+$ ]] || die "invalid e-mail: $EMAIL"
if [ -n "$IP" ]; then
  valid_address "$IP" || die "--ip: an IP address or a DNS name, without port or http:// (got: $IP)"
  case "$IP" in 127.*.*.* | 0.*.*.* | ::1 | :: | 0:0:0:0:0:0:0:1 | 0:0:0:0:0:0:0:0)
    ! { valid_ipv4 "$IP" || [[ "$IP" == *:* ]]; } || die "--ip: $IP is this server itself; load balancers need an address they can reach" ;;
  esac
fi
[[ "$BASE_URL" =~ ^https?://[^[:space:]]+$ ]] || die "invalid --base-url: $BASE_URL"
if [ -n "$PACKAGE" ]; then
  [ -f "$PACKAGE" ] || die "no such package: $PACKAGE"
  PACKAGE="$(readlink -f "$PACKAGE")"
fi
if [ -n "$TOKEN_FILE" ]; then
  { [ -f "$TOKEN_FILE" ] && [ -r "$TOKEN_FILE" ]; } || die "cannot read the release token file: $TOKEN_FILE"
  rel_token_ok "$TOKEN_FILE" || die "$TOKEN_FILE does not hold one GitHub token (github_pat_… or ghp_…)"
  [ -n "$(rel_repo "$BASE_URL")" ] || warn "--release-token-file is used for GitHub's releases only, not for $BASE_URL"
fi
if [ -n "$RESTORE" ]; then
  { [ -f "$RESTORE" ] && [ -r "$RESTORE" ]; } || die "cannot read the backup: $RESTORE"
  RESTORE="$(readlink -f "$RESTORE")"
fi

# ---- pre-flight (read only) ---------------------------------------------------------------
# IPTVOS_OS_RELEASE: another os-release file (tests only). IPTVOS_TEST_ALLOW:
# checks (systemd, ram, disk, ports, root) that only warn – honoured with
# --dry-run only, so it can never weaken a real installation.
FAILED=0
allowed() { [ "$DRY" = 1 ] && case ",${IPTVOS_TEST_ALLOW:-}," in *",$1,"*) return 0 ;; esac; return 1; }
fail() { # fail CHECK MESSAGE
  if allowed "$1"; then warn "$2 (allowed for this test)"; return 0; fi
  printf '\033[1;31mxx\033[0m %s\n' "$2" >&2; FAILED=1
}
# listening: the TCP ports in LISTEN state (from /proc: no tools needed)
listening() {
  local h
  cat /proc/net/tcp /proc/net/tcp6 2>/dev/null | awk '$4 == "0A" { n = split($2, a, ":"); print a[n] }' | sort -u |
    while read -r h; do printf '%d\n' "0x$h"; done
}
port_used() { grep -qx "$1" <<< "$(listening)"; }
ours() { command -v systemctl >/dev/null && systemctl is-active -q "$1" 2>/dev/null; }

# Ask the local routing table only. No request leaves the machine.
detect_address() {
  local a
  while read -r a; do
    case "$a" in
      ""|0.*|127.*|169.254.*|::|::1|fe[89ab]*:*|ff*:*|*%*) continue ;;
    esac
    if valid_ipv4 "$a" || { [[ "$a" == *:* ]] && valid_address "$a"; }; then
      echo "$a"; return 0
    fi
  done < <(
    for target in 1.1.1.1 2606:4700:4700::1111; do
      ip route get "$target" 2>/dev/null | awk '{for(i=1;i<NF;i++) if ($i=="src") print $(i+1)}' || true
    done
    hostname -I 2>/dev/null | awk '{for(i=1;i<=NF;i++) print $i}' || true
  )
  return 1
}

preflight() {
  stage "Checking the server" "fix what is marked xx above, then run the installer again (nothing was changed)"
  [ "$(id -u)" -eq 0 ] || fail root "run as root: curl -fsSL …/install-panel.sh | sudo bash"
  [ -d /run/systemd/system ] || fail systemd "systemd is not running (a container or an unusual init) – the panel runs as systemd services"
  local osr="${IPTVOS_OS_RELEASE:-/etc/os-release}" id ver
  [ -r "$osr" ] || die "cannot read $osr"
  # the os-release file of this server (or of a test)
  # shellcheck disable=SC1090
  id="$(. "$osr" && echo "${ID:-}")"
  # shellcheck disable=SC1090
  ver="$(. "$osr" && echo "${VERSION_ID:-}")"
  if [ "$id" != ubuntu ]; then
    fail os "Ubuntu 26.04 or 24.04 is required (found ${id:-unknown} ${ver:-})"
  else
    case "$ver" in
      26.04) say "Ubuntu 26.04 (recommended)" ;;
      24.04) say "Ubuntu 24.04 (supported; 26.04 is recommended)" ;;
      *) fail os "Ubuntu 26.04 (recommended) or 24.04 is required (found Ubuntu ${ver:-?})" ;;
    esac
  fi
  case "$(uname -m)" in
    x86_64) ARCH=amd64 ;; aarch64|arm64) ARCH=arm64 ;;
    *) ARCH="$(uname -m)"; fail arch "amd64 or arm64 is required (found $ARCH)" ;;
  esac
  local mem; mem="$(awk '/^MemTotal:/ { print int($2 / 1024) }' /proc/meminfo)"
  # the system keeps some of it for itself: a server sold with 2 GB tells less
  if [ "$mem" -lt 1800 ]; then fail ram "at least 2 GB of memory are needed (found $mem MB)"
  elif [ "$mem" -lt 3600 ]; then warn "$mem MB of memory: enough to start, 4 GB or more are recommended"
  else say "Memory: $mem MB"; fi
  local d=/var/lib free
  free="$(df -Pm "$d" | awk 'NR == 2 { print $4 }')"
  if [ -n "$EXISTING" ] && [ "$free" -ge 3072 ]; then say "Disk: $((free / 1024)) GB free under $d"   # its data is there already
  elif [ -n "$EXISTING" ]; then fail disk "at least 3 GB must be free under $d (found $free MB): delete old backups or enlarge the disk"
  elif [ "$free" -lt 20480 ]; then fail disk "at least 20 GB must be free under $d (found $((free / 1024)) GB)"
  elif [ "$free" -lt 40960 ]; then warn "$((free / 1024)) GB free under $d: 40 GB or more are recommended"
  else say "Disk: $((free / 1024)) GB free under $d"; fi
  local p
  for p in 80 443; do
    if port_used "$p" && ! ours iptvos-web; then fail ports "port $p is in use by another program (the panel needs 80 and 443)"; fi
  done
  if [ -z "$EXISTING" ] && [ ! -x "$APP/current/bin/iptv-core" ]; then
    for p in 8444 8445; do
      if port_used "$p"; then fail ports "port $p is in use by another program (streaming needs 8444 and 8445)"; fi
    done
  fi
  for p in 5432:iptvos-db 6379:iptvos-cache 8080:iptvos-core 8090:iptvos-agent; do
    if port_used "${p%%:*}" && ! ours "${p#*:}"; then fail ports "port ${p%%:*} is in use by another program (the panel needs it on 127.0.0.1)"; fi
  done
  if [ -f "$APP/docker-compose.yml" ] && [ ! -L "$APP/current" ]; then
    fail existing "this server runs a Docker-based IPTV OS – install on a fresh server"
  fi
  if [ -n "$MISSING" ]; then warn "the program files of IPTV OS $EXISTING are missing ($APP/current): they are installed again, the panel's data stays"
  elif [ -L "$APP/current" ] && [ ! -x "$APP/current/bin/iptv-core" ]; then
    fail existing "$APP holds a streaming server (edge), not a panel – install on a fresh server"
  fi
  # it had a database when the host command set up the panel's role there
  # (DB_APP, DB_APP_PASSWORD) or the panel ran: only that writes files into its
  # folder. SECRET_KEY and a release alone are a first install that was cut off.
  if [ ! -f "$DATA/db/PG_VERSION" ] && [ -n "$(kept ADMIN_TOKEN)" ] &&
    { [ -n "$(kept DB_APP)$(kept DB_APP_PASSWORD)" ] || [ -n "$(find "$DATA/core" -type f -print -quit 2>/dev/null)" ]; }; then
    fail existing "a panel is installed here, but its database is not in $DATA/db – is its disk mounted? Mount it, then run the installer again. Only if the database is lost for good: move $APP/.env away, and the installer sets up a new panel (--restore brings a backup back)"
  fi
  [ "$FAILED" = 0 ] || die "the server does not meet the requirements above"
}
preflight

ADDR="$(detect_address || true)"
AUTO_HOST=""
if [ -z "$EXISTING$RESTORE$IP$DOMAIN$(kept ENGINE_LINK_HOST)$(kept DOMAIN)" ] && { [ ! -s "$APP/.env" ] || [ ! -f "$DATA/db/PG_VERSION" ]; }; then
  [ -n "$ADDR" ] || die "No usable server address found. Check networking or supply --ip with this server's reachable address."
  AUTO_HOST="$ADDR"
  say "Streaming address: $AUTO_HOST (detected locally). Behind NAT, check reachability before adding load balancers."
fi

if [ "$DRY" = 1 ]; then
  say "Dry run: nothing is changed. The installation would:"
  plan "install from Ubuntu: postgresql, redis-server, ffmpeg, curl, jq, openssl, ca-certificates$([ "$NO_FIREWALL" = 1 ] || echo ', ufw')"
  if [ -n "$PACKAGE" ]; then plan "verify $PACKAGE with SHA256SUMS and SHA256SUMS.sig next to it (release signing key)"
  else
    [ -z "$TOKEN_FILE" ] || plan "keep the release token in $RELEASE_TOKEN (root only) and read the releases through GitHub's API with it"
    plan "read the release channel ${CHANNEL:-stable} at $BASE_URL/download/channels/ (signed)${VERSION:+ – or take version $VERSION}"
    plan "download iptvos-panel-<version>-linux-$ARCH.tar.gz, SHA256SUMS and SHA256SUMS.sig from $BASE_URL/download/v<version>/ and verify them"
  fi
  if [ -n "$EXISTING" ]; then plan "keep the installed panel $EXISTING, its secrets, data and database; install a newer release as an update"
  else
    plan "unpack the release to $APP/releases/<version> and point $APP/current to it"
    plan "keep the release files (both architectures) in $APP/dist/<version> for the load balancers, which get the release from this server only"
    plan "write random secrets to $APP/.env (mode 600) and create the database in $DATA/db"
  fi
  [ -z "$RESTORE" ] || plan "restore the backup $RESTORE (its passphrase is asked for)"
  plan "start the services iptvos-db, iptvos-cache, iptvos-core, iptvos-agent, iptvos-web"
  if [ -n "$EXISTING" ] && [ -n "$IP" ]; then plan "set the stream engine's address to $IP and enroll the agent of this server (Main) for it – unless a newer release is installed: an update keeps the panel as it is"
  elif [ -n "$EXISTING" ]; then plan "keep the stream engine as it is (sudo iptvos engine on <address> switches it on)"
  elif [ -n "$IP$DOMAIN$AUTO_HOST" ]; then
    plan "switch the stream engine on for ${IP:-${DOMAIN:-$AUTO_HOST}} (control port 8444, mutual TLS) and enroll the agent of this server (Main) by itself"
  else
    plan "keep the existing or restored streaming configuration"
  fi
  plan "check the panel and the stream engine separately and print the next step if one is not ready"
  plan "give the stream agent a VOD library, cache, Watch Folders and a recording directory on the disk with the most free space (what it has stays)"
  [ "$NO_FIREWALL" = 1 ] || plan "firewall (ufw, added to the rules there): SSH, 80, 443, 8444 and 8445 (the stream servers' link and relays), 8890/udp and 1935 (own encoders over SRT and RTMP)"
  plan "print the panel's address${DOMAIN:+ (https://$DOMAIN)}$([ -n "$EXISTING" ] || echo ' and the setup token, once')"
  exit 0
fi

# one at a time with an update and a restore (the host command's
# one_at_a_time; what this script runs from there comes with the lock, fd 9)
install -d -m 755 "$APP"
NEXT=""
exec 9> "$APP/update.lock"
flock -n 9 || die "an update, a restore or another installation runs on this server – wait for it to end, then run the installer again (nothing was changed)"

# ---- packages ------------------------------------------------------------------------------
stage "Installing packages from Ubuntu (PostgreSQL, Redis, FFmpeg)" "check that this server reaches Ubuntu's package servers (apt-get update), then run the installer again"
export DEBIAN_FRONTEND=noninteractive
# a fresh server installs Ubuntu's own updates right after its first start and
# holds apt's locks meanwhile: wait for it, at most 5 minutes each
# (DPkg::Lock::Timeout waits for dpkg's own locks only, not for those of the
# package lists and of the packages' folder)
apt_wait() { # apt_wait ARGUMENTS…: apt-get
  local out i start=$SECONDS
  for i in $(seq 1 "${IPTVOS_APT_TRIES:-30}"); do
    if out="$(LC_ALL=C apt-get "$@" 2>&1)"; then return 0; fi
    { grep -q 'Could not get lock' <<< "$out" && [ $((SECONDS - start)) -lt 300 ]; } || break
    [ "$i" != 1 ] || say "Ubuntu installs its own updates on this server: waiting for them (at most 5 minutes)"
    sleep 10
  done
  printf '%s\n' "$out" >&2
  return 100
}
apt_install() { apt_wait -o DPkg::Lock::Timeout=300 install -y -qq --no-install-recommends "$@"; }
apt_wait update -qq
apt_install ca-certificates curl jq openssl postgresql-common
# no default cluster: IPTV OS runs its own database service on $DATA/db
mkdir -p /etc/postgresql-common
if grep -q '^create_main_cluster' /etc/postgresql-common/createcluster.conf 2>/dev/null; then
  sed -i 's/^create_main_cluster.*/create_main_cluster = false/' /etc/postgresql-common/createcluster.conf
else
  echo 'create_main_cluster = false' >> /etc/postgresql-common/createcluster.conf
fi
pkgs=(postgresql redis-server ffmpeg)
[ "$NO_FIREWALL" = 1 ] || pkgs+=(ufw)
apt_install "${pkgs[@]}"
systemctl disable -q --now redis-server postgresql 2>/dev/null || true
PGVER="$(find /usr/lib/postgresql -mindepth 1 -maxdepth 1 -printf '%f\n' | grep -E '^[0-9]+$' | sort -n | tail -1)"
[ -n "$PGVER" ] || die "PostgreSQL was not installed"
if [ -f "$DATA/db/PG_VERSION" ]; then PGVER="$(cat "$DATA/db/PG_VERSION")"; fi
PGBIN="/usr/lib/postgresql/$PGVER/bin"
[ -x "$PGBIN/postgres" ] || die "PostgreSQL $PGVER (the version of the existing database) is not installed"

# ---- user and folders ----------------------------------------------------------------------
id iptvos >/dev/null 2>&1 || useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin iptvos
install -d -m 755 "$APP" "$APP/releases" "$APP/bin" "$DATA" /etc/iptvos
install -d -m 700 "$DATA/backups"
install -d -m 700 -o postgres -g postgres "$DATA/db"
install -d -m 750 -o redis -g redis "$DATA/redis"
install -d -m 750 -o iptvos -g iptvos "$DATA/core" "$DATA/caddy" "$DATA/agent"
# the trust anchor is this installer's key (also for `iptvos update` later)
# the release token (a private repository): root only, never printed
[ -z "$TOKEN_FILE" ] || rel_token_put "$TOKEN_FILE"
printf '%s\n' "$PUBKEY" > "$APP/release-signing.pub.new" && chmod 644 "$APP/release-signing.pub.new" && mv -f "$APP/release-signing.pub.new" "$APP/release-signing.pub"

# ---- the release -----------------------------------------------------------------------------
if [ -n "$PACKAGE" ]; then
  stage "Verifying the release package (signature, checksum)" "use the package, SHA256SUMS and SHA256SUMS.sig exactly as published, then run the installer again; a file that fails the check is never installed"
else
  stage "Downloading and verifying the release (signature, checksum)" "check that this server reaches $BASE_URL, then run the installer again; a file that fails the check is never installed"
fi
mkdir -p /root/iptvos-install
TMP="$(mktemp -d /root/iptvos-install/.get.XXXXXX)"   # not /tmp: may be small (RAM) or noexec (removed by finish)
verify() { openssl pkeyutl -verify -pubin -inkey "$APP/release-signing.pub" -rawin -in "$1" -sigfile "$2" >/dev/null 2>&1; }
# get PATH FILE (below $BASE_URL/download/): 0 ok, 4 not published (404), else unreachable
get() { rel_get "$BASE_URL" "$1" "$2"; }
channel_version() { # CHANNEL -> version on stdout; 4 when the channel is not published
  local rc=0
  get "channels/$1" "$TMP/channel" || rc=$?
  [ "$rc" = 0 ] || return "$rc"
  get "channels/$1.sig" "$TMP/channel.sig" || die "the channel $1 has no signature – refusing it"
  verify "$TMP/channel" "$TMP/channel.sig" || die "the channel file is not signed with the release key – refusing it"
  head -1 "$TMP/channel" | tr -d '[:space:]'
}

if [ -n "$PACKAGE" ]; then
  PKGDIR="$(dirname "$PACKAGE")"; PKG="$(basename "$PACKAGE")"
  cp "$PACKAGE" "$TMP/"
  cp "$PKGDIR/SHA256SUMS" "$PKGDIR/SHA256SUMS.sig" "$TMP/" 2>/dev/null || die "SHA256SUMS and SHA256SUMS.sig must lie next to $PACKAGE"
else
  if [ -n "$MISSING" ] && [ -z "$VERSION" ]; then VERSION="$EXISTING"; fi
  if [ -z "$VERSION" ]; then
    rc=0; VERSION="$(channel_version "${CHANNEL:-stable}")" || rc=$?
    if [ "$rc" = 4 ] && [ -z "$CHANNEL" ]; then
      say "No stable release is published yet: taking the beta channel"
      CHANNEL=beta; rc=0; VERSION="$(channel_version beta)" || rc=$?
    fi
    [ "$rc" = 0 ] || die "cannot read the release channel ${CHANNEL:-stable} at $BASE_URL"
    valid_version "$VERSION" || die "invalid version in the channel file: $VERSION"
  fi
  PKG="iptvos-panel-$VERSION-linux-$ARCH.tar.gz"
  say "IPTV OS $VERSION"
  for f in SHA256SUMS SHA256SUMS.sig "$PKG"; do
    get "v$VERSION/$f" "$TMP/$f" || die "download failed: $BASE_URL/download/v$VERSION/$f"
  done
fi
CHANNEL="${CHANNEL:-stable}"
verify "$TMP/SHA256SUMS" "$TMP/SHA256SUMS.sig" || die "the release is not signed with the release key – refusing it"
line="$(awk -v n="$PKG" '$2 == n || $2 == "*" n' "$TMP/SHA256SUMS" | head -1)"
[ -n "$line" ] || die "$PKG is not listed in the signed SHA256SUMS"
(cd "$TMP" && printf '%s\n' "$line" | sha256sum -c --quiet -) || die "checksum mismatch – the download is damaged or changed"
say "Signature verified"
mkdir -p "$TMP/x"
tar -C "$TMP/x" -xzf "$TMP/$PKG"
SRC="$(find "$TMP/x" -maxdepth 2 -name VERSION -printf '%h\n' | head -1)"
{ [ -n "$SRC" ] && [ -x "$SRC/bin/iptv-core" ] && [ -x "$SRC/bin/iptv-agent" ] && [ -x "$SRC/iptvos" ]; } || die "not an IPTV OS panel package: $PKG"
NEW="$(cat "$SRC/VERSION")"
valid_version "$NEW" || die "invalid version in $PKG"
[ "$(cat "$SRC/ARCH" 2>/dev/null)" = "$ARCH" ] || die "$PKG is not built for this server ($ARCH)"

if [ -n "$MISSING" ] && [ "$NEW" != "$EXISTING" ]; then
  die "the program files of IPTV OS $EXISTING are missing: install IPTV OS $EXISTING first (without --package and --version), then update"
fi

# the package with modules stays unless a package is given
KEEP_MODULES=0
if [ -n "$EXISTING" ] && [ -z "$PACKAGE" ] && [ "$(cat "$APP/current/EDITION" 2>/dev/null || true)" = modules ]; then KEEP_MODULES=1; fi

# A newer release on an installed panel is an update (database dump first,
# switch back when it does not come up, the agent by handover).
if [ -n "$EXISTING" ] && [ "$NEW" != "$EXISTING" ]; then
  # shellcheck disable=SC1091 # the package's host command: its newer() only
  IPTVOS_LIB_ONLY=1 . "$SRC/iptvos"
  newer "$NEW" "$EXISTING" || die "IPTV OS $EXISTING is installed; $NEW is older – refusing"
  say "IPTV OS $EXISTING is installed: updating to $NEW"
  [ -z "$DOMAIN$RESTORE" ] || warn "an update keeps the panel as it is: --domain and --restore are not applied (iptvos domain, iptvos restore)"
  [ -z "$IP" ] || warn "an update keeps the panel as it is: --ip is not applied (sudo iptvos engine on $IP)"
  STEPS=4
  stage "Updating IPTV OS $EXISTING to $NEW" "sudo iptvos logs core, then sudo iptvos check (an update that does not come up switches back by itself)"
  # a panel with the package with modules gets that package (its own command
  # fetches it), not the open one downloaded here
  if [ "$KEEP_MODULES" = 1 ]; then iptvos update --version "$NEW"; else "$SRC/iptvos" update "$TMP/$PKG"; fi
  # the update enrolled Main's agent if the engine is on; both checks, as after an install
  rc=0; iptvos check --wait || rc=$?
  [ "$rc" = 0 ] || [ "$rc" = 3 ] || rc=1   # the panel not ready: a failed step, as on an install
  TOLD=1; exit "$rc"
fi

stage "Installing IPTV OS $NEW (settings, database)" "run the installer again (secrets, data and the database are kept); if it fails the same way: sudo iptvos logs db"
if [ "$KEEP_MODULES" = 1 ]; then
  REL="$(readlink -f "$APP/current")"
  say "The package with modules of $NEW stays as it is (sudo iptvos update --open installs the open one)"
else
  REL="$APP/releases/$NEW"
  # (which package ran: what the host command told the panel)
  [ -z "$MISSING" ] || [ "$(cat "$SRC/EDITION" 2>/dev/null || true)" = modules ] || ! runuser -u iptvos -- grep -qsF '"edition":"modules"' "$DATA/core/agent.json" ||
    warn "the open package is installed; the one with modules comes back with: sudo iptvos update --modules"
  point_to() { ln -sfn "$1" "$APP/current.new" && mv -T "$APP/current.new" "$APP/current"; }
  rm -rf "$REL.new" && cp -a "$SRC" "$REL.new"
  sync -f "$REL.new" || true   # on the disk before anything points to it (a power cut)
  # current names a whole release at every moment: a copy of the running one while its folder is replaced
  if [ -d "$REL" ] && [ "$(readlink -f "$APP/current")" = "$(readlink -f "$REL")" ]; then
    rm -rf "$REL.previous" && cp -al "$REL" "$REL.previous"
    point_to "$REL.previous"
  fi
  rm -rf "$REL" && mv "$REL.new" "$REL"
  point_to "$REL"
fi
install -m 0755 "$REL/iptvos" /usr/local/bin/iptvos.new && mv -f /usr/local/bin/iptvos.new /usr/local/bin/iptvos

# ---- secrets and settings ------------------------------------------------------------------
ENV="$APP/.env"
touch "$ENV"; chmod 600 "$ENV"
rand() { openssl rand -hex "$1"; }
has() { grep -q "^$1=" "$ENV"; }
SHOW_TOKEN=0
set_env() { # KEY VALUE [keep]
  if has "$1"; then [ "${3:-0}" = 1 ] && return 0; fi
  K="$1" V="$2" awk 'BEGIN { k = ENVIRON["K"]; v = ENVIRON["V"] }
    index($0, k "=") == 1 { if (!done) print k "=" v; done = 1; next } { print }
    END { if (!done) print k "=" v }' "$ENV" > "$ENV.new" && chmod 600 "$ENV.new" && mv -f "$ENV.new" "$ENV"
}
FRESH=0; { has ADMIN_TOKEN && [ -f "$DATA/db/PG_VERSION" ]; } || FRESH=1
set_env POSTGRES_PASSWORD "$(rand 24)" 1
set_env REDIS_PASSWORD "$(rand 24)" 1
set_env ADMIN_TOKEN "$(rand 32)" 1
set_env ADMIN_PATH "$(rand 5)" 1
set_env SECRET_KEY "$(rand 32)" 1
# no panel with an empty secret (openssl failing would leave them empty)
for k in POSTGRES_PASSWORD REDIS_PASSWORD ADMIN_TOKEN ADMIN_PATH SECRET_KEY; do
  v="$(grep "^$k=" "$ENV" | cut -d= -f2-)"
  [ -n "$v" ] || die "the secret $k could not be created (openssl rand)"
done
unset v
set_env SERVER_NAME '"IPTV OS"' 1
set_env DEFAULT_LANG en 1
set_env TIMEZONE "$(timedatectl show -p Timezone --value 2>/dev/null || echo UTC)" 1
set_env UPDATE_URL "$BASE_URL"
set_env UPDATE_CHANNEL "$CHANNEL"
# the stream engine's address without a domain (with one it is the domain's, unless --ip says otherwise)
# (on an installed panel `iptvos engine on` sets it below: the panel restarts for it)
[ -z "$IP$AUTO_HOST" ] || [ "$FRESH" = 0 ] || set_env ENGINE_LINK_HOST "${IP:-$AUTO_HOST}"
# (the same for the domain: `iptvos domain` below)
if [ -n "$DOMAIN" ] && [ "$FRESH" = 1 ]; then
  set_env DOMAIN "$DOMAIN"; set_env PUBLIC_URL "https://$DOMAIN"
  [ -z "$EMAIL" ] || set_env ACME_EMAIL "$EMAIL"
fi
set_env DOMAIN "" 1; set_env PUBLIC_URL "" 1
# the load balancers get the release from this server: its files stay here
iptvos release-keep "$NEW" "$TMP"
# with a release token the host reads the channel for the panel (it cannot
# read the token): read once now, so the panel's checker takes the host's
# answer from its first start
if [ -s "$RELEASE_TOKEN" ]; then iptvos release-channels || warn "the release channel was not read with the release token now (sudo iptvos release-token status)"; fi
MEM_MB=$(awk '/MemTotal/ { print int($2 / 1024) }' /proc/meminfo)
SB=$(( MEM_MB / 4 )); [ "$SB" -gt 8192 ] && SB=8192; [ "$SB" -lt 256 ] && SB=256
CACHE=$(( MEM_MB / 2 )); [ "$CACHE" -lt 512 ] && CACHE=512
RED=$(( MEM_MB / 20 )); [ "$RED" -gt 2048 ] && RED=2048; [ "$RED" -lt 256 ] && RED=256
set_env PG_SHARED_BUFFERS "${SB}MB"
set_env PG_CACHE_SIZE "${CACHE}MB"
set_env REDIS_MAXMEMORY "${RED}mb"

# ---- database ------------------------------------------------------------------------------
iptvos render
if [ ! -f "$DATA/db/PG_VERSION" ]; then
  say "Creating the database (PostgreSQL $PGVER)"
  PWF="$(mktemp)"; chmod 600 "$PWF"
  grep '^POSTGRES_PASSWORD=' "$ENV" | cut -d= -f2- > "$PWF"
  chown postgres "$PWF"
  # in a folder of its own, renamed when it is whole: one that was cut off is
  # never taken for a database (not possible when db is a disk of its own)
  NEWDB="$DATA/db.new"
  if [ -L "$DATA/db" ] || mountpoint -q "$DATA/db"; then NEWDB="$DATA/db"
  else
    [ -z "$(ls -A "$DATA/db")" ] || die "$DATA/db is not empty and holds no database: move its files away, then run the installer again"
    rm -rf "$NEWDB" && install -d -m 700 -o postgres -g postgres "$NEWDB"
  fi
  # superuser "iptv": socket logins trusted (the socket is for root and
  # postgres only, iptvos-db.service), TCP needs the password
  runuser -u postgres -- "$PGBIN/initdb" -D "$NEWDB" -U iptv --pwfile="$PWF" --auth-host=scram-sha-256 --auth-local=trust \
    -E UTF8 --locale=C.UTF-8 >/dev/null
  rm -f "$PWF"
  [ "$NEWDB" = "$DATA/db" ] || mv -T "$NEWDB" "$DATA/db"
  systemctl enable -q --now iptvos-db
  for _ in $(seq 1 30); do runuser -u postgres -- "$PGBIN/pg_isready" -q -h /run/iptvos-db && break; sleep 1; done
else
  systemctl enable -q --now iptvos-db
fi
for _ in $(seq 1 30); do "$PGBIN/pg_isready" -q -h 127.0.0.1 && break; sleep 1; done
# db_sql DATABASE QUERY: as the database's superuser, over the socket
db_sql() { runuser -u postgres -- "$PGBIN/psql" -h /run/iptvos-db -U iptv -d "$1" -qtAc "$2"; }
# the panel's database: also when an install ended right after initdb
if [ "$(db_sql postgres "SELECT count(*) FROM pg_database WHERE datname = 'iptv'")" = 0 ]; then
  db_sql postgres "CREATE DATABASE iptv" >/dev/null
fi
iptvos render   # again, with the database: the panel's own role (iptvos_app)

# ---- restore -------------------------------------------------------------------------------
if [ -n "$RESTORE" ]; then
  iptvos restore "$RESTORE"
  FRESH=0   # the backup brought its accounts (and its setup token)
  # a domain given here wins over the backup's
  if [ -n "$DOMAIN" ]; then iptvos domain "$DOMAIN" ${EMAIL:+"$EMAIL"}; fi
fi

# ---- start ---------------------------------------------------------------------------------
stage "Starting IPTV OS and waiting for the panel" "sudo iptvos logs core (its last lines say why), then run the installer again"
iptvos up
iptvos wait-healthy >/dev/null 2>&1 || die "the panel did not become healthy"
say "Panel: ready"
# nobody has set the panel up yet (an install that ended before its last lines): the setup token is shown
if [ "$FRESH" = 0 ] && [ "$(db_sql iptv "SELECT count(*) FROM admins WHERE role IN ('owner', 'admin', 'viewer', 'staff')" 2>/dev/null || true)" = 0 ]; then SHOW_TOKEN=1; fi
stage "Stream engine: the agent of this server (Main)" "sudo iptvos check (it names what is missing)"
iptvos agent-sync
iptvos host-info
rm -f "$APP/update.pending"   # an update that was interrupted before (panel/iptvos) is finished with that
# run again on an installed panel with another --domain or --email: a restart of the panel and Caddy for it
if [ "$FRESH" = 0 ] && [ -n "$DOMAIN" ] &&
  { ! grep -qxF "DOMAIN=$DOMAIN" "$ENV" || { [ -n "$EMAIL" ] && ! grep -qxF "ACME_EMAIL=$EMAIL" "$ENV"; }; }; then
  iptvos domain "$DOMAIN" ${EMAIL:+"$EMAIL"} >/dev/null || die "the panel did not become healthy with the domain $DOMAIN"
fi
# run again on an installed panel with --ip: the address, a restart, Main for it
if [ "$FRESH" = 0 ] && [ -n "$IP" ]; then iptvos engine on "$IP" >/dev/null || true; fi
# the two checks, apart: the panel is ready here; is the engine?
ENGINE_RC=0
CHECK="$(iptvos check --wait)" || ENGINE_RC=$?
if [ "$ENGINE_RC" != 0 ] && [ "$ENGINE_RC" != 3 ]; then
  printf '%s\n' "$CHECK" | tail -n +2 >&2
  die "the panel stopped answering after its start"
fi

# ---- firewall ------------------------------------------------------------------------------
if [ "$NO_FIREWALL" = 1 ]; then
  stage "Firewall: left alone (--no-firewall)" ""
  warn "open these ports yourself: 80, 443, for load balancers 8444 and 8445, for own encoders 8890/udp (SRT) and 1935/tcp (RTMP)"
else
  stage "Firewall" "sudo ufw status (the panel runs; only the firewall rules are missing), then run the installer again"
  # every port SSH is reached on: sshd's addresses (its words in lower or mixed
  # case, by its version) and ssh.socket's, which starts sshd on newer Ubuntu
  SSH_PORTS="$( { sshd -T 2>/dev/null | awk 'tolower($1) == "listenaddress" { sub(/.*:/, "", $2); print $2; a = 1 } tolower($1) == "port" { p = p $2 "\n" } END { if (!a) printf "%s", p }'
    systemctl is-active -q ssh.socket && systemctl show -p Listen ssh.socket 2>/dev/null | sed -n 's/^Listen=.*:\([0-9]*\) (Stream)$/\1/p'; } | sort -un | tr '\n' ' ' || true)"
  SSH_PORTS="${SSH_PORTS% }"; SSH_PORTS="${SSH_PORTS:-22}"
  say "SSH $SSH_PORTS, HTTP 80, HTTPS 443, stream servers 8444 and 8445, own encoders 8890/udp and 1935"
  # added to what is there, never reset
  if ! grep -q '^Status: active' <<< "$(ufw status)"; then
    ufw default deny incoming >/dev/null
    ufw default allow outgoing >/dev/null
  fi
  for p in $SSH_PORTS; do
    grep -Eq "(port $p( |$)| $p(/tcp)?$)" <<< "$(ufw show added 2>/dev/null)" || ufw limit "$p/tcp" >/dev/null
  done
  ufw allow 80/tcp >/dev/null
  ufw allow 443/tcp >/dev/null
  # the load balancers: the panel's control port (mutual TLS) and the relays
  # from this server's agent (mutual TLS with the link certificates)
  ufw allow 8444/tcp >/dev/null
  ufw allow 8445/tcp >/dev/null
  # own encoders (SRT, RTMP): the agent listens there only while a channel
  # takes one
  ufw allow 8890/udp >/dev/null
  ufw allow 1935/tcp >/dev/null
  ufw --force enable >/dev/null
fi

# ---- done ----------------------------------------------------------------------------------
# the address without asking anybody: the source address of the default route
[ -n "$ADDR" ] || ADDR="$IP"
if [[ "$ADDR" == *:* ]]; then ADDR="[$ADDR]"; fi
[ -n "$ADDR" ] || ADDR="<this server's IP>"
ADMIN_PATH="$(grep '^ADMIN_PATH=' "$ENV" | cut -d= -f2-)"
D="$(grep '^DOMAIN=' "$ENV" | cut -d= -f2-)"
if [ -n "$D" ]; then URL="https://$D/$ADMIN_PATH"; else URL="http://$ADDR/$ADMIN_PATH"; fi
STAGE=""   # every step is done: what follows is the result
if [ "$ENGINE_RC" = 0 ]; then say "IPTV OS $NEW is installed."; else warn "IPTV OS $NEW is installed, but the stream engine is not ready."; fi
echo
echo "  Address:       $URL"
if [ -z "$D" ]; then
  echo "                 Not encrypted (plain HTTP): what you type there can be read on the way."
  echo "                 Give the panel a domain first (sudo iptvos domain <name>) unless you trust the network."
fi
# the two checks of `iptvos check` (its first line is the version)
printf '%s\n' "$CHECK" | tail -n +2
if [ "$FRESH" = 1 ] || [ "$SHOW_TOKEN" = 1 ]; then
  echo "  Setup token (shown this once): $(grep '^ADMIN_TOKEN=' "$ENV" | cut -d= -f2-)"
  echo "                 Open the panel, enter it on the page \"Set up your panel\" and create the owner account."
  echo "  Security:      then turn on two-factor sign-in: My account › Two-factor authentication."
  echo "  Account:       optional – link the panel to your IPTV OS account (module store) in Settings › IPTV OS account."
  echo "                 Until you do, the panel sends nothing to IPTV OS."
fi
echo "  Load balancers: added in the panel (Servers › Add load balancer), not here."
echo "  Commands:      iptvos status | check | engine | logs [service] | update | restore <backup>"
echo
TOLD=1
exit "$ENGINE_RC"
