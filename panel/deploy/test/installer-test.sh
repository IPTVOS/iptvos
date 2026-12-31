#!/bin/sh
# Tests of the self-hosted installer (deploy/install-panel.sh) and the panel
# server's host command (deploy/panel/iptvos), without a server:
#
#   - shellcheck on both (a local shellcheck, else the koalaman/shellcheck-alpine image)
#   - the installer's embedded signing key is deploy/release-signing.pub
#   - in a Docker ubuntu:24.04 container: --dry-run passes the pre-flight and
#     prints the plan; Ubuntu 22.04, a non-root user and a missing --restore
#     file are refused; Ubuntu 26.04 is the recommended one
#   - the host command's version order (newer)
#   - the operator's iptvos commands (#186), cli-host.sh in a container without
#     a network: grouped help, the panel's commands with the ADMIN_TOKEN only
#     in iptv-core ctl's environment, the support bundle's redaction, the
#     load balancer's command (lbinstall.sh cli)
#   - the stream engine without editing a file (#172), engine-host.sh in a
#     container without a network: `iptvos engine on`, `iptvos check`,
#     `iptvos main-enroll` (the path unit's command) and the installer end to
#     end with stand-in services and a made-up package nobody signed (the real
#     installer refuses it; a copy without the signature check runs the steps)
#   - updates, update-host.sh in a container without a network: interrupted
#     ones, two at once, jobs from the panel, the room a dump leaves
#   - restoring a backup, restore-host.sh in a container without a network: one
#     that fails or is killed at any step leaves the panel of before or the
#     backup's, never a mix
#   - the agent's storage (#71, #104, #105): the host command's
#     agent_vod_setup/agent_vod_reload and lbinstall.sh's install phase with a
#     stub agent and systemctl, then with the real iptv-agent storage-setup
#     (built for Linux when Go is installed; IPTVOS_AGENT_BIN names one)
#
#   - the release token (--release-token-file): taken from a file, refused
#     when the file holds no token, never printed
#   - with IPTVOS_RELEASE_BASE (a release directory as scripts/release.sh
#     writes it, dist/<version>) and IPTVOS_RELEASE_PUB (its public key):
#     release-test.sh, the installers, the host command and the panel reading
#     those files, and refusing them changed
#
#   panel/deploy/test/installer-test.sh
#
# A real installation needs a fresh server with systemd (not done here).
# Needs Docker (images: ubuntu:24.04, and shellcheck-alpine without a local shellcheck).
set -eu
D="$(cd "$(dirname "$0")/.." && pwd)"
IMG="${IPTVOS_TEST_IMAGE:-ubuntu:24.04}"
fails=0
ok() { printf 'ok   %s\n' "$*"; }
bad() { printf 'FAIL %s\n' "$*"; fails=$((fails + 1)); }

echo "== shellcheck"
if command -v shellcheck >/dev/null; then
	if shellcheck "$D/install-panel.sh" "$D/panel/iptvos" "$D/test/engine-host.sh" "$D/test/cli-host.sh" "$D/test/update-host.sh" "$D/test/restore-host.sh" "$0"; then ok shellcheck; else bad shellcheck; fi
else
	if docker run --rm -v "$D:/d:ro" koalaman/shellcheck-alpine:v0.10.0 shellcheck /d/install-panel.sh /d/panel/iptvos /d/test/engine-host.sh /d/test/cli-host.sh /d/test/update-host.sh /d/test/restore-host.sh /d/test/installer-test.sh; then
		ok "shellcheck (docker)"
	else bad shellcheck; fi
fi

echo "== the embedded key"
embedded="$(awk '/^PUBKEY=/{p=1; sub(/^PUBKEY=./, "")} p{print} p&&/END PUBLIC KEY/{exit}' "$D/install-panel.sh" | sed "s/'\$//")"
if [ "$embedded" = "$(cat "$D/release-signing.pub")" ]; then ok "the installer's key is release-signing.pub"; else bad "the installer's key differs from release-signing.pub"; fi

echo "== in $IMG"
# run NAME EXPECTED_RC PATTERN [docker args…] -- [installer args…]
run() {
	name="$1" want="$2" pat="$3"; shift 3
	dargs=""
	while [ "$1" != -- ]; do dargs="$dargs $1"; shift; done
	shift
	set +e
	# shellcheck disable=SC2086 # docker options split on purpose
	out="$(docker run --rm -v "$D:/d:ro" $dargs "$IMG" bash /d/install-panel.sh "$@" 2>&1)"
	rc=$?
	set -e
	if [ "$rc" = "$want" ] && printf '%s\n' "$out" | grep -q -- "$pat"; then ok "$name"
	else bad "$name (exit $rc, wanted $want and \"$pat\")"; printf '%s\n' "$out" | sed 's/^/     /'; fi
}
allow="-eIPTVOS_TEST_ALLOW=systemd,ram,disk"
run "dry run on Ubuntu 24.04" 0 "Dry run: nothing is changed" "$allow" -- --dry-run
run "24.04 is supported, 26.04 recommended" 0 "Ubuntu 24.04 (supported; 26.04 is recommended)" "$allow" -- --dry-run
run "the plan names the signed channel" 0 "read the release channel stable at https://github.com/IPTVOS/iptvos/releases/download/channels/ (signed)" "$allow" -- --dry-run
run "the plan names the agent's storage" 0 "a VOD library, cache, Watch Folders and a recording directory on the disk with the most free space" "$allow" -- --dry-run
run "the plan with a domain and restore" 0 "restore the backup /d/install-panel.sh" "$allow" -- --dry-run --domain panel.example.com --restore /d/install-panel.sh
run "Ubuntu 26.04 is recommended" 0 "Ubuntu 26.04 (recommended)" "$allow" -e IPTVOS_OS_RELEASE=/d/test/os-release-26.04 -- --dry-run
run "Ubuntu 22.04 is refused" 1 "Ubuntu 26.04 (recommended) or 24.04 is required" "$allow" -e IPTVOS_OS_RELEASE=/d/test/os-release-22.04 -- --dry-run
run "Debian is refused" 1 "Ubuntu 26.04 or 24.04 is required (found debian" "$allow" -e IPTVOS_OS_RELEASE=/d/test/os-release-debian -- --dry-run
run "a missing backup is refused" 1 "cannot read the backup" "$allow" -- --dry-run --restore /nonexistent.iptvos-backup
run "a non-root user is refused" 1 "run as root" "$allow" --user 1000 -- --dry-run
run "no systemd is refused without the test switch" 1 "systemd is not running" -e IPTVOS_TEST_ALLOW=ram,disk -- --dry-run
run "the test switch does nothing without --dry-run" 1 "systemd is not running" "$allow" -- --version 2.0.0
run "a bad e-mail is refused" 1 "invalid e-mail: you@example.com," "$allow" -- --dry-run --domain panel.example.com --email you@example.com,
run "a bad channel is refused" 1 "stable, beta or dev" -- --channel nightly --dry-run
run "a bad version is refused" 1 "a version like" -- --version 2.0 --dry-run
# the release token while the repository is private: from a file, kept root-only, never printed
tokdir="$(mktemp -d)"
printf 'github_pat_%s\n' 0123456789abcdefghij0123456789abcdefghij > "$tokdir/token"
run "a release token file: kept root-only" 0 "keep the release token in /etc/iptvos/release-token (root only)" "$allow" -v "$tokdir:/tok:ro" -- --dry-run --release-token-file /tok/token
run "a file without a token is refused" 1 "does not hold one GitHub token" "$allow" -- --dry-run --release-token-file /d/release-signing.pub
if docker run --rm -v "$D:/d:ro" -v "$tokdir:/tok:ro" -e IPTVOS_TEST_ALLOW=systemd,ram,disk "$IMG" bash /d/install-panel.sh --dry-run --release-token-file /tok/token 2>&1 | grep -q 0123456789abcdefghij0123; then
	bad "the release token is printed"
else ok "the release token is not printed"; fi
rm -rf "$tokdir"
# the stream engine in the plan (#172), the steps, and what a failure says
run "the steps are numbered" 0 "\[1/7\] Checking the server" "$allow" -- --dry-run
run "the plan with --ip: the engine on, Main by itself" 0 "switch the stream engine on for 203.0.113.5 (control port 8444, mutual TLS) and enroll the agent of this server (Main) by itself" "$allow" -- --dry-run --ip 203.0.113.5
run "the plan with a domain: the engine on" 0 "switch the stream engine on for panel.example.com" "$allow" -- --dry-run --domain panel.example.com
run "automatic streaming" 0 "switch the stream engine on for" "$allow" -- --dry-run
run "the plan names the two checks" 0 "check the panel and the stream engine separately" "$allow" -- --dry-run
run "--ip with a port is refused" 1 "--ip: an IP address or a DNS name" "$allow" -- --dry-run --ip 203.0.113.5:8444
run "--ip with a URL is refused" 1 "--ip: an IP address or a DNS name" "$allow" -- --dry-run --ip http://203.0.113.5
run "--ip 127.0.0.1 is refused" 1 "is this server itself" "$allow" -- --dry-run --ip 127.0.0.1
run "--ip without a value is refused" 2 "--ip needs an address" "$allow" -- --dry-run --ip
run "a failed step names itself" 1 "Failed in step 1/7: Checking the server" "$allow" -e IPTVOS_OS_RELEASE=/d/test/os-release-22.04 -- --dry-run
run "a failed step names the next step" 1 "Next step: fix what is marked xx above" "$allow" -e IPTVOS_OS_RELEASE=/d/test/os-release-22.04 -- --dry-run

# a program on the panel's port (perl is in the image; the check reads /proc)
set +e
out="$(docker run --rm -v "$D:/d:ro" "$allow" "$IMG" bash -c '
	perl -MIO::Socket::INET -e "my \$s = IO::Socket::INET->new(LocalAddr => q(127.0.0.1:8080), Listen => 5, Proto => q(tcp)) or die; sleep 30" &
	sleep 1; bash /d/install-panel.sh --dry-run' 2>&1)"
rc=$?
set -e
if [ "$rc" = 1 ] && printf '%s\n' "$out" | grep -q "port 8080 is in use"; then ok "a port in use is refused"; else bad "a port in use (exit $rc)"; printf '%s\n' "$out" | sed 's/^/     /'; fi

echo "== version order (newer)"
set +e
out="$(docker run --rm -v "$D:/d:ro" "$IMG" bash -c '
	IPTVOS_LIB_ONLY=1 . /d/panel/iptvos
	t() { if newer "$1" "$2"; then r=yes; else r=no; fi; [ "$r" = "$3" ] || echo "newer $1 $2: $r, wanted $3"; }
	t 2.0.0 2.0.0-beta.2 yes; t 2.0.0-beta.2 2.0.0 no; t 2.0.0-beta.10 2.0.0-beta.9 yes
	t 2.0.1 2.0.0 yes; t 2.0.0 2.0.0 no; t 2.10.0 2.9.9 yes; t 2.0.0-rc.1 2.0.0-beta.3 yes
	t 2.0.1-dev.3 2.0.1-beta.2 yes; t 2.0.1-dev.4 2.0.1-dev.3 yes; t 2.0.1 2.0.1-dev.3 yes; t 2.0.1-dev.3 2.0.1 no
	valid_version 2.0.0-beta.1 || echo "2.0.0-beta.1 invalid"; ! valid_version 2.0 || echo "2.0 valid"
	echo done' 2>&1)"
set -e
if [ "$out" = "done" ]; then ok "newer and valid_version"; else bad "newer: $out"; fi

echo "== the operator's iptvos commands on Main and on a load balancer (#186)"
set +e
out="$(docker run --rm --network none -v "$D:/d:ro" -v "$D/../internal/streamlink/lbinstall.sh:/l/lbinstall.sh:ro" "$IMG" bash /d/test/cli-host.sh 2>&1)"
set -e
if [ "$(printf '%s\n' "$out" | tail -n 1)" = "done" ]; then ok "iptvos help, the panel's commands with the token kept out of sight, redaction, the load balancer's command"; else bad "cli-host.sh"; printf '%s\n' "$out" | sed 's/^/     /'; fi

echo "== the stream engine without editing a file, Main by itself, the installer's steps (#172)"
set +e
out="$(docker run --rm --network none -v "$D:/d:ro" "$IMG" bash /d/test/engine-host.sh 2>&1)"
set -e
if [ "$(printf '%s\n' "$out" | tail -n 1)" = "done" ]; then ok "engine on, check, main-enroll, the installer end to end"; else bad "engine-host.sh"; printf '%s\n' "$out" | sed 's/^/     /'; fi

echo "== updates on the panel's server: interrupted, two at once, jobs from the panel, a full disk"
# the host command of 2.0.3, whose updates hand over to the new release's (needs the tag)
v203="$(mktemp -d)"
git -C "$D" show v2.0.3:panel/deploy/panel/iptvos > "$v203/iptvos" 2>/dev/null || { rm -f "$v203/iptvos"; echo "     (no tag v2.0.3 here: the update from its own command is not tested)"; }
set +e
out="$(docker run --rm --network none -v "$D:/d:ro" -v "$v203:/v203:ro" "$IMG" bash /d/test/update-host.sh 2>&1)"
set -e
rm -rf "$v203"
if [ "$(printf '%s\n' "$out" | tail -n 1)" = "done" ]; then ok "updates"; else bad "update-host.sh"; printf '%s\n' "$out" | sed 's/^/     /'; fi

echo "== restoring a backup: failed or killed at any step"
set +e
out="$(docker run --rm --network none -v "$D:/d:ro" "$IMG" bash /d/test/restore-host.sh 2>&1)"
set -e
if [ "$(printf '%s\n' "$out" | tail -n 1)" = "done" ]; then ok "restore"; else bad "restore-host.sh"; printf '%s\n' "$out" | sed 's/^/     /'; fi

echo "== the agent's storage (iptv-agent storage-setup) in the host command and the LB install"
# stubs: systemctl logs its calls (the agent runs while /tmp/active exists),
# apt-get does nothing, the agent prints /tmp/vod-out for storage-setup and logs upgrades
# shellcheck disable=SC2016 # expanded in the container
stubs='
	mkdir -p /stub /etc/systemd/system /root/iptvos-lb/new
	printf "#!/bin/sh\necho \"\$*\" >> /tmp/systemctl.log\n[ \"\$1\" != is-active ] || [ -f /tmp/active ]\n" > /stub/systemctl
	printf "#!/bin/sh\nexit 0\n" > /stub/apt-get
	printf "#!/bin/sh\ncase \"\$1\" in storage-setup) cat /tmp/vod-out ;; upgrade) echo upgrade >> /tmp/agent.log ;; esac\n" > /stub/agent
	chmod 755 /stub/*; touch /tmp/agent.log; chmod 666 /tmp/agent.log
	export PATH=/stub:$PATH
	id iptvos >/dev/null 2>&1 || useradd --system iptvos'
set +e
out="$(docker run --rm -v "$D:/d:ro" "$IMG" bash -c "$stubs"'
	IPTVOS_LIB_ONLY=1 . /d/panel/iptvos
	CUR=/tmp/cur DATA=/tmp/data ETC=/tmp/etc BIN=/stub AGENT_CONF=/tmp/etc/agent.json VOD_MARK=/tmp/etc/agent-vod.new
	mkdir -p $CUR/bin $DATA/agent $ETC; cp /stub/agent $CUR/bin/iptv-agent; cp /stub/agent /stub/iptv-agent
	# a library on the state disk, the agent stopped: nothing to reload
	printf "changed\n/tmp/data/agent/vod/library\n/tmp/data/agent/vod/state\n" > /tmp/vod-out
	agent_vod_setup; [ "$AGENT_RW" = /tmp/data/agent ] || echo "rw: $AGENT_RW"; [ ! -f $VOD_MARK ] || echo "marked while stopped"
	# running: a handover takes it
	touch /tmp/active; agent_vod_setup; [ -f $VOD_MARK ] || echo "not marked"
	agent_vod_reload >/dev/null; grep -q upgrade /tmp/agent.log || echo "no handover"; ! grep -q restart /tmp/systemctl.log || echo "restarted"
	# on another disk: the service may write there, one restart
	printf "changed\n/mnt/big/iptvos-vod/library\n/mnt/big/iptvos-vod/state\n/tmp/data/agent/vod/cache\n" > /tmp/vod-out
	agent_vod_setup; [ "$AGENT_RW" = "/tmp/data/agent -/mnt/big/iptvos-vod/library -/mnt/big/iptvos-vod/state" ] || echo "rw: $AGENT_RW"
	agent_vod_reload >/dev/null; grep -q "restart iptvos-agent" /tmp/systemctl.log || echo "not restarted"; [ ! -f $VOD_MARK ] || echo "mark left"
	# kept as it is: no mark, no reload
	printf "same\n/tmp/data/agent/vod/library\n" > /tmp/vod-out; : > /tmp/systemctl.log
	agent_vod_setup; agent_vod_reload; [ ! -s /tmp/systemctl.log ] || grep -v is-active /tmp/systemctl.log || true
	# render rewrote the unit before agent-sync (an update): the mark keeps
	# what the running agent may write, so it restarts all the same
	: > /tmp/systemctl.log; AGENT_UNIT=/tmp/agent.service; printf "[Service]\nReadWritePaths=/tmp/data/agent\n" > $AGENT_UNIT
	printf "changed\n/tmp/data/agent/vod/library\n/mnt/big/iptvos-record\n" > /tmp/vod-out; agent_vod_setup
	printf "[Service]\nReadWritePaths=%s\n" "$AGENT_RW" > $AGENT_UNIT
	sed -i 1s/changed/same/ /tmp/vod-out; agent_vod_setup; agent_vod_reload >/dev/null
	grep -q "restart iptvos-agent" /tmp/systemctl.log || echo "render first: not restarted"
	# new settings, no new directory (derivatives on a disk it writes already): a handover
	: > /tmp/systemctl.log; : > /tmp/agent.log
	sed -i 1s/same/changed/ /tmp/vod-out; agent_vod_setup; agent_vod_reload >/dev/null
	grep -q upgrade /tmp/agent.log || echo "no handover for settings"; ! grep -q restart /tmp/systemctl.log || echo "restarted for settings"
	rm -f $AGENT_UNIT; AGENT_UNIT=/etc/systemd/system/iptvos-agent.service; rm /tmp/active
	# storage-setup failing: a warning, the unit as before
	printf "#!/bin/sh\necho broken config >&2; exit 1\n" > $CUR/bin/iptv-agent
	agent_vod_setup 2>/tmp/warn; grep -q "storage (VOD, recordings) was not set up: broken config" /tmp/warn || echo "no warning"; [ "$AGENT_RW" = /tmp/data/agent ] || echo "rw after a failure: $AGENT_RW"
	# failing with a unit that has another disk (a rollback to an older agent): the disk stays allowed
	AGENT_UNIT=/tmp/agent.service; printf "[Service]\nReadWritePaths=/tmp/data/agent -/mnt/big/iptvos-vod/library\n" > $AGENT_UNIT
	agent_vod_setup 2>/dev/null; [ "$AGENT_RW" = "/tmp/data/agent -/mnt/big/iptvos-vod/library" ] || echo "a disk taken away: $AGENT_RW"
	echo done' 2>&1)"
set -e
if [ "$out" = "done" ]; then ok "host command: agent_vod_setup and agent_vod_reload"; else bad "host command storage: $out"; fi

set +e
out="$(docker run --rm -v "$D/../internal/streamlink/lbinstall.sh:/l/lbinstall.sh:ro" "$IMG" bash -c "$stubs"'
	inst() { mkdir -p /root/iptvos-lb/new; cp /stub/agent /root/iptvos-lb/new/iptv-agent; bash /l/lbinstall.sh install; }
	unit=/etc/systemd/system/iptvos-agent.service
	# a fresh LB: the library on its state disk
	printf "changed\n/var/lib/iptvos/agent/vod/library\n/var/lib/iptvos/agent/vod/state\n" > /tmp/vod-out
	mkdir -p /root/iptvos-lb/new
	echo license-v1 >/root/iptvos-lb/new/LICENSE
	echo credit >/root/iptvos-lb/new/NOTICE
	[ "$(inst)" = "installed enrolled=0" ] || echo "fresh install"
	grep -qx license-v1 /opt/iptvos/LICENSE || echo "missing license"
	grep -qx credit /opt/iptvos/NOTICE || echo "missing notice"
	grep -qx "ReadWritePaths=/var/lib/iptvos/agent" $unit || grep ReadWritePaths $unit
	# Update agent, running, the same program, the config got its library now: a handover
	touch /tmp/active
	mkdir -p /root/iptvos-lb/new
	echo license-v2 >/root/iptvos-lb/new/LICENSE
	[ "$(inst)" = "updated enrolled=0" ] || echo "update with a new library"
	grep -qx license-v2 /opt/iptvos/LICENSE || echo "stale license"
	grep -qx credit /opt/iptvos/NOTICE || echo "lost notice"
	grep -q upgrade /tmp/agent.log || echo "no handover"
	# nothing new: current, no handover
	: > /tmp/agent.log; printf "same\n/var/lib/iptvos/agent/vod/library\n" > /tmp/vod-out
	[ "$(inst)" = "current enrolled=0" ] || echo "current"; [ ! -s /tmp/agent.log ] || echo "handed over for nothing"
	# an enrolled server says which address of the panel it is enrolled to (the
	# panel enrolls it anew when that is not its address of now); nothing else
	# of the identity is printed, and a value that is no plain https address is left out
	mkdir -p /var/lib/iptvos/agent; echo x > /var/lib/iptvos/agent/cert.pem
	printf "{\"lb\":7,\"token_key\":\"dG9rZW4ta2V5\",\"hmac_key\":\"aG1hYy1rZXk=\",\"main_url\":\"https://203.0.113.5:8444\"}\n" > /var/lib/iptvos/agent/bundle.json
	[ "$(inst)" = "current enrolled=1 main=https://203.0.113.5:8444" ] || echo "the enrolled address: $(inst)"
	printf "{\"lb\":7,\"main_url\":\"https://[2001:db8::5]:8444\"}\n" > /var/lib/iptvos/agent/bundle.json
	[ "$(inst)" = "current enrolled=1 main=https://[2001:db8::5]:8444" ] || echo "the enrolled IPv6 address: $(inst)"
	printf "{\"lb\":7,\"main_url\":\"https://x y;z\"}\n" > /var/lib/iptvos/agent/bundle.json
	[ "$(inst)" = "current enrolled=1" ] || echo "a bad address is printed: $(inst)"
	rm -f /var/lib/iptvos/agent/bundle.json
	[ "$(inst)" = "current enrolled=1" ] || echo "no bundle: $(inst)"
	rm -f /var/lib/iptvos/agent/cert.pem; : > /tmp/agent.log
	# a library on another disk: in ReadWritePaths, one restart
	printf "changed\n/mnt/big/iptvos-vod/library\n/mnt/big/iptvos-vod/state\n" > /tmp/vod-out
	[ "$(inst)" = "updated enrolled=0" ] || echo "update to another disk"
	grep -qx "ReadWritePaths=/var/lib/iptvos/agent -/mnt/big/iptvos-vod/library -/mnt/big/iptvos-vod/state" $unit || grep ReadWritePaths $unit
	grep -q "restart iptvos-agent" /tmp/systemctl.log || echo "not restarted"
	# storage-setup failing: the install goes on and says why
	printf "#!/bin/sh\n[ \"\$1\" = storage-setup ] && { echo broken config >&2; exit 1; }\nexit 0\n" > /stub/agent
	: > /tmp/systemctl.log
	out="$(inst 2>&1)"; printf "%s\n" "$out" | grep -q "the storage (VOD, recordings) was not set up: broken config" || echo "no word: $out"
	grep -qx "ReadWritePaths=/var/lib/iptvos/agent -/mnt/big/iptvos-vod/library -/mnt/big/iptvos-vod/state" $unit || echo "a disk taken away: $(grep ReadWritePaths $unit)"
	! grep -q "restart iptvos-agent" /tmp/systemctl.log || echo "restarted for nothing"
	echo done' 2>&1)"
set -e
if [ "$out" = "done" ]; then ok "lbinstall.sh install: the storage, handover or restart"; else bad "lbinstall.sh storage: $out"; fi

echo "== the real storage-setup: a fresh Main, agent-sync on an install of #71, an LB install"
AGENT_BIN="${IPTVOS_AGENT_BIN:-}"
if [ -z "$AGENT_BIN" ] && command -v go >/dev/null; then
	case "$(docker run --rm "$IMG" uname -m)" in aarch64 | arm64) goarch=arm64 ;; *) goarch=amd64 ;; esac
	AGENT_BIN="$(mktemp -d)/iptv-agent"
	(cd "$D/../.." && CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" go build -o "$AGENT_BIN" ./cmd/iptv-agent) || AGENT_BIN=""
fi
if [ -z "$AGENT_BIN" ]; then
	echo "skip (no Go to build the agent; IPTVOS_AGENT_BIN names one)"
else
	set +e
	# a container has one overlay root file system: the storage goes under the state directory
	out="$(docker run --rm -v "$D:/d:ro" -v "$D/../internal/streamlink/lbinstall.sh:/l/lbinstall.sh:ro" -v "$AGENT_BIN:/a/iptv-agent:ro" "$IMG" bash -c "$stubs"'
		IPTVOS_LIB_ONLY=1 . /d/panel/iptvos
		CUR=/tmp/cur DATA=/tmp/data ETC=/tmp/etc BIN=/stub AGENT_CONF=/tmp/etc/agent.json VOD_MARK=/tmp/etc/agent-vod.new
		mkdir -p $CUR/bin $ETC; install -d -o iptvos -g iptvos $DATA/agent; cp /a/iptv-agent $CUR/bin/iptv-agent; cp /stub/agent /stub/iptv-agent
		# a fresh Main (render): the config as render writes it
		echo "{\"listen\": \"127.0.0.1:8090\", \"channels\": [], \"workers\": {\"runtime_dir\": \"/run/iptvos-agent/workers\"}}" > $AGENT_CONF
		agent_vod_setup; [ "$AGENT_RW" = /tmp/data/agent ] || echo "rw: $AGENT_RW"
		for d in vod/library vod/state vod/watch/movies vod/watch/series record; do
			[ "$(stat -c %U:%a $DATA/agent/$d)" = iptvos:750 ] || echo "$d: $(stat -c %U:%a $DATA/agent/$d)"
		done
		[ "$(stat -c %U $DATA/agent/vod/watch)" = root ] || echo "watch/ not root'"'"'s"
		grep -q "\"record\": {\"dir\":\"/tmp/data/agent/record\"}" $AGENT_CONF || echo "no record.dir: $(cat $AGENT_CONF)"
		grep -q "\"derivatives\":{\"hls\":true,\"trickplay\":false,\"poster\":true,\"subtitles\":true}" $AGENT_CONF || echo "derivatives: $(cat $AGENT_CONF)"
		grep -q "\"watch_folders\":\[{\"path\":\"/tmp/data/agent/vod/watch/movies\",\"kind\":\"movie\"}" $AGENT_CONF || echo "watch folders: $(cat $AGENT_CONF)"
		cp $AGENT_CONF /tmp/first.json; agent_vod_setup; cmp -s $AGENT_CONF /tmp/first.json || echo "second run changed it"
		# agent-sync on an install of #71 (running, library and a movie in it, Main enrolled)
		rm -rf $DATA/agent/*; install -d -o iptvos -g iptvos $DATA/agent/vod/library/ab $DATA/agent/vod/state
		echo movie > $DATA/agent/vod/library/ab/vod.mp4
		old="{\"vod\": {\"library\":\"/tmp/data/agent/vod/library\",\"state_dir\":\"/tmp/data/agent/vod/state\"}, \"listen\": \"127.0.0.1:8090\", \"channels\": [], \"workers\": {\"runtime_dir\": \"/run/iptvos-agent/workers\"}, \"main\": {\"state_dir\": \"/tmp/data/agent\", \"play_listen\": \":8444\", \"http_listen\": \"127.0.0.1:8446\", \"proxy_listen\": \"127.0.0.1:8447\"}}"
		echo "$old" > $AGENT_CONF; touch /tmp/active; : > /tmp/agent.log; : > /tmp/systemctl.log
		agent_vod_setup; [ -f $VOD_MARK ] || echo "not marked"; agent_vod_reload >/dev/null
		grep -q upgrade /tmp/agent.log || echo "no handover"; ! grep -q restart /tmp/systemctl.log || echo "restarted"
		[ "$(cat $DATA/agent/vod/library/ab/vod.mp4)" = movie ] || echo "the movie is gone"
		grep -qF "\"listen\": \"127.0.0.1:8090\", \"channels\": [], \"workers\": {\"runtime_dir\": \"/run/iptvos-agent/workers\"}, \"main\": {\"state_dir\": \"/tmp/data/agent\", \"play_listen\": \":8444\"" $AGENT_CONF || echo "main changed: $(cat $AGENT_CONF)"
		grep -q "\"library\":\"/tmp/data/agent/vod/library\"" $AGENT_CONF && grep -q "/tmp/data/agent/record" $AGENT_CONF || echo "storage: $(cat $AGENT_CONF)"
		rm -f /tmp/active
		# an LB install, then Update agent: the same, kept
		mkdir -p /root/iptvos-lb/new; cp /a/iptv-agent /root/iptvos-lb/new/iptv-agent
		[ "$(bash /l/lbinstall.sh install)" = "installed enrolled=0" ] || echo "lb install"
		grep -qx "ReadWritePaths=/var/lib/iptvos/agent" /etc/systemd/system/iptvos-agent.service || grep ReadWritePaths /etc/systemd/system/iptvos-agent.service
		grep -q "\"dir\":\"/var/lib/iptvos/agent/record\"" /etc/iptvos/agent.json || echo "lb record.dir: $(cat /etc/iptvos/agent.json)"
		[ -d /var/lib/iptvos/agent/vod/watch/series ] && [ -d /var/lib/iptvos/agent/record ] || echo "lb dirs"
		cp /etc/iptvos/agent.json /tmp/lb.json; mkdir -p /root/iptvos-lb/new; cp /a/iptv-agent /root/iptvos-lb/new/iptv-agent
		bash /l/lbinstall.sh install >/dev/null; cmp -s /etc/iptvos/agent.json /tmp/lb.json || echo "lb update changed it"
		echo done' 2>&1)"
	set -e
	if [ "$out" = "done" ]; then ok "storage-setup: fresh Main, agent-sync on #71, LB install"; else bad "storage-setup real: $out"; fi
fi

if [ -n "${IPTVOS_RELEASE_BASE:-}" ]; then
	echo "== a release's files (release-test.sh $IPTVOS_RELEASE_BASE)"
	if "$D/test/release-test.sh" "$IPTVOS_RELEASE_BASE" "${IPTVOS_RELEASE_PUB:-$D/release-signing.pub}" "${IPTVOS_RELEASE_CHANNEL:-beta}"; then
		ok "release-test.sh"
	else bad "release-test.sh"; fi
fi

echo
if [ "$fails" = 0 ]; then echo "installer-test: ok"; else echo "installer-test: $fails failed"; exit 1; fi
