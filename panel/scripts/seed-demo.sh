#!/bin/sh
# Seeds business demo data through the admin API, for testing the panel end
# to end (dev / test systems only – everything is reset before going live):
#
#   live channels, VOD streams, bouquets, logos (scripts/seed-demo-content.mjs),
#   payments setup (shop, manual payment, restream, trial), line packages,
#   restream packages (scripts/seed-demo-catalog.mjs), credit packs, coupons, unlimited plans, a reseller tree
#   (3 top-level resellers with 8 accounts below them and 10 below those, made-up names, example.com) with credits, own prices and
#   branding, an unlimited reseller, lines, customers and paid / open orders,
#   support staff, tickets, a status incident and problem reports.
#
# Usage: ./scripts/seed-demo.sh [panel_url] [admin_token]
# Every demo account (resellers, customers) gets DEMO_PASSWORD (below, or the
# environment). Running it again skips what exists already.
#
# Every channel gets a made-up name ("Demo DE News 1"): no real channel's
# name anywhere, so screenshots and public demos show nothing of anybody's.
# DEMO_NAMES=real seeds the real names instead (to try the logo library and
# the guide matching, which match by them) on a private test system.
#
# A demo anybody can open: DEMO_PUBLIC=1 needs DEMO_PASSWORD and LINE_SECRET
# set to random values of its own – the defaults below are in this public
# file, and an account with a known password could write to a panel that is
# meant to be read-only. The basic seed (seed.sh, the line testuser/testpass)
# is not run there: this script makes that line itself.
set -eu
PANEL="${1:-http://127.0.0.1:8080}"
TOKEN="${2:-${ADMIN_TOKEN:-admin-dev-token}}"
DEMO_PASSWORD="${DEMO_PASSWORD:-Demo-4471-Panel}"
LINE_SECRET="${LINE_SECRET:-7}" # a demo line's password is Line-<name>-<this>
export LINE_SECRET
case "${DEMO_NAMES:-fictional}" in fictional | real) ;; *) echo "DEMO_NAMES is fictional (the default) or real"; exit 1 ;; esac
if [ "${DEMO_PUBLIC:-}" = 1 ] && { [ "${DEMO_NAMES:-fictional}" != fictional ] || [ "$DEMO_PASSWORD" = "Demo-4471-Panel" ] || [ "$LINE_SECRET" = 7 ]; }; then
  echo "DEMO_PUBLIC=1 is for a public demo: made-up names only, and DEMO_PASSWORD and LINE_SECRET set to random values (not this file's defaults)"; exit 1
fi
RESELLER_PATH="${RESELLER_PATH:-reseller}"
UA='Mozilla/5.0 (seed-demo)'
TMP="$(mktemp -d)"
ALTCHA_WAS=""
# Restores the robot check (switched off below so the script can sign in as the demo resellers).
cleanup() {
  [ -n "$ALTCHA_WAS" ] && adm PATCH settings '{"altcha_enabled":'"$ALTCHA_WAS"'}' >/dev/null || true
  rm -rf "$TMP"
}
trap cleanup EXIT

command -v node >/dev/null || { echo "node is needed to read the API's JSON"; exit 1; }

# Bodies go through stdin: arguments with umlauts are mangled by some shells (Git Bash on Windows).
adm() { printf '%s' "${3:-}" | curl -sS -A "$UA" -X "$1" "$PANEL/api/admin/$2" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' ${3:+--data-binary @-}; }
# session calls: $1 jar, $2 method, $3 path, $4 body. A reseller jar signs in on first use
# only: sign-ins are rate limited, and a run that has nothing to do should not use them up.
ses() {
  case "$1" in *@*) ;; *) [ -f "$TMP/$1" ] || login "$1" ;; esac
  printf '%s' "${4:-}" | curl -sS -A "$UA" -b "$TMP/$1" -c "$TMP/$1" -X "$2" "$PANEL$3" -H 'X-Requested-With: iptvos' -H 'Content-Type: application/json' ${4:+--data-binary @-}
}
js() { node -e "let d='';process.stdin.on('data',c=>d+=c).on('end',()=>{let x;try{x=JSON.parse(d)}catch(e){console.log('');return}try{const v=($1);console.log(v===undefined||v===null?'':v)}catch(e){console.log('')}})"; }
say() { printf '%s\n' "$*"; }

ALTCHA_WAS=$(adm GET settings | js "x.values.altcha_enabled")
[ "$ALTCHA_WAS" = "true" ] && adm PATCH settings '{"altcha_enabled":false}' >/dev/null

# ---- lookups (to skip what exists) ----
account_id() { adm GET accounts | js "(x.find(a=>a.username==='$1')||{}).id"; }
# Names are compared without non-ASCII characters ("·" does not survive every shell).
package_id() { adm GET packages | js "(x.find(p=>p.name.replace(/[^ -~]/g,'')==='$1'.replace(/[^ -~]/g,''))||{}).id"; }
restream_id() { adm GET restream-packages | js "(x.find(p=>p.name==='$1')||{}).id"; }
bouquet_ids() { adm GET bouquets | js "JSON.stringify(x.filter(b=>[$1].includes(b.name)).map(b=>b.id))"; }

# Live channels (free public test streams), categories with channel numbers,
# logos, VOD streams and bouquets – before the catalogue, so the packages get the bouquets.
PANEL="$PANEL" TOKEN="$TOKEN" UA="$UA" node "$(dirname "$0")/seed-demo-content.mjs" channels || exit 1

# Payments setup, line packages, restream packages (live / VOD) and the shop:
# English main texts with Turkish translations.
PANEL="$PANEL" TOKEN="$TOKEN" UA="$UA" node "$(dirname "$0")/seed-demo-catalog.mjs" || exit 1

say "==> Credit packs (operator)"
if [ "$(adm GET billing/packs | js "x.packs.length")" = "0" ]; then
  # Literal bodies: macOS /bin/sh (bash 3.2) splits a node -e "{...}" inside "$(...)" at the commas.
  adm POST billing/packs '{"name":"Starter","credits":50,"price_cents":4000}' >/dev/null
  adm POST billing/packs '{"name":"Business","credits":100,"price_cents":7500}' >/dev/null
  adm POST billing/packs '{"name":"Pro","credits":250,"price_cents":17500}' >/dev/null
  adm POST billing/packs '{"name":"Enterprise","credits":500,"price_cents":32500}' >/dev/null
  say "    Starter 50 · Business 100 · Pro 250 · Enterprise 500"
fi

say "==> Coupons"
if [ "$(adm GET billing/coupons | js "x.length")" = "0" ]; then
  adm POST billing/coupons '{"code":"WELCOME10","kind":"percent","value":10,"scope":"shop","max_uses":100,"once_per_buyer":true,"enabled":true,"note":"New customers"}' >/dev/null
  adm POST billing/coupons '{"code":"RESELLER5","kind":"percent","value":5,"scope":"credits","max_uses":0,"once_per_buyer":false,"enabled":true,"note":"Reseller promotion"}' >/dev/null
  say "    WELCOME10 (shop, 10 %), RESELLER5 (credits, 5 %)"
fi

say "==> Unlimited plans"
if [ "$(adm GET plans | js "x.length")" = "0" ]; then
  adm POST plans '{"name":"Unlimited 300","max_lines":300,"included_subs":2,"extra_sub_credits":25,"monthly_credits":600,"enabled":true,"description":"Up to 300 active lines, any period."}' >/dev/null
  adm POST plans '{"name":"Unlimited 1000","max_lines":1000,"included_subs":5,"extra_sub_credits":20,"monthly_credits":1500,"enabled":true,"description":"For growing resellers with yearly customers."}' >/dev/null
  adm POST plans '{"name":"Unlimited 3000","max_lines":3000,"included_subs":10,"extra_sub_credits":15,"monthly_credits":3500,"enabled":true,"description":"Key accounts."}' >/dev/null
  say "    Unlimited 300 / 1000 / 3000"
fi

say "==> Reseller tree"
mkacc() { # username role parent company -> id
  id=$(account_id "$1")
  if [ -z "$id" ]; then
    parent=""; [ -n "$3" ] && parent=',"parent_id":'"$3"
    id=$(adm POST accounts '{"username":"'"$1"'","email":"'"$1"'@example.com","password":"'"$DEMO_PASSWORD"'","role":"'"$2"'","company":"'"$4"'"'"$parent"'}' | js x.admin.id)
    say "    $2 $1" >&2
  fi
  echo "$id"
}
login() { printf '%s' '{"login":"'"$1"'","access":"'"$RESELLER_PATH"'","password":"'"$DEMO_PASSWORD"'"}' | curl -sS -A "$UA" -c "$TMP/$1" -X POST "$PANEL/api/auth/login" -H 'X-Requested-With: iptvos' -H 'Content-Type: application/json' --data-binary @- >/dev/null; }
credits() { adm GET accounts | js "(x.find(a=>a.id==$1)||{}).credits"; }

ALPHA=$(mkacc alpha-media reseller "" "Alpha Media GmbH")
BETA=$(mkacc beta-stream reseller "$ALPHA" "Beta Stream UG")
DELTA=$(mkacc delta-tv reseller "$ALPHA" "Delta TV")
GAMMA=$(mkacc gamma-sub reseller "$BETA" "Gamma Medien")
OMEGA=$(mkacc omega-unlimited reseller "" "Omega Entertainment")
# More of the tree, so the Resellers list, its tree and its pages have something to show (#152):
# 3 top-level resellers, 8 accounts below them, 10 below those. Made-up names, example.com addresses.
SIGMA=$(mkacc sigma-vision reseller "" "Sigma Vision Ltd")
mkacc zeta-sub reseller "$BETA" "Zeta Home TV" >/dev/null
mkacc eta-home reseller "$DELTA" "Eta Haus Medien" >/dev/null
ECHO=$(mkacc echo-play reseller "$ALPHA" "Echo Play")
mkacc theta-net reseller "$ECHO" "Theta Net" >/dev/null
KAPPA=$(mkacc kappa-tv reseller "$OMEGA" "Kappa TV")
mkacc iota-play reseller "$KAPPA" "Iota Play" >/dev/null
mkacc mu-stream reseller "$KAPPA" "Mu Stream" >/dev/null
LAMBDA=$(mkacc lambda-media reseller "$OMEGA" "Lambda Media")
mkacc nu-vision reseller "$LAMBDA" "Nu Vision" >/dev/null
NOVA=$(mkacc nova-stream reseller "$SIGMA" "Nova Stream")
mkacc xi-tv reseller "$NOVA" "Xi TV" >/dev/null
ORION=$(mkacc orion-tv reseller "$SIGMA" "Orion TV")
mkacc rho-media reseller "$ORION" "Rho Media" >/dev/null
PIXEL=$(mkacc pixel-play reseller "$SIGMA" "Pixel Play")
mkacc tau-cast reseller "$PIXEL" "Tau Cast" >/dev/null
# The panel's owner: signs in to the admin panel (and finishes the first-run setup).
mkacc admin owner "" "" >/dev/null

adm PATCH accounts/$ALPHA '{"dns":"http://tv.alpha-media.test:8080","brand_name":"Alpha TV","brand_color":"#0f766e","brand_support":"WhatsApp +49 170 0000000 · support@alpha-media.test"}' >/dev/null
adm PATCH accounts/$OMEGA '{"dns":"http://tv.omega.test:8080","brand_name":"Omega TV","brand_color":"#7c3aed"}' >/dev/null
# Beta brands itself (its group Reseller may); Alpha takes the permission from Delta, which keeps Alpha's brand.
ses alpha-media PUT /api/admin/accounts/$DELTA/permissions '{"override":{"brand":false}}' >/dev/null
ses beta-stream PATCH /api/auth/me '{"dns":"http://tv.beta-stream.test:8080","brand_name":"Beta Stream","brand_color":"#2563eb"}' >/dev/null

if [ "$(credits "$ALPHA")" = "0" ]; then
  adm POST accounts/$ALPHA/credits '{"amount":2000,"note":"Startguthaben – Überweisung 1.500 €","value_cents":150000}' >/dev/null
  ses alpha-media POST /api/admin/accounts/$BETA/credits '{"amount":400,"note":"Bar bezahlt","value_cents":44000}' >/dev/null
  ses alpha-media POST /api/admin/accounts/$DELTA/credits '{"amount":150,"note":"Überweisung","value_cents":16500}' >/dev/null
  ses beta-stream POST /api/admin/accounts/$GAMMA/credits '{"amount":60,"note":"PayPal","value_cents":8400}' >/dev/null
  say "    credits: Alpha 2000 (from you) -> Beta 400, Delta 150; Beta -> Gamma 60"
fi
if [ "$(credits "$SIGMA")" = "0" ]; then
  adm POST accounts/$SIGMA/credits '{"amount":800,"note":"Starting balance (demo)","value_cents":64000}' >/dev/null
  ses sigma-vision POST /api/admin/accounts/$NOVA/credits '{"amount":120,"note":"Bank transfer (demo)"}' >/dev/null
  ses sigma-vision POST /api/admin/accounts/$ORION/credits '{"amount":80,"note":"Cash (demo)"}' >/dev/null
  say "    credits: Sigma 800 (from you) -> Nova 120, Orion 80"
fi

# Each seller sells credits to the accounts directly below it (own prices, manual payment).
ses alpha-media PUT /api/admin/billing/sell '{"currency":"EUR","credits_enabled":true,"renew_enabled":false,"shop_enabled":false,"shop_info":"","signup_enabled":false,"manual_enabled":true,"manual_info":"Alpha Media GmbH · IBAN DE00 1111 1111 1111 1111 11 (Demo)","reminder_days":0,"trial_package_id":0}' >/dev/null
ses beta-stream PUT /api/admin/billing/sell '{"currency":"EUR","credits_enabled":true,"renew_enabled":false,"shop_enabled":false,"shop_info":"","signup_enabled":false,"manual_enabled":true,"manual_info":"Beta Stream · PayPal beta@beta-stream.test (Demo)","reminder_days":0,"trial_package_id":0}' >/dev/null
if [ "$(ses alpha-media GET /api/admin/billing/sell/packs | js "x.packs.length")" = "0" ]; then
  ses alpha-media POST /api/admin/billing/sell/packs '{"name":"Reseller 100","credits":100,"price_cents":11000}' >/dev/null
  ses alpha-media POST /api/admin/billing/sell/packs '{"name":"Reseller 250","credits":250,"price_cents":25000}' >/dev/null
  ses beta-stream POST /api/admin/billing/sell/packs '{"name":"Sub 50","credits":50,"price_cents":7000}' >/dev/null
  say "    Alpha sells 100 for 110 € / 250 for 250 €; Beta sells 50 for 70 € (manual payment)"
fi

say "==> Unlimited reseller"
if [ -z "$(adm GET accounts/$OMEGA/plan | js "x.plan&&x.plan.plan.name")" ]; then
  adm POST accounts/$OMEGA/credits '{"amount":1500,"note":"Unlimited 300 – zwei Monate im Voraus","value_cents":110000}' >/dev/null
  PLAN=$(adm GET plans | js "x.find(p=>p.name==='Unlimited 300').id")
  adm POST accounts/$OMEGA/plan '{"plan_id":'"$PLAN"',"charge":true}' >/dev/null
  say "    omega-unlimited on Unlimited 300 (first month booked)"
fi

say "==> Lines"
P1=$(package_id "Premium · 1 month"); P3=$(package_id "Premium · 3 months"); P12=$(package_id "Premium · 12 months"); PF=$P12; PDE=$P1
mkline() { # jar username package [extra json]
  body='{"username":"'"$2"'","password":"Line-'"$2"'-'"$LINE_SECRET"'","package_id":'"$3"''"${4:+,$4}"'}'
  ses "$1" POST /api/admin/lines "$body" | js "x.id?'':(x.error&&(x.error.code+' '+x.error.message))" | grep -v '^$' | grep -v 'exists\|taken' | sed "s/^/    $2: /" || true
}
for n in mueller schneider fischer weber meyer; do mkline alpha-media "alpha-$n" "$P3"; done
for n in wagner becker schulz hoffmann koch richter klein wolf; do mkline beta-stream "beta-$n" "$P1"; done
mkline beta-stream "beta-familie-braun" "$PF"
for n in neumann schwarz zimmermann; do mkline gamma-sub "gamma-$n" "$PDE"; done
for n in krueger hartmann lange; do mkline delta-tv "delta-$n" "$P12"; done
EXP=$(node -e "console.log(new Date(Date.now()+365*864e5).toISOString())")
for n in yilmaz kaya demir sahin celik ozturk; do mkline omega-unlimited "omega-$n" "$P1" '"exp_date":"'"$EXP"'"'; done
# the operator's own test line; where seed.sh ran it exists already and stays (its password, testpass, is used
# only with the default LINE_SECRET, never on a public demo)
if [ "$LINE_SECRET" = 7 ]; then TESTPW=testpass; else TESTPW="Line-testuser-$LINE_SECRET"; fi
printf '%s' '{"username":"testuser","password":"'"$TESTPW"'","package_id":'"$P1"'}' | curl -sS -A "$UA" -X POST "$PANEL/api/admin/lines" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' --data-binary @- >/dev/null
say "    lines of Alpha, Beta, Gamma, Delta (credits) and Omega (unlimited, 1 year)"

say "==> Credit orders down the tree"
if [ "$(ses alpha-media GET /api/admin/billing/sell/orders | js "x.length")" = "0" ]; then
  PK=$(ses delta-tv GET /api/admin/billing/packs | js "x.packs.find(p=>p.name==='Reseller 100').id")
  O=$(ses delta-tv POST /api/admin/billing/buy '{"pack_id":'"$PK"',"method":"manual"}' | js x.id)
  ses alpha-media POST /api/admin/billing/sell/orders/$O/confirm >/dev/null
  ses beta-stream POST /api/admin/billing/buy '{"pack_id":'"$(ses beta-stream GET /api/admin/billing/packs | js "x.packs.find(p=>p.name==='Reseller 250').id")"',"method":"manual"}' >/dev/null
  say "    Delta bought 100 from Alpha (paid), Beta ordered 250 from Alpha (open)"
fi
if [ "$(adm GET billing/orders | js "x.filter(o=>o.kind==='credits').length")" = "0" ]; then
  PK=$(ses alpha-media GET /api/admin/billing/packs | js "x.packs.find(p=>p.name==='Pro').id")
  O=$(ses alpha-media POST /api/admin/billing/buy '{"pack_id":'"$PK"',"method":"manual"}' | js x.id)
  adm POST billing/orders/$O/confirm >/dev/null
  say "    Alpha bought Pro (250) from you (paid)"
fi

say "==> Customers (shop)"
mkcust() { # email name
  id=$(adm GET customers | js "(x.find(c=>c.email==='$1')||{}).id")
  if [ -n "$id" ]; then adm PATCH customers/$id '{"name":"'"$2"'"}' >/dev/null; return 1; fi
  adm POST customers '{"email":"'"$1"'","name":"'"$2"'","password":"'"$DEMO_PASSWORD"'"}' >/dev/null
  ses "$1" POST /api/account/login '{"email":"'"$1"'","password":"'"$DEMO_PASSWORD"'"}' >/dev/null
  say "    $2 <$1>"
}
if mkcust anna.schmidt@example.com "Anna Schmidt"; then
  O=$(ses anna.schmidt@example.com POST /api/shop/order '{"package_id":'"$P3"',"kind":"line","method":"manual"}' | js x.ref)
  adm POST "billing/orders/$(adm GET billing/orders | js "x.find(o=>o.ref==='$O').id")/confirm" >/dev/null
fi
if mkcust mehmet.yilmaz@example.com "Mehmet Yılmaz"; then
  RS=$(restream_id "Live Restream 50"); VOD=$(restream_id "VOD Restream 50")
  O=$(ses mehmet.yilmaz@example.com POST /api/shop/order '{"package_id":'"$RS"',"kind":"restream","months":3,"addon_package_id":'"$VOD"',"method":"manual"}' | js x.ref)
  adm POST "billing/orders/$(adm GET billing/orders | js "x.find(o=>o.ref==='$O').id")/confirm" >/dev/null
  L=$(ses mehmet.yilmaz@example.com GET /api/account/lines | js "x.find(l=>l.kind==='restream').id")
  ses mehmet.yilmaz@example.com PUT /api/account/lines/$L/ips '{"ips":["203.0.113.10","203.0.113.11"]}' >/dev/null
fi
if mkcust john.smith@example.com "John Smith"; then
  P12ID=$P12
  ses john.smith@example.com POST /api/shop/order '{"package_id":'"$P12ID"',"kind":"line","method":"manual"}' >/dev/null
fi
say "    Anna: Premium 3 months (paid) · Mehmet: Live Restream 50 + VOD 50, 3 months (paid, server IPs) · John: 12 months (open)"

# Support: line bouquets, staff, saved replies, help articles, a resolved status
# incident, tickets (German / Turkish / English) and problem reports.
PANEL="$PANEL" TOKEN="$TOKEN" UA="$UA" DEMO_PASSWORD="$DEMO_PASSWORD" RESELLER_PATH="$RESELLER_PATH" node "$(dirname "$0")/seed-demo-content.mjs" support || exit 1

say
say "Done. Admin panel: $PANEL/$(adm GET settings | js "x.values.admin_path") as admin."
say "Demo accounts (admin, resellers in the reseller panel /$RESELLER_PATH, customers in /account) use DEMO_PASSWORD from this script."
