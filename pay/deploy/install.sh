#!/usr/bin/env bash
# Installs IPTV OS Pay with an unmodified Bitcart on a fresh Linux server.
# Running it again updates IPTV OS Pay and keeps all data.
set -euo pipefail

DOMAIN="" EMAIL="" COINS="btc,ltc" COINS_SET=false TESTNET=false DRY=false SKIP_DNS=false PRIVATE=false
DIR=${PAY_DIR:-/opt/iptvos-pay/bitcart-docker}
BITCART_REPO=https://github.com/bitcart/bitcart-docker
PAY_REPO=https://github.com/IPTVOS/iptvos
PAY_REF=${PAY_REF:-main}

usage() {
    cat <<'END'
Usage: install.sh --domain pay.example.com --email you@example.com [options]
  --coins LIST        Default btc,ltc. Updates retain the existing list.
                      API options: btc,ltc,trx,eth,bnb
  --testnet           Test coins instead of real money; Bitcoin and Litecoin only
  --private-webhooks  Allow webhooks to private addresses (panel in the same network)
  --skip-dns-check    Install before the DNS record works
  --dry-run           Check and write the plugin to a temporary folder, change nothing

First make one DNS record for this server:  *.pay.example.com  A  <server address>
END
}
say() { printf '\n==> %s\n' "$*"; }
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
    case $1 in
    --domain | --email | --coins)
        [ $# -ge 2 ] || die "$1 needs a value"
        case $1 in --domain) DOMAIN=${2,,} ;; --email) EMAIL=$2 ;; --coins) COINS=${2,,}; COINS_SET=true ;; esac
        shift ;;
    --testnet) TESTNET=true ;;
    --private-webhooks) PRIVATE=true ;;
    --skip-dns-check) SKIP_DNS=true ;;
    --dry-run) DRY=true ;;
    -h | --help) usage; exit 0 ;;
    *) usage >&2; die "unknown option $1" ;;
    esac
    shift
done

[[ $DOMAIN =~ ^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$ ]] || { usage >&2; die "give a domain like pay.example.com"; }
[[ $EMAIL =~ ^[A-Za-z0-9._+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]] || { usage >&2; die "give an email address"; }
valid_coins() {
    [[ $1 =~ ^(btc|ltc|trx|eth|bnb)(,(btc|ltc|trx|eth|bnb))*$ ]]
}
valid_coins "$COINS" || die "coins: btc,ltc,trx,eth,bnb"
if $TESTNET; then
    if $COINS_SET && [[ $COINS != btc,ltc && $COINS != ltc,btc ]]; then
        die "testnet needs BTC and LTC only. Omit --coins"
    fi
    COINS=btc,ltc
fi

# The plugin folder: our source, one service file, and the data folder.
write_plugin() {
    local to=$1 src=$2
    mkdir -p "$to/components" "$to/data" "$to/rules"
    cp "$src/deploy/pay_logging.py" "$to/rules/pay_logging.py"
    chmod 700 "$to/data"
    rm -rf "$to/src.new"
    mkdir "$to/src.new"
    cp "$src"/go.mod "$src"/go.sum "$src"/*.go "$src"/Dockerfile "$src"/LICENSE "$to/src.new/"
    cp -R "$src/console" "$to/src.new/console"
    rm -f "$to"/src.new/*_test.go
    rm -rf "$to/src"
    mv "$to/src.new" "$to/src"
    sed -e "s|@DOMAIN@|$DOMAIN|g" -e "s|@EMAIL@|$EMAIL|g" -e "s|@COINS@|$COINS|g" -e "s|@TESTNET@|$TESTNET|g" -e "s|@PRIVATE@|$PRIVATE|g" \
        "$src/deploy/iptvos-pay.yml.in" >"$to/components/iptvos-pay.yml"
}

SRC=""
self=${BASH_SOURCE[0]:-}
if [ -n "$self" ] && [ -f "$(dirname "$self")/iptvos-pay.yml.in" ]; then
    SRC=$(cd "$(dirname "$self")/.." && pwd)
fi

if $DRY; then
    [ -n "$SRC" ] || die "--dry-run needs a copy of the repository"
    out=$(mktemp -d)
    write_plugin "$out/iptvos-pay" "$SRC"
    echo "$out/iptvos-pay"
    exit 0
fi

[ "$(uname -s)" = Linux ] || die "this needs Linux"
[ "$(id -u)" = 0 ] || die "run it as root (sudo)"
case $(uname -m) in x86_64 | aarch64 | arm64) ;; *) die "this processor is not supported: $(uname -m)" ;; esac
exec 9>/var/lock/iptvos-pay-install.lock
flock -n 9 || die "another installation is running"

# Read only the two generated fields. Do not source the plugin configuration.
# Refuse ambiguous or missing settings before touching an existing installation.
plugin="$DIR/compose/plugins/docker/iptvos-pay"
component="$plugin/components/iptvos-pay.yml"
UPDATE=false
if [[ -e $component || -L $component ]]; then
    UPDATE=true
    [[ -f $component && ! -L $component ]] || die "invalid plugin configuration"
    previous=$(awk '
        /^[[:space:]]*PAY_COINS[[:space:]]*:/ {
            if ($0 !~ /^      PAY_COINS: "[a-z,]+"$/ || coins++) exit 1
            list = $2
        }
        /^[[:space:]]*PAY_TESTNET[[:space:]]*:/ {
            if ($0 !~ /^      PAY_TESTNET: "(true|false)"$/ || networks++) exit 1
            mode = $2
        }
        END {
            if (coins != 1 || networks != 1) exit 1
            gsub(/"/, "", list)
            gsub(/"/, "", mode)
            print mode, list
        }
    ' "$component") || die "cannot verify installed payment settings"
    read -r previous_testnet previous_coins <<<"$previous"
    valid_coins "$previous_coins" || die "unsupported installed coins"
    [[ $TESTNET == "$previous_testnet" ]] || die "network mismatch. Use the original network settings"
    if $TESTNET && [[ $previous_coins != btc,ltc ]]; then
        die "invalid installed testnet coins"
    fi
    if $COINS_SET && [[ $COINS != "$previous_coins" ]]; then
        die "coin list mismatch. Omit --coins to retain installed coins"
    fi
    COINS=$previous_coins
elif [[ -e $plugin/data ]]; then
    die "plugin data exists without payment settings. Restore the component before updating"
else
    if [ -e /etc/profile.d/bitcart-env.sh ]; then
        die "Bitcart is already installed on this server. Use a fresh server"
    fi
    free_mb=$(df -Pm /var | awk 'NR==2 {print $4}')
    [ "$free_mb" -ge 15000 ] || die "15 GB of free disk space is needed, there are $((free_mb / 1024)) GB"
    ram_mb=$(awk '/MemTotal/ {print int($2 / 1024)}' /proc/meminfo)
    [ "$ram_mb" -ge 1800 ] || die "2 GB of memory is needed, there are $ram_mb MB"
    if command -v ss >/dev/null; then
        listeners=$(ss -Hltn '( sport = :80 or sport = :443 )') || die "could not check ports 80 and 443"
        if [ -n "$listeners" ]; then
            die "port 80 or 443 is in use. IPTV OS Pay needs its own server, not the panel's"
        fi
    fi
fi

missing=()
for c in git curl; do command -v "$c" >/dev/null || missing+=("$c"); done
if [ ${#missing[@]} -gt 0 ]; then
    command -v apt-get >/dev/null || die "install ${missing[*]} first"
    say "Installing ${missing[*]}"
    apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -yq "${missing[@]}" ca-certificates
fi

if ! $SKIP_DNS && ! $UPDATE; then
    say "Checking DNS"
    me=$(curl -4fsS --max-time 10 https://api.ipify.org || true)
    for h in api checkout bitcart; do
        got=$(getent ahostsv4 "$h.$DOMAIN" | awk 'NR==1 {print $1}' || true)
        [ -n "$got" ] || die "$h.$DOMAIN has no address. Make the DNS record  *.$DOMAIN  A  ${me:-<server address>}"
        if [ -n "$me" ] && [ "$got" != "$me" ]; then
            die "$h.$DOMAIN points to $got, this server is $me (a proxy such as Cloudflare must be off)"
        fi
    done
fi

if [ -z "$SRC" ]; then
    say "Getting IPTV OS Pay"
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    git clone -q --depth 1 --branch "$PAY_REF" "$PAY_REPO" "$tmp/r"
    SRC=$tmp/r/pay
fi

if [ ! -d "$DIR/.git" ]; then
    say "Getting Bitcart"
    mkdir -p "$(dirname "$DIR")"
    git clone -q "$BITCART_REPO" "$DIR"
fi
say "Adding the plugin"
write_plugin "$plugin" "$SRC"

# Only these settings are given to Bitcart. No lightning: it would need a hot wallet.
export BITCART_HOST="bitcart.$DOMAIN" BITCART_CHECKOUT_HOST="checkout.$DOMAIN" BITCART_LETSENCRYPT_EMAIL="$EMAIL"
export BITCART_INSTALL=backend BITCART_ADDITIONAL_COMPONENTS=checkout BITCART_REVERSEPROXY=nginx-https BITCART_CRYPTOS="$COINS"
net=mainnet
if $TESTNET; then net=testnet; fi
export BTC_NETWORK=$net LTC_NETWORK=$net

say "Starting Bitcart and IPTV OS Pay (5 to 10 minutes)"
cd "$DIR"
./setup.sh 9>&-

pay() { docker compose -p "${NAME:-compose}" -f "$DIR/compose/generated.yml" exec -T iptvos-pay /iptvos-pay "$@"; }
say "Waiting for IPTV OS Pay"
ready=false
for _ in $(seq 60); do
    if pay ready >/dev/null 2>&1; then
        ready=true
        break
    fi
    sleep 5
done
$ready || die "it did not start. See: docker compose -p ${NAME:-compose} -f $DIR/compose/generated.yml logs iptvos-pay"
$UPDATE && { say "Updated."; exit 0; }
code=$(pay pair "first store") || die "Could not create a pairing code"
[ -n "$code" ] || die "Empty pairing code"
cat <<END

IPTV OS Pay is ready.

  Address:       https://api.$DOMAIN
  Pairing code:  $code   (for one store, 24 hours)

Use the code once with POST /v1/pair to provision a new store.
For an existing store, skip pairing. In the IPTV OS panel, use the API
address above and an ipk_ payment key with Panel access. Never enter a
wallet key, recovery phrase or pairing code into the panel.
For another store (each reseller has its own):
  docker compose -p ${NAME:-compose} -f $DIR/compose/generated.yml exec iptvos-pay /iptvos-pay pair "reseller name"
END
