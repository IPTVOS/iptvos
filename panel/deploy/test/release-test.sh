#!/bin/sh
# Reads the files of a release the way every reader of releases does and
# checks that each one takes them, and refuses them once they are changed:
#
#   panel/deploy/test/release-test.sh <base dir> <public key> [beta|stable|dev]
#
# <base dir> has the layout below UPDATE_URL (deploy/README.md, section 11):
# download/channels/<channel> and .sig, download/v<version>/SHA256SUMS, .sig
# and the packages – what scripts/release.sh writes to dist/<version>/.
# <public key> is the key the files must be signed with: the release key for
# a real release, a throwaway key in tests. The readers, from this checkout:
#
#   - deploy/install-panel.sh (its embedded key replaced by <public key> in a
#     copy) reads the channel from a local HTTP server, downloads, verifies and
#     unpacks the package and stops at an installed newer panel (99.0.0);
#   - the host command (deploy/panel/iptvos update --check, update --version,
#     release-keep: the files Main keeps for its load balancers);
#   - lbinstall.sh download (the load balancers; key placed as the panel does)
#     from a stand-in of Main's control port (HTTPS with a link CA, the files at
#     /lb/v1/release/<version>/, as the panel serves them);
#   - the panel's update checker and upload check (go test -run TestReleaseFiles
#     in internal/updates);
#
# each for amd64 and arm64 (uname -m answers x86_64 or aarch64, so both run on any machine), then the same
# readers with a changed SHA256SUMS, a changed channel file and a changed
# package (each must be refused), and the unchanged installer (the real
# release key) with these files, refused unless they are signed with it.
#
# Runs in a container of the CI image iptv-os-ci (ci/Dockerfile, built when
# missing) as root, with a fake installed panel and stubs for apt-get and
# systemctl: nothing is installed and nothing leaves the container.
set -eu
BASE="${1:-}" PUB="${2:-}" CH="${3:-beta}"
[ -d "$BASE" ] && [ -f "$PUB" ] || { echo "usage: release-test.sh <base dir> <public key> [beta|stable|dev]" >&2; exit 2; }
case "$CH" in beta | stable | dev) ;; *) echo "release-test: channel beta, stable or dev" >&2; exit 2 ;; esac
D="$(cd "$(dirname "$0")/.." && pwd)" # panel/deploy
P="$(cd "$D/.." && pwd)"              # panel
BASE="$(cd "$BASE" && pwd)"
PUB="$(cd "$(dirname "$PUB")" && pwd)/$(basename "$PUB")"
V="$(head -n 1 "$BASE/download/channels/$CH" 2>/dev/null | tr -d '[:space:]')"
[ -n "$V" ] || { echo "release-test: no channel file download/channels/$CH in $BASE" >&2; exit 1; }
[ -f "$BASE/download/v$V/SHA256SUMS" ] || { echo "release-test: no download/v$V/SHA256SUMS in $BASE" >&2; exit 1; }
IMAGE=iptv-os-ci
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
	echo "release-test: building the image $IMAGE (ci/Dockerfile)"
	docker build -q -t "$IMAGE" - <"$P/../ci/Dockerfile" >/dev/null
fi
echo "release-test: $V, channel $CH, files in $BASE"

# shellcheck disable=SC2016 # expanded in the container
docker run --rm --user 0 -e V="$V" -e CH="$CH" \
	-v "$P/..:/r:ro" -v "$BASE:/dist:ro" -v "$PUB:/k.pub:ro" \
	-v iptv-os-ci-gomod:/gomod:ro -e GOMODCACHE=/gomod/pkg/mod -e GOFLAGS=-mod=readonly -e GOPROXY=off \
	-e GOCACHE=/tmp/gocache \
	"$IMAGE" bash -c '
set -uo pipefail
fails=0
ok() { printf "ok   %s\n" "$*"; }
bad() { printf "FAIL %s\n" "$*"; fails=$((fails + 1)); }

# the files: as built, and three changed copies
W=/work; mkdir -p $W
cp -a /dist $W/good
cp -a /dist $W/sums && sed -i "1s/^./$(head -c1 /dist/download/v$V/SHA256SUMS | tr 0-9a-f 1-9a-f0)/" $W/sums/download/v$V/SHA256SUMS
cp -a /dist $W/channel && printf "%s\n" "99.9.9" > $W/channel/download/channels/$CH
cp -a /dist $W/pkg && for f in $W/pkg/download/v$V/*.tar.gz; do printf x >> "$f"; done
cmp -s $W/good/download/v$V/SHA256SUMS $W/sums/download/v$V/SHA256SUMS && { echo "could not change SHA256SUMS"; exit 1; }
python3 -m http.server 8765 --bind 127.0.0.1 --directory $W >/tmp/http.log 2>&1 &
for _ in $(seq 1 50); do curl -fs -o /dev/null http://127.0.0.1:8765/good/download/channels/$CH && break; sleep 0.2; done
U=http://127.0.0.1:8765
# the stand-in serves plain HTTP: the release source allows it only with this switch
export IPTVOS_TEST_ALLOW_HTTP=1
# Main for the load balancers: HTTPS with a link CA, one port per variant
mkdir -p /tmp/tls
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout /tmp/tls/ca.key -out /tmp/tls/ca.pem -subj /CN=link-ca -days 1 >/dev/null 2>&1
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout /tmp/tls/srv.key -subj /CN=127.0.0.1 -addext subjectAltName=IP:127.0.0.1 2>/dev/null |
	openssl x509 -req -CA /tmp/tls/ca.pem -CAkey /tmp/tls/ca.key -CAcreateserial -copy_extensions copy -days 1 -out /tmp/tls/srv.pem >/dev/null 2>&1
cat > /tmp/main.py <<PY
import functools, http.server, ssl, sys
d, port = sys.argv[1], int(sys.argv[2])
s = http.server.ThreadingHTTPServer(("127.0.0.1", port), functools.partial(http.server.SimpleHTTPRequestHandler, directory=d))
c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
c.load_cert_chain("/tmp/tls/srv.pem", "/tmp/tls/srv.key")
s.socket = c.wrap_socket(s.socket, server_side=True)
s.serve_forever()
PY
port=8770
for t in good sums pkg; do
	port=$((port + 1)); mkdir -p $W/main-$t/lb/v1/release; ln -s $W/$t/download/v$V $W/main-$t/lb/v1/release/$V
	python3 /tmp/main.py $W/main-$t $port >/tmp/main-$t.log 2>&1 &
done
for _ in $(seq 1 50); do curl -fs --cacert /tmp/tls/ca.pem -o /dev/null https://127.0.0.1:8771/lb/v1/release/$V/SHA256SUMS && break; sleep 0.2; done
main_good=https://127.0.0.1:8771 main_sums=https://127.0.0.1:8772 main_pkg=https://127.0.0.1:8773
# lbinstall.sh download from Main as after the panel uploaded the link CA and a token
lbget() {
	install -d -m 700 /root/iptvos-lb && cp /tmp/tls/ca.pem /root/iptvos-lb/main-ca.pem
	printf "Authorization: Bearer test\n" > /root/iptvos-lb/main.header
	bash /tmp/lbinstall.sh download "$@"
}

# stubs: nothing is installed or started; uname -m answers x86_64 in /amd64
mkdir -p /stub /amd64 /arm64 /run/systemd/system
printf "#!/bin/sh\nexit 0\n" > /stub/apt-get
printf "#!/bin/sh\n[ \"\$1\" != is-active ] || exit 3\nexit 0\n" > /stub/systemctl
printf "#!/bin/sh\n[ \"\$1\" = -m ] && { echo x86_64; exit 0; }\nexec /usr/bin/uname \"\$@\"\n" > /amd64/uname
printf "#!/bin/sh\n[ \"\$1\" = -m ] && { echo aarch64; exit 0; }\nexec /usr/bin/uname \"\$@\"\n" > /arm64/uname
chmod 755 /stub/* /amd64/uname /arm64/uname
export PATH=/stub:$PATH
# the installer and lbinstall.sh with the given key (the panel puts the key
# into lbinstall.sh the same way, internal/streamlink/install.go)
key="$(cat /k.pub)"
awk -v k="$key" "/^PUBKEY=/ { print \"PUBKEY=\x27\" k \"\x27\"; skip = 1; next } skip && /END PUBLIC KEY/ { skip = 0; next } !skip" /r/panel/deploy/install-panel.sh > /tmp/install-panel.sh
grep -qF "$(sed -n 2p /k.pub)" /tmp/install-panel.sh || { echo "the key was not put into the installer"; exit 1; }
K="$key" awk "{ i = index(\$0, \"@@RELEASE_KEY@@\"); if (i) \$0 = substr(\$0, 1, i - 1) ENVIRON[\"K\"] substr(\$0, i + 15); print }" /r/panel/internal/streamlink/lbinstall.sh > /tmp/lbinstall.sh
grep -q "@@RELEASE_KEY@@" /tmp/lbinstall.sh && { echo "the key was not put into lbinstall.sh"; exit 1; }
# an installed panel, newer than anything: the installer and the host command
# stop after the download, the verification and the unpacking
installed() {
	rm -rf /opt/iptvos/releases/fake; mkdir -p /opt/iptvos/releases/fake/bin
	echo "$1" > /opt/iptvos/releases/fake/VERSION
	printf "#!/bin/sh\n" > /opt/iptvos/releases/fake/bin/iptv-core; chmod 755 /opt/iptvos/releases/fake/bin/iptv-core
	ln -sfn /opt/iptvos/releases/fake /opt/iptvos/current
	# with a database: without one the installer takes it for a first install
	# that was cut off and goes on with that
	mkdir -p /var/lib/iptvos/db; echo 18 > /var/lib/iptvos/db/PG_VERSION
}
# expect NAME RC PATTERN command…: the exit code and a line of the output
expect() {
	local name="$1" want="$2" pat="$3" out rc; shift 3
	out="$("$@" 2>&1)"; rc=$?
	if [ "$rc" = "$want" ] && printf "%s\n" "$out" | grep -qF -- "$pat"; then ok "$name"
	else bad "$name (exit $rc, wanted $want and \"$pat\")"; printf "%s\n" "$out" | tail -n 15 | sed "s/^/     /"; fi
}
os="IPTVOS_OS_RELEASE=/r/panel/deploy/test/os-release-26.04"

for arch in amd64 arm64; do
	A=/$arch:
	export PATH="$A/stub:/usr/local/go/bin:/usr/lib/postgresql/18/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	pkg="iptvos-panel-$V-linux-$arch.tar.gz"
	echo "== $arch: $pkg"
	installed 99.0.0
	expect "install-panel.sh reads channel $CH, verifies and unpacks $pkg" 1 "IPTV OS 99.0.0 is installed; $V is older" \
		env $os bash /tmp/install-panel.sh --base-url $U/good --channel $CH --no-firewall
	expect "install-panel.sh: the signature line" 1 "Signature verified" \
		env $os bash /tmp/install-panel.sh --base-url $U/good --channel $CH --no-firewall
	if [ "$CH" = beta ] && [ ! -f /dist/download/channels/stable ]; then
		[ ! -f /opt/iptvos/.env ] || sed -i "/^UPDATE_CHANNEL=/d" /opt/iptvos/.env # a kept channel counts as chosen
		expect "install-panel.sh without --channel: beta while no stable release exists" 1 "No stable release is published yet: taking the beta channel" \
			env $os bash /tmp/install-panel.sh --base-url $U/good --no-firewall
	fi
	expect "install-panel.sh --version $V" 1 "IPTV OS 99.0.0 is installed; $V is older" \
		env $os bash /tmp/install-panel.sh --base-url $U/good --version $V --no-firewall
	rm -rf /root/iptvos-lb
	expect "lbinstall.sh download from Main: $pkg verified" 0 "$V" lbget $main_good $V
	[ ! -e /root/iptvos-lb/main.header ] && ok "lbinstall.sh: the download token removed after use" || bad "lbinstall.sh: the token stays"
	[ -x /root/iptvos-lb/new/iptv-agent ] && ok "lbinstall.sh: the agent taken from the package" || bad "lbinstall.sh: no agent from the package"
	cmp -s /tmp/lbinstall.sh /root/iptvos-lb/new/lbinstall.sh && ok "LB updater matches the installer" || bad "LB updater missing or differs"
	for notice in LICENSE NOTICE; do
		cmp -s "/r/$notice" "/root/iptvos-lb/new/$notice" && ok "LB $notice matches" || bad "LB $notice missing or differs"
	done
	printf "UPDATE_URL=%s\nUPDATE_CHANNEL=%s\n" "$U/good" "$CH" > /opt/iptvos/.env
	cp /k.pub /opt/iptvos/release-signing.pub
	installed 0.0.1
	expect "iptvos update --check: channel $CH" 0 "update available: 0.0.1 -> $V" bash /r/panel/deploy/panel/iptvos update --check
	installed 99.0.0
	expect "iptvos update --version $V: downloaded, verified, unpacked" 1 "$V is older than the installed 99.0.0" bash /r/panel/deploy/panel/iptvos update --version $V

	echo "== $arch: changed files are refused"
	for t in sums pkg; do
		case $t in sums) msg="the release is not signed with the release key"; lbrc=21; lbmsg="the release is not signed"; host="the release signature does not match"; m=$main_sums ;;
		pkg) msg="checksum mismatch"; lbrc=22; lbmsg="checksum mismatch"; host="checksum mismatch"; m=$main_pkg ;; esac
		expect "install-panel.sh: changed $t" 1 "$msg" env $os bash /tmp/install-panel.sh --base-url $U/$t --channel $CH --no-firewall
		rm -rf /root/iptvos-lb
		expect "lbinstall.sh: changed $t" $lbrc "$lbmsg" lbget $m $V
		[ ! -e /root/iptvos-lb/new/iptv-agent ] || bad "lbinstall.sh: changed $t, yet an agent was taken"
		sed -i "s#^UPDATE_URL=.*#UPDATE_URL=$U/$t#" /opt/iptvos/.env
		expect "iptvos update: changed $t" 1 "$host" bash /r/panel/deploy/panel/iptvos update --version $V
	done
	expect "install-panel.sh: changed channel file" 1 "the channel file is not signed with the release key" \
		env $os bash /tmp/install-panel.sh --base-url $U/channel --channel $CH --no-firewall
	rm -rf /root/iptvos-lb
	expect "lbinstall.sh: a version Main does not keep" 23 "the panel keeps no such release file" lbget $main_good 99.9.9
	rm -f /root/iptvos-lb/main.header
	expect "lbinstall.sh: without a token or a link certificate" 20 "neither a download token" bash /tmp/lbinstall.sh download $main_good $V
	sed -i "s#^UPDATE_URL=.*#UPDATE_URL=$U/channel#" /opt/iptvos/.env
	expect "iptvos update --check: changed channel file" 1 "the channel file is not signed with the release key" bash /r/panel/deploy/panel/iptvos update --check
	if cmp -s /k.pub /r/panel/deploy/release-signing.pub; then
		expect "the unchanged install-panel.sh (release key) takes them" 1 "IPTV OS 99.0.0 is installed; $V is older" \
			env $os bash /r/panel/deploy/install-panel.sh --base-url $U/good --channel $CH --no-firewall
	else
		expect "the unchanged install-panel.sh (release key) refuses a test key" 1 "the channel file is not signed with the release key" \
			env $os bash /r/panel/deploy/install-panel.sh --base-url $U/good --channel $CH --no-firewall
	fi
	cp /k.pub /opt/iptvos/release-signing.pub
done

echo "== Main keeps the release files for its load balancers (iptvos release-keep)"
installed 0.0.1
printf "UPDATE_URL=%s\n" "$U/good" > /opt/iptvos/.env
rm -rf /opt/iptvos/dist
expect "iptvos release-keep: both architectures" 0 "Kept for the load balancers: IPTV OS $V (amd64, arm64)" bash /r/panel/deploy/panel/iptvos release-keep $V
for f in SHA256SUMS SHA256SUMS.sig iptvos-panel-$V-linux-amd64.tar.gz iptvos-panel-$V-linux-arm64.tar.gz; do
	cmp -s /opt/iptvos/dist/$V/$f $W/good/download/v$V/$f || bad "release-keep: $f is not the published file"
done
[ "$(stat -c %a /opt/iptvos/dist/$V/SHA256SUMS)" = 644 ] && [ "$(stat -c %a /opt/iptvos/dist/$V)" = 755 ] && ok "release-keep: readable for the panel" || bad "release-keep: modes"
mkdir -p /tmp/keep && cp $W/good/download/v$V/SHA256SUMS $W/good/download/v$V/SHA256SUMS.sig $W/good/download/v$V/iptvos-panel-$V-linux-amd64.tar.gz /tmp/keep/
rm -rf /opt/iptvos/dist
sed -i "s#^UPDATE_URL=.*#UPDATE_URL=$U/pkg#" /opt/iptvos/.env
expect "iptvos release-keep: the downloaded files taken, a changed package refused" 0 "Kept for the load balancers: IPTV OS $V (amd64)" \
	bash /r/panel/deploy/panel/iptvos release-keep $V /tmp/keep
[ ! -e /opt/iptvos/dist/$V/iptvos-panel-$V-linux-arm64.tar.gz ] && ok "release-keep: the changed arm64 package is not kept" || bad "release-keep: a changed package kept"
rm -rf /opt/iptvos/dist
sed -i "s#^UPDATE_URL=.*#UPDATE_URL=$U/sums#" /opt/iptvos/.env
expect "iptvos release-keep: a changed SHA256SUMS is refused" 0 "not signed with the release key" bash /r/panel/deploy/panel/iptvos release-keep $V
[ ! -e /opt/iptvos/dist/$V ] && ok "release-keep: nothing kept" || bad "release-keep: files kept with a changed SHA256SUMS"

echo "== the panel: update checker and upload check (internal/updates)"
gt() { (cd /r/panel && IPTVOS_RELEASE_BASE="$1" IPTVOS_RELEASE_PUB=/k.pub IPTVOS_RELEASE_CHANNEL=$CH IPTVOS_RELEASE_VERSION=$V IPTVOS_RELEASE_EXPECT="$2" \
	go test -count=1 -run "^TestReleaseFiles$" -v ./internal/updates 2>&1); }
for c in "good ok" "sums release" "pkg release" "channel channel"; do
	set -- $c
	out="$(gt "$W/$1" "$2")"; rc=$?
	if [ $rc = 0 ] && printf "%s\n" "$out" | grep -q "^--- PASS: TestReleaseFiles"; then ok "go test TestReleaseFiles: $1 ($2)"
	else bad "go test TestReleaseFiles: $1 ($2)"; printf "%s\n" "$out" | tail -n 15 | sed "s/^/     /"; fi
done

echo
if [ "$fails" = 0 ]; then echo "release-test: ok ($V, $CH)"; else echo "release-test: $fails failed"; exit 1; fi
'
