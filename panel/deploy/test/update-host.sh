#!/usr/bin/env bash
# Runs inside a test container (installer-test.sh, as root, no network): the
# host command's update on the panel's server with made-up releases, the real
# script and stand-ins for everything around it (curl serves the files of
# /tmp/t/pub, openssl takes every signature, systemctl logs its calls):
#
#   - an update takes every file it needs before it switches the release
#   - one that was interrupted after the switch is finished by the next run,
#     and `iptvos up` (the installer) restarts a panel that still runs the
#     program of before
#   - a job from the panel stops at the first failed step
#   - one update at a time; the folders of killed runs go
#   - the dump before an update leaves the database room on its disk
#
# Prints "done" as its last line when every case passed.
# shellcheck disable=SC2016,SC2015 # stand-ins are written with literal $; A && B || bad is meant
set -u
[ -f /.dockerenv ] || { echo "only inside the test container (installer-test.sh)" >&2; exit 1; }
T=/tmp/t
APP=/opt/iptvos DATA=/var/lib/iptvos
fails=0
bad() { echo "FAIL $*"; fails=$((fails + 1)); }
has() { grep -qF -- "$2" <<< "$1" || bad "$3: no \"$2\" in: $1"; }
case "$(uname -m)" in x86_64) arch=amd64 other=arm64 ;; *) arch=arm64 other=amd64 ;; esac

mkdir -p $T/pub /stub /etc/iptvos /etc/systemd/system /usr/local/bin /usr/lib/postgresql/16/bin
chmod 777 $T
for u in iptvos postgres redis; do id $u >/dev/null 2>&1 || useradd --system $u; done

cat > /stub/curl <<EOF
#!/bin/bash
out="" url=""
while [ \$# -gt 0 ]; do case "\$1" in -o) out="\$2"; shift ;; http*) url="\$1" ;; esac; shift; done
echo "\$(basename "\$(readlink $APP/current)") \${url##*/}" >> $T/curl.log
f="$T/pub/\${url#*/download/}"
if [ -f "\$f" ]; then cp "\$f" "\$out"; printf 200; else printf 404; fi
EOF
cat > /stub/openssl <<'EOF'
#!/bin/sh
[ "$1 $2" != "rand -hex" ] || { od -An -tx1 -N "$3" /dev/urandom | tr -d ' \n'; echo; }
exit 0
EOF
# kill-at-restart: the session that runs the update goes away right then
cat > /stub/systemctl <<EOF
#!/bin/bash
echo "\$*" >> $T/systemctl.log
case "\$*" in
  "show -p MainPID --value iptvos-core") cat $T/core.pid 2>/dev/null || echo 0 ;;
  "show -p MainPID --value iptvos-web") echo 0 ;;
  "restart iptvos-core"*)
    if [ -f $T/kill-at-restart ]; then rm -f $T/kill-at-restart; kill -9 \$PPID; exit 0; fi
    basename "\$(readlink $APP/current)" > $T/core-runs ;;
esac
exit 0
EOF
printf '#!/bin/sh\nexit 0\n' > /stub/sysctl
cat > /stub/cp <<EOF
#!/bin/sh
if [ -f $T/cp-fails ] && [ "\$1" = -a ]; then echo "cp: No space left on device" >&2; exit 1; fi
exec /usr/bin/cp "\$@"
EOF
# the free space of the data disk in MB, when a case sets it
cat > /stub/df <<EOF
#!/bin/sh
[ -f $T/df-free ] || exec /usr/bin/df "\$@"
printf 'Filesystem 1048576-blocks Used Available Capacity Mounted on\n/dev/x 100000 1 %s 1%% /\n' "\$(cat $T/df-free)"
EOF
for p in psql pg_isready; do printf '#!/bin/sh\nexit 0\n' > /usr/lib/postgresql/16/bin/$p; done
cat > /usr/lib/postgresql/16/bin/pg_dump <<EOF
#!/bin/sh
while [ \$# -gt 0 ]; do [ "\$1" = -f ] && f="\$2"; shift; done
exec dd if=/dev/zero of="\$f" bs=1024 count="\$(cat $T/dump-kb 2>/dev/null || echo 1)" 2>/dev/null
EOF
chmod 755 /stub/* /usr/lib/postgresql/16/bin/*
export PATH=/stub:$PATH IPTVOS_HEALTH_TRIES=2 IPTVOS_ENGINE_WAIT=1

tree() { # tree VERSION DIR: a release's files (the host command names its version, so each differs)
  mkdir -p "$2/bin"
  echo "$1" > "$2/VERSION"; echo "$arch" > "$2/ARCH"
  printf '#!/bin/sh\n# %s\n' "$1" > "$2/bin/iptv-core"
  printf '#!/bin/sh\n# %s\n[ "$1" != storage-setup ] || echo same\n' "$1" > "$2/bin/iptv-agent"
  { cat /d/panel/iptvos; [ "${SAME_HOST:-0}" = 1 ] || echo "# $1"; } > "$2/iptvos"
  chmod 755 "$2"/bin/* "$2/iptvos"
}
publish() { # publish VERSION
  local n="iptvos-panel-$1-linux-$arch" d="$T/pub/v$1"
  rm -rf "$T/build" "$d"; mkdir -p "$T/build" "$d" "$T/pub/channels"
  tree "$1" "$T/build/$n"
  tar -C "$T/build" -czf "$d/$n.tar.gz" "$n"
  echo "the other package of $1" > "$d/iptvos-panel-$1-linux-$other.tar.gz"
  (cd "$d" && sha256sum -- *.tar.gz > SHA256SUMS && : > SHA256SUMS.sig)
  echo "$1" > "$T/pub/channels/stable"; : > "$T/pub/channels/stable.sig"
}
installed() { # a panel of 2.1.0
  rm -rf "$APP" "$DATA" $T/core.pid $T/cp-fails $T/df-free $T/dump-kb
  mkdir -p "$APP/releases" "$APP/bin" "$DATA/core/jobs/queue" "$DATA/db"
  echo 16 > "$DATA/db/PG_VERSION"
  chown -R iptvos:iptvos "$DATA/core"
  tree 2.1.0 "$APP/releases/2.1.0"
  ln -sfn "$APP/releases/2.1.0" "$APP/current"
  cp "$APP/current/iptvos" /usr/local/bin/iptvos; cp "$APP/current/bin/iptv-agent" "$APP/bin/iptv-agent"
  echo key > "$APP/release-signing.pub"
  printf 'POSTGRES_PASSWORD=x\nREDIS_PASSWORD=x\nADMIN_TOKEN=x\nDOMAIN=\nUPDATE_CHANNEL=stable\nUPDATE_URL=https://releases.example.com\n' > "$APP/.env"
  chmod 600 "$APP/.env"
  iptvos host-info
  : > $T/systemctl.log; : > $T/curl.log; echo 2.1.0 > $T/core-runs
}
run() { out="$("$@" 2>&1)"; rc=$?; }
version() { cat "$APP/current/VERSION"; }
host_info() { cat "$DATA/core/agent.json"; }
job() { # job NAME: an update to 2.1.1 the panel asked for
  printf 'type=update\nchannel=stable\nversion=2.1.1\n' > "$DATA/core/jobs/queue/$1.job"
  chown -R iptvos:iptvos "$DATA/core"
  run iptvos jobs
  st="$(cat "$DATA/core/jobs/$1.status")"
}

# ---- a whole update: every file first, then the switch -----------------------------------
installed; publish 2.1.1
run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "update: exit $rc, $(version): $out"
[ "$(cat $T/core-runs)" = 2.1.1 ] || bad "update: the panel was not restarted"
has "$(host_info)" '"version":"2.1.1"' "update: the host's version for the panel"
[ -f "$APP/dist/2.1.1/iptvos-panel-2.1.1-linux-$other.tar.gz" ] || bad "update: the other package is not kept for the load balancers"
! grep -q '^2\.1\.1 ' $T/curl.log || bad "update: downloads after the switch: $(grep '^2\.1\.1 ' $T/curl.log | tr '\n' ' ')"
cmp -s "$APP/current/iptvos" /usr/local/bin/iptvos || bad "update: the host command is the old one"
run iptvos update; has "$out" "already up to date (2.1.1)" "update again"
[ "$(grep -c '^restart iptvos-core' $T/systemctl.log)" = 1 ] || bad "update again restarted the panel"

# every service comes back by itself after a crash
for u in /etc/systemd/system/iptvos-*.service; do
  grep -q '^Type=oneshot' "$u" || grep -q '^Restart=always' "$u" || bad "$(basename "$u") does not restart after a crash"
done

# ---- interrupted between the switch and the restart: the next run finishes it ------------
installed; touch $T/kill-at-restart
run iptvos update
[ "$(version)" = 2.1.1 ] && [ "$(cat $T/core-runs)" = 2.1.0 ] || bad "the interruption was not played: $(version), $(cat $T/core-runs)"
run iptvos update
[ "$rc" = 0 ] || bad "update after an interrupted one: exit $rc: $out"
has "$out" "finishing it" "update after an interrupted one"
[ "$(cat $T/core-runs)" = 2.1.1 ] || bad "update after an interrupted one: the old panel still runs"
cmp -s "$APP/current/iptvos" /usr/local/bin/iptvos || bad "update after an interrupted one: the host command is the old one"
cmp -s "$APP/current/bin/iptv-agent" "$APP/bin/iptv-agent" || bad "update after an interrupted one: the agent is the old one"
has "$(host_info)" '"version":"2.1.1"' "update after an interrupted one"

# ---- iptvos up (the installer): a panel that runs another program than the release's ------
installed
# (a shell as the program: sleep and its like are one program with many names on 26.04)
/usr/bin/cp /bin/bash $T/old-core; $T/old-core -c 'sleep 300; :' & pid=$!; echo $pid > $T/core.pid; sleep 0.3
run iptvos up
grep -q '^restart iptvos-core$' $T/systemctl.log || bad "up: the panel still runs the old program: $(tr '\n' ';' < $T/systemctl.log)"
/usr/bin/cp /bin/bash "$APP/current/bin/iptv-core"; : > $T/systemctl.log
run iptvos up
! grep -q '^restart iptvos-core' $T/systemctl.log || bad "up: a panel that runs the release's program was restarted"
kill $pid; wait $pid 2>/dev/null

# ---- a job from the panel: the first failed step ends it ----------------------------------
export SAME_HOST=1
installed; publish 2.1.1; touch $T/cp-fails
job job-1
[ "$st" = failed ] || bad "a job with a failed step: $st"
[ "$(version)" = 2.1.0 ] && [ -x "$APP/current/bin/iptv-core" ] || bad "a job with a failed step changed the release: $(cat "$DATA/core/jobs/job-1.log")"
! grep -q '^restart iptvos-core' $T/systemctl.log || bad "a job with a failed step restarted the panel"
rm -f $T/cp-fails
job job-2
[ "$st" = "done" ] && [ "$(version)" = 2.1.1 ] || bad "a job: $st: $(cat "$DATA/core/jobs/job-2.log")"
export SAME_HOST=0

# ---- one update at a time; what killed runs left goes --------------------------------------
installed; publish 2.1.1
mkdir "$APP/.update.dead01" "$APP/.update.new001"; touch -d '3 hours ago' "$APP/.update.dead01"
exec 7> "$APP/update.lock"; flock 7
run iptvos update
exec 7>&-
[ "$rc" = 1 ] && [ "$(version)" = 2.1.0 ] || bad "two updates at once: exit $rc, $(version)"
has "$out" "another update runs" "two updates at once"
run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "the update after the other ended: exit $rc: $out"
[ ! -e "$APP/.update.dead01" ] || bad "the folder of a killed update stays"
[ -e "$APP/.update.new001" ] || bad "a fresh folder was taken for a dead one"

# ---- the dump before an update never fills the disk ----------------------------------------
installed; echo 900 > $T/df-free
run iptvos update
[ "$rc" = 1 ] && [ "$(version)" = 2.1.0 ] || bad "a full disk: exit $rc, $(version)"
has "$out" "only 900 MB are free" "a full disk"
echo 1026 > $T/df-free; echo 4096 > $T/dump-kb   # room for 2 MB, the dump needs 4
run iptvos update
[ "$rc" = 1 ] && [ "$(version)" = 2.1.0 ] || bad "a dump larger than the room: exit $rc, $(version)"
has "$out" "nothing was changed" "a dump larger than the room"
[ -z "$(ls "$DATA/backups" 2>/dev/null)" ] || bad "a dump larger than the room is left: $(ls -l "$DATA/backups")"
echo 1024 > $T/dump-kb; run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "a dump that fits: exit $rc: $out"

if [ "$fails" = 0 ]; then echo "done"; fi
