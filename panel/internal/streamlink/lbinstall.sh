#!/usr/bin/env bash
# Installs the IPTV OS stream agent on a load balancer (#65, K-223). The panel
# (panel/internal/streamlink/install.go) uploads this file over SSH as root and
# runs one phase at a time, so its page shows each step:
#
#   lbinstall.sh check
#   lbinstall.sh download <Main's control URL> <version>
#   lbinstall.sh install
#   lbinstall.sh enroll <enrollment URL> <one-time code>
#   lbinstall.sh start <restart: 0|1>
#
# and, on the server, without the panel's SSH login (#181):
#
#   lbinstall.sh bootstrap <Main's control URL> <version>
#                                  the install command (Servers › Install command): every phase above;
#                                  the one-time code on standard input (never on a command line)
#   lbinstall.sh auto-update
#   lbinstall.sh cli <command>     the operator's iptvos command (#186; /usr/local/bin/iptvos)
#
# The release comes from Main only, never from the internet (the panel's
# releaseserve.go): GET <Main>/lb/v1/release/<version>/<file>, Main's
# certificate checked against the link CA. An install brings that CA and a
# download token for itself (main-ca.pem, main.header in /root/iptvos-lb,
# root only: written over the SSH login, or by the install command); the
# updater uses the agent's link certificate (mutual TLS) and its CA instead.
#
# The start phase sets up the updater: a copy of this script in
# /opt/iptvos/lib, /etc/iptvos/lbupdate.conf (source=main: the release comes
# from the panel the agent is enrolled to), and a systemd path unit that runs auto-update
# when the agent writes a version into its update directory
# (/var/lib/iptvos/agent/update/request: Main asked it to follow the panel,
# protocol 20). auto-update installs that signed release the way an update
# over SSH does, but never an older one and never when the agent would have
# to restart (viewers would reconnect: exit 50); it writes its result into
# the same directory as the agent's user, for the agent's report.
#
# The release is checked as deploy/install-panel.sh checks it: SHA256SUMS
# signed with the release key below (Ed25519), the package's hash in it. No
# root password ever reaches this server: the panel uses it for the SSH login
# only. Exit codes the panel turns into plain words: 10 unsupported system,
# 11 an IPTV OS panel runs here, 20 the panel's release cannot be downloaded
# (unreachable, or the download refused), 21 signature refused, 22 damaged or
# wrong package, 23 Main keeps no such release file, 30 enrollment refused,
# 40 the agent does not start, 50 the update would restart the agent
# (auto-update only).
set -euo pipefail
umask 022
export DEBIAN_FRONTEND=noninteractive LC_ALL=C

APP=/opt/iptvos
BIN=$APP/bin
ETC=/etc/iptvos
CONF=$ETC/agent.json
STATE=/var/lib/iptvos/agent
WORK=/root/iptvos-lb
UPD="$STATE/update"                # the agent's update requests and the updater's results
UPD_SCRIPT="$APP/lib/lbinstall.sh" # the updater: this script
UPD_CONF="$ETC/lbupdate.conf"      # source=main: the release comes from the panel (Main)
PUBKEY_PEM='@@RELEASE_KEY@@'

fail() { printf '%s\n' "$2" >&2; exit "$1"; }

arch() {
	case "$(uname -m)" in
	x86_64 | amd64) echo amd64 ;;
	aarch64 | arm64) echo arm64 ;;
	*) fail 10 "CPU $(uname -m)" ;;
	esac
}

check() {
	local a id ver pretty
	a="$(arch)"
	# shellcheck disable=SC1091
	id="$(. /etc/os-release && echo "${ID:-}")"
	# shellcheck disable=SC1091
	ver="$(. /etc/os-release && echo "${VERSION_ID:-}")"
	# shellcheck disable=SC1091
	pretty="$(. /etc/os-release && echo "${PRETTY_NAME:-unknown}")"
	if [ "$id" != ubuntu ] || { [ "$ver" != 24.04 ] && [ "$ver" != 26.04 ]; }; then fail 10 "$pretty"; fi
	command -v systemctl >/dev/null || fail 10 "$pretty without systemd"
	[ ! -e "$APP/current/bin/iptv-core" ] || fail 11 "an IPTV OS panel is installed here"
	printf '%s %s %s %s\n' "$a" "$id" "$ver" "$(hostname)"
}

# get URL FILE: a release file from Main. Its certificate is checked against
# the link CA; the request carries the install's download token (main.header)
# or, for the updater (IDENTITY=1) and without a token, this agent's link
# certificate.
# Read only as the service user. Never pass paths in its writable
# tree to privileged tools. Bound both the size and time of a read.
agent_read() {
 runuser -u iptvos -- timeout 5 dd "if=$1" iflag=nofollow,nonblock,fullblock "bs=$2" count=1 status=none
}

IDENTITY=0
get() {
	local code rc=0 auth
	if [ "$IDENTITY" = 0 ] && [ -f "$WORK/main.header" ] && [ -f "$WORK/main-ca.pem" ]; then
		auth=(--cacert "$WORK/main-ca.pem" -H "@$WORK/main.header")
	elif [ -f "$STATE/cert.pem" ] && [ -f "$STATE/key.pem" ] && [ -f "$STATE/ca.pem" ]; then
		local part
 for part in ca.pem cert.pem key.pem; do
  (umask 077; agent_read "$STATE/$part" 65536 >"$WORK/peer-$part") || fail 20 "cannot read agent identity"
 done
 auth=(--cacert "$WORK/peer-ca.pem" --cert "$WORK/peer-cert.pem" --key "$WORK/peer-key.pem")
	else
		fail 20 "neither a download token of an install nor a link certificate: install the agent from the panel (Servers)"
	fi
	code="$(curl -sS --proto '=https' --max-time 900 "${auth[@]}" -o "$2" -w '%{http_code}' "$1" 2>/dev/null)" || rc=$?
	[ "$rc" = 0 ] || fail 20 "the download of $1 from the panel was cut off (HTTP ${code:-none}, curl $rc)"
	case "$code" in
	200) return 0 ;;
	404) fail 23 "the panel keeps no such release file: $1" ;;
	401 | 403) fail 20 "the panel refused the download (the install's token ended, or this server is not enrolled): $1" ;;
	*) fail 20 "cannot download $1 from the panel (HTTP ${code:-none}, curl $rc)" ;;
	esac
}
verify() { openssl pkeyutl -verify -pubin -inkey "$WORK/release-signing.pub" -rawin -in "$1" -sigfile "$2" >/dev/null 2>&1; }

# apt_get PACKAGE…: installs Ubuntu packages. A fresh server installs Ubuntu's
# own updates right after its first start and holds apt's locks meanwhile:
# wait for it, at most 5 minutes (DPkg::Lock::Timeout waits for dpkg's own
# locks only).
apt_get() {
	local out _ start=$SECONDS
	for _ in $(seq 1 "${IPTVOS_APT_TRIES:-30}"); do
		if out="$({ LC_ALL=C apt-get update -qq &&
			LC_ALL=C apt-get -o DPkg::Lock::Timeout=300 install -y -qq --no-install-recommends "$@"; } 2>&1)"; then return 0; fi
		[ $((SECONDS - start)) -lt 300 ] || return 1
		case "$out" in *"Could not get lock"*) sleep 10 ;; *) return 1 ;; esac
	done
	return 1
}

# download MAIN VERSION: the release of VERSION from Main (MAIN: its control
# URL, https://host:8444), checked with the release key.
download() {
	local main="${1%/}" version="$2" a pkg line src notice
	a="$(arch)"
	if ! command -v curl >/dev/null || ! command -v openssl >/dev/null; then
		apt_get curl openssl ca-certificates || fail 20 "apt-get cannot install curl and openssl"
	fi
	[[ "$main" =~ ^https://[][A-Za-z0-9.:-]+$ ]] || fail 20 "not the panel's control address: $main"
	[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || fail 22 "invalid version: $version"
	rm -rf "$WORK/get" "$WORK/new"
	install -d -m 700 "$WORK/get" "$WORK/new"
	printf '%s\n' "$PUBKEY_PEM" >"$WORK/release-signing.pub"
	cd "$WORK/get"
	pkg="iptvos-panel-$version-linux-$a.tar.gz"
	for f in SHA256SUMS SHA256SUMS.sig "$pkg"; do get "$main/lb/v1/release/$version/$f" "$f"; done
	rm -f "$WORK/main.header" # the install's token has done its work
	verify SHA256SUMS SHA256SUMS.sig || fail 21 "the release is not signed with the release key"
	line="$(awk -v n="$pkg" '$2 == n || $2 == "*" n' SHA256SUMS | head -1)"
	[ -n "$line" ] || fail 22 "$pkg is not listed in the signed SHA256SUMS"
	printf '%s\n' "$line" | sha256sum -c --quiet - >/dev/null 2>&1 || fail 22 "checksum mismatch: $pkg"
	mkdir -p x
	tar -C x -xzf "$pkg" || fail 22 "cannot unpack $pkg"
	src="$(find x -maxdepth 2 -name VERSION -printf '%h\n' | head -1)"
	if [ -z "$src" ] || [ ! -x "$src/bin/iptv-agent" ]; then fail 22 "not an IPTV OS release: $pkg"; fi
	[ "$(cat "$src/ARCH" 2>/dev/null)" = "$a" ] || fail 22 "$pkg is not built for $a"
	[ "$(cat "$src/VERSION")" = "$version" ] || fail 22 "wrong release version: $pkg"
	cp "$src/bin/iptv-agent" "$WORK/new/"
	# Only take updater code from the verified archive. Keep the local trust anchor.
	if [ -f "$src/lbinstall.sh" ]; then
		stage_updater "$src/lbinstall.sh"
	fi
	# Older releases predate the core license files.
	for notice in LICENSE NOTICE; do
		if [ -f "$src/$notice" ]; then cp "$src/$notice" "$WORK/new/"; fi
	done
	if [ -x "$src/bin/iptv-worker" ]; then cp "$src/bin/iptv-worker" "$WORK/new/"; fi
	rm -rf "$WORK/get"
	# the updater downloads from Main too, with the agent's link certificate (setup_updater)
	printf 'source=main\n' >"$WORK/release.conf"
	echo "$version"
}

put_bin() { install -m 0755 "$1" "$BIN/$2.new" && mv -f "$BIN/$2.new" "$BIN/$2"; }
same_file() { [ -f "$1" ] && [ -f "$2" ] && [ "$(sha256sum <"$1")" = "$(sha256sum <"$2")" ]; }

# Insert the same public key as Main does in Engine.script. A release
# template contains exactly one marker. Do not replace the live file until
# both rendering and shell validation have succeeded.
stage_updater() {
	local mark='@@RELEASE_''KEY@@' out="$WORK/new/lbinstall.sh"
	[[ "$PUBKEY_PEM" != *"'"* && "$PUBKEY_PEM" != "$mark" ]] || fail 22 "invalid release key"
	K="$PUBKEY_PEM" awk -v mark="$mark" '
		{ i = index($0, mark); if (i) { n++; $0 = substr($0, 1, i-1) ENVIRON["K"] substr($0, i+length(mark)) }; print }
		END { if (n != 1) exit 1 }
	' "$1" >"$out" || fail 22 "invalid updater template"
	if grep -Fq "$mark" "$out" || ! bash -n "$out" 2>/dev/null; then fail 22 "invalid updater"; fi
}

install_support() {
	# Refresh legal files even when the agent executable has not changed.
	local notice
	for notice in LICENSE NOTICE; do
		if [ -f "$WORK/new/$notice" ]; then
			install -m 0644 "$WORK/new/$notice" "$APP/$notice.new"
			mv -f "$APP/$notice.new" "$APP/$notice"
		fi
	done
	if [ -s "$WORK/new/lbinstall.sh" ]; then
		install -d -m 0755 "$APP/lib"
		install -m 0700 "$WORK/new/lbinstall.sh" "$UPD_SCRIPT.new"
		mv -f "$UPD_SCRIPT.new" "$UPD_SCRIPT"
	fi
}

# One-time bridge for an updater predating support files. Run from a
# trusted source checkout. Never replace the running binaries or enrollment.
repair_support() (
	[ "$(id -u)" = 0 ] || fail 2 "run as root"
	check >/dev/null
	[ -f "$UPD_SCRIPT" ] && [ -x "$BIN/iptv-agent" ] || fail 2 "no installed load balancer updater"
	exec 9>/run/iptvos-agent-update.lock
	flock -n 9 || fail 2 "another agent update is running"
	local template version main keyfile
	template="$(readlink -f "$0")"
	keyfile="$(dirname "$template")/../../deploy/release-signing.pub"
	[ -r "$keyfile" ] || fail 2 "run repair from a trusted source checkout"
	PUBKEY_PEM="$(cat "$keyfile")"
	openssl pkey -pubin -in "$keyfile" -noout >/dev/null 2>&1 || fail 22 "invalid release key"
	version="$("$BIN/iptv-agent" version)"
	main="$(agent_read "$STATE/bundle.json" 131072 | sed -n 's/.*"main_url":"\(https:\/\/[][A-Za-z0-9.:-]*\)".*/\1/p' | head -n 1)"
	WORK="$(mktemp -d /root/iptvos-repair.XXXXXXXX)"
	trap 'rm -rf "$WORK"' EXIT
	IDENTITY=1 download "$main" "$version" >/dev/null
	same_file "$BIN/iptv-agent" "$WORK/new/iptv-agent" || fail 22 "installed agent differs from the signed release"
	[ -s "$WORK/new/LICENSE" ] && [ -s "$WORK/new/NOTICE" ] || fail 22 "release has no notices"
	# beta.7 has notices but no updater template in its package.
	if [ ! -s "$WORK/new/lbinstall.sh" ]; then stage_updater "$template"; fi
	if [ ! -e "$UPD_SCRIPT.before-repair" ]; then cp -p "$UPD_SCRIPT" "$UPD_SCRIPT.before-repair"; fi
	install_support
	echo "Updated the load balancer updater and notices for $version. No restart."
)

# new_workers: the agent that runs opens the next sources in the worker
# program that was put in place; the ones it reads stay where they are. Only an
# agent that cannot do that (an older release) is drained and restarted.
new_workers() {
	[ "$(runuser -u iptvos -- "$BIN/iptv-agent" status -config "$CONF" -field workers.follow 2>/dev/null)" = true ] ||
		runuser -u iptvos -- "$BIN/iptv-agent" drain -config "$CONF" -then restart >/dev/null 2>&1 || true
}

# update_programs CONFIG_CHANGED: the running agent hands over once to the new
# program (viewers stay connected); also to the same one when the config got
# new storage settings (1). Both programs are in place before that, and both
# of before come back when it fails. HOW is updated or current then. It is
# called plainly, not in "$(…)" or before ||: there bash would ignore set -e,
# and a program that did not fit on the disk would pass as an update.
update_programs() {
	local new_agent=0 new_worker=0 p
	same_file "$WORK/new/iptv-agent" "$BIN/iptv-agent" && [ "$1" != 1 ] || new_agent=1
	if [ -x "$WORK/new/iptv-worker" ]; then same_file "$WORK/new/iptv-worker" "$BIN/iptv-worker" || new_worker=1; fi
	if [ "$new_agent$new_worker" = 00 ]; then
		HOW=current
		return 0
	fi
	# the copies first: without room for them nothing has changed
	if [ "$new_worker" = 1 ] && [ -f "$BIN/iptv-worker" ]; then cp -p "$BIN/iptv-worker" "$BIN/iptv-worker.old"; fi
	if [ "$new_agent" = 1 ]; then cp -p "$BIN/iptv-agent" "$BIN/iptv-agent.old"; fi
	if [ "$new_worker" = 1 ]; then
		put_bin "$WORK/new/iptv-worker" iptv-worker
	fi
	if [ "$new_agent" = 1 ]; then
		put_bin "$WORK/new/iptv-agent" iptv-agent
		if ! runuser -u iptvos -- "$BIN/iptv-agent" upgrade -config "$CONF" >/dev/null 2>&1; then
			for p in iptv-agent iptv-worker; do
				if [ -f "$BIN/$p.old" ]; then mv -f "$BIN/$p.old" "$BIN/$p"; fi
			done
			fail 40 "the running agent did not hand over to the new program; the old one goes on"
		fi
	fi
	rm -f "$BIN/iptv-agent.old" "$BIN/iptv-worker.old"
	if [ "$new_worker" = 1 ]; then new_workers; fi
	HOW=updated
}

install_agent() {
	[ -x "$WORK/new/iptv-agent" ] || fail 22 "no downloaded agent"
	id iptvos >/dev/null 2>&1 || useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin iptvos
	install -d -m 755 "$APP" "$BIN" "$ETC" /var/lib/iptvos
	[ ! -L "$STATE" ] || fail 20 "invalid agent directory"
 install -d -m 750 -o iptvos -g iptvos "$STATE"
	if [ ! -e "$CONF" ]; then
		cat >"$CONF" <<EOF
{"listen": "127.0.0.1:8090", "channels": [], "workers": {"runtime_dir": "/run/iptvos-agent/workers"},
 "main": {"state_dir": "$STATE", "play_listen": ":443", "http_listen": ":80"}}
EOF
		chmod 644 "$CONF"
	fi
	# Storage (#71, #104, #105): a VOD library, cache, Watch Folders,
	# derivatives and a recording directory on the disk with the most free
	# space, by the new agent's rule (storage-setup, docs/stream-engine.md);
	# what the config has stays. The service may write to its directories.
	local unit=/etc/systemd/system/iptvos-agent.service old_rw="" vod_out vod_changed=0 rw="$STATE" d
	if [ -f "$unit" ]; then old_rw="$(grep '^ReadWritePaths=' "$unit" || true)"; fi
	if vod_out="$("$WORK/new/iptv-agent" storage-setup -config "$CONF" -state "$STATE" -owner iptvos 2>&1)"; then
		if [ "$(printf '%s\n' "$vod_out" | head -n 1)" = changed ]; then vod_changed=1; fi
		while IFS= read -r d; do
			case "$d" in
			"$STATE" | "$STATE"/* | *[[:space:]]*) ;;
			/*) rw="$rw -$d" ;;
			esac
		done < <(printf '%s\n' "$vod_out" | tail -n +2)
	else
		printf 'the storage (VOD, recordings) was not set up: %s\n' "$(printf '%s\n' "$vod_out" | tail -n 1)" >&2
		if [ -n "$old_rw" ]; then rw="${old_rw#ReadWritePaths=}"; fi # no disk is taken away
	fi
	# FFmpeg imports the VOD files (Ubuntu's package)
	if ! command -v ffmpeg >/dev/null; then
		apt_get ffmpeg ||
			printf 'FFmpeg was not installed: VOD imports wait for it\n' >&2
	fi
	# the updater (auto-update) only hands over: it stops before anything
	# that would restart the agent and make its viewers reconnect
	if [ "${AUTO:-0}" = 1 ]; then
		if ! systemctl is-active -q iptvos-agent || [ ! -x "$BIN/iptv-agent" ] ||
			{ [ -n "$old_rw" ] && [ "$old_rw" != "ReadWritePaths=$rw" ]; }; then
			fail 50 "the agent would have to restart (new storage, or it is stopped): viewers would reconnect"
		fi
	fi
	# as on Main (deploy/panel/iptvos, docs/stream-engine.md): after an upgrade
	# by handover the main process is the new one, for which systemd does not
	# wait (ExecStop does); workers outlive the agent
	cat >"$unit.new" <<EOF
[Unit]
Description=IPTV OS stream agent
After=network-online.target
Wants=network-online.target

[Service]
Type=notify
NotifyAccess=all
User=iptvos
Group=iptvos
ExecStart=$BIN/iptv-agent -config $CONF
ExecReload=/bin/kill -HUP \$MAINPID
ExecStop=/bin/sh -c 'if kill -TERM "\$\$1" 2>/dev/null; then while kill -0 "\$\$1" 2>/dev/null; do sleep 0.1; done; fi' sh \$MAINPID
KillMode=process
OOMPolicy=continue
RuntimeDirectory=iptvos-agent
RuntimeDirectoryMode=0750
RuntimeDirectoryPreserve=yes
ReadWritePaths=$rw
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
LockPersonality=yes
LimitNOFILE=1048576
Restart=always
RestartSec=3
TimeoutStartSec=90
TimeoutStopSec=30

[Install]
WantedBy=multi-user.target
EOF
	mv -f "$unit.new" "$unit"
	systemctl daemon-reload
	local enrolled=0 how=installed main=""
	[ -f "$STATE/cert.pem" ] && enrolled=1
	# the address of the panel this server is enrolled to (only that one value
	# of bundle.json, and only a plain https address): the panel enrolls a
	# server anew that still names an address the panel has left
	if [ "$enrolled" = 1 ] && [ -f "$STATE/bundle.json" ]; then
		main="$(agent_read "$STATE/bundle.json" 131072 | sed -n 's/.*"main_url":"\(https:\/\/[][A-Za-z0-9.:-]*\)".*/\1/p' 2>/dev/null | head -n 1)"
	fi
	if systemctl is-active -q iptvos-agent && [ -x "$BIN/iptv-agent" ] &&
		[ -n "$old_rw" ] && [ "$old_rw" != "ReadWritePaths=$rw" ]; then
		# storage in a new place: the service may write there only after a
		# restart (viewers reconnect once; a handover keeps the old sandbox)
		put_bin "$WORK/new/iptv-agent" iptv-agent
		local new_worker=0
		if [ -x "$WORK/new/iptv-worker" ] && ! same_file "$WORK/new/iptv-worker" "$BIN/iptv-worker"; then
			put_bin "$WORK/new/iptv-worker" iptv-worker
			new_worker=1
		fi
		systemctl restart iptvos-agent
		# the source workers outlive a restart
		if [ "$new_worker" = 1 ]; then new_workers; fi
		how=updated
	elif systemctl is-active -q iptvos-agent && [ -x "$BIN/iptv-agent" ]; then
		update_programs "$vod_changed"
		how="$HOW"
	else
		put_bin "$WORK/new/iptv-agent" iptv-agent
		if [ -x "$WORK/new/iptv-worker" ]; then put_bin "$WORK/new/iptv-worker" iptv-worker; fi
	fi
	install_support
	rm -rf "$WORK/new"
	echo "$how enrolled=$enrolled${main:+ main=$main}"
}

enroll() {
	local out
	# the code on the agent's standard input (printf is a builtin): not on its command line
	if ! out="$(printf '%s\n' "$2" | runuser -u iptvos -- "$BIN/iptv-agent" enroll -url "$1" -code - -state "$STATE" 2>&1)"; then
		printf '%s\n' "$out" | tail -3 >&2
		exit 30
	fi
	echo enrolled
}

start() {
	systemctl enable -q iptvos-agent
	if [ "$1" = 1 ]; then systemctl restart iptvos-agent; else systemctl start iptvos-agent || true; fi
	local _
	for _ in $(seq 1 30); do
		if systemctl is-active -q iptvos-agent; then break; fi
		sleep 1
	done
	if ! systemctl is-active -q iptvos-agent; then
		journalctl -u iptvos-agent -n 5 --no-pager -o cat >&2 2>/dev/null || true
		exit 40
	fi
	# viewers and the certificate's HTTP check: 80 and 443 (only when ufw is on)
	if command -v ufw >/dev/null && grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then
		ufw allow 80/tcp >/dev/null && ufw allow 443/tcp >/dev/null
	fi
	setup_updater
	echo running
}

# setup_updater: the panel can update this agent by itself from now on
# (#181): this script as root's updater, the release address of the last
# download, the agent's update directory and the path unit that watches it.
setup_updater() {
	[ -f "$WORK/release.conf" ] || return 0
	install -d -m 755 "$APP/lib"
	if [ "$(readlink -f "$0")" != "$UPD_SCRIPT" ]; then
		install -m 0700 "$0" "$UPD_SCRIPT.new" && mv -f "$UPD_SCRIPT.new" "$UPD_SCRIPT"
	fi
	install -m 0644 "$WORK/release.conf" "$UPD_CONF"
	if [ -L "$UPD" ]; then unlink "$UPD"; fi
	[ ! -L "$UPD" ] || fail 20 "invalid update directory"
 runuser -u iptvos -- mkdir -p -m 750 "$UPD"
	cat >/etc/systemd/system/iptvos-agent-update.path <<EOF
[Unit]
Description=IPTV OS stream agent: updates the panel asks for

[Path]
PathExists=$UPD/request
Unit=iptvos-agent-update.service

[Install]
WantedBy=multi-user.target
EOF
	cat >/etc/systemd/system/iptvos-agent-update.service <<EOF
[Unit]
Description=IPTV OS stream agent: update to the version the panel asked for

[Service]
Type=oneshot
ExecStart=/bin/bash $UPD_SCRIPT auto-update
TimeoutStartSec=30min
EOF
	systemctl daemon-reload
	systemctl enable -q iptvos-agent-update.path
	systemctl restart iptvos-agent-update.path
	write_cli # the operator's iptvos command (#186)
}

# upd_result STATE VERSION [CODE MESSAGE…]: the updater's result for the
# agent's report, written as the agent's user (root never writes into a
# directory that user owns).
upd_result() {
	printf '%s\n' "$*" | runuser -u iptvos -- tee "$UPD/.result.new" >/dev/null &&
		runuser -u iptvos -- mv -f "$UPD/.result.new" "$UPD/result"
}

# Compare numeric versions first. Stable follows all its prereleases.
older_core() {
 local a="$1" b="$2" x y
 [ "$a" != "$b" ] || return 1
 x="$(printf %s "$a" | cut -d- -f1)"
 y="$(printf %s "$b" | cut -d- -f1)"
 if [ "$x" = "$y" ]; then
  [ "$a" != "$x" ] || return 1
  [ "$b" != "$y" ] || return 0
  x="$a"; y="$b"
 fi
 [ "$(printf '%s\n%s\n' "$x" "$y" | LC_ALL=C sort -V | head -n 1)" = "$x" ]
}

# auto_update: the version the agent asked for (Main's), installed by
# handover; nothing that would make viewers reconnect. The release comes
# from the panel the agent is enrolled to, with its link certificate.
auto_update() {
	local req version cur main out rc=0 last
	exec 9>/run/iptvos-agent-update.lock
	flock -n 9 || exit 0
	if [ ! -d "$UPD" ] || [ -L "$UPD" ]; then exit 0; fi
	req="$(agent_read "$UPD/request" 64 2>/dev/null || true)"
	runuser -u iptvos -- unlink "$UPD/request" 2>/dev/null || true
	version="$(printf '%s\n' "$req" | head -n 1 | tr -d '[:space:]')"
	if ! [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
		upd_result failed - 22 "invalid version"
		return 0
	fi
	main="$(agent_read "$STATE/bundle.json" 131072 | sed -n 's/.*"main_url":"\(https:\/\/[][A-Za-z0-9.:-]*\)".*/\1/p' 2>/dev/null | head -n 1)"
	if [ -z "$main" ] || [ ! -f "$STATE/cert.pem" ]; then
		upd_result failed "$version" 20 "not enrolled to a panel: update the agent once on Servers"
		return 0
	fi
	cur="$("$BIN/iptv-agent" version 2>/dev/null || true)"
	if [ "$cur" = "$version" ]; then
		upd_result "done" "$version" current
		return 0
	fi
	if [ -n "$cur" ] && older_core "$version" "$cur"; then
		upd_result failed "$version" 22 "older than the installed agent ($cur)"
		return 0
	fi
	upd_result running "$version"
	# a subshell that stops at the first error (not in an && or || list,
	# where bash would ignore set -e)
	install -d -m 700 "$WORK"
	set +e
	(
		set -e
		IDENTITY=1 download "$main" "$version" >/dev/null
		AUTO=1 install_agent
	) >"$WORK/auto-update.out" 2>&1
	rc=$?
	set -e
	out="$(cat "$WORK/auto-update.out")"
	last="$(printf '%s\n' "$out" | grep -v '^[[:space:]]*$' | tail -n 1 | cut -c1-300)"
	if [ "$rc" = 0 ]; then
		upd_result "done" "$version" "${last%% *}"
	else
		upd_result failed "$version" "$rc" "${last:-exit $rc}"
	fi
}

# ---- the operator's command on a load balancer (#186) ------------------------
# setup_updater writes /usr/local/bin/iptvos, which runs `lbinstall.sh cli …`
# from $UPD_SCRIPT: the same command name as on the panel's server, for what
# a load balancer has (its agent, its link to Main, its updater). It changes
# nothing the panel decides: channels, viewers and certificates come from
# Main; the agent is asked through its own status listener and admin socket.
CLI_BIN=/usr/local/bin/iptvos
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then C_B=$'\033[1;34m' C_Y=$'\033[1;33m' C_R=$'\033[1;31m' C_G=$'\033[1;32m' C_0=$'\033[0m'; else C_B='' C_Y='' C_R='' C_G='' C_0=''; fi
say() { printf '%s==>%s %s\n' "$C_B" "$C_0" "$*"; }
warn() { printf '%s!!%s %s\n' "$C_Y" "$C_0" "$*" >&2; }
die() { printf '%sxx%s %s\n' "$C_R" "$C_0" "$*" >&2; exit 1; }
root_only() { [ "$(id -u)" -eq 0 ] || die "run as root (sudo iptvos $*)"; }

write_cli() {
	cat >"$CLI_BIN.new" <<EOF
#!/bin/sh
# IPTV OS load balancer: the operator's command (written by the panel's installer, lbinstall.sh; iptvos help)
exec /bin/bash $UPD_SCRIPT cli "\$@"
EOF
	chmod 755 "$CLI_BIN.new" && mv -f "$CLI_BIN.new" "$CLI_BIN"
}

agent_status() { "$BIN/iptv-agent" status -config "$CONF" "$@"; }

# pem_end FILE: the certificate's end as YYYY-MM-DD and days left ("" when none)
pem_end() {
	local end
	[ -f "$1" ] || return 0
	end="$(agent_read "$1" 262144 | openssl x509 -noout -enddate 2>/dev/null | cut -d= -f2)"
	[ -n "$end" ] || return 0
	printf '%s %s\n' "$(date -d "$end" +%F)" "$((($(date -d "$end" +%s) - $(date +%s)) / 86400))"
}

lb_usage() {
	cat <<EOF
${C_B}iptvos${C_0} – IPTV OS load balancer (agent $("$BIN/iptv-agent" version 2>/dev/null || echo '?'))

  iptvos status                 the agent, its link to Main, versions, viewers, channels, certificates, ports
  iptvos check                  every check with the next step for each problem (also: iptvos doctor)
  iptvos logs [-f]              the agent's log (-f: follow)
  iptvos restart [--hard]       restart the agent by handover (viewers stay); --hard: a real restart (they reconnect)
  iptvos update                 update the agent to the panel's version (signed release, by handover)
  iptvos drain on|off           take no new viewers (they go to the other servers) / take them again
  iptvos cert status|renew      the play and link certificates (they come from the panel)
  iptvos enroll <code> [--url https://main:8444]   connect to the panel again with a code from Servers
  iptvos main-address <address> the panel (Main) moved to another server: connect there (its link CA is checked;
                                --show prints the address in use)
  iptvos firewall status        ufw and the ports viewers (80, 443) and own encoders use
  iptvos firewall encoders on|off   let own encoders in (SRT 8890/udp, RTMP 1935/tcp), or not
  iptvos ports                  what listens on this server
  iptvos test <channel>         a channel's state here (c12 or 12) and whether the play ports answer
  iptvos support-bundle         logs and settings without secrets in one file to send
  iptvos uninstall [--purge]    remove the agent (--purge: its data too)
  iptvos version

Colours only on a terminal (NO_COLOR=1: none). --json: iptvos status --json.
EOF
}

lb_status() {
	if [ "${1:-}" = --json ]; then agent_status -json; return; fi
	local st e
	st="$(systemctl is-active iptvos-agent 2>/dev/null || true)"
	echo "IPTV OS load balancer · $(hostname)"
	if [ "$st" = active ]; then printf '  %-18s %s\n' "Service:" "${C_G}running${C_0}"; else printf '  %-18s %s\n' "Service:" "${C_R}${st:-not installed}${C_0} (sudo iptvos logs)"; fi
	agent_status 2>/dev/null || echo "  the agent does not answer on its status port"
	e="$(pem_end "$STATE/play/play.pem")"
	if [ -n "$e" ]; then printf '  %-18s valid until %s (%s days)\n' "Play certificate:" "${e% *}" "${e#* }"; else printf '  %-18s none (the panel sends it)\n' "Play certificate:"; fi
	printf '  %-18s %s\n' "Ports:" "$(lb_listen 80) $(lb_listen 443)"
	if systemctl is-enabled -q iptvos-agent-update.path 2>/dev/null; then printf '  %-18s %s\n' "Updater:" "on (follows the panel)"; else printf '  %-18s %s\n' "Updater:" "${C_Y}not set up${C_0} (Servers › Update agent in the panel, once)"; fi
}

lb_listen() { if [ -n "$(ss -Hltn "sport = :$1" 2>/dev/null)" ]; then printf '%s' "$1 ${C_G}listening${C_0}"; else printf '%s' "$1 ${C_R}closed${C_0}"; fi; }

# lb_allows PORT/PROTO: ufw lets it in (as ufw_allows of the panel's command)
lb_allows() {
	# ufw's own list, where an application's name stands with its ports: the
	# first rule for the port that holds for every address decides, else the default
	awk -v want="${1%/*}" -v proto="${1#*/}" '
	  /^Default: allow \(incoming\)/ { open = 1 }
	  !/^Default:/ && match($0, / (ALLOW|LIMIT|DENY|REJECT)( IN)? +Anywhere/) {
	    to = substr($0, 1, RSTART - 1); in_rule = substr($0, RSTART + 1, RLENGTH - 1)
	    gsub(/ \([^)]*\)| on [^ ]+/, "", to); n = split(to, w, " "); to = w[n]
	    if (split(to, pp, "/") == 2 && pp[2] != proto) next
	    n = split(pp[1], ports, ","); hit = pp[1] == "Anywhere"
	    for (i = 1; i <= n; i++) if (ports[i] == want || split(ports[i], r, ":") == 2 && r[1] + 0 <= want + 0 && want + 0 <= r[2] + 0) hit = 1
	    if (hit) { open = in_rule ~ /^(ALLOW|LIMIT)/; exit }
	  }
	  END { exit !open }' <<< "$(ufw status verbose 2>/dev/null)"
}

lb_doctor() {
	local bad=0 v pct e link
	ok() { printf '  %sok  %s %s\n' "$C_G" "$C_0" "$*"; }
	wn() { printf '  %swarn%s %s\n' "$C_Y" "$C_0" "$*"; }
	fl() { printf '  %sFAIL%s %s\n' "$C_R" "$C_0" "$*"; bad=1; }
	if systemctl is-active -q iptvos-agent; then ok "the agent runs"; else fl "the agent does not run – next step: sudo iptvos restart --hard; why: sudo iptvos logs"; fi
	link="$(agent_status -field link.state 2>/dev/null || true)"
	case "$link" in
	connected) ok "connected to the panel" ;;
	"") fl "the agent does not answer on its status port – next step: sudo iptvos logs" ;;
	cancelled) fl "the panel cancelled this server – next step: add it again in the panel, then sudo iptvos enroll <code>" ;;
	*) fl "not connected to the panel ($link) – next step: this server must reach the panel's port 8444; sudo iptvos logs" ;;
	esac
	v="$(agent_status -field version 2>/dev/null || true)"
	e="$(agent_status -field link.main_version 2>/dev/null || true)"
	if [ -n "$e" ] && [ -n "$v" ] && [ "$v" != "$e" ]; then wn "agent $v, the panel $e – next step: sudo iptvos update"; elif [ -n "$v" ]; then ok "agent $v"; fi
	[ "$(agent_status -field draining 2>/dev/null)" = true ] && wn "draining: no new viewers – sudo iptvos drain off"
	e="$(pem_end "$STATE/play/play.pem")"
	if [ -z "$e" ]; then wn "no play certificate yet (the panel sends it; viewers use plain HTTP on 80)"
	elif [ "${e#* }" -lt 3 ]; then fl "play certificate ends ${e% *} – next step: sudo iptvos cert renew"
	elif [ "${e#* }" -lt 10 ]; then wn "play certificate ends ${e% *} (${e#* } days)"
	else ok "play certificate valid until ${e% *}"; fi
	for v in 80 443; do
		if [ -n "$(ss -Hltn "sport = :$v" 2>/dev/null)" ]; then ok "port $v listening"; else fl "port $v closed – next step: sudo iptvos logs"; fi
	done
	if command -v ufw >/dev/null && grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then
		for v in 80 443; do
			if lb_allows "$v/tcp"; then ok "firewall lets in $v"; else fl "firewall blocks $v – next step: sudo ufw allow $v/tcp"; fi
		done
	fi
	pct="$(df -P "$STATE" 2>/dev/null | awk 'NR==2 {gsub("%","",$5); print $5}')"
	if [ "${pct:-0}" -ge 95 ]; then fl "disk ${pct}% full"; elif [ "${pct:-0}" -ge 85 ]; then wn "disk ${pct}% full"; else ok "disk ${pct}% full"; fi
	if [ "$(timedatectl show -p NTPSynchronized --value 2>/dev/null)" = yes ]; then ok "clock synchronised"; else wn "the clock is not synchronised (viewer tokens need it) – sudo timedatectl set-ntp true"; fi
	if systemctl is-enabled -q iptvos-agent-update.path 2>/dev/null; then ok "updater on"; else wn "no updater: Servers › Update agent in the panel sets it up"; fi
	if [ "$bad" = 0 ]; then say "No problem found."; else return 1; fi
}

lb_restart() {
	root_only restart
	if [ "${1:-}" = --hard ]; then
		systemctl restart iptvos-agent
		say "The agent restarted (its viewers reconnect)."
		return 0
	fi
	[ -z "${1:-}" ] || die "usage: iptvos restart [--hard]"
	if runuser -u iptvos -- "$BIN/iptv-agent" upgrade -config "$CONF" >/dev/null 2>&1; then
		say "The agent restarted by handover (viewers stay connected)."
	else
		die "the handover did not work – the old agent goes on; a real restart: sudo iptvos restart --hard"
	fi
}

# lb_update: the panel's version (from the agent's link) through the updater
# the installer set up (auto-update), as when Main asks; waits for its result.
lb_update() {
	root_only update
	local want have res i
	want="$(agent_status -field link.main_version 2>/dev/null || true)"
	have="$("$BIN/iptv-agent" version 2>/dev/null || true)"
	[ -n "$want" ] || die "the panel has not told its version (not connected, or a panel before this release) – update from the panel: Servers › Update agent"
	if [ "$want" = "$have" ]; then say "The agent is on the panel's version ($have)."; return 0; fi
	if [ ! -f "$UPD_CONF" ] || ! systemctl is-enabled -q iptvos-agent-update.path 2>/dev/null; then
		die "no updater on this server – Servers › Update agent in the panel (over SSH) sets it up once"
	fi
	say "Updating the agent $have → $want (signed release, by handover: viewers stay)"
	runuser -u iptvos -- rm -f "$UPD/result" 2>/dev/null || true
	printf '%s\n' "$want" | runuser -u iptvos -- tee "$UPD/.request.new" >/dev/null && runuser -u iptvos -- mv -f "$UPD/.request.new" "$UPD/request"
	for i in $(seq 1 360); do
		res="$(agent_read "$UPD/result" 4096 2>/dev/null || true)"
		case "$res" in
		done*) say "Updated: $("$BIN/iptv-agent" version 2>/dev/null)"; return 0 ;;
		failed*) die "the update failed: ${res#failed }" ;;
		esac
		[ $((i % 15)) -ne 0 ] || echo "   … ${res:-waiting for the updater}"
		sleep 5
	done
	die "no result after 30 minutes – sudo journalctl -u iptvos-agent-update -n 50"
}

lb_drain() {
	root_only drain
	case "${1:-}" in
	on)
		runuser -u iptvos -- "$BIN/iptv-agent" drain -config "$CONF" -wait 1s >/dev/null 2>&1 || die "the agent did not answer (sudo iptvos logs)"
		say "Draining: no new viewers here (the panel sends them to the other servers); those watching stay. Back: sudo iptvos drain off" ;;
	off)
		runuser -u iptvos -- "$BIN/iptv-agent" drain -config "$CONF" -off >/dev/null 2>&1 || die "the agent did not answer (sudo iptvos logs)"
		say "Not draining: this server takes new viewers again." ;;
	*) die "usage: iptvos drain on|off" ;;
	esac
}

lb_cert() {
	local e
	case "${1:-status}" in
	status)
		e="$(pem_end "$STATE/play/play.pem")"
		if [ -n "$e" ]; then
			printf '  %-18s %s · valid until %s (%s days)\n' "Play certificate:" "$(agent_read "$STATE/play/play.pem" 262144 | openssl x509 -noout -ext subjectAltName 2>/dev/null | tail -n +2 | tr -d ' ' | sed 's/DNS://g; s/IPAddress://g')" "${e% *}" "${e#* }"
		else
			printf '  %-18s none yet (the panel sends it: Settings › Streaming, or one for this server'"'"'s address)\n' "Play certificate:"
		fi
		e="$(pem_end "$STATE/cert.pem")"
		[ -z "$e" ] || printf '  %-18s valid until %s (%s days; the panel renews it)\n' "Link certificate:" "${e% *}" "${e#* }" ;;
	renew)
		say "The certificates of a load balancer come from the panel: on the panel's server run sudo iptvos cert renew (or Servers › this server › Certificate)." ;;
	*) die "usage: iptvos cert status|renew" ;;
	esac
}

lb_enroll() {
	root_only enroll
	local code="${1:-}" url="" main
	[ -n "$code" ] || die "usage: iptvos enroll <code> [--url https://<panel>:8444] (the code: Servers › this server › New code)"
	if [ "${2:-}" = --url ]; then url="${3:-}"; fi
	if [ -z "$url" ] && [ -f "$STATE/bundle.json" ]; then
		main="$(agent_read "$STATE/bundle.json" 131072 | sed -n 's/.*"main_url":"\(https:\/\/[][A-Za-z0-9.:-]*\)".*/\1/p' 2>/dev/null | head -n 1)"
		[ -z "$main" ] || url="$main"
	fi
	[ -n "$url" ] || die "no panel address known here – sudo iptvos enroll <code> --url https://<panel>:8444"
	url="${url%/}"
	case "$url" in */lb/v1/enroll) ;; *) url="$url/lb/v1/enroll" ;; esac
	enroll "$url" "$code" >/dev/null
	systemctl restart iptvos-agent
	say "Enrolled anew with the panel at ${url%/lb/v1/enroll}; the agent restarted. Check: sudo iptvos status"
}

# lb_main_address <host[:port]|https://host[:port]> | --show: Main moved to
# another server (#147) and could not tell this one (it was gone, or this
# agent is older than protocol 24). The new address must answer with a
# certificate of the link CA this server already trusts (iptv-agent
# main-address checks it): a panel of another CA is refused, nothing is
# enrolled again. The agent then restarts by handover (viewers stay).
lb_main_address() {
	root_only main-address
	local a="${1:-}" out
	case "$a" in
	--show | "")
		[ -n "$a" ] || die "usage: iptvos main-address <new Main's IP or name>[:port] | --show"
		runuser -u iptvos -- "$BIN/iptv-agent" main-address -state "$STATE" -show
		return ;;
	esac
	[ $# -eq 1 ] || die "usage: iptvos main-address <new Main's IP or name>[:port] | --show"
	if ! out="$(runuser -u iptvos -- "$BIN/iptv-agent" main-address -state "$STATE" -url "$a" 2>&1)"; then
		printf '%s\n' "$out" >&2
		die "the address was not taken – nothing changed (is the new Main installed from this panel's backup and its port 8444 reachable from here?)"
	fi
	say "$out"
	if runuser -u iptvos -- "$BIN/iptv-agent" upgrade -config "$CONF" >/dev/null 2>&1; then
		say "The agent restarted by handover and connects to the new Main (viewers stay). Check: sudo iptvos status"
	else
		systemctl restart iptvos-agent
		say "The agent restarted and connects to the new Main (its viewers reconnect). Check: sudo iptvos status"
	fi
}

# lb_firewall encoders on|off: the ports own encoders send to, let in or
# closed again. Only ever on this request: no install and no update of the
# agent opens them, and none brings back a rule that was removed.
lb_firewall_encoders() {
	root_only firewall
	case "${1:-}" in on | off) ;; *) die "usage: iptvos firewall encoders on|off" ;; esac
	if ! command -v ufw >/dev/null; then warn "ufw is not installed: nothing to change here. A firewall of your hosting provider is opened there (8890/udp for SRT, 1935/tcp for RTMP)."; return 0; fi
	if ! grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then warn "ufw is off: every listening port is reachable, nothing to change"; return 0; fi
	if [ "$1" = on ]; then
		if ! ufw allow 8890/udp >/dev/null || ! ufw allow 1935/tcp >/dev/null; then die "ufw refused the rules"; fi
		say "Own encoders are let in: 8890/udp (SRT) and 1935/tcp (RTMP)"
	else
		ufw delete allow 8890/udp >/dev/null 2>&1 || true
		ufw delete allow 1935/tcp >/dev/null 2>&1 || true
		say "Own encoders are no longer let in (8890/udp, 1935/tcp)"
	fi
}

lb_firewall() {
	local p
	if [ "${1:-status}" = encoders ]; then lb_firewall_encoders "${2:-}"; return; fi
	if ! command -v ufw >/dev/null; then warn "ufw is not installed: the ports are open as far as the provider's firewall allows"; return 0; fi
	if ! grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then warn "ufw is off: every listening port is reachable"; return 0; fi
	say "ufw is on"
	for p in 80 443; do
		if lb_allows "$p/tcp"; then printf '  %-8s %syes%s  viewers (%s)\n' "$p/tcp" "$C_G" "$C_0" "$([ "$p" = 80 ] && echo 'HTTP, certificate checks' || echo HTTPS)"
		else printf '  %-8s %sNO%s   viewers – sudo ufw allow %s/tcp\n' "$p/tcp" "$C_R" "$C_0" "$p"; fi
	done
	for p in 8890/udp 1935/tcp; do
		if lb_allows "$p"; then printf '  %-8s %syes%s  own encoders (%s)\n' "$p" "$C_G" "$C_0" "$([ "$p" = 8890/udp ] && echo SRT || echo RTMP)"
		else printf '  %-8s no   own encoders (%s) – to let them in: sudo iptvos firewall encoders on\n' "$p" "$([ "$p" = 8890/udp ] && echo SRT || echo RTMP)"; fi
	done
	ufw status verbose 2>/dev/null | sed 's/^/  /'
}

lb_ports() { ss -Hlntup 2>/dev/null | awk '{printf "  %-5s %-28s %s\n", $1, $5, $7}'; }

lb_test() {
	local ch="${1:-}" p rc=0 url
	[ -n "$ch" ] || die "usage: iptvos test <channel> (its number, as in the panel: c12 or 12)"
	agent_status -channel "$ch" || rc=$?
	for p in 80 443; do
		url="http://127.0.0.1/healthz"
		[ "$p" = 80 ] || url="https://127.0.0.1/healthz"
		if curl -sk -o /dev/null -m 5 "$url"; then
			echo "  port $p: answers"
		else
			echo "  port $p: ${C_R}does not answer${C_0}"
			rc=1
		fi
	done
	echo "  (playing needs the panel's token: test a line's link in the panel, Lines › the line › Play.)"
	return "$rc"
}

lb_bundle() {
	root_only support-bundle
	local dir out s
	dir="$(mktemp -d)"
	out="/root/iptvos-lb-support-$(date -u +%Y%m%d-%H%M%S).tar.gz"
	say "Collecting (no keys or tokens; the log names viewers' IP addresses – send it only to someone you trust)"
	{
		# shellcheck disable=SC1091 # the system's own file
		echo "agent $("$BIN/iptv-agent" version 2>/dev/null) · $(uname -srm) · $(. /etc/os-release && echo "$PRETTY_NAME")"
		date -u; uptime; echo; df -h; echo; free -m
	} >"$dir/system.txt" 2>&1
	lb_status >"$dir/status.txt" 2>&1 || true
	lb_doctor >"$dir/check.txt" 2>&1 || true
	lb_ports >"$dir/ports.txt" 2>&1 || true
	lb_firewall >"$dir/firewall.txt" 2>&1 || true
	lb_redact <"$CONF" >"$dir/agent.json" 2>/dev/null || true
	cp "$UPD_CONF" "$dir/lbupdate.conf" 2>/dev/null || true
	agent_read "$UPD/result" 4096 >"$dir/update-result.txt" 2>/dev/null || true
	for s in iptvos-agent iptvos-agent-update; do
		journalctl -u "$s" -n 2000 --no-pager -o short-iso 2>/dev/null | lb_redact >"$dir/log-$s.txt" || true
	done
	tar -C "$dir" -czf "$out" . && chmod 600 "$out"
	rm -rf "$dir"
	say "Support bundle: $out"
}

lb_redact() {
	sed -E \
		-e 's/("[A-Za-z_]*(secret|token|password|pass|key)[A-Za-z_]*" *: *")[^"]*"/\1[removed]"/gI' \
		-e 's/([?&](t|s|token|username|password|pass|passphrase|key)=)[^&[:space:]"]*/\1[removed]/g' \
		-e 's#(://)[^/@[:space:]"]*@#\1[removed]@#g' \
		-e 's#(://[^/[:space:]"]+)/[^/[:space:]"]+/[^/[:space:]"]+/([0-9]+(\.[A-Za-z0-9]+)?([^A-Za-z0-9/]|$))#\1/[user]/[pass]/\2#g' \
		-e 's#/(live|movie|series|timeshift)/[^/[:space:]]+/[^/[:space:]]+/#/\1/[user]/[pass]/#g'
}

lb_uninstall() {
	root_only uninstall
	local purge=0 yes=0 a
	for a in "$@"; do
		case "$a" in --purge) purge=1 ;; --yes) yes=1 ;; *) die "usage: iptvos uninstall [--purge] [--yes]" ;; esac
	done
	if [ "$yes" = 0 ]; then
		[ -t 0 ] || die "not on a terminal: sudo iptvos uninstall --yes [--purge]"
		printf 'Remove the IPTV OS agent from this server%s? Its viewers end. Remove it in the panel too (Servers › Remove). [y/N] ' "$([ "$purge" = 1 ] && echo ' with its data')"
		read -r a
		case "$a" in y | Y | yes) ;; *) die "nothing removed" ;; esac
	fi
	systemctl disable -q --now iptvos-agent-update.path iptvos-agent 2>/dev/null || true
	rm -f /etc/systemd/system/iptvos-agent.service /etc/systemd/system/iptvos-agent-update.path /etc/systemd/system/iptvos-agent-update.service
	systemctl daemon-reload
	rm -rf "$APP" "$ETC" "$WORK" "$CLI_BIN"
	if [ "$purge" = 1 ]; then rm -rf /var/lib/iptvos; fi
	say "The agent is removed$([ "$purge" = 1 ] && echo ', its data too' || echo '; its data stays in /var/lib/iptvos (--purge removes it)'). The firewall rules for 80 and 443 stay."
}

cli() {
	local cmd="${1:-help}"
	[ $# -eq 0 ] || shift
	case "$cmd" in
	status) lb_status "$@" ;;
	check | doctor) lb_doctor ;;
	logs) root_only logs; journalctl -u iptvos-agent -n 200 --no-pager "$@" ;;
	restart) lb_restart "$@" ;;
	update) lb_update ;;
	drain) lb_drain "$@" ;;
	cert) lb_cert "$@" ;;
	enroll) lb_enroll "$@" ;;
	main-address) lb_main_address "$@" ;;
	firewall) lb_firewall "$@" ;;
	ports) lb_ports ;;
	test) lb_test "$@" ;;
	support-bundle) lb_bundle ;;
	uninstall) lb_uninstall "$@" ;;
	version) "$BIN/iptv-agent" version ;;
	help | -h | --help) lb_usage ;;
	*) lb_usage >&2; exit 2 ;;
	esac
}

# bootstrap MAIN VERSION: the install command (Servers › Install
# command, releaseserve.go): every phase of an install over SSH, here. The
# one-time code comes on standard input (its first line).
bootstrap() {
	local main="$1" version="$2" code="" out
	IFS= read -r code || true
	exec </dev/null
	[ -n "$code" ] || fail 2 "no enrollment code on standard input"
	echo "==> Checking the system"
	out="$(check)"
	echo "    ${out}"
	echo "==> Downloading IPTV OS $version from the panel"
	download "$main" "$version" >/dev/null
	echo "==> Installing the stream agent"
	install_agent >/dev/null
	echo "==> Enrolling with the panel"
	enroll "${main%/}/lb/v1/enroll" "$code" >/dev/null
	echo "==> Starting the agent"
	start 1 >/dev/null
	echo "==> Done: the server shows as connected on the panel's Servers page."
}

case "${1:-}" in
check) check ;;
download) download "$2" "$3" ;;
bootstrap) bootstrap "$2" "$3" ;;
install) install_agent ;;
enroll) enroll "$2" "$3" ;;
start) start "$2" ;;
auto-update) auto_update ;;
repair) repair_support ;;
cli) shift; cli "$@" ;;
*) fail 2 "unknown phase: ${1:-}" ;;
esac
