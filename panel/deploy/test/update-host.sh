#!/usr/bin/env bash
# Runs inside a test container (installer-test.sh, as root, no network): the
# host command's update on the panel's server with made-up releases, the real
# script and stand-ins for everything around it (curl serves the files of
# /tmp/t/pub, openssl takes every signature, systemctl logs its calls):
#
#   - an update takes every file it needs before it switches the release
#   - one that was interrupted after the switch is finished by the next run,
#     (also one that 2.0.3's own command started, /v203/iptvos when it is
#     there) or taken back when the new panel does not come up, and `iptvos up`
#     (the installer) restarts a panel that still runs the program of before
#   - `current` names a whole release at every moment
#   - a job from the panel stops at the first failed step
#   - one update at a time; the folders of killed runs go
#   - a restore waits for no update and an update for no restore: one at a time;
#     nothing of the panel before stays in the cache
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
# kill-at-restart N: the session that runs the update goes away at the Nth restart
cat > /stub/systemctl <<EOF
#!/bin/bash
echo "\$*" >> $T/systemctl.log
case "\$*" in
  "show -p MainPID --value iptvos-core")
    [ ! -f $T/crashes ] || echo \$((\$(cat $T/core.pid) + 1)) > $T/core.pid   # started anew since the last look
    cat $T/core.pid 2>/dev/null || echo 0 ;;
  "show -p MainPID --value iptvos-web") echo 0 ;;
  "show -p MainPID --value iptvos-agent") cat $T/agent.pid 2>/dev/null || echo 0 ;;
  "restart iptvos-core"*)
    if [ -f $T/kill-at-restart ]; then
      n=\$(cat $T/kill-at-restart)
      if [ "\$n" -gt 1 ]; then echo \$((n - 1)) > $T/kill-at-restart; else rm -f $T/kill-at-restart; kill -9 \$PPID; exit 0; fi
    fi
    basename "\$(readlink $APP/current)" > $T/core-runs
    [ ! -f $T/bad-from-now ] || mv $T/bad-from-now $T/bad-\$(cat $T/core-runs) ;;
esac
exit 0
EOF
printf '#!/bin/sh\nexit 0\n' > /stub/sysctl
printf '#!/bin/sh\necho "$(basename "$(readlink %s/current)") $*" >> %s/sync.log\n' $APP $T > /stub/sync
# a shell stands in for a program that runs (runs below); it finds what it is asked for here
printf '#!/bin/sh\n[ ! -f %s/bad-$(basename "$(readlink %s/current)") ]\n' $T $APP > /stub/healthcheck
printf '#!/bin/sh\necho same\n' > /stub/storage-setup
cat > /stub/cp <<EOF
#!/bin/sh
# kill-at-handover: the same when the stream agent gets its new program
if [ -f $T/kill-at-handover ] && [ "\$1" = -p ]; then rm -f $T/kill-at-handover; kill -9 \$PPID; exit 1; fi
if [ -f $T/cp-fails ] && [ "\$1" = -a ]; then echo "cp: No space left on device" >&2; exit 1; fi
exec /usr/bin/cp "\$@"
EOF
# kill-at-mv N: the same at the Nth mv
cat > /stub/mv <<EOF
#!/bin/bash
if [ -f $T/kill-at-mv ]; then
  n=\$(cat $T/kill-at-mv)
  if [ "\$n" -gt 1 ]; then echo \$((n - 1)) > $T/kill-at-mv; else rm -f $T/kill-at-mv; kill -9 \$PPID; exit 1; fi
fi
exec /usr/bin/mv "\$@"
EOF
# the free space of the data disk in MB, when a case sets it (df-free), and the
# same less what the dumps and backups hold (df-room)
cat > /stub/df <<EOF
#!/bin/sh
[ -f $T/df-free ] || [ -f $T/df-room ] || exec /usr/bin/df "\$@"
[ ! -f $T/df-room ] || echo \$((\$(cat $T/df-room) - \$(cat $DATA/backups/* $DATA/core/backups/* 2>/dev/null | wc -c) / 1048576)) > $T/df-free
printf 'Filesystem 1048576-blocks Used Available Capacity Mounted on\n/dev/x 100000 1 %s 1%% /\n' "\$(cat $T/df-free)"
EOF
printf '#!/bin/sh\nexit 0\n' > /usr/lib/postgresql/16/bin/pg_isready
# psql: the database's size in MB, when a case sets it; migrating N: the new
# panel's statement runs for N more looks, then the panel answers
cat > /usr/lib/postgresql/16/bin/psql <<EOF
#!/bin/bash
case "\$*" in
  *pg_database_size*) cat $T/db-mb 2>/dev/null ;;
  *pg_tables*) echo 80 ;;
  *pg_stat_activity*application_name*)   # the panel's own sessions, not an operator's
    n=\$(cat $T/migrating 2>/dev/null || echo 0)
    if [ "\$n" -gt 0 ]; then echo 1; echo \$((n - 1)) > $T/migrating; [ "\$n" -gt 1 ] || rm -f $T/bad-2.1.1; else echo 0; fi ;;
esac
exit 0
EOF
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
  # the panel answers unless /tmp/t/bad-VERSION exists; a backup holds no settings
  printf '#!/bin/sh\n[ "$1" != backup-restore ] || { while [ $# -gt 0 ]; do [ "$1" = -env-out ] && : > "$2"; shift; done; exit 0; }\n[ "$1" != healthcheck ] || [ ! -f %s/bad-%s ]\n' $T "$1" > "$2/bin/iptv-core"
  printf '#!/bin/sh\n# %s\n[ "$1" != storage-setup ] || echo same\n[ "$1" != status ] || cat %s/follow 2>/dev/null\n[ "$1" != drain ] || [ ! -f %s/drain-fails ] || exit 1\n[ "$1" != upgrade ] || [ ! -f %s/upgrade-fails ] || exit 1\ncase "$1" in upgrade|drain) echo "$1 with worker $(cat %s/bin/iptv-worker 2>/dev/null)" >> %s/agent.log ;; esac\n' "$1" $T $T $T $APP $T > "$2/bin/iptv-agent"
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
  rm -rf "$APP" "$DATA" $T/core.pid $T/cp-fails $T/df-free $T/df-room $T/db-mb $T/dump-kb $T/bad-* $T/kill-at-* $T/migrating $T/crashes $T/agent.pid $T/drain-fails $T/upgrade-fails $T/follow
  : > $T/agent.log; : > $T/sync.log; chmod 666 $T/agent.log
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
runs() { # runs PROGRAM PIDFILE: PROGRAM (a shell from now on) runs, as a service would
  /usr/bin/cp /bin/bash "$1.new"; /usr/bin/mv -f "$1.new" "$1"
  "$1" -c 'sleep 300; :' >/dev/null 2>&1 & echo $! > "$2"; sleep 0.3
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
grep -q "^2\.1\.0 -f $APP/releases/2.1.1.new$" $T/sync.log || bad "update: the new release is not on the disk before the switch: $(cat $T/sync.log)"
! grep -q '^2\.1\.1 ' $T/curl.log || bad "update: downloads after the switch: $(grep '^2\.1\.1 ' $T/curl.log | tr '\n' ' ')"
cmp -s "$APP/current/iptvos" /usr/local/bin/iptvos || bad "update: the host command is the old one"
run iptvos update; has "$out" "already up to date (2.1.1)" "update again"
[ "$(grep -c '^restart iptvos-core' $T/systemctl.log)" = 1 ] || bad "update again restarted the panel"

# every service comes back by itself after a crash
for u in /etc/systemd/system/iptvos-*.service; do
  grep -q '^Type=oneshot' "$u" || grep -q '^Restart=always' "$u" || bad "$(basename "$u") does not restart after a crash"
done

# ---- interrupted between the switch and the restart: the next run finishes it ------------
installed; echo 1 > $T/kill-at-restart
run iptvos update
[ "$(stat -c '%U %a' "$APP/update.pending" 2>&1)" = "root 600" ] || bad "the release to go back to is not kept root-only"
[ "$(version)" = 2.1.1 ] && [ "$(cat $T/core-runs)" = 2.1.0 ] || bad "the interruption was not played: $(version), $(cat $T/core-runs)"
run iptvos update
[ "$rc" = 0 ] || bad "update after an interrupted one: exit $rc: $out"
has "$out" "finishing it" "update after an interrupted one"
[ "$(cat $T/core-runs)" = 2.1.1 ] || bad "update after an interrupted one: the old panel still runs"
cmp -s "$APP/current/iptvos" /usr/local/bin/iptvos || bad "update after an interrupted one: the host command is the old one"
cmp -s "$APP/current/bin/iptv-agent" "$APP/bin/iptv-agent" || bad "update after an interrupted one: the agent is the old one"
has "$(host_info)" '"version":"2.1.1"' "update after an interrupted one"
[ ! -e "$APP/update.pending" ] || bad "update after an interrupted one: still marked as unfinished"
run iptvos update; has "$out" "already up to date (2.1.1)" "update after a finished one"

# the panel's page asks for the version that runs: the same
installed; echo 1 > $T/kill-at-restart; run iptvos update
job job-0
[ "$st" = "done" ] && [ "$(cat $T/core-runs)" = 2.1.1 ] || bad "finishing from the panel: $st, $(cat $T/core-runs)"
has "$(cat "$DATA/core/jobs/job-0.log")" "finishing it" "finishing from the panel"

# ... and one that 2.0.3's command started: it hands over to the new release's
if [ -f /v203/iptvos ]; then
  installed; cp /v203/iptvos "$APP/current/iptvos"; cp /v203/iptvos /usr/local/bin/iptvos; echo 1 > $T/kill-at-restart
  run iptvos update
  [ "$(version)" = 2.1.1 ] && [ "$(cat $T/core-runs)" = 2.1.0 ] || bad "2.0.3: the interruption was not played: $(version), $(cat $T/core-runs): $out"
  run iptvos update
  [ "$rc" = 0 ] && [ "$(cat $T/core-runs)" = 2.1.1 ] || bad "2.0.3: update after an interrupted one: exit $rc, $(cat $T/core-runs) runs: $out"
  has "$(host_info)" '"version":"2.1.1"' "2.0.3: update after an interrupted one"
fi

# ---- a new release that does not come up: back to the one before, interrupted or not ------
back() { # back WHAT: 2.1.0 runs again with its own host command
  [ "$rc" = 1 ] && [ "$(version)" = 2.1.0 ] && [ "$(cat $T/core-runs)" = 2.1.0 ] || bad "$1: exit $rc, $(version), $(cat $T/core-runs) runs: $out"
  has "$out" "switching back to 2.1.0" "$1"
  cmp -s "$APP/current/iptvos" /usr/local/bin/iptvos || bad "$1: the host command is not the release's"
  [ ! -e "$APP/update.pending" ] || bad "$1: still marked as unfinished"
}
installed; touch $T/bad-2.1.1; run iptvos update; back "a release that does not come up"
installed; touch $T/bad-2.1.1; echo 1 > $T/kill-at-restart; run iptvos update
[ "$(version)" = 2.1.1 ] || bad "the interruption was not played"
run iptvos update; back "an interrupted update to a release that does not come up"
rm -f $T/bad-2.1.1; run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "the update after one that was taken back: exit $rc: $out"
# interrupted on the way back
installed; touch $T/bad-2.1.1; echo 2 > $T/kill-at-restart; run iptvos update
[ "$(version)" = 2.1.0 ] || bad "the interruption on the way back was not played: $(version)"
run iptvos update; back "an update interrupted on its way back"

# a new panel that still changes its database is waited for, longer than the tries (2) allow
installed; touch $T/bad-2.1.1; echo 6 > $T/migrating; run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "a long migration was taken back: exit $rc, $(version): $out"
has "$out" "changes its database" "a long migration"
# ... but not one that ends and starts anew while it does
installed; touch $T/bad-2.1.1 $T/crashes; echo 100 > $T/core.pid; echo 25 > $T/migrating; run iptvos update; back "a panel that fails in its migration"

# ... nor one that never ends
installed; touch $T/bad-2.1.1; echo 1000 > $T/migrating
export IPTVOS_MIGRATE_MAX=5; run iptvos update; unset IPTVOS_MIGRATE_MAX; back "a migration without an end"
has "$out" "longer than" "a migration without an end"

# the update was cut off, the server started again: the new release runs since
# then, and it is the one a later update goes back to
installed; echo 1 > $T/kill-at-restart; run iptvos update; runs "$APP/current/bin/iptv-core" $T/core.pid
publish 2.1.2; touch $T/bad-2.1.2; run iptvos update; kill "$(cat $T/core.pid)"
[ "$rc" = 1 ] && [ "$(version)" = 2.1.1 ] || bad "an update after one that was cut off, then ran: back to $(version): $out"
# the same when it is finished later and does not come up then
publish 2.1.1; installed; echo 1 > $T/kill-at-restart; run iptvos update; runs "$APP/current/bin/iptv-core" $T/core.pid
touch $T/bad-from-now; run iptvos update; kill "$(cat $T/core.pid)"
[ "$rc" = 1 ] && [ "$(version)" = 2.1.1 ] || bad "finishing an update that ran since then: back to $(version): $out"

# the stream agent: cut off after its new program was put in place, the old one still runs
installed; runs $T/old-agent $T/agent.pid
run iptvos agent-sync
[ "$rc" = 0 ] && grep -q ^upgrade $T/agent.log || bad "an agent of before goes on: exit $rc: $out"
kill "$(cat $T/agent.pid)"; : > $T/agent.log
runs "$APP/bin/iptv-agent" $T/agent.pid; /usr/bin/cp "$APP/bin/iptv-agent" "$APP/releases/2.1.0/bin/iptv-agent"
run iptvos agent-sync
[ "$rc" = 0 ] && ! grep -q "handing over" <<< "$out" || bad "an agent that runs the release's program is upgraded again: $out"
kill "$(cat $T/agent.pid)"
# its workers. An update is one handover, with both programs in place; the
# agent takes the new workers by itself
workers() { # workers AGENT WORKER: what is installed, against "new" in the release
  installed; echo "$2" > "$APP/bin/iptv-worker"; echo new > "$APP/current/bin/iptv-worker"; chmod 755 "$APP/bin/iptv-worker" "$APP/current/bin/iptv-worker"
  [ "$1" = same ] || { sed 's/^# .*/# older/' "$APP/current/bin/iptv-agent" > "$APP/bin/iptv-agent"; }
}
agent_did() { [ "$(cat $T/agent.log)" = "$1" ] || bad "$2: the agent was asked: $(cat $T/agent.log); $out"; }
workers older old; echo true > $T/follow; run iptvos agent-sync; agent_did "upgrade with worker new" "an update"
[ "$rc" = 0 ] && [ "$(ls "$APP/bin")" = "$(printf 'iptv-agent\niptv-worker')" ] && [ ! -e "$APP/agent-workers.new" ] || bad "an update leaves: $(ls "$APP" "$APP/bin") $out"
: > $T/agent.log; run iptvos agent-sync; agent_did "" "an update that is done"
# only the workers are others: nothing has to be handed over
workers same old; echo true > $T/follow; run iptvos agent-sync; agent_did "" "new workers only"
[ "$(cat "$APP/bin/iptv-worker")" = new ] && [ ! -e "$APP/agent-workers.new" ] || bad "new workers only: $out"
# a handover that fails: both programs are the ones of before, the next run tries again
workers older old; echo true > $T/follow; touch $T/upgrade-fails; run iptvos agent-sync
has "$out" "its program is back in place" "a handover that fails"
[ "$(cat "$APP/bin/iptv-worker")" = old ] && grep -q "^# older" "$APP/bin/iptv-agent" && [ ! -e "$APP/agent-workers.new" ] || bad "a handover that fails leaves the new programs: $out"
rm -f $T/upgrade-fails; run iptvos agent-sync; agent_did "upgrade with worker new" "the update after one that failed"
# an agent of a release that cannot do it: until the drain is done, the next run does it
workers same old; touch $T/drain-fails; run iptvos agent-sync; has "$out" "the drain did not finish" "a drain that fails"
rm -f $T/drain-fails; run iptvos agent-sync; agent_did "drain with worker new" "the drain that is made up for"
: > $T/agent.log; run iptvos agent-sync; agent_did "" "a drain that is done"

# interrupted after the new panel answered: it is finished, and never goes back any more
installed; touch $T/kill-at-handover; run iptvos update
[ ! -f $T/kill-at-handover ] && [ "$(cat $T/core-runs)" = 2.1.1 ] || bad "the interruption after the start was not played"
touch $T/bad-2.1.1; run iptvos update
[ "$rc" = 1 ] && [ "$(version)" = 2.1.1 ] || bad "a panel that came up once was taken back: exit $rc, $(version): $out"
rm -f $T/bad-2.1.1; run iptvos update
[ "$rc" = 0 ] && [ ! -e "$APP/update.pending" ] || bad "finishing after the start: exit $rc: $out"

# ---- killed at any step: a whole release stays, and the next run repairs -------------------
for v in 2.1.1 2.1.0; do   # the update, and the installed version once more
  publish $v; n=0 cut=1
  while [ $cut = 1 ] && [ $n -lt 40 ]; do
    n=$((n + 1)); installed; echo $n > $T/kill-at-mv
    run iptvos update --version $v
    [ ! -f $T/kill-at-mv ] || { cut=0; rm -f $T/kill-at-mv; continue; }
    [ -x "$APP/current/bin/iptv-core" ] && [ -f "$APP/current/VERSION" ] || bad "$v killed at mv $n: no release left ($(readlink "$APP/current"))"
    run iptvos update --version $v
    [ "$rc" = 0 ] && [ "$(version)" = $v ] && [ "$(cat $T/core-runs)" = $v ] && [ ! -e "$APP/update.pending" ] || bad "$v after a kill at mv $n: exit $rc, $(version): $out"
    [ -z "$(ls -d "$APP"/releases/*.new 2>/dev/null)" ] || bad "$v after a kill at mv $n: an unfinished copy stays"
  done
  [ $n -gt 3 ] && [ $n -lt 40 ] || bad "$v: kills played: $n"
done
publish 2.1.1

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

# a job that is silent for long (a large dump, a long migration) shows that it lives
installed; touch $T/bad-2.1.1; echo 5 > $T/migrating
(export IPTVOS_JOB_BEAT=1; job job-3) & pid=$!
for _ in $(seq 1 100); do [ "$(cat "$DATA/core/jobs/job-3.status" 2>/dev/null)" = running ] && grep -q "changes its database" "$DATA/core/jobs/job-3.log" 2>/dev/null && break; sleep 0.1; done
touch -d '2 hours ago' "$DATA/core/jobs/job-3.status"; sleep 2.5
[ "$(cat "$DATA/core/jobs/job-3.status")" = running ] && [ -n "$(find "$DATA/core/jobs/job-3.status" -mmin -1)" ] || bad "a silent job shows no sign of life: $(cat "$DATA/core/jobs/job-3.status"), $(date -r "$DATA/core/jobs/job-3.status")"
wait $pid
[ "$(cat "$DATA/core/jobs/job-3.status")" = "done" ] || bad "a silent job: $(cat "$DATA/core/jobs/job-3.status")"
export SAME_HOST=0

# ---- one update at a time; what killed runs left goes --------------------------------------
installed; publish 2.1.1
mkdir "$APP/.update.dead01" "$APP/.update.new001"; touch -d '3 hours ago' "$APP/.update.dead01"
exec 7> "$APP/update.lock"; flock 7
run iptvos update
exec 7>&-
[ "$rc" = 1 ] && [ "$(version)" = 2.1.0 ] || bad "two updates at once: exit $rc, $(version)"
has "$out" "another update, restore or installation runs" "two updates at once"
exec 7> "$APP/update.lock"; flock 7; echo backup > $T/backup; : > $T/systemctl.log
run env IPTVOS_BACKUP_PASSPHRASE=made-up iptvos restore $T/backup --force
exec 7>&-
[ "$rc" = 1 ] && ! grep -q '^stop' $T/systemctl.log || bad "a restore during an update: exit $rc: $out"
has "$out" "another update, restore or installation runs" "a restore during an update"
install -d -o redis "$DATA/redis/appendonlydir"; echo session > "$DATA/redis/dump.rdb"; echo x > "$DATA/redis/appendonlydir/a.aof"; chown -R redis "$DATA/redis"
run env IPTVOS_BACKUP_PASSPHRASE=made-up iptvos restore $T/backup --force
[ "$rc" = 0 ] || bad "restore --force: exit $rc: $out"
[ -z "$(ls -A "$DATA/redis")" ] || bad "restore --force: the cache of the panel before stays: $(ls -A "$DATA/redis")"
[ "$(grep -E '^(stop|start|restart) iptvos-(core|cache)$' $T/systemctl.log | tr '\n' ',')" = "stop iptvos-core,stop iptvos-cache,start iptvos-cache,start iptvos-core," ] ||
  bad "restore --force: the services: $(tr '\n' ',' < $T/systemctl.log)"
run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "the update after the other ended: exit $rc: $out"
[ ! -e "$APP/.update.dead01" ] || bad "the folder of a killed update stays"
[ -e "$APP/.update.new001" ] || bad "a fresh folder was taken for a dead one"

mkdir -p "$APP/dist/.keep.dead01" "$APP/dist/.old.2.0.9" "$APP/dist/.keep.new001"; touch -d '3 hours ago' "$APP"/dist/.[ko]*.dead01 "$APP/dist/.old.2.0.9"
publish 2.1.2; run iptvos update
[ "$rc" = 0 ] && [ ! -e "$APP/dist/.keep.dead01" ] && [ ! -e "$APP/dist/.old.2.0.9" ] || bad "what a killed update left of the load balancers' files stays: $(ls -A "$APP/dist")"
[ -e "$APP/dist/.keep.new001" ] || bad "a fresh folder of the load balancers' files was taken for a dead one"
# the hand-over's folder goes with the update that failed after it, too
rm -rf "$APP"/.update.*; publish 2.1.3; touch $T/cp-fails; run iptvos update; rm -f $T/cp-fails
[ "$rc" = 1 ] && has "$out" "Handing over" "an update that fails after the hand-over"
[ -z "$(ls -d "$APP"/.update.* 2>/dev/null)" ] || bad "the hand-over's folder stays: $(ls -d "$APP"/.update.*)"
rm -rf "$APP"/.update.*; run iptvos update
[ "$rc" = 0 ] && [ -z "$(ls -d "$APP"/.update.* 2>/dev/null)" ] || bad "the hand-over's folder stays after an update: exit $rc, $(ls -d "$APP"/.update.*)"
publish 2.1.1

# the process that holds the load balancer installs back keeps none of root's locks (fd 8 and 9)
installed
# shellcheck disable=SC1091 # the host command, its helpers only
( IPTVOS_LIB_ONLY=1 . /d/panel/iptvos; set +e
  exec 8> $T/lock8 9> $T/lock9
  installs_hold || { echo "installs_hold failed"; exit; }
  for p in $(pgrep -u iptvos); do ls "/proc/$p/fd"; done
  installs_release ) > $T/holder 2>&1
grep -qx 0 $T/holder && ! grep -qx '[89]' $T/holder || bad "the installs' holder keeps root's locks: $(cat $T/holder)"

# ---- jq for the release token: apt's lock of the packages' folder is waited for ------------
installed; touch $T/apt-locked
cat > /stub/apt-get <<EOF
#!/bin/sh
if [ -f $T/apt-locked ]; then rm -f $T/apt-locked; echo "E: Could not get lock /var/cache/apt/archives/lock. It is held by process 1 (apt-get)" >&2; exit 100; fi
printf '#!/bin/sh\nexit 0\n' > /stub/jq; chmod 755 /stub/jq
EOF
printf '#!/bin/sh\n[ "$1" != 10 ] || exit 0\nexec /usr/bin/sleep "$@"\n' > /stub/sleep; chmod 755 /stub/apt-get /stub/sleep
printf 'github_pat_%s\n' 0123456789abcdefghij0123456789abcdefghij > $T/release-token
run iptvos release-token set $T/release-token
[ -x /stub/jq ] && [ -s /etc/iptvos/release-token ] || bad "jq while apt's lock is held: exit $rc: $out"
rm -f /stub/jq /stub/apt-get /etc/iptvos/release-token

# ---- the dump before an update never fills the disk ----------------------------------------
installed; echo 900 > $T/df-free
run iptvos update
[ "$rc" = 1 ] && [ "$(version)" = 2.1.0 ] || bad "a full disk: exit $rc, $(version)"
has "$out" "only 900 MB are free" "a full disk"
has "$out" "$DATA/backups" "a full disk: the folder"
echo 1026 > $T/df-free; echo 4096 > $T/dump-kb   # room for 2 MB, the dump needs 4
run iptvos update
[ "$rc" = 1 ] && [ "$(version)" = 2.1.0 ] || bad "a dump larger than the room: exit $rc, $(version)"
has "$out" "nothing was changed" "a dump larger than the room"
[ -z "$(ls "$DATA/backups" 2>/dev/null)" ] || bad "a dump larger than the room is left: $(ls -l "$DATA/backups")"
echo 1024 > $T/dump-kb; run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "a dump that fits: exit $rc: $out"

# a small server: what stays free goes by the size of the database, at least 256 MB
installed; echo 700 > $T/df-free; echo 40 > $T/db-mb
run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "700 MB free with a small database: exit $rc: $out"
installed; echo 250 > $T/df-free; echo 40 > $T/db-mb
run iptvos update
[ "$rc" = 1 ] && [ "$(version)" = 2.1.0 ] || bad "250 MB free with a small database: exit $rc"

# no room: the oldest dumps and automatic backups go first, never the newest of each, never one made by hand
old_files() { # MB of room: two dumps and three automatic backups of 20 MB, one by hand
  installed; echo "$1" > $T/df-room; echo 40 > $T/db-mb
  install -d -m 700 "$DATA/backups"; install -d -o iptvos "$DATA/core/backups"
  for f in "$DATA/backups/pre-update-2.0.8-20260101T000000Z.dump" "$DATA/backups/pre-update-2.0.9-20260201T000000Z.dump" \
    "$DATA"/core/backups/iptvos-2026010{1,2,3}-030000-auto.iptvos-backup "$DATA/core/backups/iptvos-20260101-120000-manual.iptvos-backup"; do
    head -c 20971520 /dev/zero > "$f"; chown --reference="$(dirname "$f")" "$f"
  done
  touch -d '9 days ago' "$DATA"/backups/*2.0.8*; touch -d '8 days ago' "$DATA"/backups/*2.0.9*
}
left() { find "$DATA/backups" "$DATA/core/backups" -type f -name "*$1*" | wc -l; }
old_files 390   # 270 free, 256 + the dump's 20 are needed: one file is enough
run iptvos update
[ "$rc" = 0 ] && [ "$(version)" = 2.1.1 ] || bad "room by an old dump: exit $rc: $out"
[ "$(left 2.0.8)$(left 2.0.9)$(left auto)$(left manual)" = 0131 ] || bad "room by an old dump: $(ls "$DATA/backups" "$DATA/core/backups")"
old_files 345   # 225 free: the old dump and two automatic backups
run iptvos update
[ "$rc" = 0 ] && [ "$(left 2.0.9)$(left auto)$(left manual)" = 111 ] && [ -f "$DATA/core/backups/iptvos-20260103-030000-auto.iptvos-backup" ] ||
  bad "room by old backups: exit $rc, $(ls "$DATA/backups" "$DATA/core/backups"): $out"
has "$out" "iptvos-20260101-030000-auto.iptvos-backup" "a deleted backup is named"
old_files 320   # not enough whatever goes: nothing goes
run iptvos update
[ "$rc" = 1 ] && [ "$(left 2.0.)$(left auto)" = 23 ] || bad "no room whatever goes: exit $rc, $(ls "$DATA/backups" "$DATA/core/backups")"
# automatic backups on another disk make no room here: they stay
old_files 345; mkdir /dev/shm/b
for f in "$DATA"/core/backups/*; do truncate -s 20M "/dev/shm/b/$(basename "$f")"; done
chown -R iptvos /dev/shm/b; rm -rf "$DATA/core/backups"; ln -s /dev/shm/b "$DATA/core/backups"
run iptvos update
[ "$rc" = 1 ] && [ "$(find /dev/shm/b -name '*-auto*' | wc -l)" = 3 ] && [ -n "$(ls "$DATA"/backups/*2.0.8*)" ] || bad "backups on another disk were deleted for room here: exit $rc, $(ls /dev/shm/b "$DATA/backups")"
rm -rf /dev/shm/b
# when something was deleted and the dump fails after all, it says so
old_files 390; echo 40960 > $T/dump-kb
run iptvos update
[ "$rc" = 1 ] && [ "$(left 2.0.8)" = 0 ] || bad "a dump that fails after room was made: exit $rc: $out"
! grep -q "nothing was changed" <<< "$out" || bad "\"nothing was changed\" after a dump was deleted"
has "$out" "the panel was not changed" "a dump that fails after room was made"

if [ "$fails" = 0 ]; then echo "done"; fi
