#!/usr/bin/env bash
# Runs inside the test container (installer-test.sh, as root, no network): the
# host command's stream engine side (#172) – `iptvos engine on`, `iptvos
# check`, `iptvos main-enroll`, agent-sync – with the real script at its real
# paths and stand-ins for everything around it:
#
#   systemctl   logs its calls; "restart iptvos-core" plays the panel: with an
#               address in .env it opens the control port and writes the
#               enrollment file (a made-up code), without one it closes it
#   iptv-core   healthcheck answers while /tmp/t/core-up exists
#   iptv-agent  enroll writes the link certificate; it logs that it ran, never
#               its arguments
#   psql        "the panel heard from Main" while /tmp/t/reports exists
#
# Prints "done" as its last line when every case passed. PREVIEW=1 also
# prints the terminal output of a good and of a failed run (no secret in it:
# the test fails if the enrollment code shows up anywhere).
# shellcheck disable=SC2031,SC2015,SC2016,SC2329 # APP is set again below; A && B || bad is meant; stand-in functions the sourced script calls
set -u
T=/tmp/t
APP=/opt/iptvos DATA=/var/lib/iptvos
CODE="abcdefghijklmnopqrstuvwx.0123456789abcdef0123456789abcdef"   # made up, the form of a one-time code
fails=0
bad() { echo "FAIL $*"; fails=$((fails + 1)); }
has() { grep -qF -- "$2" <<< "$1" || bad "$3: no \"$2\" in: $1"; }
hasnt() { ! grep -qF -- "$2" <<< "$1" || bad "$3: \"$2\" in: $1"; }

mkdir -p $T /stub "$APP/releases/2.0.0/bin" "$APP/bin" /etc/iptvos /etc/systemd/system /usr/lib/postgresql/16/bin /usr/local/bin
id iptvos >/dev/null 2>&1 || useradd --system iptvos
install -d -o iptvos -g iptvos "$DATA/core" "$DATA/agent" "$DATA/caddy"
ln -sfn "$APP/releases/2.0.0" "$APP/current"
echo 2.0.0 > "$APP/current/VERSION"
cp /d/panel/iptvos /usr/local/bin/iptvos; chmod 755 /usr/local/bin/iptvos
: > $T/systemctl.log; : > $T/agent.log; chmod 666 $T/agent.log
chmod 777 $T   # the agent stand-in runs as iptvos and marks "reports" there
touch $T/core-up $T/agent-active

# the address the stand-ins take from .env, as the panel does
cat > /stub/link-host <<EOF
#!/bin/sh
sed -n 's/^ENGINE_LINK_HOST=//p' $APP/.env | grep -v '^\$' | head -1 | grep . ||
  sed -n 's#^PUBLIC_URL=https\{0,1\}://##p' $APP/.env | grep -v '^\$' | head -1
EOF
cat > /stub/systemctl <<EOF
#!/bin/bash
echo "\$*" >> $T/systemctl.log
case "\$1 \$2" in
  "is-active -q") case "\$3" in iptvos-agent) [ -f $T/agent-active ] ;; *) [ -f $T/core-up ] ;; esac; exit ;;
esac
case "\$*" in *ssh.socket*) cat $T/ssh-listen 2>/dev/null; exit 0 ;; esac
if [ "\$1" = show ]; then cat $T/core-mono 2>/dev/null; exit 0; fi   # ActiveEnterTimestampMonotonic of the panel
case "\$1" in start | restart) ;; *) exit 0 ;; esac
case " \$* " in *" iptvos-core "*) ;; *) exit 0 ;; esac
# could a load balancer install start in the panel now (the shared lock, as
# internal/streamlink/install.go takes it)? It must not while iptvos restarts
# the panel to enroll Main anew (iptvos check --wait)
if [ "\$1" = restart ] && runuser -u iptvos -- flock -n -s $DATA/core/engine-installs.lock true 2>/dev/null; then touch $T/lock-free-at-restart; fi
# no process of the service user may hold root's agent lock (fd 8 of iptvos,
# agent_lock; its link cannot be read here without CAP_SYS_PTRACE)
if [ "\$1" = restart ]; then for p in \$(pgrep -u iptvos); do ls /proc/\$p/fd 2>/dev/null | grep -qx 8 && touch $T/agent-lock-leaked; done; fi
# a running panel is not started again: only a restart reads .env anew
if [ "\$1" = start ] && [ -f $T/core-started ]; then exit 0; fi
touch $T/core-started; echo "\$(cut -d. -f1 /proc/uptime)000000" > $T/core-mono
pkill -f control-port-stub 2>/dev/null
# a report from before this start stays in the database (the marker keeps its
# time); the agent reports again only when its identity names the address
# the panel has now
rm -f $DATA/core/engine-main.enroll
[ ! -f $T/core-broken ] || exit 0
full="\$(/stub/link-host)"; host="\${full%%:*}"
port="\$(sed -n 's/^ENGINE_LINK_ADDR=.*://p' $APP/.env | head -1)"; port="\${port:-8444}"
pub="\$port"; case "\$full" in *:*) pub="\${full##*:}" ;; esac
echo "\$host:\$pub" > $T/link-now   # main_url's address, for the agent stand-in (it cannot read .env)
if [ -n "\$host" ] && ! grep -qx 'ENGINE_LINK_ADDR=off' $APP/.env; then
  perl -MIO::Socket::INET -e 'my \$n = q(control-port-stub); my \$s = IO::Socket::INET->new(LocalAddr => qq(127.0.0.1:\$ARGV[0]), Listen => 5, Proto => q(tcp), ReuseAddr => 1) or die; sleep 600' "\$port" >/dev/null 2>&1 9>&- &
  sleep 0.5
  if [ ! -f $T/on-record ] && [ ! -f $T/no-enroll-file ]; then
    printf 'https://127.0.0.1:%s/lb/v1/enroll\n%s\n' "\$port" '$CODE' > $DATA/core/engine-main.enroll
    chown iptvos:iptvos $DATA/core/engine-main.enroll; chmod 600 $DATA/core/engine-main.enroll
  fi
  # the agent comes back when its identity names this address and the database holds its certificate
  if grep -qF "\"main_url\":\"https://\$host:\$pub\"" $DATA/agent/link/bundle.json 2>/dev/null &&
    [ "\$(cat $T/on-record 2>/dev/null)" = "\$(sha256sum < $DATA/agent/link/cert.pem | cut -d' ' -f1)" ]; then touch $T/reports; fi
fi
exit 0
EOF
cat > "$APP/current/bin/iptv-core" <<EOF
#!/bin/sh
[ "\$1" = healthcheck ] && [ -f $T/core-up ]
EOF
cat > "$APP/bin/iptv-agent" <<EOF
#!/bin/sh
case "\$1" in
  enroll)
    echo enroll >> $T/agent.log
    [ ! -f $T/enroll-fails ] || { echo "enrollment refused" >&2; exit 1; }
    while [ \$# -gt 0 ]; do [ "\$1" = -state ] && state="\$2"; shift; done
    # the identity names the panel's address of now (bundle.json: main_url)
    echo "certificate \$(date +%s%N)" > "\$state/cert.pem"; printf '{"lb":1,"main_url":"https://%s"}\n' "\$(cat $T/link-now)" > "\$state/bundle.json"
    sha256sum < "\$state/cert.pem" | cut -d' ' -f1 > $T/on-record; touch $T/reports ;;
  storage-setup) echo same ;;
  upgrade) echo upgrade >> $T/agent.log ;;
esac
EOF
cp "$APP/bin/iptv-agent" "$APP/current/bin/iptv-agent"
# the panel's database: "heard from Main since the start", "Main is on record", and Main's reset
cat > /usr/lib/postgresql/16/bin/psql <<EOF
#!/bin/sh
case "\$*" in
  *"UPDATE engine_servers SET cert_fp = ''"*) rm -f $T/on-record $T/reports; echo reset >> $T/agent.log ;;
  # heard from Main since the panel's start: the report marker is not older than the start
  *last_report_at*make_interval*) if [ -f $T/reports ] && [ ! $T/reports -ot $T/core-started ]; then echo 1; else echo 0; fi ;;
  *"SELECT 'fp=' || cert_fp"*) [ ! -f $T/on-record ] || echo "fp=\$(cat $T/on-record)" ;;
  *"FROM admins"*) cat $T/admins 2>/dev/null ;;
  *"FROM pg_database"*) if [ -f $T/no-database ]; then echo 0; else echo 1; fi ;;
  *"CREATE DATABASE iptv"*) rm -f $T/no-database; echo created >> $T/database.log ;;
  *"cert_fp <> ''"*) if [ -s $T/on-record ]; then echo 1; else echo 0; fi ;;
esac
EOF
printf '#!/bin/sh\n[ "$1" = show ] || echo "$*" >> %s/ufw.log\n' "$T" > /stub/ufw; : > $T/ufw.log
# openssl: a certificate passes through as it is (the stand-in agent's are no
# real ones); everything else is the image's own openssl if it has one, else
# random hex only – no signature is ever verified by the stand-in
real_openssl="$(command -v openssl || true)"
printf '#!/bin/sh\n[ "$1" != x509 ] || exec cat\n[ -z "%s" ] || exec "%s" "$@"\n[ "$1 $2" = "rand -hex" ] || exit 1\nod -An -tx1 -N "$3" /dev/urandom | tr -d " \\n"; echo\n' "$real_openssl" "$real_openssl" > /stub/openssl
chmod 755 /stub/* "$APP/current/bin/"* "$APP/bin/"* /usr/lib/postgresql/16/bin/psql
export PATH=/stub:$PATH
export IPTVOS_ENGINE_WAIT=3 IPTVOS_HEALTH_TRIES=2   # the waits of a real server, shortened

reset() { # a panel installed without a domain: the engine is off
  pkill -f control-port-stub 2>/dev/null
  rm -rf "$DATA/agent/link" "$DATA/core/engine-main.enroll" $T/reports $T/on-record $T/core-started $T/enroll-fails $T/core-broken $T/no-enroll-file
  touch $T/core-up $T/agent-active
  printf 'POSTGRES_PASSWORD=pg-test-only\nADMIN_TOKEN=token-test-only\nDOMAIN=\nPUBLIC_URL=\n' > "$APP/.env"; chmod 600 "$APP/.env"
  echo '{"listen": "127.0.0.1:8090", "channels": [], "workers": {"runtime_dir": "/run/iptvos-agent/workers"}}' > /etc/iptvos/agent.json
  : > $T/systemctl.log; : > $T/agent.log
}
all=""   # everything the commands printed: no secret may be in it
run() { out="$("$@" 2>&1)"; rc=$?; all="$all$out"; }

# ---- helpers (sourced) ------------------------------------------------------------------
# shellcheck disable=SC1091 # the script under test
out="$(IPTVOS_LIB_ONLY=1 . /d/panel/iptvos
  for a in 203.0.113.5 panel.example.com 2001:db8::1 1:: lb-1.example.co.uk; do valid_address "$a" || echo "refused $a"; done
  for a in "" 203.0.113 256.1.1.1 010.1.1.1 "1:2:3:4:5:6:7:" ":1::2" "12345::1" "203.0.113.5:8444" "http://x.example.com" "a b.example.com" 'x;id.example.com' "-x.example.com" localhost '$(id).example.com' ":::" "1:2" "1::2::3" "1:2:3:4:5:6:7:8:9" "1:2:3"; do
    ! valid_address "$a" || echo "accepted $a"; done
  for a in 10.0.0.5 192.168.1.9 172.16.0.1 172.31.9.9 fd00::1; do local_only "$a" || echo "public $a"; done
  for a in 203.0.113.5 172.32.0.1 172.15.0.1 2001:db8::1 fcbarcelona.example.com 10.example.com; do ! local_only "$a" || echo "private $a"; done
  for a in 127.0.0.1 0.0.0.0 ::1 0:0:0:0:0:0:0:1; do itself "$a" || echo "not itself: $a"; done
  for a in 0.pool.example.com 127.example.com 203.0.113.5; do ! itself "$a" || echo "itself: $a"; done
  # shellcheck disable=SC2030 # this subshell's own .env
  APP=$T/app; mkdir -p $APP
  t() { printf '%s\n' "$1" > $APP/.env; [ "$(link_host):$(link_port)" = "$2" ] || echo "link of [$1]: $(link_host):$(link_port), wanted $2"; }
  t "PUBLIC_URL=" ":8444"
  t "PUBLIC_URL=https://panel.example.com" "panel.example.com:8444"
  t "PUBLIC_URL=https://panel.example.com:8443/x" "panel.example.com:8444"
  t "PUBLIC_URL=http://[2001:db8::1]:8080" "2001:db8::1:8444"
  t "ENGINE_LINK_HOST=203.0.113.5"$'\n'"PUBLIC_URL=https://panel.example.com" "203.0.113.5:8444"
  t "ENGINE_LINK_HOST=203.0.113.5"$'\n'"ENGINE_LINK_ADDR=:9444" "203.0.113.5:9444"
  t "ENGINE_LINK_HOST=panel.example.com:9443" "panel.example.com:8444"
  [ "$(link_public_port)" = 9443 ] || echo "public port: $(link_public_port)"
  t "ENGINE_LINK_HOST=2001:db8::1" "2001:db8::1:8444"; [ "$(link_public_port)" = 8444 ] || echo "public port of an IPv6 address: $(link_public_port)"
  t "ENGINE_LINK_HOST=[2001:db8::1]:9443" "2001:db8::1:8444"; [ "$(link_public_port)" = 9443 ] || echo "public port of [v6]:port: $(link_public_port)"
  # main_reports: a report counts for 30 seconds, and never from before the panel's start
  PROC_UPTIME=$T/uptime
  systemctl() { echo "$mono"; }; pg() { echo "$*" > "$T/q"; echo 1; }   # pg runs in a subshell: its query goes to a file
  w() { mono="$1"; echo "$2" > $PROC_UPTIME; main_reports; q="$(cat "$T/q")"; case "$q" in *"make_interval(secs => $3)"*) ;; *) echo "start $1, up $2: $q" ;; esac; }
  w 100000000 105.20 5; w 100000000 100.99 0; w 100000000 5000.00 30; w 100000000 99.00 30; w "" 500.00 30; w n/a 500.00 30
  echo ok)"
[ "$out" = ok ] || bad "helpers: $out"

# ---- no address: check says off and the next step, exit 0 ---------------------------------
reset
run iptvos check
[ "$rc" = 0 ] || bad "check without an address: exit $rc"
has "$out" "Panel:         ready" "check"
has "$out" "Stream engine: off (the panel has no address" "check"
has "$out" "Next step:     sudo iptvos engine on" "check"
preview_off="$out"

# ---- engine on <ip>: the address, the restart, Main enrolled, ready -----------------------
run iptvos engine on 203.0.113.5
[ "$rc" = 0 ] || bad "engine on: exit $rc: $out"
grep -qx 'ENGINE_LINK_HOST=203.0.113.5' "$APP/.env" || bad "engine on: .env: $(grep -c . "$APP/.env") lines, no address"
has "$out" "Step 3/3" "engine on"
has "$out" "Stream engine: ready (Main's agent is connected; address for load balancers: 203.0.113.5, port 8444)" "engine on"
has "$out" "Servers › Add load balancer" "engine on"
[ -f "$DATA/agent/link/cert.pem" ] || bad "engine on: not enrolled"
[ ! -e "$DATA/core/engine-main.enroll" ] || bad "engine on: the enrollment file stays"
grep -q '"main": {"state_dir": "/var/lib/iptvos/agent/link", "play_listen": ":8445", "http_listen": "127.0.0.1:8446", "proxy_listen": "127.0.0.1:8447"}' /etc/iptvos/agent.json || bad "engine on: agent.json: $(cat /etc/iptvos/agent.json)"
grep -qx 'restart iptvos-core' $T/systemctl.log && grep -qx 'restart iptvos-agent' $T/systemctl.log || bad "engine on: restarts: $(tr '\n' ';' < $T/systemctl.log)"
[ "$(grep -c '^enroll' $T/agent.log)" = 1 ] || bad "engine on: enrolled $(grep -c '^enroll' $T/agent.log) times"
[ "$(stat -c %a "$APP/.env")" = 600 ] || bad ".env mode $(stat -c %a "$APP/.env")"
preview_ok="$out"
run iptvos check; [ "$rc" = 0 ] || bad "check after engine on: exit $rc"
run iptvos engine status; has "$out" "Stream engine: ready" "engine status"
# again: nothing to enroll, still ready, no second enrollment
run iptvos engine on; [ "$rc" = 0 ] || bad "engine on again: exit $rc"
[ "$(grep -c '^enroll' $T/agent.log)" = 1 ] || bad "engine on again enrolled once more"
# a restart of the panel while the agent cannot come back (its identity names
# another address): the report from before the restart does not make it "ready"
printf '{"lb":1,"main_url":"https://old.example.com:8444"}\n' > "$DATA/agent/link/bundle.json"; touch $T/reports; sleep 1.1
systemctl restart iptvos-core
run iptvos check
[ "$rc" = 3 ] || bad "a report from before the restart counts: exit $rc: $out"
has "$out" "has not heard from Main's agent" "stale report"
has "$out" "The agent is enrolled for old.example.com:8444, the panel's address is 203.0.113.5:8444 now." "stale report"
has "$out" "Next step:     sudo iptvos check --wait" "stale report"
run iptvos check --wait   # …which enrolls it anew for the address of now
[ "$rc" = 0 ] && grep -qF 'https://203.0.113.5:' "$DATA/agent/link/bundle.json" || bad "identity elsewhere, check --wait: exit $rc: $out"
: > $T/agent.log; echo enroll >> $T/agent.log
# another address: said (load balancers keep the old one), and Main – whose
# identity names the old address – enrolls anew and reports again
run iptvos engine on 203.0.113.9
[ "$rc" = 0 ] || bad "address change: exit $rc: $out"
has "$out" "the address changes from 203.0.113.5 to 203.0.113.9" "address change"
has "$out" "enrolling anew for the new address" "address change"
has "$out" "address for load balancers: 203.0.113.9" "address change"
grep -qF 'https://203.0.113.9:' "$DATA/agent/link/bundle.json" && [ "$(grep -c '^enroll' $T/agent.log)" = 2 ] || bad "address change: Main keeps the old address ($(cat "$DATA/agent/link/bundle.json"), $(tr '\n' ' ' < $T/agent.log))"
# the same address again: no reset, no enrollment
run iptvos engine on 203.0.113.9; [ "$rc" = 0 ] && [ "$(grep -c '^enroll' $T/agent.log)" = 2 ] && [ "$(grep -c reset $T/agent.log)" = 1 ] || bad "same address again: $(tr '\n' ' ' < $T/agent.log)"
# an enrolled Main whose report is late is left alone: no reset, its identity stays
: > $T/agent.log; rm -f $T/reports
run iptvos check --wait
[ "$rc" = 3 ] && ! grep -q reset $T/agent.log && [ -f "$DATA/agent/link/cert.pem" ] || bad "a healthy Main that is late was reset: exit $rc, $(tr '\n' ' ' < $T/agent.log)"
has "$out" "sudo iptvos logs agent" "late report"; hasnt "$out" "enrolling" "late report"
# a backup restored over this server: the database holds another certificate, the address is the same
echo fingerprint-of-the-backup > $T/on-record; systemctl restart iptvos-core
run iptvos check; [ "$rc" = 3 ] || bad "another certificate: exit $rc"
has "$out" "holds another certificate than this server's agent has" "another certificate"
run iptvos check --wait
[ "$rc" = 0 ] && [ "$(grep -c reset $T/agent.log)" = 1 ] && [ "$(grep -c '^enroll' $T/agent.log)" = 1 ] || bad "another certificate, check --wait: exit $rc, $(tr '\n' ' ' < $T/agent.log): $out"
# another control port: the agent dials the old one, so it enrolls anew
echo 'ENGINE_LINK_ADDR=:9444' >> "$APP/.env"
run iptvos engine on
[ "$rc" = 0 ] && grep -qF 'https://203.0.113.9:9444"' "$DATA/agent/link/bundle.json" || bad "another port: exit $rc, $(cat "$DATA/agent/link/bundle.json"): $out"
# a domain, removed, then an IP: Main, enrolled for the domain, enrolls for the IP
reset
run iptvos domain panel.example.com; [ "$rc" = 0 ] || bad "domain: exit $rc: $out"
has "$out" "address for load balancers: panel.example.com, port 8444" "domain"
run iptvos domain --none; has "$out" "Stream engine: off (the panel has no address" "domain --none"
[ -f "$DATA/agent/link/cert.pem" ] || bad "domain --none took the agent's identity (the engine is off)"
run iptvos engine on 203.0.113.5
[ "$rc" = 0 ] && grep -qF 'https://203.0.113.5:' "$DATA/agent/link/bundle.json" || bad "domain, none, then an IP: exit $rc, $(cat "$DATA/agent/link/bundle.json"): $out"
# the engine off: another domain clears nothing (no new code would come; the agent needs its identity to start)
run iptvos engine off; : > $T/agent.log
run iptvos domain other.example.com
[ -f "$DATA/agent/link/cert.pem" ] && ! grep -q reset $T/agent.log || bad "the identity was cleared while the engine is off"
hasnt "$out" "enrolling anew" "domain while the engine is off"
# a control port and an address with a port, set by hand, survive off and on
reset; printf 'ENGINE_LINK_ADDR=:9444\nENGINE_LINK_HOST=panel.example.com:9443\n' >> "$APP/.env"
run iptvos engine off; run iptvos engine on
[ "$rc" = 0 ] || bad "hand-set values: exit $rc: $out"
grep -qx 'ENGINE_LINK_ADDR=:9444' "$APP/.env" && grep -qx 'ENGINE_LINK_HOST=panel.example.com:9443' "$APP/.env" || bad "hand-set values changed: $(grep ENGINE_ "$APP/.env" | tr '\n' ' ')"
has "$out" "address for load balancers: panel.example.com, port 9443" "hand-set values"

# ---- the panel knows an agent, this server has no identity of it (a restored backup) -------
reset; echo 'ENGINE_LINK_HOST=203.0.113.5' >> "$APP/.env"; echo fingerprint-of-the-backup > $T/on-record; systemctl restart iptvos-core
run iptvos check; [ "$rc" = 3 ] || bad "lost identity: exit $rc"
has "$out" "the server has no identity of it" "lost identity"; has "$out" "Next step:     sudo iptvos check --wait" "lost identity"
rm -f $T/lock-free-at-restart $T/agent-lock-leaked; : > $T/systemctl.log
run iptvos check --wait
[ "$rc" = 0 ] && [ -f "$DATA/agent/link/cert.pem" ] || bad "lost identity, check --wait: exit $rc: $out"
has "$out" "Stream engine: ready" "lost identity, check --wait"
# the check and the restart are one step: no install could begin in between
grep -qx 'restart iptvos-core' $T/systemctl.log || bad "lost identity, check --wait: no restart"
[ ! -f $T/lock-free-at-restart ] || bad "lost identity, check --wait: an install could start while the panel restarted"
[ ! -f $T/agent-lock-leaked ] || bad "lost identity, check --wait: the install lock's holder got the agent lock"
runuser -u iptvos -- flock -n -x "$DATA/core/engine-installs.lock" true || bad "check --wait left the install lock held"
! pgrep -f 'flock -n -x' >/dev/null || bad "check --wait left its lock holder running"

# ---- the same while a load balancer install runs in the panel: no restart (it would drop the job) ----
reset; echo 'ENGINE_LINK_HOST=203.0.113.5' >> "$APP/.env"; echo fingerprint-of-the-backup > $T/on-record; systemctl restart iptvos-core
# the panel holds the install lock shared while an install runs (install.go)
runuser -u iptvos -- flock -o -s "$DATA/core/engine-installs.lock" sleep 600 & inst=$!   # -o: only flock holds it
sleep 0.5; : > $T/systemctl.log; : > $T/agent.log
run iptvos check --wait
[ "$rc" = 3 ] || bad "an install runs, check --wait: exit $rc: $out"
! grep -qx 'restart iptvos-core' $T/systemctl.log || bad "an install runs: the panel was restarted"
! grep -q reset $T/agent.log || bad "an install runs: Main's enrollment was cleared"
has "$out" "a load balancer install is running in the panel" "an install runs"
has "$out" "Next step:     sudo iptvos check --wait" "an install runs"
[ "$(grep -c 'a load balancer install is running' <<< "$out")" = 1 ] || bad "an install runs: the warning more than once"
! pgrep -f 'flock -n -x' >/dev/null || bad "an install runs: a lock holder is left running"
pkill -f "flock -o -s $DATA/core/engine-installs.lock" 2>/dev/null; wait "$inst" 2>/dev/null
rm -f $T/lock-free-at-restart; : > $T/systemctl.log
run iptvos check --wait
[ "$rc" = 0 ] && [ -f "$DATA/agent/link/cert.pem" ] && grep -qx 'restart iptvos-core' $T/systemctl.log || bad "the install ended, check --wait: exit $rc: $out"
[ ! -f $T/lock-free-at-restart ] || bad "the install ended: an install could start while the panel restarted"

# ---- the path unit's command: the file appears (a restart with the engine on) --------------
reset; echo 'ENGINE_LINK_HOST=203.0.113.5' >> "$APP/.env"
systemctl restart iptvos-core   # the panel wrote the file; iptvos-main-enroll.path runs:
grep -q "^ExecStart=$APP/current/iptvos main-enroll$" /d/panel/iptvos 2>/dev/null || grep -q 'ExecStart=\$CUR/iptvos main-enroll' /d/panel/iptvos || bad "the path unit's service does not run the release's own host command"
run iptvos main-enroll
[ "$rc" = 0 ] && [ -f "$DATA/agent/link/cert.pem" ] && [ ! -e "$DATA/core/engine-main.enroll" ] || bad "main-enroll: exit $rc: $out"
run iptvos main-enroll   # the file is gone (the unit fires for that too): nothing, no error
[ "$rc" = 0 ] && [ -z "$out" ] && [ "$(grep -c '^enroll' $T/agent.log)" = 1 ] || bad "main-enroll again: exit $rc: $out"
run iptvos check; [ "$rc" = 0 ] || bad "check after main-enroll: exit $rc: $out"

# two at once (the path unit against an update's agent-sync): one enrollment
reset; echo 'ENGINE_LINK_HOST=203.0.113.5' >> "$APP/.env"; systemctl restart iptvos-core
iptvos main-enroll > $T/a.out 2>&1 & iptvos agent-sync > $T/b.out 2>&1; wait
all="$all$(cat $T/a.out $T/b.out)"
[ "$(grep -c '^enroll' $T/agent.log)" = 1 ] || bad "two at once: enrolled $(grep -c '^enroll' $T/agent.log) times"
[ "$(grep -o '"main"' /etc/iptvos/agent.json | wc -l)" = 1 ] || bad "two at once: agent.json: $(cat /etc/iptvos/agent.json)"

# ---- failures: each its own words, the next step, exit 3 (2: the panel itself) -------------
# the enrollment is refused
reset; touch $T/enroll-fails
run iptvos engine on 203.0.113.5
[ "$rc" = 3 ] || bad "refused enrollment: exit $rc"
has "$out" "NOT READY – the agent of this server (Main) is not enrolled yet" "refused enrollment"
has "$out" "Next step:     sudo iptvos restart core" "refused enrollment"
hasnt "$out" "Add load balancer" "refused enrollment"
preview_fail="$out"
# a file that is not the panel's form is not used
reset; echo 'ENGINE_LINK_HOST=203.0.113.5' >> "$APP/.env"; systemctl restart iptvos-core
printf 'https://203.0.113.77:8444/lb/v1/enroll\n%s\n' "$CODE" > "$DATA/core/engine-main.enroll"
run iptvos main-enroll
has "$out" "is not valid – skipped" "foreign enrollment URL"; [ ! -s $T/agent.log ] || bad "enrolled with a foreign URL"
# the control port does not open
reset; touch $T/no-enroll-file; echo 'ENGINE_LINK_HOST=203.0.113.5' >> "$APP/.env"
run iptvos check
[ "$rc" = 3 ] || bad "control port closed: exit $rc"
has "$out" "the control port 8444 is not open" "control port closed"; has "$out" "sudo iptvos logs core" "control port closed"
# enrolled, the agent stopped
reset; iptvos engine on 203.0.113.5 >/dev/null 2>&1; rm -f $T/agent-active
run iptvos check; [ "$rc" = 3 ] || bad "agent stopped: exit $rc"
has "$out" "the stream agent is not running" "agent stopped"; has "$out" "sudo iptvos start agent" "agent stopped"
# enrolled and running, the panel does not hear from it
touch $T/agent-active; rm -f $T/reports
run iptvos check; [ "$rc" = 3 ] || bad "not connected: exit $rc"
has "$out" "has not heard from Main's agent" "not connected"; has "$out" "sudo iptvos logs agent" "not connected"
has "$out" "The agent reaches the panel at 203.0.113.5, port 8444" "not connected"
# the panel itself is down: its own answer, the engine is not judged
rm -f $T/core-up
run iptvos check; [ "$rc" = 2 ] || bad "panel down: exit $rc"
has "$out" "Panel:         NOT READY" "panel down"; has "$out" "Stream engine: not checked" "panel down"
preview_panel="$out"
touch $T/core-up
# the panel does not come back after the change
reset; rm -f $T/core-up
run iptvos engine on 203.0.113.5
[ "$rc" = 1 ] || bad "engine on, panel not healthy: exit $rc"
has "$out" "next step: sudo iptvos logs core" "engine on, panel not healthy"

# ---- addresses that are refused, before anything changes ----------------------------------
reset
for a in 127.0.0.1 ::1 "203.0.113.5:8444" "http://panel.example.com" 'x;id' "203.0.113" ""; do
  run iptvos engine on "$a"
  [ "$rc" = 1 ] || bad "engine on $a: exit $rc"
  has "$out" "next step: sudo iptvos engine on <public IP or name>" "engine on $a"
  ! grep -q '^ENGINE_LINK_HOST=' "$APP/.env" || bad "engine on $a wrote .env"
  [ ! -s $T/systemctl.log ] || bad "engine on $a restarted something"
done
run iptvos engine on 10.0.0.5; has "$out" "10.0.0.5 is a private address" "private address"

# ---- off and on again ----------------------------------------------------------------------
run iptvos engine off; grep -qx 'ENGINE_LINK_ADDR=off' "$APP/.env" || bad "engine off"
run iptvos check; [ "$rc" = 0 ] || bad "check when off: exit $rc"; has "$out" "Stream engine: off (ENGINE_LINK_ADDR=off" "check when off"
run iptvos engine on; [ "$rc" = 0 ] || bad "engine on after off: exit $rc: $out"
! grep -qx 'ENGINE_LINK_ADDR=off' "$APP/.env" || bad "still off in .env"

# ---- the installer, end to end, on a "fresh server" ----------------------------------------
# A made-up package (stand-in programs, the real host command) that nobody
# signed. The real installer must refuse it. Its steps after that check run in
# a copy whose signature check is taken out – in this container only – so the
# steps, the two checks and the end of the output are seen without a release.
case "$(uname -m)" in x86_64) arch=amd64 ;; *) arch=arm64 ;; esac
P=$T/pkg/iptvos-panel-2.0.0-linux-$arch
mkdir -p "$P/bin" /run/systemd/system
cp "$APP/current/bin/iptv-core" "$APP/bin/iptv-agent" "$P/bin/"; cp /d/panel/iptvos "$P/iptvos"; chmod 755 "$P/iptvos"
echo 2.0.0 > "$P/VERSION"; echo "$arch" > "$P/ARCH"
tar -C $T/pkg -czf "$P.tar.gz" "$(basename "$P")"
(cd $T/pkg && sha256sum "$(basename "$P").tar.gz" > SHA256SUMS && : > SHA256SUMS.sig)
for u in postgres redis; do id $u >/dev/null 2>&1 || useradd --system $u; done
# apt-locked: Ubuntu's own updates hold the lock of the packages' folder once,
# the one DPkg::Lock::Timeout does not wait for
cat > /stub/apt-get <<EOF
#!/bin/sh
[ ! -f $T/apt-fails ] || exit 100
case "\$*" in *install*)
  if [ -f $T/apt-locked ]; then rm -f $T/apt-locked; echo "E: Could not get lock /var/cache/apt/archives/lock. It is held by process 1 (apt-get)" >&2; exit 100; fi ;;
esac
exit 0
EOF
printf '#!/bin/sh\n[ "$1" != 10 ] || exit 0\nexec /usr/bin/sleep "$@"\n' > /stub/sleep   # the wait between two tries of apt-get
printf '#!/bin/sh\nwhile [ $# -gt 0 ]; do [ "$1" = -f ] && echo dump > "$2"; shift; done\nexit 0\n' > /usr/lib/postgresql/16/bin/pg_dump
printf '#!/bin/sh\nexit 0\n' > /usr/lib/postgresql/16/bin/postgres
printf '#!/bin/sh\n[ -f %s/db/PG_VERSION ]\n' "$DATA" > /usr/lib/postgresql/16/bin/pg_isready   # no cluster, no answer
# a cluster as initdb makes it: the version file in its folder first, the rest
# after it (initdb-cut: the server went away in between)
cat > /usr/lib/postgresql/16/bin/initdb <<EOF
#!/bin/sh
[ ! -f $T/initdb-fails ] || exit 1
while [ \$# -gt 0 ]; do [ "\$1" = -D ] && d="\$2"; shift; done
echo 16 > "\$d/PG_VERSION"
[ ! -f $T/initdb-cut ] || exit 1
echo x > "\$d/whole"
EOF
# kill-at-mv N: the installer goes away at the Nth mv of a release or of current
cat > /stub/mv <<EOF
#!/bin/bash
case "\$*" in *$APP/releases/*|*$APP/current*)
  if [ -f $T/kill-at-mv ]; then
    n=\$(cat $T/kill-at-mv)
    if [ "\$n" -gt 1 ]; then echo \$((n - 1)) > $T/kill-at-mv; else rm -f $T/kill-at-mv; kill -9 \$PPID; exit 1; fi
  fi ;;
esac
exec /usr/bin/mv "\$@"
EOF
printf '#!/bin/sh\nexit 0\n' > /stub/sysctl
chmod 755 /stub/* /usr/lib/postgresql/16/bin/*
# both copies: the pre-flight's size checks may be waived without --dry-run (a container is small)
sed 's/^allowed() { \[ "\$DRY" = 1 \] \&\& /allowed() { /' /d/install-panel.sh > $T/install-real.sh
sed 's/^verify() { .*/verify() { true; }/' $T/install-real.sh > $T/install-unverified.sh
grep -q '^allowed() { case' $T/install-real.sh && grep -qx 'verify() { true; }' $T/install-unverified.sh || bad "the installer's test copies were not made"
export IPTVOS_TEST_ALLOW=ram,disk
fresh() {
  pkill -f control-port-stub 2>/dev/null
  rm -rf "$APP" "$DATA" /etc/iptvos /usr/local/bin/iptvos /root/iptvos-install $T/reports $T/on-record $T/core-started $T/enroll-fails $T/apt-fails $T/admins $T/no-database $T/initdb-cut $T/kill-at-mv
  touch $T/core-up $T/agent-active; : > $T/systemctl.log; : > $T/agent.log
}
token() { sed -n 's/^ADMIN_TOKEN=//p' "$APP/.env" 2>/dev/null; }

# the real installer refuses the unsigned package and installs nothing
fresh; run bash $T/install-real.sh --package "$P.tar.gz" --ip 203.0.113.5
[ "$rc" = 1 ] || bad "unsigned package: exit $rc"
has "$out" "the release is not signed with the release key – refusing it" "unsigned package"
has "$out" "Failed in step 3/7: Verifying the release package (signature, checksum)" "unsigned package"
has "$out" "Next step: use the package, SHA256SUMS and SHA256SUMS.sig exactly as published" "unsigned package"
[ ! -e "$APP/current" ] && [ ! -e "$APP/.env" ] || bad "unsigned package: something was installed"
[ -z "$(ls -A /root/iptvos-install 2>/dev/null)" ] || bad "unsigned package: the download folder stays"
preview_unsigned="$out"

# This container deliberately has no network. Fail before making changes.
fresh; run bash $T/install-unverified.sh --package "$P.tar.gz"
has "$out" "No usable server address found" "missing route"
[ ! -e "$APP/.env" ] || bad "no usable address: settings written"
printf '%s\n' '#!/bin/sh' 'echo "route dev eth0 src 192.0.2.24"' >/stub/ip
chmod +x /stub/ip

# a command that fails on its own names its step too
fresh; touch $T/apt-fails; run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 100 ] || bad "apt fails: exit $rc"
has "$out" "a command of this step failed (exit 100)" "apt fails"; has "$out" "Failed in step 2/7: Installing packages" "apt fails"
has "$out" "Next step: check that this server reaches Ubuntu's package servers" "apt fails"

# Ubuntu installs its own updates: waited for, at the install too
fresh; touch $T/apt-locked; run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] && [ ! -f $T/apt-locked ] || bad "apt's lock is held for a moment: exit $rc: $out"
has "$out" "Ubuntu installs its own updates on this server: waiting" "apt's lock is held for a moment"
all="${all//$(token)/}"

# --ip: every step, the engine on, Main enrolled by the install, both checks
mv /stub/ip /stub/ip.saved
fresh; run bash $T/install-unverified.sh --package "$P.tar.gz" --ip 203.0.113.5
mv /stub/ip.saved /stub/ip
[ "$rc" = 0 ] || bad "install --ip: exit $rc: $out"
for n in 1 2 3 4 5 6 7; do has "$out" "[$n/7]" "install --ip"; done
has "$out" "Panel:         ready" "install --ip"
has "$out" "Address:       http://203.0.113.5/" "explicit address without a route"
has "$out" "Stream engine: ready (Main's agent is connected; address for load balancers: 203.0.113.5, port 8444)" "install --ip"
has "$out" "Not encrypted (plain HTTP)" "install --ip"
has "$out" "Load balancers: added in the panel" "install --ip"
grep -qx 'ENGINE_LINK_HOST=203.0.113.5' "$APP/.env" || bad "install --ip: no address in .env"
[ -f "$DATA/agent/link/cert.pem" ] && [ "$(grep -c '^enroll' $T/agent.log)" = 1 ] || bad "install --ip: Main not enrolled once"
grep -q "^PathChanged=$DATA/core/engine-main.enroll$" /etc/systemd/system/iptvos-main-enroll.path || bad "no path unit"
grep -q '^ExecStart=/opt/iptvos/current/iptvos main-enroll$' /etc/systemd/system/iptvos-main-enroll.service || bad "no enroll service"
grep -qx 'enable -q iptvos-main-enroll.path' $T/systemctl.log || bad "the path unit is not enabled"
tok="$(token)"; [ "${#tok}" = 64 ] || bad "no setup token"
[ "$(grep -oF "$tok" <<< "$out" | wc -l)" = 1 ] || bad "the setup token is not shown exactly once"
all="${all//$tok/}"   # shown once on purpose (the operator's terminal); nothing else may be
for k in POSTGRES_PASSWORD REDIS_PASSWORD SECRET_KEY DB_APP_PASSWORD; do
  v="$(sed -n "s/^$k=//p" "$APP/.env")"; [ -n "$v" ] || { bad "no $k"; continue; }
  hasnt "$out" "$v" "install --ip: $k in the output"
done
preview_install="${out//$tok/<shown once on the server; left out here>}"
# again on the installed server: kept, no token, no second enrollment
run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] || bad "install again: exit $rc"; hasnt "$out" "Setup token" "install again"
[ "$(token)" = "$tok" ] && [ "$(grep -c '^enroll' $T/agent.log)" = 1 ] || bad "install again changed the token or enrolled again"
has "$out" "Stream engine: ready" "install again"
# again with another --ip: the address, a restart of the panel, Main for it
: > $T/systemctl.log
run bash $T/install-unverified.sh --package "$P.tar.gz" --ip 203.0.113.9
[ "$rc" = 0 ] || bad "install again with another --ip: exit $rc: $out"
has "$out" "address for load balancers: 203.0.113.9, port 8444" "install again with another --ip"
grep -qx 'restart iptvos-core' $T/systemctl.log || bad "install again with another --ip: the panel was not restarted"
grep -qF 'https://203.0.113.9:' "$DATA/agent/link/bundle.json" || bad "install again with another --ip: Main keeps the old address"

# again with a domain: the running panel gets it too (its links, its address for the load balancers)
fresh; run bash $T/install-unverified.sh --package "$P.tar.gz"
: > $T/systemctl.log; run bash $T/install-unverified.sh --package "$P.tar.gz" --domain panel.example.com --email you@example.com
[ "$rc" = 0 ] || bad "install again with --domain: exit $rc: $out"
has "$out" "Address:       https://panel.example.com/" "install again with --domain"
grep -qx 'PUBLIC_URL=https://panel.example.com' "$APP/.env" || bad "install again with --domain: .env"
grep -q '^restart .*iptvos-core' $T/systemctl.log || bad "install again with --domain: the running panel keeps the address of before"
grep -qE '^(restart|reload) .*iptvos-web' $T/systemctl.log || bad "install again with --domain: Caddy keeps the address of before"
: > $T/systemctl.log; run bash $T/install-unverified.sh --package "$P.tar.gz" --domain panel.example.com
! grep -q '^restart .*iptvos-core' $T/systemctl.log || bad "install again with the same --domain restarted the panel"

# the firewall comes on last: every port SSH listens on is let in before, as
# sshd -T tells it (its words in lower or mixed case, by its version) and as
# ssh.socket has it (Ubuntu 24.04 and later start sshd by it)
ssh_rules() { # ssh_rules WHAT PORTS: those and no others are let in, before the firewall is on
  : > $T/ufw.log; run bash $T/install-unverified.sh --package "$P.tar.gz"
  [ "$rc" = 0 ] || bad "$1: exit $rc: $out"
  got="$(sed -n '/enable$/q; s#^limit \([0-9]*\)/tcp$#\1#p' $T/ufw.log | tr '\n' ' ')"
  [ "$got" = "$2 " ] || bad "$1: SSH ports let in: ${got:-none}, wanted $2"
}
sshd_says() { { echo '#!/bin/sh'; printf 'echo "%s"\n' "$@"; } > /stub/sshd; chmod 755 /stub/sshd; }
ssh_rules "no word of sshd" 22
sshd_says "port 2222" "listenaddress 0.0.0.0:2222" "listenaddress [::]:2222"; ssh_rules "another SSH port" 2222
sshd_says "Port 2222" "ListenAddress 0.0.0.0:2222" "ListenAddress [::]:2222"; ssh_rules "another SSH port, mixed case" 2222
sshd_says "port 22" "port 2222" "listenaddress 0.0.0.0:22" "listenaddress [::]:22" "listenaddress 0.0.0.0:2222" "listenaddress [::]:2222"
ssh_rules "two SSH ports" "22 2222"
sshd_says "port 22" "listenaddress 203.0.113.5:2200"; ssh_rules "the port of a ListenAddress" 2200
sshd_says "port 22" "listenaddress 0.0.0.0:22"; printf 'Listen=0.0.0.0:2022 (Stream)\nListen=[::]:2022 (Stream)\n' > $T/ssh-listen
ssh_rules "the port of ssh.socket" "22 2022"
rm -f /stub/sshd $T/ssh-listen

# Default discovery, preserving explicit settings on a rerun.
fresh; run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] || bad "automatic setup: exit $rc"
has "$out" "Stream engine: ready" "automatic setup"
has "$out" "address for load balancers: 192.0.2.24" "automatic setup"
grep -qx 'ENGINE_LINK_HOST=192.0.2.24' "$APP/.env" || bad "detected address missing"
all="${all//$(token)/}"
run iptvos engine on 203.0.113.5
[ "$rc" = 0 ] || bad "address override failed"
run bash $T/install-unverified.sh --package "$P.tar.gz"
has "$out" "address for load balancers: 203.0.113.5" "rerun keeps override"

# a first install that ended before its database: the next run is still the
# first one (the address of the stream engine, the setup token)
fresh; touch $T/initdb-fails; run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" != 0 ] && [ -x "$APP/current/bin/iptv-core" ] && [ -n "$(token)" ] || bad "the broken install was not played: exit $rc"
rm -f $T/initdb-fails; sed -i '/^ENGINE_LINK_HOST=/d' "$APP/.env"   # as it is while the release files are fetched
tok="$(token)"; run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] || bad "after a broken install: exit $rc: $out"
has "$out" "Setup token (shown this once): $tok" "after a broken install"
has "$out" "address for load balancers: 192.0.2.24" "after a broken install"
all="${all//$tok/}"
# ended between the cluster and its database, or before anybody set the panel up
touch $T/no-database; : > $T/database.log; chmod 666 $T/database.log; echo 0 > $T/admins
run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] && grep -qx created $T/database.log || bad "a cluster without the panel's database: exit $rc, not created"
has "$out" "Setup token (shown this once): $tok" "a panel nobody has set up"
all="${all//$tok/}"
echo 1 > $T/admins; run bash $T/install-unverified.sh --package "$P.tar.gz"
hasnt "$out" "Setup token" "a panel that is set up"
rm -f $T/admins

# cut off while initdb runs: the next run makes a whole cluster, and what the
# first one was told (--ip, --channel, --base-url) stays
fresh; touch $T/initdb-cut
run bash $T/install-unverified.sh --package "$P.tar.gz" --ip 203.0.113.5 --channel beta --base-url https://mirror.example.com/releases
[ "$rc" != 0 ] && [ ! -f "$DATA/db/whole" ] || bad "the cut-off initdb was not played: exit $rc"
rm -f $T/initdb-cut; run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] && [ -f "$DATA/db/whole" ] || bad "after a cut-off initdb: exit $rc, $(ls "$DATA/db" 2>&1): $out"
for l in ENGINE_LINK_HOST=203.0.113.5 UPDATE_CHANNEL=beta UPDATE_URL=https://mirror.example.com/releases; do
  grep -qx "$l" "$APP/.env" || bad "after a cut-off first install: no $l: $(grep -E '^(ENGINE_LINK_HOST|UPDATE_)' "$APP/.env" | tr '\n' ' ')"
done
[ -z "$(ls -d "$DATA"/db.* 2>/dev/null)" ] || bad "after a cut-off initdb: an unfinished cluster stays"
all="${all//$(token)/}"
# the same with a domain: the detected address does not take its place
fresh; touch $T/initdb-fails; run bash $T/install-unverified.sh --package "$P.tar.gz" --domain panel.example.com
rm -f $T/initdb-fails; run bash $T/install-unverified.sh --package "$P.tar.gz"
has "$out" "address for load balancers: panel.example.com, port 8444" "after a cut-off first install with --domain"
all="${all//$(token)/}"

# an installed panel whose database is not there (its disk is not mounted): nothing is changed
# (without DB_APP in .env the panel's own files or its role's password tell it)
/usr/bin/cp -p "$APP/.env" $T/env
for l in '/^DB_APP/d' '/^DB_APP=/d'; do
  sed -i "$l" "$APP/.env"; mv "$DATA/db" /disk; mkdir "$DATA/db"
  [ "$l" != '/^DB_APP=/d' ] || { mkdir /core; /usr/bin/cp -a "$DATA/core/." /core/; find "$DATA/core" -type f -delete; }
  run bash $T/install-unverified.sh --package "$P.tar.gz"
  [ "$rc" = 1 ] && [ -z "$(ls -A "$DATA/db")" ] || bad "no database and no DB_APP ($l): exit $rc, a new one was made"
  has "$out" "is its disk mounted" "no database and no DB_APP ($l)"
  rm -rf "$DATA/db"; mv /disk "$DATA/db"; [ ! -d /core ] || { /usr/bin/cp -a /core/. "$DATA/core/"; rm -rf /core; }
  /usr/bin/cp -p $T/env "$APP/.env"
done
for d in "$DATA/db" "$DATA"; do
  mv "$d" /disk; mkdir "$d"; before="$(cat "$APP/.env"; ls -lR --time-style=full-iso "$d")"; : > $T/systemctl.log
  run bash $T/install-unverified.sh --package "$P.tar.gz"
  [ "$rc" = 1 ] && [ "$before" = "$(cat "$APP/.env"; ls -lR --time-style=full-iso "$d")" ] || bad "$d is not mounted: exit $rc, something was changed: $(ls -A "$d")"
  has "$out" "is its disk mounted" "$d is not mounted"
  ! grep -qE '^(re)?start|^stop' $T/systemctl.log || bad "$d is not mounted: services: $(tr '\n' ';' < $T/systemctl.log)"
  rm -rf "$d"; mv /disk "$d"
done
run bash $T/install-unverified.sh --package "$P.tar.gz"; [ "$rc" = 0 ] || bad "with its disk again: exit $rc: $out"

# not while an update runs
exec 7> "$APP/update.lock"; flock 7; before="$(ls -l --time-style=full-iso "$APP/.env" "$APP/current" "$APP/releases")"
run bash $T/install-unverified.sh --package "$P.tar.gz"
exec 7>&-
[ "$rc" = 1 ] && [ "$before" = "$(ls -l --time-style=full-iso "$APP/.env" "$APP/current" "$APP/releases")" ] || bad "the installer during an update: exit $rc"
has "$out" "wait for it to end, then run the installer again" "the installer during an update"

# killed while the release is put in place once more: a whole one stays, the next run repairs
tok="$(token)"; cut=1 n=0
while [ $cut = 1 ] && [ $n -lt 20 ]; do
  n=$((n + 1)); echo $n > $T/kill-at-mv; run bash $T/install-unverified.sh --package "$P.tar.gz"
  [ ! -f $T/kill-at-mv ] || { cut=0; rm -f $T/kill-at-mv; continue; }
  [ -x "$APP/current/bin/iptv-core" ] || bad "killed at mv $n: no release left ($(readlink "$APP/current"))"
  run bash $T/install-unverified.sh --package "$P.tar.gz"
  [ "$rc" = 0 ] && [ "$(token)" = "$tok" ] && [ "$(readlink "$APP/current")" = "$APP/releases/2.0.0" ] || bad "after a kill at mv $n: exit $rc: $out"
done
[ $n -gt 2 ] && [ $n -lt 20 ] || bad "kills of the installer played: $n"

# the release is gone (an older installer was killed there), the panel's data is not: it is put back
rm -rf "$APP/releases/2.0.0"
run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] && [ -x "$APP/current/bin/iptv-core" ] && [ "$(token)" = "$tok" ] && [ -f "$DATA/db/whole" ] || bad "a panel without its release: exit $rc: $out"
has "$out" "program files of IPTV OS 2.0.0 are missing" "a panel without its release"
hasnt "$out" "Setup token" "a panel without its release (it has admins)"
# ... but a server that never was a panel is left alone
mv "$APP/.env" $T/env; rm -rf "$APP/releases/2.0.0"; run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 1 ] || bad "a streaming server: exit $rc"; has "$out" "holds a streaming server (edge)" "a streaming server"
mv $T/env "$APP/.env"; run bash $T/install-unverified.sh --package "$P.tar.gz"

# over an interrupted update: the installer finished it, nothing goes back to the release before
echo "$APP/releases/1.9.0" > "$APP/update.pending"
run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] && [ ! -e "$APP/update.pending" ] || bad "the installer over an interrupted update: exit $rc, still marked as unfinished"

# again without options: the release channel and the mirror stay, and the room a fresh server needs is not asked for
sed -i 's#^UPDATE_CHANNEL=.*#UPDATE_CHANNEL=beta#; s#^UPDATE_URL=.*#UPDATE_URL=https://mirror.example.com/releases#' "$APP/.env"
printf '#!/bin/sh\nprintf "Filesystem MB Used Available Capacity Mounted\\n/dev/x 9 1 5000 1%%%% /\\n"\n' > /stub/df; chmod 755 /stub/df
run bash $T/install-unverified.sh --package "$P.tar.gz"
[ "$rc" = 0 ] && grep -qx UPDATE_CHANNEL=beta "$APP/.env" && grep -qx UPDATE_URL=https://mirror.example.com/releases "$APP/.env" ||
  bad "again without options: exit $rc, $(grep ^UPDATE_ "$APP/.env" | tr '\n' ' ')"
hasnt "$out" "20 GB" "again on a server with 5 GB free"
rm -f /stub/df
run bash $T/install-unverified.sh --package "$P.tar.gz" --channel stable
grep -qx UPDATE_CHANNEL=stable "$APP/.env" || bad "again with --channel: $(grep ^UPDATE_CHANNEL "$APP/.env")"

# a panel with the package with modules keeps it: at the same version, and at a newer one
# (curl and systemd-run hand out the made-up packages of $T/pkg and $T/pkg-mod)
modpkg() { # modpkg VERSION: both packages of VERSION
  local n="iptvos-panel-$1-linux-$arch" m="iptvos-panel-modules-$1-linux-$arch"
  rm -rf $T/pkg-mod $T/mk; mkdir -p $T/pkg-mod $T/mk
  cp -a "$P" "$T/mk/$n"; echo "$1" > "$T/mk/$n/VERSION"; cp -a "$T/mk/$n" "$T/mk/$m"; echo modules > "$T/mk/$m/EDITION"
  tar -C $T/mk -czf "$T/pkg-mod/$n.tar.gz" "$n"; tar -C $T/mk -czf "$T/pkg-mod/$m.tar.gz" "$m"
  (cd $T/pkg-mod && sha256sum -- *.tar.gz > SHA256SUMS && : > SHA256SUMS.sig)
}
cat > /stub/curl <<EOF
#!/bin/bash
while [ \$# -gt 0 ]; do case "\$1" in -o) out="\$2"; shift ;; http*) url="\$1" ;; esac; shift; done
if [ -f "$T/pkg-mod/\${url##*/}" ]; then cp "$T/pkg-mod/\${url##*/}" "\$out"; printf 200; else printf 404; fi
EOF
cat > /stub/systemd-run <<EOF
#!/bin/bash
case "\$*" in
  *"module-package status"*) echo modules ;;
  *"module-package fetch"*)
    while [ \$# -gt 0 ]; do [ "\$1" = -out ] && d="\$2"; shift; done
    cp $T/pkg-mod/* "\$d/"; chown iptvos "\$d"/*; basename $T/pkg-mod/iptvos-panel-modules-*.tar.gz ;;
esac
EOF
sed -i 's/^verify_sig() .*/verify_sig() { return 0; }\nverify_sig_real() {/' "$P/iptvos"   # nobody signed these either
grep -q '^verify_sig() { return 0; }' "$P/iptvos" || bad "the package's test copy was not made"
chmod 755 /stub/curl /stub/systemd-run
modpkg 2.0.0
fresh; run bash $T/install-unverified.sh --package "$T/pkg-mod/iptvos-panel-modules-2.0.0-linux-$arch.tar.gz"
[ "$rc" = 0 ] && [ "$(cat "$APP/current/EDITION" 2>/dev/null)" = modules ] || bad "the package with modules: exit $rc: $out"
all="${all//$(token)/}"
run bash $T/install-unverified.sh --version 2.0.0
[ "$rc" = 0 ] && [ "$(cat "$APP/current/EDITION" 2>/dev/null)" = modules ] || bad "again over the package with modules: exit $rc, $(cat "$APP/current/EDITION" 2>&1)"
# without its release: the installed version again first, never another one over the database
rm -rf "$(readlink -f "$APP/current")"; modpkg 2.0.1; run bash $T/install-unverified.sh --version 2.0.1
[ "$rc" = 1 ] && has "$out" "IPTV OS 2.0.0 first" "another version over a panel without its release" || bad "another version over a panel without its release: exit $rc"
modpkg 2.0.0; run bash $T/install-unverified.sh
[ "$rc" = 0 ] && [ "$(cat "$APP/current/VERSION")" = 2.0.0 ] || bad "a panel without its release, no options: exit $rc: $out"
has "$out" "iptvos update --modules" "a panel without its release, with modules"
rm -rf "$APP/releases"/*; run bash $T/install-unverified.sh --package "$T/pkg-mod/iptvos-panel-modules-2.0.0-linux-$arch.tar.gz"
[ "$(cat "$APP/current/EDITION" 2>/dev/null)" = modules ] || bad "the package with modules again: exit $rc: $out"
modpkg 2.0.1
run bash $T/install-unverified.sh --version 2.0.1
[ "$rc" = 0 ] && [ "$(cat "$APP/current/VERSION")" = 2.0.1 ] && [ "$(cat "$APP/current/EDITION" 2>/dev/null)" = modules ] ||
  bad "a newer release over the package with modules: exit $rc, $(cat "$APP/current/VERSION" "$APP/current/EDITION" 2>&1): $out"
rm -f /stub/curl /stub/systemd-run

# --domain: as before, and Main enrolls
fresh; run bash $T/install-unverified.sh --package "$P.tar.gz" --domain panel.example.com
[ "$rc" = 0 ] || bad "install --domain: exit $rc: $out"
has "$out" "Address:       https://panel.example.com/" "install --domain"; hasnt "$out" "Not encrypted" "install --domain"
has "$out" "address for load balancers: panel.example.com, port 8444" "install --domain"
! grep -q '^ENGINE_LINK_HOST=' "$APP/.env" || bad "install --domain wrote ENGINE_LINK_HOST"
all="${all//$(token)/}"

# a release token (a private repository): kept root-only, and the channel is
# read through the host once, so the panel's checker uses the host's answer
# from its first start (no network here: the read fails and says so)
printf 'github_pat_%s\n' 0123456789abcdefghij0123456789abcdefghij > $T/release-token
fresh; run env IPTVOS_GITHUB_API=https://127.0.0.1:9 bash $T/install-unverified.sh --package "$P.tar.gz" --release-token-file $T/release-token
[ "$rc" = 0 ] || bad "install with a release token: exit $rc: $out"
[ "$(stat -c '%U %a' /etc/iptvos/release-token 2>/dev/null)" = "root 600" ] || bad "install with a release token: not kept root-only"
[ -d "$APP/channels" ] && [ -s "$APP/channels/status" ] || bad "install with a release token: the host did not read the channel for the panel"
hasnt "$out" "0123456789abcdefghij0123" "install with a release token: the token in the output"
all="${all//$(token)/}"
rm -f $T/release-token

# the panel comes up, the engine does not: exit 3, said apart, with the next step
fresh; touch $T/enroll-fails; run bash $T/install-unverified.sh --package "$P.tar.gz" --ip 203.0.113.5
[ "$rc" = 3 ] || bad "install, engine not ready: exit $rc: $out"
has "$out" "is installed, but the stream engine is not ready" "install, engine not ready"
has "$out" "Panel:         ready" "install, engine not ready"; has "$out" "Stream engine: NOT READY" "install, engine not ready"
has "$out" "Next step:     sudo iptvos restart core" "install, engine not ready"
hasnt "$out" "Failed in step" "install, engine not ready"
all="${all//$(token)/}"

# the panel does not come up: step 5, its next step, exit 1
fresh; rm -f $T/core-up; run bash $T/install-unverified.sh --package "$P.tar.gz" --ip 203.0.113.5
[ "$rc" = 1 ] || bad "install, panel not healthy: exit $rc"
has "$out" "Failed in step 5/7: Starting IPTV OS and waiting for the panel" "install, panel not healthy"
has "$out" "Next step: sudo iptvos logs core" "install, panel not healthy"
hasnt "$out" "Setup token" "install, panel not healthy"
preview_step5="$out"
touch $T/core-up

# ---- nothing secret was printed ------------------------------------------------------------
for secret in "$CODE" "${CODE%%.*}" pg-test-only token-test-only; do
  hasnt "$all" "$secret" "a secret in the output"
done
! grep -rqF "$CODE" $T/agent.log $T/systemctl.log || bad "the code is in a log"

pkill -f control-port-stub 2>/dev/null
if [ "${PREVIEW:-}" = 1 ]; then
  printf '\n--- preview: sudo iptvos check (installed without a domain) ---\n%s\n' "$preview_off"
  printf '\n--- preview: sudo iptvos engine on 203.0.113.5 (success) ---\n%s\n' "$preview_ok"
  printf '\n--- preview: sudo iptvos engine on 203.0.113.5 (the enrollment fails) ---\n%s\n' "$preview_fail"
  printf '\n--- preview: sudo iptvos check (the panel does not answer) ---\n%s\n' "$preview_panel"
  printf '\n--- preview: install-panel.sh --ip 203.0.113.5 (success; made-up package, stand-in services) ---\n%s\n' "$preview_install"
  printf '\n--- preview: install-panel.sh with a package nobody signed (refused) ---\n%s\n' "$preview_unsigned"
  printf '\n--- preview: install-panel.sh, the panel does not start ---\n%s\n\n' "$preview_step5"
fi
# the ports of own encoders are opened on request only (iptvos firewall
# encoders on): not by the installer
! grep -qE '8890|1935' $T/ufw.log || bad "the installer opened the ports of own encoders by itself: $(grep -E '8890|1935' $T/ufw.log)"
if [ "$fails" = 0 ]; then echo "done"; else echo "$fails failed"; exit 1; fi
