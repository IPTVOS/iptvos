#!/bin/sh
# The CI of this repository, run locally on the Mac mini (K-226): every job of
# .github/workflows/ci.yml on a clean copy of one commit, each in its own Linux
# container of the image iptv-os-ci (ci/Dockerfile). The repository is mounted
# read-only and cloned inside, so the working tree is not touched and
# uncommitted changes are not tested.
#
#   scripts/ci-local.sh [--quick] [--post <PR number>] [ref]    (default ref: HEAD)
#
#   go        scripts/ci.sh (gofmt, vet, race tests, build), with FFmpeg
#   panel     scripts/ci-panel.sh with Postgres 18 and Redis, CI=true
#   pkg-amd64 panel/scripts/check-package.sh amd64
#   pkg-arm64 panel/scripts/check-package.sh arm64
#
# --quick runs go and panel only (small PRs). --post comments the result on
# the PR with gh (from the host, after the run). Prints one PASS/FAIL line per
# job and the log tail of each failed job; exits non-zero if any job failed
# (or the comment could not be posted). The run directory may not contain
# spaces (IPTVOS_CI_RUNS). go, panel and the packages run natively on the Mac's
# arm64 Linux, not amd64 as on GitHub.
# The logs stay in ~/.cache/iptv-os-ci/<run>/ (the last 20 runs are kept).
#
# The jobs run in two lanes at a time (go, pkg-amd64, pkg-arm64 | panel):
# OrbStack's Linux machine has 12 GB and more Go builds at once get
# the compiler killed. IPTVOS_CI_LANES=1 runs them one after another;
# IPTVOS_CI_GO_P sets go build -p per job (default 6). The Go, npm and
# download caches are the named volumes iptv-os-ci-*.
set -eu

usage() { echo "usage: scripts/ci-local.sh [--quick] [--post <PR number>] [ref]" >&2; exit 2; }
quick=0 post="" ref=HEAD
while [ $# -gt 0 ]; do
	case "$1" in
	--quick) quick=1 ;;
	--post) [ $# -ge 2 ] || usage; post="$2"; shift ;;
	-h | --help) sed -n '2,/^set -eu/p' "$0" | sed '$d; s/^# \{0,1\}//'; exit 0 ;;
	-*) usage ;;
	*) ref="$1" ;;
	esac
	shift
done
case "$post" in "" | *[!0-9]*) [ -z "$post" ] || usage ;; esac

R="$(cd "$(dirname "$0")/.." && pwd)"
GITDIR="$(git -C "$R" rev-parse --path-format=absolute --git-common-dir)"
SHA="$(git -C "$R" rev-parse --verify --quiet "$ref^{commit}")" || { echo "ci-local: unknown ref $ref" >&2; exit 2; }
SUBJECT="$(git -C "$R" log -1 --format=%s "$SHA")"
IMAGE=iptv-os-ci
RUNS="${IPTVOS_CI_RUNS:-$HOME/.cache/iptv-os-ci}"
ID="$(date +%Y%m%d-%H%M%S)-$(echo "$SHA" | cut -c1-9)-$$"
RUN="$RUNS/$ID"
mkdir -p "$RUN"
RUN="$(cd "$RUN" && pwd -P)"
# keep the last 20 runs
# shellcheck disable=SC2012 # the names are ours: date-sha
ls -1d "$RUNS"/2*-* 2>/dev/null | sort -r | tail -n +21 | while read -r old; do rm -rf "$old"; done

if [ "$quick" = 1 ]; then
	lanes="go panel"
else
	lanes="go,pkg-amd64,pkg-arm64 panel"
fi
[ "${IPTVOS_CI_LANES:-2}" = 1 ] && lanes="$(echo "$lanes" | tr ' ' ',')"
alljobs="$(echo "$lanes" | tr ',' ' ')"

echo "ci-local: $(echo "$SHA" | cut -c1-9) $SUBJECT"
echo "ci-local: logs in $RUN"

# the image, built from the tested commit's ci/Dockerfile when that changed
# (this script's copy for a commit that has none)
git -C "$R" show "$SHA:ci/Dockerfile" >"$RUN/Dockerfile" 2>/dev/null || cp "$R/ci/Dockerfile" "$RUN/Dockerfile"
sum="$(git hash-object "$RUN/Dockerfile")"
if [ "$(docker image inspect -f '{{index .Config.Labels "iptv-os-ci.dockerfile"}}' "$IMAGE" 2>/dev/null)" != "$sum" ]; then
	echo "ci-local: building the image $IMAGE"
	docker build -q --label "iptv-os-ci.dockerfile=$sum" -t "$IMAGE" - <"$RUN/Dockerfile" >"$RUN/image.log" 2>&1 ||
		{ cat "$RUN/image.log"; echo "ci-local: the image does not build" >&2; exit 1; }
fi

name="iptv-os-ci-$ID"
# shellcheck disable=SC2317 # called by the traps
cleanup() {
	ids="$(docker ps -aq --filter "name=^$name-")"
	# shellcheck disable=SC2086 # one argument per container
	[ -z "$ids" ] || docker rm -f $ids >/dev/null 2>&1 || true
}
# shellcheck disable=SC2317
stop() { touch "$RUN/.stopped"; cleanup; echo "ci-local: stopped" >&2; exit 130; }
trap cleanup EXIT
trap stop INT TERM

# one job: a fresh clone of $SHA in a container of its own, the job's commands
# after it; writes <job>.log and <job>.status ("PASS 3m12s")
runjob() {
	j="$1" cmd=""
	[ ! -e "$RUN/.stopped" ] || return 0
	case "$j" in
	go) cmd="scripts/ci.sh" ;;
	panel)
		cmd='initdb -D /tmp/pg -U postgres --auth=trust -E UTF8 >/tmp/initdb.log
			pg_ctl -D /tmp/pg -l /tmp/pg.log -w -o "-c listen_addresses=localhost -c unix_socket_directories=/tmp -c fsync=off -c max_connections=300" start >/dev/null
			redis-server --daemonize yes --port 6379 --save "" --appendonly no >/dev/null
			export IPTVOS_TEST_DATABASE_URL="postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable" IPTVOS_TEST_REDIS_ADDR=localhost:6379
			scripts/ci-panel.sh' ;;
	pkg-amd64 | pkg-arm64) cmd="panel/scripts/check-package.sh ${j#pkg-}" ;;
	esac
	echo "ci-local: $j started"
	t0="$(date +%s)" rc=0
	docker run --rm --init --name "$name-$j" \
		-v "$GITDIR:/repo.git:ro" -e CI=true -e GOFLAGS="-p=${IPTVOS_CI_GO_P:-6}" \
		-e IPTVOS_THIRDPARTY_CACHE=/home/ci/thirdparty \
		-v iptv-os-ci-gocache:/home/ci/.cache -v iptv-os-ci-gomod:/home/ci/go \
		-v iptv-os-ci-npm:/home/ci/.npm -v iptv-os-ci-thirdparty:/home/ci/thirdparty \
		"$IMAGE" sh -ec '
			git config --global --add safe.directory "*"
			git clone -q --shared --no-checkout /repo.git /home/ci/src
			cd /home/ci/src && git checkout -q --detach "$1"
			echo "commit $(git log --oneline -1)"
			eval "$2"
		' job "$SHA" "$cmd" >"$RUN/$j.log" 2>&1 || rc=$?
	t="$(($(date +%s) - t0))"
	[ ! -e "$RUN/.stopped" ] || return 0
	if [ "$rc" = 0 ]; then st=PASS; else st=FAIL; fi
	echo "$st $((t / 60))m$((t % 60))s" >"$RUN/$j.status"
	echo "ci-local: $j $st ($((t / 60))m$((t % 60))s)"
}

T0="$(date +%s)"
pids=""
for lane in $lanes; do
	(for j in $(echo "$lane" | tr ',' ' '); do runjob "$j"; done) &
	pids="$pids $!"
done
for p in $pids; do wait "$p" || true; done
T="$(($(date +%s) - T0))"

# the result: one line per job, then the log tail of each failed job
failed=0
{
	echo
	echo "ci-local $(echo "$SHA" | cut -c1-9) ($SUBJECT): $((T / 60))m$((T % 60))s"
	for j in $alljobs; do
		st="$(cat "$RUN/$j.status" 2>/dev/null || echo "FAIL (did not run)")"
		printf '%s %-10s %s\n' "${st%% *}" "$j" "${st#* }"
	done
} >"$RUN/summary.txt"
for j in $alljobs; do
	case "$(cat "$RUN/$j.status" 2>/dev/null)" in
	PASS*) ;;
	*)
		failed=1
		{ echo; echo "----- $j: log tail ($RUN/$j.log)"; tail -n 60 "$RUN/$j.log" 2>/dev/null; } >>"$RUN/tails.txt"
		;;
	esac
done
cat "$RUN/summary.txt"
[ ! -f "$RUN/tails.txt" ] || cat "$RUN/tails.txt"

if [ -n "$post" ]; then
	head="$(gh pr view "$post" -R IPTVOS/iptvos --json headRefOid -q .headRefOid 2>/dev/null || true)"
	{
		if [ "$failed" = 0 ]; then echo "**Local CI: PASS**"; else echo "**Local CI: FAIL**"; fi
		echo
		echo "Commit \`$SHA\`$([ "$quick" = 1 ] && echo ", quick (go and panel only)"), \`scripts/ci-local.sh\` on the Mac mini (K-226)."
		[ -z "$head" ] || [ "$head" = "$SHA" ] || echo "Note: the PR's head is \`$head\`, not the tested commit."
		echo
		echo '````'
		tail -n +2 "$RUN/summary.txt"
		echo '````'
		if [ -f "$RUN/tails.txt" ]; then
			echo
			echo "<details><summary>Log tail of the failed jobs</summary>"
			echo
			echo '````'
			cat "$RUN/tails.txt"
			echo '````'
			echo "</details>"
		fi
	} >"$RUN/comment.md"
	if gh pr comment "$post" -R IPTVOS/iptvos --body-file "$RUN/comment.md"; then
		echo "ci-local: posted on PR #$post"
	else
		echo "ci-local: could not post on PR #$post ($RUN/comment.md)" >&2
		failed=1
	fi
fi
exit "$failed"
