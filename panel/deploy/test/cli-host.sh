#!/usr/bin/env bash
# Runs inside a test container (installer-test.sh, as root, no network): the
# operator's iptvos commands (#186) on the panel's server (deploy/panel/iptvos)
# and on a load balancer (lbinstall.sh cli), with stand-ins for the panel
# (iptv-core ctl records how it was called), the agent (iptv-agent) and
# systemctl:
#
#   - grouped help, plain text off a terminal, unknown commands refused
#   - the panel's commands go to iptv-core ctl with the ADMIN_TOKEN in the
#     environment only: never on its command line, never in the output
#   - the support bundle's redaction
#   - the load balancer's help, status, drain, update without an updater
#   - db size|vacuum|shell through PostgreSQL's socket as postgres (runuser and
#     the PostgreSQL programs are stand-ins), access-path rotate, uninstall
#     (with --keep-data .env and agent.json are always kept, never the release token)
#   - update --channel: refused while the panel is down and with --check; a
#     job from the panel never sets the dev channel
#   - move start|finish (#147): the passphrase and the code only in iptv-core's
#     environment; main-address on a load balancer (the agent checks the CA);
#     restore refuses a panel that moved away without --force-moved and
#     removes the marker of a move this server prepared
#
# Prints "done" as its last line when every case passed.
# shellcheck disable=SC2015,SC2016,SC2329 # stand-ins are written with literal $; functions the sourced script calls
set -u
T=/tmp/t
fails=0
bad() { echo "FAIL $*"; fails=$((fails + 1)); }
has() { grep -qF -- "$2" <<< "$1" || bad "$3: no \"$2\" in: $1"; }
hasnt() { ! grep -qF -- "$2" <<< "$1" || bad "$3: \"$2\" in: $1"; }
TOKEN="tok-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"

mkdir -p $T /stub /opt/iptvos/releases/2.1.0/bin /opt/iptvos/bin /opt/iptvos/lib /etc/iptvos /var/lib/iptvos/agent/update /usr/local/bin
id iptvos >/dev/null 2>&1 || useradd --system iptvos
chown iptvos:iptvos /var/lib/iptvos/agent /var/lib/iptvos/agent/update
ln -sfn /opt/iptvos/releases/2.1.0 /opt/iptvos/current
echo 2.1.0 > /opt/iptvos/current/VERSION
printf 'ADMIN_TOKEN=%s\nDOMAIN=\nUPDATE_CHANNEL=stable\n' "$TOKEN" > /opt/iptvos/.env
chmod 600 /opt/iptvos/.env
cp /d/panel/iptvos /usr/local/bin/iptvos; chmod 755 /usr/local/bin/iptvos

cat > /stub/systemctl <<'EOF'
#!/bin/sh
echo "systemctl $*" >> /tmp/t/systemctl.log
case "$1" in is-active|is-enabled) exit 0 ;; esac
case "$*" in *iptvos-caddy*) echo "Unit iptvos-caddy.service not found." >&2; exit 5 ;; esac
exit 0
EOF
cat > /stub/journalctl <<'EOF'
#!/bin/sh
echo "journalctl $*" >> /tmp/t/journalctl.log
EOF
cat > /stub/ss <<'EOF'
#!/bin/sh
echo 'udp UNCONN 0 0 0.0.0.0:443 0.0.0.0:* users:(("caddy",pid=1,fd=1))'
echo 'tcp LISTEN 0 0 0.0.0.0:443 0.0.0.0:* users:(("caddy",pid=1,fd=2))'
EOF
cat > /opt/iptvos/current/bin/iptv-core <<'EOF'
#!/bin/sh
case "$1" in
  healthcheck) [ ! -e /tmp/t/core-down ] ;;
  ctl) shift
       printf 'argv: %s\n' "$*" >> /tmp/t/ctl.log
       if [ -n "${IPTVOS_ADMIN_TOKEN:-}" ] && grep -q "^ADMIN_TOKEN=$IPTVOS_ADMIN_TOKEN$" /opt/iptvos/.env; then echo "env: token ok" >> /tmp/t/ctl.log; fi
       echo "url: $IPTVOS_PANEL_URL" >> /tmp/t/ctl.log
       if [ -n "${IPTVOS_MOVE_PASSPHRASE:-}" ] && [ "$IPTVOS_MOVE_PASSPHRASE" = "$(cat /tmp/t/expect-secret 2>/dev/null)" ]; then echo "env: passphrase ok" >> /tmp/t/ctl.log; fi
       if [ -n "${IPTVOS_MOVE_CODE:-}" ] && [ "$IPTVOS_MOVE_CODE" = "$(cat /tmp/t/expect-secret 2>/dev/null)" ]; then echo "env: code ok" >> /tmp/t/ctl.log; fi
       if [ "$*" = "release-channel stable" ]; then echo "xx the panel says: No stable release is published yet" >&2; exit 1; fi
       if [ "$*" = "access-path rotate" ] && [ -n "${IPTVOS_CTL_RESULT:-}" ]; then echo k9newpath42x > "$IPTVOS_CTL_RESULT"; fi
       echo "the panel answered $1" ;;
  backup-restore) shift
       echo "backup-restore $*" >> /tmp/t/restore.log
       [ -e /tmp/t/restore-ok ] || exit 1
       while [ $# -gt 0 ]; do
         case "$1" in -env-out) : > "$2" ;; -data-dir) mkdir -p "$2"; echo '{"version":"1.9.9","edition":"open"}' > "$2/agent.json" ;; esac
         shift
       done ;;
esac
EOF
chmod 755 /stub/systemctl /stub/journalctl /stub/ss /opt/iptvos/current/bin/iptv-core
export PATH="/stub:$PATH"

# ---- the panel's server ---------------------------------------------------------------
out="$(iptvos help 2>&1)"
for g in panel access servers streams maintenance diagnostics "iptvos admin password <user>" "iptvos maintenance announce" "iptvos support-bundle" \
  "iptvos channels [--down|--no-server]" "iptvos channel restart|stop|start <id|slug>" "iptvos connections [--line <name>] [--server <name>]" \
  "iptvos kick <line|ip>" "iptvos line extend <name> [days]" "iptvos db size|vacuum|shell" "iptvos access-path rotate" "iptvos uninstall [--keep-data]"; do has "$out" "$g" "help"; done
out="$(iptvos help streams 2>&1)"
has "$out" "iptvos line show <name>" "help streams"; hasnt "$out" "iptvos db size" "help streams shows one group"
hasnt "$out" $'\033[' "help off a terminal is plain text"
out="$(iptvos help servers 2>&1)"
has "$out" "iptvos lb update" "help servers"; hasnt "$out" "iptvos admin list" "help servers shows one group"
out="$(iptvos frobnicate 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "an unknown command exits 1 (got $rc)"; has "$out" "unknown command: frobnicate" "unknown command"

: > $T/ctl.log
out="$(iptvos url --json 2>&1)"
has "$out" "the panel answered url" "url"
log="$(cat $T/ctl.log)"
has "$log" "argv: url --json" "url's arguments"; has "$log" "env: token ok" "the token in the environment"
has "$log" "url: http://127.0.0.1:8080" "the panel's local address"
hasnt "$log" "$TOKEN" "the token on the command line"; hasnt "$out" "$TOKEN" "the token in the output"
: > $T/ctl.log
iptvos maintenance announce --title "Kernel update" --start "2026-12-24 02:00" --minutes 30 --broadcast >/dev/null 2>&1
has "$(cat $T/ctl.log)" "argv: maintenance announce --title Kernel update --start 2026-12-24 02:00 --minutes 30 --broadcast" "maintenance's arguments"
for c in "admin list" "servers" "versions" "lb update --all" "backup list" "status-page off" "channels --down" "channel restart news-one" \
  "connections --line alice --server lb-one" "kick 198.51.100.7" "line extend alice 30" "line disable alice"; do
  : > $T/ctl.log
  # shellcheck disable=SC2086 # the words are the command's arguments
  iptvos $c >/dev/null 2>&1
  has "$(cat $T/ctl.log)" "argv: $c" "iptvos $c"
done
printf 'ADMIN_TOKEN=\n' > /opt/iptvos/.env
out="$(iptvos servers 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "no token exits 1 (got $rc)"; has "$out" "no ADMIN_TOKEN" "no token"
printf 'ADMIN_TOKEN=%s\n' "$TOKEN" > /opt/iptvos/.env

# the services by the names the help lists; an unknown one stops the command
: > $T/journalctl.log; : > $T/systemctl.log
for s in core agent caddy db cache stream; do iptvos logs $s >/dev/null 2>&1 || bad "logs $s exits $?"; done
[ "$(wc -l < $T/journalctl.log)" = 6 ] && has "$(tail -n 1 $T/journalctl.log)" "-u iptvos-agent " "logs stream"
: > $T/journalctl.log
out="$(iptvos logs nope 2>&1)"; rc=$?
[ "$rc" = 1 ] && [ ! -s $T/journalctl.log ] || bad "logs of an unknown service: exit $rc, $(cat $T/journalctl.log)"
out="$(iptvos restart core nope 2>&1)"; rc=$?
[ "$rc" = 1 ] && ! grep -q restart $T/systemctl.log || bad "restart of an unknown service: exit $rc, $(cat $T/systemctl.log)"
has "$out" "unknown service: nope" "restart of an unknown service"
out="$(iptvos ports 2>&1)"
has "$out" "  udp    0.0.0.0:443" "ports: UDP"; has "$out" "  tcp    0.0.0.0:443" "ports: TCP on the same port"

# the firewall as ufw tells it: rules for a list or a range of ports, for an
# application by its name and with a protocol count like those for one port
cat > /stub/ufw <<'EOF'
#!/bin/sh
case "$*" in
  status) printf 'Status: active\n\nTo                         Action      From\n'; cut -d'|' -f1 /tmp/t/ufw | sed 's/ IN / /' ;;
  "status verbose") printf 'Status: active\nLogging: on (low)\nDefault: %s (incoming), allow (outgoing), disabled (routed)\nNew profiles: skip\n\nTo                         Action      From\n--                         ------      ----\n' "$(cat /tmp/t/ufw-default)"
    cut -d'|' -f1 /tmp/t/ufw ;;
  "show added") echo "Added user rules (see 'ufw status' for running firewall):"; cut -d'|' -f2 /tmp/t/ufw ;;
  *) echo "$*" >> /tmp/t/ufw.calls ;;
esac
EOF
chmod 755 /stub/ufw; echo deny > $T/ufw-default
allowed() { # allowed WHAT PORTS: the ports `iptvos firewall status` calls allowed
  got="$(iptvos firewall status 2>&1 | awk '$2 == "yes" { printf "%s ", $1 }')"
  [ "$got" = "$2" ] || bad "firewall status, $1: allowed ${got:-none}, wanted ${2:-none}"
  # the same question on a load balancer
  got="$(bash -c 'eval "$(sed -n "/^lb_allows() {/,/^}/p" /l/lbinstall.sh)"; for p in 80 443 8444 8445; do ! lb_allows "$p/tcp" || printf "%s/tcp " "$p"; done')"
  want="${2%8890/udp 1935/tcp }" # the encoders' ports are asked for below
  [ "$got" = "$want" ] || bad "firewall on a load balancer, $1: allowed ${got:-none}, wanted ${want:-none}"
}
printf '%s\n' '80/tcp                     ALLOW IN    Anywhere|ufw allow 80/tcp' '443                        LIMIT IN    Anywhere                   # panel|ufw limit 443 comment '"'panel'" > $T/ufw
allowed "one port each" "80/tcp 443/tcp "
echo '80,443/tcp                 ALLOW IN    Anywhere|ufw allow 80,443/tcp' > $T/ufw; allowed "a list" "80/tcp 443/tcp "
echo '80,443/tcp (Nginx Full)    ALLOW IN    Anywhere|ufw allow '"'Nginx Full'" > $T/ufw; allowed "an application" "80/tcp 443/tcp "
echo '8000:9000/tcp              ALLOW IN    Anywhere|ufw allow 8000:9000/tcp' > $T/ufw; allowed "a range" "8444/tcp 8445/tcp "
echo '443/tcp on eth0            ALLOW IN    Anywhere|ufw allow in on eth0 to any port 443 proto tcp' > $T/ufw; allowed "an interface" "443/tcp "
echo '443/tcp (v6)               ALLOW IN    Anywhere (v6)|ufw allow 443/tcp' > $T/ufw; allowed "IPv6" "443/tcp "
printf '%s\n' '443/tcp                    ALLOW IN    198.51.100.7|ufw allow from 198.51.100.7 to any port 443 proto tcp' '80/udp                     ALLOW IN    Anywhere|ufw allow 80/udp' \
  '8444/tcp                   DENY IN     Anywhere|ufw deny 8444/tcp' '8444/tcp                   ALLOW IN    Anywhere|ufw allow 8444/tcp' '8445/tcp                   ALLOW OUT   Anywhere|ufw allow out 8445/tcp' > $T/ufw
allowed "one address, another protocol, a refusal before, outgoing" ""
: > $T/ufw; allowed "no rule" ""; echo allow > $T/ufw-default; allowed "everything is let in" "80/tcp 443/tcp 8444/tcp 8445/tcp 8890/udp 1935/tcp "

# own encoders (SRT 8890/udp, RTMP 1935/tcp): let in by the command only
: > $T/ufw; echo deny > $T/ufw-default; : > $T/ufw.calls
out="$(iptvos firewall status 2>&1)"
has "$out" "sudo iptvos firewall encoders on" "firewall status says how own encoders are let in"
[ ! -s $T/ufw.calls ] || bad "firewall status changed the firewall: $(cat $T/ufw.calls)"
out="$(iptvos firewall encoders on 2>&1)"; rc=$?
[ "$rc" = 0 ] && [ "$(tr '\n' ' ' < $T/ufw.calls)" = "allow 8890/udp allow 1935/tcp " ] || bad "firewall encoders on: exit $rc, ufw $(cat $T/ufw.calls): $out"
: > $T/ufw.calls; out="$(iptvos firewall encoders off 2>&1)"; rc=$?
[ "$rc" = 0 ] && [ "$(tr '\n' ' ' < $T/ufw.calls)" = "delete allow 8890/udp delete allow 1935/tcp " ] || bad "firewall encoders off: exit $rc, ufw $(cat $T/ufw.calls): $out"
: > $T/ufw.calls; out="$(iptvos firewall encoders 2>&1)"; rc=$?
[ "$rc" = 1 ] && [ ! -s $T/ufw.calls ] || bad "firewall encoders without on|off: exit $rc, ufw $(cat $T/ufw.calls)"
has "$out" "iptvos firewall encoders on|off" "firewall encoders without on|off"
mv /stub/ufw $T/ufw-stub # again for the load balancer below

# domain: what cannot be an e-mail address is refused, and nothing is changed
cp /opt/iptvos/.env $T/env
for a in --email you@example "you@example.com,"; do
  out="$(iptvos domain panel.example.com "$a" 2>&1)"; rc=$?
  [ "$rc" = 1 ] || bad "domain with the e-mail $a exits $rc"; has "$out" "invalid e-mail: $a" "domain with the e-mail $a"
  cmp -s /opt/iptvos/.env $T/env || bad "domain with the e-mail $a changed .env: $(diff $T/env /opt/iptvos/.env)"
  cp $T/env /opt/iptvos/.env
done

# cert renew: Caddy's unit, then the stream servers' certificates
printf 'ENGINE_LINK_HOST=203.0.113.5\n' >> /opt/iptvos/.env
: > $T/ctl.log; : > $T/systemctl.log
out="$(iptvos cert renew 2>&1)"; rc=$?
[ "$rc" = 0 ] || bad "cert renew exits $rc: $out"
has "$(cat $T/systemctl.log)" "systemctl reload iptvos-web" "cert renew reloads Caddy"
has "$(cat $T/ctl.log)" "argv: cert renew" "cert renew asks the panel"

# the move of Main (#147): the passphrase and the code from standard input
# (off a terminal) into iptv-core's environment, never on its command line or in the output
SECRET="move-secret-$TOKEN"; printf '%s' "$SECRET" > $T/expect-secret
out="$(iptvos help maintenance 2>&1)"
for c in "iptvos move start <address>" "iptvos move finish" "iptvos move mark-moved <url>"; do has "$out" "$c" "help maintenance: move"; done
: > $T/ctl.log
out="$(printf '%s\n' "$SECRET" | iptvos move start 203.0.113.5 2>&1)"
has "$(cat $T/ctl.log)" "argv: move start 203.0.113.5" "move start's arguments"; has "$(cat $T/ctl.log)" "env: passphrase ok" "move start: the passphrase in the environment"
hasnt "$(cat $T/ctl.log)" "$SECRET" "move start: the passphrase on the command line"; hasnt "$out" "$SECRET" "move start: the passphrase in the output"
for a in 127.0.0.1 http://203.0.113.5 "203.0.113.5:8444"; do
  : > $T/ctl.log
  out="$(printf '%s\n' "$SECRET" | iptvos move start "$a" 2>&1)"; rc=$?
  [ "$rc" = 1 ] || bad "move start $a exits 1 (got $rc)"; [ ! -s $T/ctl.log ] || bad "move start $a reached the panel"
done
out="$(: | iptvos move start 203.0.113.5 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "move start without a passphrase exits 1 (got $rc)"; has "$out" "no passphrase given" "move start without a passphrase"
: > $T/ctl.log
out="$(printf '%s\n' "$SECRET" | iptvos move finish 2>&1)"
has "$(cat $T/ctl.log)" "argv: move finish" "move finish's arguments"; has "$(cat $T/ctl.log)" "env: code ok" "move finish: the code in the environment"
hasnt "$(cat $T/ctl.log)" "$SECRET" "move finish: the code on the command line"; hasnt "$out" "$SECRET" "move finish: the code in the output"
out="$(: | iptvos move finish 2>&1)"; has "$out" "no move code given" "move finish without a code"
out="$(iptvos move finish "$SECRET" 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "move finish <code> exits 1 (got $rc)"; has "$out" "it asks for the move code" "move finish takes no code argument"
for c in "move status" "move cancel" "move mark-moved https://new.example.com"; do
  : > $T/ctl.log
  # shellcheck disable=SC2086 # the words are the command's arguments
  iptvos $c >/dev/null 2>&1
  has "$(cat $T/ctl.log)" "argv: $c" "iptvos $c"
done
out="$(iptvos move frob 2>&1)"; rc=$?; [ "$rc" = 1 ] || bad "move frob exits 1 (got $rc)"; has "$out" "usage: iptvos move" "move usage"

# the release channel (#195): the panel first (it refuses stable while none is published), then .env;
# dev is accepted here (never offered in the panel), anything else refused
printf 'UPDATE_CHANNEL=stable\n' >> /opt/iptvos/.env
: > $T/ctl.log
out="$(iptvos update --channel nightly 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "an unknown channel exits 1 (got $rc)"; has "$out" "channel: stable, beta or dev" "unknown channel"
[ ! -s $T/ctl.log ] || bad "an unknown channel reached the panel: $(cat $T/ctl.log)"
out="$(iptvos update --channel stable 2>&1)"
has "$out" "No stable release is published yet" "stable refused by the panel"; has "$out" "the release channel stays stable" "stable refused: the channel stays"
grep -qx 'UPDATE_CHANNEL=stable' /opt/iptvos/.env || bad "a refused channel changed .env: $(grep UPDATE_CHANNEL /opt/iptvos/.env)"
: > $T/ctl.log
iptvos update --channel dev >/dev/null 2>&1   # the release is not downloaded here (no network): the channel is set first
has "$(cat $T/ctl.log)" "argv: release-channel dev" "update --channel dev asks the panel"
grep -qx 'UPDATE_CHANNEL=dev' /opt/iptvos/.env || bad "update --channel dev: $(grep UPDATE_CHANNEL /opt/iptvos/.env)"
out="$(iptvos doctor 2>&1)"; has "$out" "release channel: dev (the development channel" "doctor names the dev channel"
: > $T/ctl.log
iptvos update --channel beta >/dev/null 2>&1
has "$(cat $T/ctl.log)" "argv: release-channel beta" "update --channel beta leaves dev"
grep -qx 'UPDATE_CHANNEL=beta' /opt/iptvos/.env || bad "update --channel beta: $(grep UPDATE_CHANNEL /opt/iptvos/.env)"
# --check only looks: it never changes the channel
: > $T/ctl.log
out="$(iptvos update --check --channel stable 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "update --check --channel exits 1 (got $rc)"; has "$out" "--check does not change the channel" "update --check --channel refused"
[ ! -s $T/ctl.log ] || bad "update --check --channel reached the panel: $(cat $T/ctl.log)"
grep -qx 'UPDATE_CHANNEL=beta' /opt/iptvos/.env || bad "update --check changed the channel: $(grep UPDATE_CHANNEL /opt/iptvos/.env)"
# the panel does not run: refused, .env alone is never changed (the panel's setting would differ)
touch $T/core-down
out="$(iptvos update --channel dev 2>&1)"; rc=$?
rm -f $T/core-down
[ "$rc" = 1 ] || bad "update --channel with the panel down exits 1 (got $rc)"
has "$out" "the panel is not running – start it" "update --channel with the panel down"
grep -qx 'UPDATE_CHANNEL=beta' /opt/iptvos/.env || bad "update --channel with the panel down changed .env: $(grep UPDATE_CHANNEL /opt/iptvos/.env)"

# access-path rotate: the panel sets the new path; .env follows (the path comes back in a file, not on a command line)
printf 'ADMIN_PATH=oldpath\n' >> /opt/iptvos/.env
: > $T/ctl.log
out="$(iptvos access-path rotate 2>&1)"
has "$(cat $T/ctl.log)" "argv: access-path rotate" "access-path rotate asks the panel"; has "$(cat $T/ctl.log)" "env: token ok" "access-path: the token in the environment"
grep -qx 'ADMIN_PATH=k9newpath42x' /opt/iptvos/.env || bad "access-path rotate: .env $(grep ADMIN_PATH /opt/iptvos/.env)"
out="$(iptvos access-path 2>&1)"; rc=$?; [ "$rc" = 1 ] || bad "access-path without rotate exits 1 (got $rc)"; has "$out" "usage: iptvos access-path rotate" "access-path usage"

# db: PostgreSQL's programs as postgres on its socket (no password anywhere), as the panel's role
PGB=/usr/lib/postgresql/16/bin
mkdir -p $PGB
cat > /stub/runuser <<'EOF'
#!/bin/sh
echo "runuser $*" >> /tmp/t/runuser.log
shift 3; exec "$@"
EOF
for p in psql pg_isready pg_dump; do printf '#!/bin/sh\necho "%s $*" >> /tmp/t/pg.log\n' "$p" > $PGB/$p; done
cat >> $PGB/psql <<'EOF'
case "$*" in *json_build_object*) echo '{"database": 8380416, "tables": []}' ;; *pg_size_pretty\(pg_database_size*) echo "8184 kB" ;; *relname*) printf 'streams\t1024 kB\n' ;;
  *pg_tables*) echo 42 ;; *main_move*) cat /tmp/t/main-move 2>/dev/null ;; esac
EOF
cat >> $PGB/pg_dump <<'EOF'
while [ $# -gt 0 ]; do [ "$1" = -f ] && echo dump > "$2"; shift; done
EOF
chmod 755 /stub/runuser $PGB/*
printf 'DB_APP=1\nPOSTGRES_PASSWORD=pg-secret-%s\n' "$TOKEN" >> /opt/iptvos/.env
: > $T/runuser.log; : > $T/pg.log
out="$(iptvos db size 2>&1)"
has "$out" "Database: 8184 kB" "db size"; has "$out" "streams" "db size: the largest tables"
has "$(cat $T/runuser.log)" "-u postgres -- env PSQL_HISTORY=/dev/null $PGB/psql -h /run/iptvos-db -U iptvos_app -d iptv" "db size as the panel's role on the socket"
out="$(iptvos db size --json 2>&1)"; has "$out" '"database": 8380416' "db size --json"
: > $T/runuser.log
echo 'SELECT 1;' | iptvos db shell >/dev/null 2>&1
has "$(cat $T/runuser.log)" "-U iptvos_app -d iptv -X" "db shell: psql as iptvos_app"
: > $T/pg.log
out="$(iptvos db vacuum 2>&1)"
has "$(cat $T/pg.log)" "-U iptv -d iptv -X -q -v ON_ERROR_STOP=1 -c VACUUM (ANALYZE)" "db vacuum as the database's owner"; has "$out" "Done in" "db vacuum says what it did"
hasnt "$(cat $T/runuser.log $T/pg.log)" "pg-secret" "no database password on a command line"
out="$(iptvos db drop 2>&1)"; rc=$?; [ "$rc" = 1 ] || bad "db drop exits 1 (got $rc)"; has "$out" "usage: iptvos db size" "db usage"

# restore (#147): a panel that moved away is not restored over without
# --force-moved; a restore removes the marker of a move this server prepared
echo backup > $T/panel.iptvos-backup
printf '{"id":"m1","state":"moved","new_panel":"https://new.example.com"}' > $T/main-move
: > $T/restore.log
out="$(IPTVOS_BACKUP_PASSPHRASE=pw iptvos restore $T/panel.iptvos-backup --force 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "restore on a moved panel exits 1 (got $rc)"; has "$out" "this panel moved to another server" "restore on a moved panel"
has "$out" "--force-moved" "restore on a moved panel names --force-moved"; [ ! -s $T/restore.log ] || bad "restore on a moved panel restored"
out="$(IPTVOS_BACKUP_PASSPHRASE=pw iptvos restore $T/panel.iptvos-backup --force --force-moved 2>&1)"
has "$out" "restoring it here anyway" "restore --force-moved warns"; has "$(cat $T/restore.log)" "backup-restore -in $T/panel.iptvos-backup" "restore --force-moved restores"
printf '{"id":"m1","state":"prepared"}' > $T/main-move
: > $T/restore.log
out="$(IPTVOS_BACKUP_PASSPHRASE=pw iptvos restore $T/panel.iptvos-backup --force 2>&1)"
hasnt "$out" "moved to another server" "restore with a prepared move"; has "$(cat $T/restore.log)" "backup-restore" "restore with a prepared move restores"
# the backup's files name the host side of the server it was made on: this server's own again
mkdir -p /var/lib/iptvos/core; chown iptvos:iptvos /var/lib/iptvos/core; id redis >/dev/null 2>&1 || useradd --system redis
printf '#!/bin/sh\n[ "$1" != storage-setup ] || echo same\n' > /opt/iptvos/current/bin/iptv-agent
printf '#!/bin/sh\n[ "$1 $2" != "rand -hex" ] || echo 0123456789abcdef\n' > /stub/openssl
chmod 755 /stub/openssl /opt/iptvos/current/bin/iptv-agent
touch $T/restore-ok
out="$(IPTVOS_BACKUP_PASSPHRASE=pw iptvos restore $T/panel.iptvos-backup --force 2>&1)"; rc=$?
rm -f $T/restore-ok
[ "$rc" = 0 ] || bad "a restore exits $rc: $out"
has "$(cat /var/lib/iptvos/core/agent.json)" '"version":"2.1.0"' "restore: the host's version"
out="$(iptvos restore $T/panel.iptvos-backup --nope 2>&1)"; rc=$?; [ "$rc" = 1 ] || bad "restore --nope exits 1 (got $rc)"
mkdir -p /var/lib/iptvos/core/move; echo m1 > /var/lib/iptvos/core/move/source; chown -R iptvos:iptvos /var/lib/iptvos/core
IPTVOS_LIB_ONLY=1 bash -c '. /usr/local/bin/iptvos; forget_move_source' || bad "forget_move_source failed"
[ ! -e /var/lib/iptvos/core/move ] || bad "the restore kept the marker of a prepared move"
grep -q '^  forget_move_source$' /usr/local/bin/iptvos || bad "cmd_restore does not forget the move's marker"
rm -f $T/main-move

# jobs from the panel: never the dev channel (only the server's own command sets it)
mkdir -p /var/lib/iptvos/core/jobs/queue; chown -R iptvos:iptvos /var/lib/iptvos/core
printf 'type=update\nchannel=dev\n' > /var/lib/iptvos/core/jobs/queue/job-dev-1.job; chown iptvos:iptvos /var/lib/iptvos/core/jobs/queue/job-dev-1.job
iptvos jobs >/dev/null 2>&1
[ "$(cat /var/lib/iptvos/core/jobs/job-dev-1.status 2>/dev/null)" = failed ] || bad "a job with channel=dev did not fail: $(cat /var/lib/iptvos/core/jobs/job-dev-1.status 2>&1)"
has "$(cat /var/lib/iptvos/core/jobs/job-dev-1.log 2>&1)" "the panel may not set the dev channel" "a job with channel=dev is refused"
grep -qx 'UPDATE_CHANNEL=beta' /opt/iptvos/.env || bad "a job from the panel set the channel: $(grep UPDATE_CHANNEL /opt/iptvos/.env)"

# the support bundle's redaction
source_lines='{"msg":"source ended","err":"Get \"http://tv.example.com:8080/carol/wonder1/123\": dial tcp"}
{"msg":"source ended","err":"Get \"http://tv.example.com/carol/wonder1/77.m3u8?x=1\": EOF"}
{"err":"Get \"http://dave:open5esame@tv.example.com/feed\": EOF"} srt://tv.example.com:9000?mode=caller&passphrase=longphrase7
{"err":"Get \"http://tv.example.com/xmltv.php?username=erin&password=guide99\": EOF"} https://api.example.com/v1/panel/status'
source_kept() { # source_kept TEXT WHAT: the logins are gone, the rest of the line stays
  local s
  for s in carol wonder1 dave open5esame longphrase7 erin guide99; do hasnt "$1" "$s" "$2: a source's login"; done
  for s in "http://tv.example.com:8080/[user]/[pass]/123" "/77.m3u8?x=1" "@tv.example.com/feed" "mode=caller" "https://api.example.com/v1/panel/status" "source ended"; do has "$1" "$s" "$2 keeps"; done
}
source_kept "$(bash -c 'eval "$(sed -n "/^redact() {/,/^}/p" /usr/local/bin/iptvos)"; redact' <<< "$source_lines")" redact
source_kept "$(bash -c 'eval "$(sed -n "/^lb_redact() {/,/^}/p" /l/lbinstall.sh)"; lb_redact' <<< "$source_lines")" "redact on a load balancer"
has "$(bash -c 'eval "$(sed -n "/^redact() {/,/^}/p" /usr/local/bin/iptvos)"; redact' <<< '{"msg":"log.sources_replaced","find":"/carol/wonder1/","replace":"/x/y/","streams":"3"}')" '"find":"[removed]","replace":"[removed]","streams":"3"' "redact: a replaced address"
red="$(IPTVOS_LIB_ONLY=1 bash -c '. /usr/local/bin/iptvos 2>/dev/null; sed -n "/^redact() {/,/^}/p" /usr/local/bin/iptvos > /tmp/t/redact.sh; . /tmp/t/redact.sh; redact' <<'EOF'
ADMIN_TOKEN=abc123 SECRET_KEY=s3cr3t POSTGRES_PASSWORD=pw DOMAIN=tv.example.com
Authorization: Bearer eyJhbGciOi.payload.sig
GET /live/alice/hunter2/123.ts and /movie/bob/pa55/9.mkv
GET /live/12.ts?t=TOKENVALUE&x=1 and /hls/1.m3u8?s=SESSION
{"hmac_key": "deadbeef", "name": "lb-one", "api_token":"zzz"}
EOF
)"
for s in abc123 s3cr3t "=pw" eyJhbGciOi hunter2 alice pa55 TOKENVALUE SESSION deadbeef zzz; do hasnt "$red" "$s" "redact"; done
for s in "DOMAIN=tv.example.com" "/live/[user]/[pass]/123.ts" '"name": "lb-one"' "x=1"; do has "$red" "$s" "redact keeps"; done

# ---- a load balancer ------------------------------------------------------------------
cp /l/lbinstall.sh /opt/iptvos/lib/lbinstall.sh
printf '{"listen": "127.0.0.1:8090"}\n' > /etc/iptvos/agent.json
cat > /opt/iptvos/bin/iptv-agent <<'EOF'
#!/bin/sh
echo "agent $*" >> /tmp/t/agent.log
case "$1" in
  version) echo 2.0.9 ;;
  status) case "$*" in
    *link.main_version*) echo 2.1.0 ;;
    *link.state*) echo connected ;;
    *-field\ version*) echo 2.0.9 ;;
    *draining*) echo false ;;
    *) echo "  Main:              connected · panel 2.1.0" ;;
  esac ;;
  drain) exit 0 ;;
  upgrade) exit 0 ;;
  main-address) case "$*" in
    *-show*) echo https://203.0.113.5:8444 ;;
    *wrong*) echo "main-address: uplink: wrong.example.com:8444 does not hold this server's link CA (another panel?)" >&2; exit 1 ;;
    *) echo "Main's address: https://new.example.com:8444 (its certificate chains to this server's link CA)" ;;
  esac ;;
esac
EOF
chmod 755 /opt/iptvos/bin/iptv-agent; chmod 666 $T/agent.log 2>/dev/null || { : > $T/agent.log; chmod 666 $T/agent.log; }
lb() { bash /opt/iptvos/lib/lbinstall.sh cli "$@"; }
# its packages: apt's lock of the packages' folder, held by Ubuntu's own updates, is waited for
(
  eval "$(sed -n '/^apt_get() {/,/^}/p' /l/lbinstall.sh)"
  sleep() { :; }
  apt-get() { case "$*" in *install*) echo x >> "$T/apt"; [ "$(wc -l < "$T/apt")" -ge 3 ] || { echo "E: Could not get lock /var/cache/apt/archives/lock. It is held by process 1 (apt-get)" >&2; return 100; } ;; esac; }
  rm -f $T/apt; apt_get curl && [ "$(wc -l < $T/apt)" = 3 ]
) || bad "the load balancer's packages while apt's lock is held"
# an update whose new program does not fit on the disk stops there, with the program of before in place
cat > $T/update-disk.sh <<'EOF'
set -euo pipefail
eval "$(sed -n -e '/^fail() {/p' -e '/^put_bin() {/p' -e '/^same_file() {/p' -e '/^update_programs() {/,/^}/p' /l/lbinstall.sh)"
WORK="$1/upd"; BIN="$1/upd/bin"; CONF=/dev/null
mkdir -p "$BIN" "$WORK/new"
for p in iptv-agent iptv-worker; do printf 'old %s' "$p" > "$BIN/$p"; printf 'new %s' "$p" > "$WORK/new/$p"; chmod 755 "$BIN/$p" "$WORK/new/$p"; done
runuser() { echo "handed over"; }
new_workers() { :; }
if [ "$2" = full ]; then install() { echo "install: No space left on device" >&2; return 1; }; fi
if [ "$2" = nocopy ]; then cp() { echo "cp: No space left on device" >&2; return 1; }; fi
update_programs 0
echo "$HOW"
EOF
for how in full nocopy; do
  rm -rf $T/upd
  if out="$(bash $T/update-disk.sh $T $how 2>&1)"; then bad "an update without room on the disk ($how) passes: $out"; fi
  hasnt "$out" "handed over" "no handover without the new program ($how)"
  [ "$(cat $T/upd/bin/iptv-agent)" = "old iptv-agent" ] || bad "the old agent stays ($how)"
done
rm -rf $T/upd
[ "$(bash $T/update-disk.sh $T room 2>&1)" = updated ] || bad "an update with room on the disk"
[ "$(cat $T/upd/bin/iptv-agent)" = "new iptv-agent" ] || bad "the new agent is in place"
[ "$(bash -c "sed 's/^for p in.*//' $T/update-disk.sh > $T/u2.sh; bash $T/u2.sh $T room" 2>&1)" = current ] || bad "the same programs again are current"
out="$(lb help 2>&1)"
for c in "iptvos status" "iptvos check" "iptvos update" "iptvos drain on|off" "iptvos enroll <code>" "iptvos test <channel>" "iptvos uninstall"; do has "$out" "$c" "lb help"; done
hasnt "$out" $'\033[' "lb help off a terminal is plain text"
out="$(lb status 2>&1)"
has "$out" "connected · panel 2.1.0" "lb status"
: > $T/agent.log
out="$(lb drain on 2>&1)"
has "$out" "Draining: no new viewers" "lb drain on"; has "$(cat $T/agent.log)" "agent drain -config /etc/iptvos/agent.json -wait 1s" "lb drain asks the agent"
out="$(lb drain off 2>&1)"; has "$(cat $T/agent.log)" "-off" "lb drain off"
out="$(lb update 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "lb update without an updater exits 1 (got $rc)"; has "$out" "no updater on this server" "lb update without an updater"
out="$(lb cert renew 2>&1)"; has "$out" "come from the panel" "lb cert renew"
# own encoders on a load balancer: the same command, and nothing without it
mv $T/ufw-stub /stub/ufw
: > $T/ufw; echo deny > $T/ufw-default; : > $T/ufw.calls
out="$(lb firewall status 2>&1)"; has "$out" "sudo iptvos firewall encoders on" "lb firewall status says how own encoders are let in"
[ ! -s $T/ufw.calls ] || bad "lb firewall status changed the firewall: $(cat $T/ufw.calls)"
out="$(lb firewall encoders on 2>&1)"; rc=$?
[ "$rc" = 0 ] && [ "$(tr '\n' ' ' < $T/ufw.calls)" = "allow 8890/udp allow 1935/tcp " ] || bad "lb firewall encoders on: exit $rc, ufw $(cat $T/ufw.calls): $out"
: > $T/ufw.calls; out="$(lb firewall encoders off 2>&1)"; rc=$?
[ "$rc" = 0 ] && [ "$(tr '\n' ' ' < $T/ufw.calls)" = "delete allow 8890/udp delete allow 1935/tcp " ] || bad "lb firewall encoders off: exit $rc, ufw $(cat $T/ufw.calls): $out"
: > $T/ufw.calls; out="$(lb firewall encoders maybe 2>&1)"; rc=$?
[ "$rc" = 1 ] && [ ! -s $T/ufw.calls ] || bad "lb firewall encoders with another word: exit $rc"
rm -f /stub/ufw
out="$(lb nope 2>&1)"; rc=$?; [ "$rc" = 2 ] || bad "lb: an unknown command exits 2 (got $rc)"
# Main moved (#147): the agent checks the new address against its link CA, then hands over
has "$(lb help 2>&1)" "iptvos main-address <address>" "lb help: main-address"
: > $T/agent.log
out="$(lb main-address new.example.com 2>&1)"; rc=$?
[ "$rc" = 0 ] || bad "lb main-address exits 0 (got $rc): $out"
has "$(cat $T/agent.log)" "agent main-address -state /var/lib/iptvos/agent -url new.example.com" "lb main-address asks the agent"
has "$(cat $T/agent.log)" "agent upgrade -config /etc/iptvos/agent.json" "lb main-address restarts by handover"
has "$out" "chains to this server's link CA" "lb main-address says what it checked"
: > $T/agent.log
out="$(lb main-address wrong.example.com 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "lb main-address to another CA exits 1 (got $rc)"; has "$out" "does not hold this server's link CA" "lb main-address: another CA"
has "$out" "nothing changed" "lb main-address: another CA changes nothing"; hasnt "$(cat $T/agent.log)" "upgrade" "lb main-address: no restart after a refusal"
out="$(lb main-address --show 2>&1)"; has "$out" "https://203.0.113.5:8444" "lb main-address --show"
out="$(lb main-address 2>&1)"; rc=$?; [ "$rc" = 1 ] || bad "lb main-address without an address exits 1 (got $rc)"

# ---- uninstall (last: it removes the panel's files) -------------------------------------
mkdir -p /etc/systemd/system /var/lib/iptvos/core
for u in iptvos-core.service iptvos-jobs.path; do : > /etc/systemd/system/$u; done
out="$(iptvos uninstall < /dev/null 2>&1)"; rc=$?
[ "$rc" = 1 ] || bad "uninstall off a terminal exits 1 (got $rc)"; has "$out" "not on a terminal: sudo iptvos uninstall --yes" "uninstall needs --yes off a terminal"
if command -v script >/dev/null; then
  out="$(printf 'not-this-one\n' | script -qec "iptvos uninstall" /dev/null 2>&1)"
  has "$out" "Type the name of this server ($(hostname -s 2>/dev/null || hostname))" "uninstall asks for the server's name"
  has "$out" "not confirmed – nothing was removed" "uninstall: a wrong name"
  [ -d /opt/iptvos ] || bad "uninstall removed files without the name"
fi
out="$(iptvos uninstall --nope 2>&1)"; rc=$?; [ "$rc" = 1 ] || bad "uninstall --nope exits 1 (got $rc)"
: > $T/pg.log
out="$(iptvos uninstall --yes 2>&1)"; rc=$?
[ "$rc" = 0 ] || bad "uninstall --yes exits 0 (got $rc): $out"
has "$(cat $T/pg.log)" "pg_dump -h 127.0.0.1 -U iptv -Fc -d iptv -f /root/iptvos-final-" "uninstall: the final dump"
d="$(find /root -maxdepth 1 -name 'iptvos-final-*' | head -n 1)"
{ [ -n "$d" ] && [ -s "$d/iptv.dump" ] && [ "$(stat -c %a "$d")" = 700 ] && [ "$(stat -c %a "$d/env")" = 600 ]; } || bad "uninstall: the final dump in $d"
for f in /opt/iptvos /etc/iptvos /usr/local/bin/iptvos /var/lib/iptvos /etc/systemd/system/iptvos-core.service /etc/systemd/system/iptvos-jobs.path; do
  [ ! -e "$f" ] || bad "uninstall left $f"
done
has "$(cat $T/systemctl.log)" "systemctl disable -q --now iptvos-core.service" "uninstall stops the services"
has "$out" "IPTV OS is removed from" "uninstall says what it did"

# --keep-data --no-dump: no dump, but the settings and keys the kept data needs are copied (never the release token)
rm -rf /root/iptvos-final-*
mkdir -p /opt/iptvos/releases/2.1.0/bin /etc/iptvos /var/lib/iptvos/core
ln -sfn /opt/iptvos/releases/2.1.0 /opt/iptvos/current; echo 2.1.0 > /opt/iptvos/current/VERSION
printf 'ADMIN_TOKEN=%s\nSECRET_KEY=kept\n' "$TOKEN" > /opt/iptvos/.env; chmod 600 /opt/iptvos/.env
echo '{"listen": "127.0.0.1:8090"}' > /etc/iptvos/agent.json; echo rel-token-not-copied > /etc/iptvos/release-token
cp /d/panel/iptvos /usr/local/bin/iptvos; chmod 755 /usr/local/bin/iptvos
if command -v script >/dev/null; then
  out="$(printf 'not-this-one\n' | script -qec "iptvos uninstall --keep-data --no-dump" /dev/null 2>&1)"
  has "$out" "The settings and keys the kept data needs (.env, agent.json) are copied to /root/iptvos-final-" "uninstall --keep-data: the prompt names the copy"
fi
: > $T/pg.log
out="$(iptvos uninstall --yes --keep-data --no-dump 2>&1)"; rc=$?
[ "$rc" = 0 ] || bad "uninstall --keep-data --no-dump exits 0 (got $rc): $out"
[ ! -s $T/pg.log ] || bad "uninstall --no-dump made a dump: $(cat $T/pg.log)"
d="$(find /root -maxdepth 1 -name 'iptvos-final-*' | head -n 1)"
if [ -z "$d" ]; then bad "uninstall --keep-data --no-dump kept no copy of .env"
else
  { [ "$(stat -c %a "$d")" = 700 ] && [ "$(stat -c %a "$d/env")" = 600 ] && [ "$(stat -c %a "$d/agent.json")" = 600 ]; } || bad "uninstall --keep-data: the modes in $d"
  grep -qx 'SECRET_KEY=kept' "$d/env" || bad "uninstall --keep-data: $d/env is not the .env"
  [ ! -e "$d/iptv.dump" ] || bad "uninstall --no-dump: a dump in $d"
  ! grep -rq rel-token-not-copied "$d" || bad "uninstall --keep-data copied the release token"
fi
has "$out" "The settings and keys the kept data needs: $d/env and $d/agent.json" "uninstall --keep-data says where the copy is"
[ -d /var/lib/iptvos/core ] || bad "uninstall --keep-data removed the data"
[ ! -e /opt/iptvos ] || bad "uninstall --keep-data left /opt/iptvos"

if [ "$fails" = 0 ]; then echo "done"; fi
