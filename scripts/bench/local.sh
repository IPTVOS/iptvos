#!/usr/bin/env bash
# A scaled-down bench run on one machine (IPTVOS/iptvos#79): test sources,
# AGENTS stream agents (standalone, engine only) and one load generator, each in
# its own Docker container on a private network, with a collector next to every
# agent; then report.md with charts in <out-dir>/report.
#
#   scripts/bench/local.sh <smoke|ramp|soak|chaos|upgrade> <out-dir>
#
# Environment (defaults in brackets): AGENTS [3], CHANNELS [60], KBPS (per
# channel) [800], VIEWERS [300], DURATION [5m], LEVELS (ramp) [100,200,300,400],
# STEP (ramp) [90s], HLS (share) [0.2], WATCH (mean time on a channel) [30s],
# CHAOS_EVERY (testsrc faults) [30s], UPGRADE_AT (seconds after the start) [90],
# NETEM (a tc netem profile applied to the agents' interface, e.g.
# "delay 20ms 5ms loss 0.1%"; needs NET_ADMIN, see scripts/bench/netem.sh) [none].
#
# Sources: most channels plain HTTP (read by the agent), every fifth HTTPS
# (read by a worker process). chaos: one channel in ten goes silent, one in ten
# restarts, one in ten jumps its clock. upgrade: every channel HTTPS (workers keep
# the source connections across the handover) and every agent upgraded once,
# UPGRADE_AT seconds in.
#
# Needs Go and Docker (image alpine:latest). No ports are published; nothing
# outside the containers is touched. Exit status 3 when a criterion fails.
set -euo pipefail

scenario=${1:?usage: scripts/bench/local.sh <smoke|ramp|soak|chaos|upgrade> <out-dir>}
out=${2:?usage: scripts/bench/local.sh <scenario> <out-dir>}
case $scenario in
smoke | ramp | soak | chaos | upgrade) ;;
*) echo "unknown scenario: $scenario" >&2; exit 2 ;;
esac
repo=$(cd "$(dirname "$0")/../.." && pwd)
agents=${AGENTS:-3}
channels=${CHANNELS:-60}
kbps=${KBPS:-800}
viewers=${VIEWERS:-300}
duration=${DURATION:-5m}
levels=${LEVELS:-100,200,300,400}
step=${STEP:-90s}
hls=${HLS:-0.2}
watch=${WATCH:-30s}
chaos_every=${CHAOS_EVERY:-30s}
upgrade_at=${UPGRADE_AT:-90}
image=alpine:latest
label=iptvos-bench
net=iptvos-bench
prefix=iptvos-bench

mkdir -p "$out"
out=$(cd "$out" && pwd)
# a new run in the same directory starts over (the report reads every file there)
rm -rf "$out/gen1.jsonl" "$out/events.jsonl" "$out"/collect-*.jsonl.gz "$out/report" "$out/logs"
work=$(mktemp -d "${TMPDIR:-/tmp}/iptvos-bench.XXXXXX")
mkdir -p "$work/bin" "$work/conf" "$out/logs"

log() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*" >&2; }

cleanup() {
	set +e
	local ids
	ids=$(docker ps -aq --filter "label=$label")
	if [ -n "$ids" ]; then
		# shellcheck disable=SC2086 # one id per word
		docker rm -f $ids >/dev/null 2>&1
	fi
	docker network rm "$net" >/dev/null 2>&1
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

for tool in go docker; do
	command -v "$tool" >/dev/null || { log "missing: $tool"; exit 1; }
done
leftover=$(docker ps -aq --filter "label=$label")
if [ -n "$leftover" ]; then
	# shellcheck disable=SC2086 # one id per word
	docker rm -f $leftover >/dev/null
fi
docker network rm "$net" >/dev/null 2>&1 || true

arch=$(docker version --format '{{.Server.Arch}}')
commit=$(git -C "$repo" rev-parse --short HEAD)
if [ -n "$(git -C "$repo" status --porcelain)" ]; then
	commit="$commit+dirty"
fi
log "building for linux/$arch ($commit)"
(cd "$repo" &&
	GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -ldflags "-X main.version=$commit" -o "$work/bin/iptv-agent" ./cmd/iptv-agent &&
	GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -ldflags "-X main.version=$commit-next" -o "$work/bin/iptv-agent-next" ./cmd/iptv-agent &&
	GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -o "$work/bin/iptv-worker" ./cmd/iptv-worker &&
	GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -o "$work/bin/iptv-testsrc" ./cmd/iptv-testsrc &&
	GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -o "$work/bin/bench" ./tools/bench &&
	go build -o "$work/bench-host" ./tools/bench)

# source_url <n>: the channel's source for this scenario
source_url() {
	local n=$1 http="http://$prefix-src:9100" https="https://$prefix-src:9443"
	if [ "$scenario" = upgrade ]; then
		echo "$https/ch/$n.ts"
		return
	fi
	if [ "$scenario" = chaos ]; then
		case $((n % 10)) in
		1) echo "$http/silent/$n.ts"; return ;;
		2) echo "$http/restart/$n.ts"; return ;;
		3) echo "$http/jump/$n.ts"; return ;;
		esac
	fi
	if [ $((n % 5)) -eq 4 ]; then
		echo "$https/ch/$n.ts"
	else
		echo "$http/ch/$n.ts"
	fi
}

{
	printf '{"listen": "0.0.0.0:8090",\n "hls": {"dir": "/dev/shm/hls"},\n'
	printf ' "workers": {"binary": "/b/iptv-worker", "runtime_dir": "/tmp/w", "ca_file": "/tls/cert.pem"},\n "channels": [\n'
	for n in $(seq 0 $((channels - 1))); do
		sep=","
		[ "$n" -eq $((channels - 1)) ] && sep=""
		printf '  {"id": "%d", "sources": [{"url": "%s"}]}%s\n' "$n" "$(source_url "$n")" "$sep"
	done
	printf ' ]}\n'
} >"$work/conf/agent.json"

{
	echo "date=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	echo "scenario=$scenario"
	echo "commit=$commit"
	echo "go=$(go version | awk '{print $3}')"
	echo "host=$(uname -s) $(uname -r) $(uname -m)"
	echo "docker=$(docker version --format '{{.Server.Version}}') linux/$arch"
	echo "agents=$agents channels=$channels kbps=$kbps hls=$hls watch=$watch"
	case $scenario in
	ramp) echo "levels=$levels step=$step" ;;
	*) echo "viewers=$viewers duration=$duration" ;;
	esac
	[ "$scenario" = chaos ] && echo "chaos_every=$chaos_every"
	[ "$scenario" = upgrade ] && echo "upgrade_at=${upgrade_at}s"
	[ -n "${NETEM:-}" ] && echo "netem=$NETEM"
	echo "cpus=$(docker info --format '{{.NCPU}}') memory=$(docker info --format '{{.MemTotal}}')"
} >"$out/run.txt"

docker network create --label "$label" "$net" >/dev/null
mkdir -p "$work/tls"
log "starting the test sources ($channels channels, ~$kbps kbit/s each)"
docker run -d --name "$prefix-src" --label "$label" --network "$net" \
	-v "$work/bin:/b:ro" -v "$work/tls:/tls" "$image" \
	/b/iptv-testsrc -listen :9100 -channels "$channels" -kbps "$kbps" -chaos-every "$chaos_every" \
	-tls-listen :9443 -tls-dir /tls -tls-hosts "$prefix-src" >/dev/null
for _ in $(seq 50); do
	[ -s "$work/tls/cert.pem" ] && break
	sleep 0.2
done
[ -s "$work/tls/cert.pem" ] || { log "test sources did not start"; docker logs "$prefix-src" >&2; exit 1; }

capadd=()
if [ -n "${NETEM:-}" ]; then
	capadd=(--cap-add NET_ADMIN)
fi
agent_urls=""
for i in $(seq 1 "$agents"); do
	name=lb$i
	events=""
	[ "$i" -eq 1 ] && events="-events http://$prefix-src:9100/events"
	# the collector is the container's main process (it sees the agent's /proc
	# entries); the agent runs next to it, and after an upgrade its successor
	docker run -d --name "$prefix-$name" --hostname "$name" --label "$label" --network "$net" \
		--shm-size 1g ${capadd[@]+"${capadd[@]}"} \
		-v "$work/bin:/b:ro" -v "$work/conf:/c:ro" -v "$work/tls:/tls:ro" -v "$out:/out" "$image" \
		sh -c "/b/iptv-agent -config /c/agent.json >>/out/logs/agent-$name.log 2>&1 &
exec /b/bench collect -name $name -status http://127.0.0.1:8090/status.json $events -out /out/collect-$name.jsonl.gz 2>>/out/logs/collect-$name.log" >/dev/null
	agent_urls="$agent_urls${agent_urls:+,}http://$prefix-$name:8090"
done
if [ -n "${NETEM:-}" ]; then
	for i in $(seq 1 "$agents"); do
		docker exec "$prefix-lb$i" sh -c "command -v tc >/dev/null || apk add -q iproute2-tc >/dev/null; tc qdisc add dev eth0 root netem $NETEM" ||
			{ log "netem failed on lb$i (needs the tc tool in the image)"; exit 1; }
	done
fi
for i in $(seq 1 "$agents"); do
	ok=""
	for _ in $(seq 50); do
		if docker exec "$prefix-lb$i" wget -q -O /dev/null http://127.0.0.1:8090/healthz 2>/dev/null; then
			ok=1
			break
		fi
		sleep 0.2
	done
	[ -n "$ok" ] || { log "agent lb$i did not come up; see $out/logs/agent-lb$i.log"; exit 1; }
done

args=(-agent "$agent_urls" -name gen1 -out /out/gen1.jsonl -hls "$hls" -watch "$watch")
case $scenario in
ramp) args+=(-levels "$levels" -step "$step") ;;
*) args+=(-viewers "$viewers" -duration "$duration") ;;
esac
log "running $scenario: ${args[*]}"
docker run -d --name "$prefix-gen" --label "$label" --network "$net" \
	-v "$work/bin:/b:ro" -v "$out:/out" "$image" /b/bench "$scenario" "${args[@]}" >/dev/null

if [ "$scenario" = upgrade ]; then
	sleep "$upgrade_at"
	# a new version replaces the program on disk, as a package update does
	cp "$work/bin/iptv-agent-next" "$work/bin/iptv-agent.new"
	mv "$work/bin/iptv-agent.new" "$work/bin/iptv-agent"
	for i in $(seq 1 "$agents"); do
		"$work/bench-host" event -out "$out/events.jsonl" upgrade_start "lb$i"
		res=$(docker exec "$prefix-lb$i" /b/iptv-agent upgrade -config /c/agent.json 2>&1) || res="failed: $res"
		"$work/bench-host" event -out "$out/events.jsonl" upgrade_done "lb$i: $res"
		log "lb$i: $res"
		sleep 20
	done
fi

status=$(docker wait "$prefix-gen")
docker logs "$prefix-gen" >"$out/logs/gen1.log" 2>&1 || true
if [ "$status" != 0 ]; then
	log "the generator failed ($status); see $out/logs/gen1.log"
	exit 1
fi
log "generator ended; stopping the agents"
for i in $(seq 1 "$agents"); do
	docker stop -t 10 "$prefix-lb$i" >/dev/null # the collector closes its file on SIGTERM
done
docker logs "$prefix-src" >"$out/logs/testsrc.log" 2>&1 || true
docker rm -f "$prefix-src" >/dev/null

log "writing the report"
title="Bench $scenario, local ($agents agents, $channels channels)"
if "$work/bench-host" report -title "$title" -out "$out/report" "$out"; then
	log "done: $out/report/report.md"
else
	rc=$?
	log "done with failures ($rc): $out/report/report.md"
	exit "$rc"
fi
