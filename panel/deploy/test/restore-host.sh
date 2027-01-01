#!/usr/bin/env bash
# Runs inside a test container (installer-test.sh, as root, no network): the
# host command's restore (`iptvos restore FILE --force`) with stand-ins for
# everything around it. The databases are files of /tmp/t/db that hold whose
# they are, so what a restore leaves can be told: the panel of before or the
# backup's, never a mix of both.
#
#   - a restore takes the database, the settings and the files over
#   - one that fails at any step, or whose panel does not come up, puts the
#     panel of before back, starts it and names the step and what to do next
#   - one that was killed at any step does not block the next one, which puts
#     the panel of before back first
#   - on a first install (no panel runs) a failed restore starts none
#
# Prints "done" as its last line when every case passed.
# shellcheck disable=SC2015,SC2016 # A && B || bad is meant; stand-ins are written with literal $
set -u
[ -f /.dockerenv ] || { echo "only inside the test container (installer-test.sh)" >&2; exit 1; }
T=/tmp/t
APP=/opt/iptvos DATA=/var/lib/iptvos
fails=0
bad() { echo "FAIL $*"; fails=$((fails + 1)); }
has() { grep -qF -- "$2" <<< "$1" || bad "$3: no \"$2\" in: $1"; }

mkdir -p $T/db /stub /etc/iptvos /etc/systemd/system /usr/local/bin /usr/lib/postgresql/16/bin
chmod 777 $T
for u in iptvos postgres redis; do id $u >/dev/null 2>&1 || useradd --system $u; done

# tick: kill-at N ends the restore at the Nth call of systemctl, psql or mv
cat > /stub/tick <<EOF
#!/bin/bash
[ -f $T/kill-at ] || exit 0
n=\$(cat $T/kill-at)
if [ "\$n" -gt 1 ]; then echo \$((n - 1)) > $T/kill-at; exit 0; fi
rm -f $T/kill-at
pkill -9 -f 'bin/iptvos restore'
EOF
# fails NAME: the step a case lets fail does so once
cat > /stub/fails <<EOF
#!/bin/sh
[ -f $T/fails-\$1 ] && rm -f $T/fails-\$1
EOF
cat > /stub/systemctl <<EOF
#!/bin/bash
tick
case "\$*" in
  "is-active -q iptvos-core") [ -f $T/core-active ]; exit ;;
  "stop iptvos-core") rm -f $T/core-active ;;
  "start iptvos-core") touch $T/core-active ;;
  "stop iptvos-cache") ! fails cache || { echo "Job for iptvos-cache.service failed" >&2; exit 1; } ;;
  "show -p MainPID"*) echo 0 ;;
esac
exit 0
EOF
cat > /stub/mv <<EOF
#!/bin/bash
tick
case "\$*" in *"$APP/.env") ! fails settings || { echo "mv: No space left on device" >&2; exit 1; } ;; esac
exec /usr/bin/mv "\$@"
EOF
cat > /stub/cp <<EOF
#!/bin/sh
case "\$*" in "-a "*"$DATA/core/") ! fails files || { echo "cp: No space left on device" >&2; exit 1; } ;; esac
exec /usr/bin/cp "\$@"
EOF
printf '#!/bin/sh\nexit 0\n' > /stub/sysctl
printf '#!/bin/sh\n[ "$1 $2" != "rand -hex" ] || echo 0123456789abcdef\n' > /stub/openssl
printf '#!/bin/sh\nexit 0\n' > /usr/lib/postgresql/16/bin/pg_isready
# psql: each statement of its own, in one transaction with -1
cat > /usr/lib/postgresql/16/bin/psql <<EOF
#!/bin/bash
tick
cd $T/db || exit 1
sql=() one=0
while [ \$# -gt 0 ]; do case "\$1" in -1) one=1 ;; -c) sql+=("\$2"); shift ;; -*c) sql+=("\$2"); shift ;; esac; shift; done
[ \$one = 0 ] || { rm -rf ../db.saved; /usr/bin/cp -a . ../db.saved; }
die() { [ \$one = 0 ] || { rm -f ./*; /usr/bin/cp -a ../db.saved/. .; }; echo "ERROR: \$1" >&2; exit 1; }
for q in "\${sql[@]}"; do
  case "\$q" in
    "DROP DATABASE IF EXISTS "*) set -- \$q; rm -f "\$5" ;;
    "CREATE DATABASE "*) set -- \$q; [ ! -e "\$3" ] || die "\$3 exists"; echo empty > "\$3" ;;
    "ALTER DATABASE "*" RENAME TO "*) set -- \$q; [ -e "\$3" ] && [ ! -e "\$6" ] && ! fails rename || die "\$q"; /usr/bin/mv "\$3" "\$6" ;;
    *"FROM pg_database WHERE datname = '"*) d="\${q##*= \'}"; if [ -e "\${d%\'}" ]; then echo 1; else echo 0; fi ;;
    *pg_tables*) if [ "\$(cat iptv 2>/dev/null)" = empty ]; then echo 0; else echo 80; fi ;;
  esac
done
exit 0
EOF
chmod 755 /stub/* /usr/lib/postgresql/16/bin/*
export PATH=/stub:$PATH IPTVOS_HEALTH_TRIES=1 IPTVOS_ENGINE_WAIT=1 IPTVOS_BACKUP_PASSPHRASE=made-up

panel() { # a panel that runs, whose everything is "old"
  rm -rf "$APP" "$DATA" $T/kill-at $T/fails-* $T/bad-*; rm -f $T/db/*
  mkdir -p "$APP/releases/2.1.0/bin" "$APP/bin" "$DATA/core/move" "$DATA/core/logos" "$DATA/db" "$DATA/redis"
  echo 16 > "$DATA/db/PG_VERSION"; echo 2.1.0 > "$APP/releases/2.1.0/VERSION"; ln -s "$APP/releases/2.1.0" "$APP/current"
  cp /d/panel/iptvos /usr/local/bin/iptvos; chmod 755 /usr/local/bin/iptvos
  # iptv-core: a backup with its own key, one file of the panel's and one it does not have
  cat > "$APP/current/bin/iptv-core" <<EOF
#!/bin/bash
case "\$1" in
  healthcheck) [ ! -f $T/bad-restored ] || [ "\$(cat $T/db/iptv)" != backup ] ;;
  backup-restore)
    [ ! -f $T/bad-passphrase ] || { echo "the passphrase is wrong" >&2; exit 1; }
    while [ \$# -gt 0 ]; do case "\$1" in -env-out) e="\$2" ;; -data-dir) d="\$2" ;; esac; shift; done
    echo SECRET_KEY=backup > "\$e"; mkdir -p "\$d/logos"; echo backup > "\$d/logos/a.png"; echo backup > "\$d/logos/new one.png"
    echo '{"version":"1.9.9"}' > "\$d/agent.json"; echo backup > $T/db/iptv_restore ;;
esac
EOF
  printf '#!/bin/sh\n[ "$1" != storage-setup ] || echo same\n' > "$APP/current/bin/iptv-agent"
  chmod 755 "$APP"/current/bin/*; cp "$APP/current/bin/iptv-agent" "$APP/bin/"
  echo old > "$DATA/core/logos/a.png"; echo old > "$DATA/core/logos/kept.png"; echo old > "$DATA/core/move/source"
  chown -R iptvos:iptvos "$DATA/core"; echo old > $T/db/iptv; touch $T/core-active
  printf 'POSTGRES_PASSWORD=x\nREDIS_PASSWORD=x\nADMIN_TOKEN=x\nSECRET_KEY=old\nDOMAIN=\n' > "$APP/.env"; chmod 600 "$APP/.env"
  iptvos host-info
}
run() { out="$("$@" 2>&1)"; rc=$?; }
restore() { run iptvos restore $T/backup --force; }
# state: whose the parts are; "old" and "backup" when all are of one panel
state() {
  local s
  s="$(cat $T/db/iptv 2>/dev/null) $(sed -n 's/^SECRET_KEY=//p' "$APP/.env") $(cat "$DATA/core/logos/a.png") $(cat "$DATA/core/logos/new one.png" 2>/dev/null) $(cat "$DATA/core/move/source" 2>/dev/null) $(cat "$DATA/core/logos/kept.png")"
  case "$s" in "old old old  old old") echo old ;; "backup backup backup backup  old") echo backup ;; *) echo "mixed: $s" ;; esac
}
leftovers() { # what must not stay: other databases, folders of the restore
  find $T/db -type f ! -name iptv ! -name iptv_check; ls -d "$APP"/.restore.* "$APP"/restore.before "$DATA"/restore.before 2>/dev/null
}
check() { # check WHAT WHOSE: that panel runs, whole, nothing else is left
  [ "$(state)" = "$2" ] || bad "$1: $(state), not $2: $out"
  [ -f $T/core-active ] || bad "$1: the panel does not run"
  [ -z "$(leftovers)" ] || bad "$1: left: $(leftovers | tr '\n' ' ')"
  grep -q '"version":"2.1.0"' "$DATA/core/agent.json" || bad "$1: agent.json: $(cat "$DATA/core/agent.json")"
}
echo backup > $T/backup

panel; restore
[ "$rc" = 0 ] || bad "a restore: exit $rc: $out"
check "a restore" backup

# ---- it fails: the panel of before is back and runs --------------------------------------
for f in cache rename files settings; do
  panel; touch $T/fails-$f; restore
  [ "$rc" != 0 ] && [ ! -f $T/fails-$f ] || bad "$f fails: exit $rc: $out"
  check "$f fails" old
  has "$out" "the restore stopped at:" "$f fails"; has "$out" "Next step:" "$f fails"
  restore; [ "$rc" = 0 ] || bad "the restore after one whose $f failed: exit $rc: $out"
  check "the restore after one whose $f failed" backup
done
panel; touch $T/bad-restored; restore
[ "$rc" = 1 ] || bad "a restored panel that does not come up: exit $rc"
check "a restored panel that does not come up" old; has "$out" "iptvos logs core" "a restored panel that does not come up"
panel; touch $T/bad-passphrase; restore
[ "$rc" = 1 ] || bad "a wrong passphrase: exit $rc"
check "a wrong passphrase" old; has "$out" "nothing was changed" "a wrong passphrase"

# on a first install no panel runs yet: none is started over the empty database
panel; rm -f $T/core-active; echo empty > $T/db/iptv; touch $T/fails-files
run iptvos restore $T/backup
[ "$rc" != 0 ] && [ ! -f $T/core-active ] && [ "$(cat $T/db/iptv)" = empty ] || bad "a failed restore on a first install: exit $rc, the panel runs over $(cat $T/db/iptv): $out"
run iptvos restore $T/backup
[ "$rc" = 0 ] && [ "$(cat $T/db/iptv)" = backup ] || bad "the next restore on a first install: exit $rc: $out"

# ---- killed at any step ---------------------------------------------------------------------
n=0 cut=1
while [ $cut = 1 ] && [ $n -lt 120 ]; do
  n=$((n + 1)); panel; echo $n > $T/kill-at; restore
  [ ! -f $T/kill-at ] || { cut=0; continue; }
  # the next one does not get through either: whole all the same, and running
  touch $T/bad-passphrase; restore; rm -f $T/bad-passphrase
  case "$(state)" in old) check "killed at $n, then a wrong passphrase" old ;; *) check "killed at $n, then a wrong passphrase" backup ;; esac
  restore; [ "$rc" = 0 ] || bad "killed at $n, then restored: exit $rc: $out"
  check "killed at $n, then restored" backup
done
echo "killed at $((n - 1)) points"
[ $n -gt 15 ] && [ $n -lt 120 ] || bad "kills played: $n"

# killed while the restored panel starts, which then ran for days: it stays,
# also when it does not answer at the moment of the next restore
panel; touch $T/bad-restored; (restore) & sleep 0.1
for _ in $(seq 1 100); do [ "$(cat "$APP/restore.before/stage" 2>/dev/null)" = placed ] && break; sleep 0.1; done
pkill -9 -f 'bin/iptvos restore'; wait
[ "$(cat "$APP/restore.before/stage" 2>/dev/null)" = placed ] || bad "the kill at the start of the restored panel was not played"
touch -d '2 days ago' "$APP/restore.before/stage"; touch $T/bad-passphrase; restore
check "a restored panel that ran since then" backup

if [ "$fails" = 0 ]; then echo "done"; fi
