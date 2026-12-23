#!/usr/bin/env bash
# Real-codec evidence run for the stream engine (IPTVOS/iptvos#28).
#
#   scripts/evidence/run.sh <out-dir>
#
# Starts FFmpeg test-pattern sources in Docker, builds iptv-agent and runs it
# (standalone mode) against them, records its MPEG-TS and HLS outputs with
# FFmpeg clients through five scenarios (steady, source pause, backup source
# and back, agent restart, agent upgrade by socket handover) and writes report.md, frame mosaics (PNG) and
# timelines (SVG) into <out-dir>. Synthetic test patterns only. The playout
# scenario (#81, not in the default list) runs the agent itself in the FFmpeg
# image (it starts FFmpeg for a 24/7 channel of three generated files). The
# hls-source scenario (#89, not in the default list) reads two live HLS
# sources that FFmpeg writes (a master playlist with AES-128, a
# discontinuity every 20 s) and freezes the primary's playlist. The
# hls-audio scenario (#92, not in the default list) reads a master playlist
# whose audio is a separate rendition (its packager restarts a few media
# sequence numbers back every 20 s), measures A/V sync by a flash and a
# beep every second, and fails over to a backup whose HTTP playlist has
# HTTPS segments (read by a worker).
#
# Needs Go, Docker (OrbStack or Docker Desktop: the clients reach the agent at
# host.docker.internal), curl, jq, openssl (a throwaway test certificate for
# the upgrade scenario's HTTPS source) and the image linuxserver/ffmpeg. Takes about
# ten minutes: the switch scenario waits for the agent's background primary
# retry (every 5 min).
#
# Environment: SCENARIOS (default "steady pause switch restart upgrade"; also
# "playout", "hls-source" and "hls-audio"), AGENT_PORT
# (18090), SOURCE_PORT_A (18101), SOURCE_PORT_B (18102), SOURCE_PORT_C
# (18103, the hls-audio backup's HTTPS segments), FFMPEG_IMAGE
# (linuxserver/ffmpeg:latest), SWITCH_MAX_WAIT (seconds to wait for the primary
# to take over again, 420), KEEP_WORK=1 keeps the recordings and logs.
# Exit status: 0 when every scenario passes, 3 when one fails (the report is
# written either way), other values on errors.
set -euo pipefail

out=${1:?usage: scripts/evidence/run.sh <out-dir>}
repo=$(cd "$(dirname "$0")/../.." && pwd)
image=${FFMPEG_IMAGE:-linuxserver/ffmpeg:latest}
scenarios=${SCENARIOS:-steady pause switch restart upgrade}
agent_port=${AGENT_PORT:-18090}
port_a=${SOURCE_PORT_A:-18101}
port_b=${SOURCE_PORT_B:-18102}
port_c=${SOURCE_PORT_C:-18103}
switch_wait=${SWITCH_MAX_WAIT:-420}
label=iptvos-evidence
prefix=iptvos-evidence
font=/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf
agent_url=http://127.0.0.1:$agent_port

mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/iptvos-evidence.XXXXXX")
mkdir -p "$work/tls" # the upgrade scenario's test certificate (mounted into every source)
pids=""
serve_pids="" # evidence serve (hls-source scenario)
agent_pid=""

log() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*" >&2; }

# stop_workers ends the worker processes an agent left (they outlive it).
stop_workers() {
	local f
	for f in "${runtime:-/nonexistent}"/*/pid; do
		[ -f "$f" ] || continue
		kill -9 -- "-$(cat "$f")" 2>/dev/null || true
	done
}

cleanup() {
	set +e
	for p in $agent_pid $pids $serve_pids; do
		kill "$p" 2>/dev/null
	done
	stop_workers
	local ids
	ids=$(docker ps -aq --filter "label=$label")
	if [ -n "$ids" ]; then
		# shellcheck disable=SC2086 # one id per word
		docker rm -f $ids >/dev/null 2>&1
	fi
	rm -rf "${runtime:-}"
	if [ "${KEEP_WORK:-}" = 1 ]; then
		log "work directory kept: $work"
	else
		rm -rf "$work"
	fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM

for tool in go docker curl jq openssl; do
	command -v "$tool" >/dev/null || { log "missing: $tool"; exit 1; }
done
if curl -fsS -m 1 "$agent_url/healthz" >/dev/null 2>&1; then
	log "something already answers on port $agent_port; stop it or set AGENT_PORT"
	exit 1
fi
cleanup_leftovers=$(docker ps -aq --filter "label=$label")
if [ -n "$cleanup_leftovers" ]; then
	# shellcheck disable=SC2086 # one id per word
	docker rm -f $cleanup_leftovers >/dev/null
fi

log "building iptv-agent and the evidence helper"
mkdir -p "$work/bin"
commit=$(git -C "$repo" rev-parse --short HEAD)
if [ -n "$(git -C "$repo" status --porcelain)" ]; then
	commit="$commit+dirty"
fi
(cd "$repo" && go build -ldflags "-X main.version=$commit" -o "$work/bin/iptv-agent" ./cmd/iptv-agent &&
	go build -ldflags "-X main.version=$commit-next" -o "$work/bin/iptv-agent-next" ./cmd/iptv-agent &&
	CGO_ENABLED=0 go build -o "$work/bin/iptv-worker" ./cmd/iptv-worker &&
	go build -o "$work/bin/evidence" ./tools/evidence)
case " $scenarios " in
*" playout "*) # the agent runs in the FFmpeg image (Linux, the Docker host's architecture)
	(cd "$repo" && CGO_ENABLED=0 GOOS=linux GOARCH="$(docker version --format '{{.Server.Arch}}')" \
		go build -ldflags "-X main.version=$commit" -o "$work/bin/iptv-agent-linux" ./cmd/iptv-agent) ;;
esac
# the workers' runtime directory: short (Unix socket paths have a limit)
runtime=$(mktemp -d "/tmp/iev.XXXXXX")
ev_tool=$work/bin/evidence

{
	echo "date=$(date -u +%Y-%m-%d)"
	echo "commit=$commit"
	echo "branch=$(git -C "$repo" rev-parse --abbrev-ref HEAD)"
	echo "go=$(go version | awk '{print $3}')"
	echo "os=$(uname -s) $(uname -r) $(uname -m)"
	echo "docker=$(docker version --format '{{.Server.Version}}')"
	echo "image=$image"
	echo "ffmpeg=$(docker run --rm --entrypoint ffmpeg "$image" -hide_banner -version | head -1 | awk '{print $1, $2, $3}')"
	echo "scenarios=$scenarios"
} >"$work/meta.txt"

ev() { echo "$("$ev_tool" now) $*" >>"$scn_dir/events.log"; }

# start_source <name> <port> <pattern> <tone Hz> <caption> [tls]: the picture
# carries the caption and the source's own clock, so a frozen or new picture
# shows. With tls the source is an HTTPS server with the test certificate in
# $work/tls. Every connection it serves logs a LISTEN line first.
start_source() {
	local proto=http tlsopt=""
	if [ "${6:-}" = tls ]; then
		proto=https
		tlsopt="-tls_verify 0 -cert_file /tls/cert.pem -key_file /tls/key.pem"
	fi
	docker run -d --name "$prefix-src-$1" --label "$label" -p "127.0.0.1:$2:8000" \
		-v "$work/tls:/tls:ro" -e PROTO="$proto" -e TLSOPT="$tlsopt" \
		-e PATTERN="$3" -e TONE="$4" \
		-e VF="drawtext=fontfile=$font:text='$5  src %{pts\\:hms}':x=30:y=h-100:fontsize=64:fontcolor=white:box=1:boxcolor=black@0.7" \
		--entrypoint sh "$image" -c '
while :; do
	echo LISTEN
	# shellcheck disable=SC2086 # TLSOPT is several options
	ffmpeg -nostdin -hide_banner -loglevel error \
		-re -f lavfi -i "$PATTERN=size=1280x720:rate=25" \
		-re -f lavfi -i "sine=frequency=$TONE:sample_rate=48000" \
		-vf "$VF" \
		-c:v libx264 -preset veryfast -profile:v high -bf 2 -g 50 -keyint_min 50 -sc_threshold 0 \
		-b:v 2500k -maxrate 2500k -bufsize 5000k -pix_fmt yuv420p \
		-c:a aac -b:a 128k -ar 48000 -ac 2 \
		-f mpegts -listen 1 $TLSOPT "$PROTO://0.0.0.0:8000/src.ts"
	sleep 0.2
done' >/dev/null
}

# write_config <source ports...>
write_config() {
	local srcs="" p
	for p in "$@"; do
		srcs="$srcs${srcs:+,}{\"url\": \"http://127.0.0.1:$p/src.ts\"}"
	done
	cat >"$work/agent.json" <<JSON
{"listen": "127.0.0.1:$agent_port",
 "hls": {"dir": "$work/hls"},
 "channels": [{"id": "evid", "sources": [$srcs]}]}
JSON
}

# write_config_tls <port>: one HTTPS source, read by a worker process.
write_config_tls() {
	cat >"$work/agent.json" <<JSON
{"listen": "127.0.0.1:$agent_port",
 "hls": {"dir": "$work/hls"},
 "workers": {"binary": "$work/bin/iptv-worker", "runtime_dir": "$runtime", "ca_file": "$work/tls/cert.pem"},
 "channels": [{"id": "evid", "sources": [{"url": "https://127.0.0.1:$1/src.ts"}]}]}
JSON
}

start_agent() {
	"$work/bin/iptv-agent" -config "$work/agent.json" >>"$scn_dir/agent.log" 2>&1 &
	agent_pid=$!
	local i
	for i in $(seq 50); do
		if curl -fsS -m 1 "$agent_url/healthz" >/dev/null 2>&1; then
			return 0
		fi
		: "$i"
		sleep 0.2
	done
	log "agent did not come up; see agent.log"
	return 1
}

stop_agent() {
	if [ -n "$agent_pid" ]; then
		kill "$agent_pid" 2>/dev/null || true
		wait "$agent_pid" 2>/dev/null || true
		local i
		for i in $(seq 50); do # after an upgrade the agent is not this shell's child
			kill -0 "$agent_pid" 2>/dev/null || break
			: "$i"
			sleep 0.2
		done
		agent_pid=""
	fi
}

# start_client <ts|hls> <url>: records in a loop (a new part per connection)
# and writes ffmpeg's -progress lines, stamped, to <kind>.progress.
start_client() {
	docker run --rm --init --name "$prefix-$1" --label "$label" -v "$scn_dir:/work" \
		-e KIND="$1" -e URL="$2" --entrypoint sh "$image" -c '
trap "kill -INT \$p 2>/dev/null; wait \$p; exit 0" TERM INT
i=0
while :; do
	echo "EVENT connect $i"
	ffmpeg -nostdin -hide_banner -loglevel error -progress pipe:1 -stats_period 1 \
		-probesize 2M -analyzeduration 1M -i "$URL" -c copy -flush_packets 1 -f mpegts -y "/work/$KIND-$i.ts" 2>>"/work/$KIND.ffmpeg.log" &
	p=$!
	wait $p
	echo "EVENT exit $i $?"
	i=$((i + 1))
	sleep 0.5
done' | "$ev_tool" stamp >"$scn_dir/$1.progress" &
	pids="$pids $!"
}

begin() {
	"$ev_tool" poll -status "$agent_url/status.json" -hls "$agent_url/live/evid.m3u8" -channel evid \
		-sources "A=http://127.0.0.1:$port_a,B=http://127.0.0.1:$port_b" -out "$scn_dir/status.jsonl" &
	poll_pid=$!
	pids="$pids $poll_pid"
	ev start
	start_client ts "http://host.docker.internal:$agent_port/live/evid.ts"
	start_client hls "http://host.docker.internal:$agent_port/live/evid.m3u8"
}

finish() {
	ev stop
	docker stop -t 5 "$prefix-ts" "$prefix-hls" >/dev/null 2>&1 || true
	kill "$poll_pid" 2>/dev/null || true
	local p
	for p in $pids; do
		wait "$p" 2>/dev/null || true
	done
	pids=""
	stop_agent
	docker rm -f "$prefix-src-a" "$prefix-src-b" >/dev/null 2>&1 || true
}

last_active() { tail -n 1 "$scn_dir/status.jsonl" 2>/dev/null | jq -r '.active // ""' 2>/dev/null || true; }

run_steady() {
	start_source a "$port_a" testsrc2 1000 "A PRIMARY"
	write_config "$port_a"
	sleep 2
	start_agent
	begin
	sleep 30
	finish
}

run_pause() {
	start_source a "$port_a" testsrc2 1000 "A PRIMARY"
	write_config "$port_a"
	sleep 2
	start_agent
	begin
	sleep 15
	docker pause "$prefix-src-a" >/dev/null
	ev pause
	sleep 8
	docker unpause "$prefix-src-a" >/dev/null
	ev unpause
	sleep 22
	finish
}

run_switch() {
	start_source a "$port_a" testsrc2 1000 "A PRIMARY"
	start_source b "$port_b" testsrc 440 "B BACKUP"
	write_config "$port_a" "$port_b"
	sleep 2
	start_agent
	begin
	sleep 15
	ev primary_kill
	docker kill "$prefix-src-a" >/dev/null
	sleep 30
	docker start "$prefix-src-a" >/dev/null
	ev primary_start
	log "waiting up to ${switch_wait}s for the primary to take over again"
	local waited=0
	while [ "$waited" -lt "$switch_wait" ] && [ "$(last_active)" != A ]; do
		sleep 1
		waited=$((waited + 1))
	done
	sleep 15
	finish
}

run_restart() {
	start_source a "$port_a" testsrc2 1000 "A PRIMARY"
	write_config "$port_a"
	sleep 2
	start_agent
	begin
	sleep 15
	ev agent_kill
	stop_agent
	sleep 2
	start_agent
	ev agent_start
	sleep 28
	finish
}

run_upgrade() {
	make_test_cert
	start_source a "$port_a" testsrc2 1000 "A PRIMARY" tls
	write_config_tls "$port_a"
	sleep 2
	cp "$work/bin/iptv-agent" "$work/bin/iptv-agent-run" # the installed program
	"$work/bin/iptv-agent-run" -config "$work/agent.json" >>"$scn_dir/agent.log" 2>&1 &
	agent_pid=$!
	local i
	for i in $(seq 50); do
		curl -fsS -m 1 "$agent_url/healthz" >/dev/null 2>&1 && break
		: "$i"
		sleep 0.2
	done
	begin
	sleep 15
	# a new version replaces the program on disk, as a package update does
	cp "$work/bin/iptv-agent-next" "$work/bin/iptv-agent-run.new"
	mv "$work/bin/iptv-agent-run.new" "$work/bin/iptv-agent-run"
	ev upgrade_start
	local old=$agent_pid out
	out=$("$work/bin/iptv-agent-run" upgrade -config "$work/agent.json" 2>&1) || log "upgrade failed: $out"
	echo "$out" >"$scn_dir/upgrade.txt"
	agent_pid=$(echo "$out" | sed -n 's/.*pid \([0-9][0-9]*\).*/\1/p')
	ev upgrade_done "old $old new ${agent_pid:-none} $(echo "$out" | sed -n 's/.*version \(.*\)$/\1/p')"
	if [ -z "$agent_pid" ]; then
		agent_pid=$old
	fi
	sleep 25
	ev source_listens "$(docker logs "$prefix-src-a" 2>/dev/null | grep -c LISTEN)"
	finish
	stop_workers
}

# make_playout_files: three 7 s files in $work/playout-files, each labelled with its
# letter and its own clock: H.264 High with B-frames (GOP 1 s) and AAC.
make_playout_files() {
	mkdir -p "$work/playout-files"
	local n pat tone
	for n in a b c; do
		case $n in
		a) pat=testsrc2 tone=440 ;;
		b) pat=smptebars tone=660 ;;
		*) pat=testsrc tone=880 ;;
		esac
		docker run --rm --label "$label" -v "$work/playout-files:/out" --entrypoint ffmpeg "$image" -nostdin -hide_banner -loglevel error -y \
			-f lavfi -i "$pat=size=1280x720:rate=25" -f lavfi -i "sine=frequency=$tone:sample_rate=48000" -t 7 \
			-vf "drawtext=fontfile=$font:text='FILE $n  %{pts\\:hms}':x=30:y=h-100:fontsize=64:fontcolor=white:box=1:boxcolor=black@0.7" \
			-c:v libx264 -preset veryfast -profile:v high -bf 2 -g 25 -keyint_min 25 -sc_threshold 0 -pix_fmt yuv420p \
			-c:a aac -b:a 128k -ar 48000 -ac 2 -shortest -movflags +faststart "/out/$n.mp4"
	done
}

# run_playout: a 24/7 channel of the three files, looped (about two rounds);
# the agent runs in the FFmpeg image, so it can start FFmpeg.
run_playout() {
	make_playout_files
	cat >"$work/agent.json" <<JSON
{"listen": "0.0.0.0:$agent_port",
 "hls": {"dir": "$work/hls"},
 "workers": {"disabled": true},
 "ffmpeg": {"playout_root": "$work/playout-files", "runtime_dir": "$work/ffmpeg-run"},
 "channels": [{"id": "evid", "sources": [{"url": "playout:", "playout": {"files": [{"path": "a.mp4"}, {"path": "b.mp4"}, {"path": "c.mp4"}]}}]}]}
JSON
	docker run -d --name "$prefix-agent" --label "$label" -p "127.0.0.1:$agent_port:$agent_port" -v "$work:$work" \
		--entrypoint "$work/bin/iptv-agent-linux" "$image" -config "$work/agent.json" >/dev/null
	local i
	for i in $(seq 50); do
		curl -fsS -m 1 "$agent_url/healthz" >/dev/null 2>&1 && break
		: "$i"
		sleep 0.2
	done
	begin
	sleep 45
	ev ffmpeg_processes "$(curl -fsS -m 2 "$agent_url/metrics" | awk '$1 == "iptv_agent_ffmpeg_processes" {print $2}')"
	finish
	docker stop -t 5 "$prefix-agent" >/dev/null 2>&1 || true
	docker logs "$prefix-agent" >>"$scn_dir/agent.log" 2>&1 || true
	ev ffmpeg_left "$(find "$work/ffmpeg-run" -type f 2>/dev/null | wc -l | tr -d ' ')"
	docker rm -f "$prefix-agent" >/dev/null 2>&1 || true
}

# start_hls_source <name> <port> <pattern> <tone Hz> <caption> [aes]: FFmpeg writes a
# live HLS source into $work/hls-<name> (2 s TS segments, six in the playlist):
# with aes a master playlist of two variants (1280x720 at 2.5 Mbit/s and
# 640x360 at 0.6 Mbit/s) encrypted with AES-128 (a throwaway key), else one
# media playlist. FFmpeg is restarted every 20 s and appends to its playlist,
# which writes an EXT-X-DISCONTINUITY (its timestamps start again). The
# directory is served by `evidence serve` on the port (requests logged).
start_hls_source() {
	local dir=$work/hls-$1 aes=""
	mkdir -p "$dir"
	if [ "${6:-}" = aes ]; then
		aes=1
		openssl rand 16 >"$dir/key.bin"
		printf '/key.bin\n/out/key.bin\n' >"$dir/keyinfo"
	fi
	docker run -d --name "$prefix-src-$1" --label "$label" -v "$dir:/out" \
		-e PATTERN="$3" -e TONE="$4" -e AES="$aes" \
		-e VF="drawtext=fontfile=$font:text='$5 HLS  src %{pts\\:hms}':x=30:y=h-100:fontsize=64:fontcolor=white:box=1:boxcolor=black@0.7" \
		--entrypoint sh "$image" -c '
enc() {
	ffmpeg -nostdin -hide_banner -loglevel error -re -f lavfi -i "$PATTERN=size=1280x720:rate=25" \
		-re -f lavfi -i "sine=frequency=$TONE:sample_rate=48000" -t 20 \
		-c:v libx264 -preset veryfast -profile:v high -bf 2 -g 50 -keyint_min 50 -sc_threshold 0 -pix_fmt yuv420p \
		-c:a aac -b:a 128k -ar 48000 -ac 2 \
		-f hls -hls_time 2 -hls_list_size 6 -hls_flags delete_segments+append_list+omit_endlist "$@"
}
while :; do
	echo START
	if [ -n "$AES" ]; then
		enc -filter_complex "[0:v]$VF,split=2[a][b];[b]scale=640:360[b2]" -map "[a]" -map 1:a -map "[b2]" -map 1:a \
			-b:v:0 2500k -b:v:1 600k -hls_key_info_file /out/keyinfo -var_stream_map "v:0,a:0 v:1,a:1" \
			-master_pl_name master.m3u8 -hls_segment_filename "/out/v%v/s%d.ts" "/out/v%v/index.m3u8"
	else
		enc -vf "$VF" -b:v 2500k -hls_segment_filename /out/s%d.ts /out/index.m3u8
	fi
done' >/dev/null
	"$ev_tool" serve -addr "127.0.0.1:$2" -dir "$dir" -log "$scn_dir/requests-$1.log" &
	serve_pids="$serve_pids $!"
}

# run_hls_source: two HLS sources, A (primary: master playlist, AES-128) and B
# (backup), both restarting their FFmpeg every 20 s (a discontinuity each
# time). 50 s in, A's FFmpeg is frozen (`docker pause`) while its server keeps
# answering: its playlist stops advancing, which is the HLS stall.
run_hls_source() {
	start_hls_source a "$port_a" testsrc2 1000 "A PRIMARY" aes
	start_hls_source b "$port_b" testsrc 440 "B BACKUP"
	cat >"$work/agent.json" <<JSON
{"listen": "127.0.0.1:$agent_port",
 "hls": {"dir": "$work/hls"},
 "channels": [{"id": "evid", "sources": [{"url": "http://127.0.0.1:$port_a/master.m3u8"}, {"url": "http://127.0.0.1:$port_b/index.m3u8"}]}]}
JSON
	local i na nb
	for i in $(seq 60); do # three segments in both playlists
		na=$(grep -c '^s' "$work/hls-a/v0/index.m3u8" 2>/dev/null || true)
		nb=$(grep -c '^s' "$work/hls-b/index.m3u8" 2>/dev/null || true)
		if [ "${na:-0}" -ge 3 ] && [ "${nb:-0}" -ge 3 ]; then
			break
		fi
		: "$i"
		sleep 0.5
	done
	start_agent
	begin
	sleep 50
	docker pause "$prefix-src-a" >/dev/null
	ev primary_freeze
	sleep 25
	ev requests_a "$(awk '{n[$2]++} END {printf "master %d v0 %d v1 %d key %d", n["/master.m3u8"], n["/v0/index.m3u8"], n["/v1/index.m3u8"], n["/key.bin"]}' "$scn_dir/requests-a.log")"
	ev source_starts "$(docker logs "$prefix-src-a" 2>/dev/null | grep -c START)"
	docker unpause "$prefix-src-a" >/dev/null 2>&1 || true
	finish
	stop_serve
}

# make_test_cert: a throwaway certificate for 127.0.0.1 in $work/tls.
make_test_cert() {
	openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=127.0.0.1" -addext "subjectAltName=IP:127.0.0.1" \
		-keyout "$work/tls/key.pem" -out "$work/tls/cert.pem" >/dev/null 2>&1
	chmod 0644 "$work/tls/key.pem" # read by the source container; a throwaway test key
}

# run_hls_audio: A (primary) is a master playlist whose audio is a separate
# rendition (EXT-X-MEDIA TYPE=AUDIO with a URI; FFmpeg -var_stream_map with
# an audio group): a black picture with a white flash and a 1 kHz beep at
# every whole second of the source's clock, so the recordings show the A/V
# sync. A's FFmpeg is restarted every 20 s three media sequence numbers
# before its last segment, with new segment names and without a
# discontinuity tag (a small sequence reset). B (backup) is an HTTP media
# playlist whose segment URLs are HTTPS (-hls_base_url), served on port C:
# the agent moves it to a worker. 60 s in, A's FFmpeg is frozen.
run_hls_audio() {
	make_test_cert
	local dir=$work/hls-a
	mkdir -p "$dir" "$work/hls-b"
	docker run -d --name "$prefix-src-a" --label "$label" -v "$dir:/out" \
		-e VF="drawbox=x=0:y=0:w=iw:h=ih:color=white:t=fill:enable='lt(mod(t,1),0.04)',drawtext=fontfile=$font:text='A PRIMARY  audio rendition  src %{pts\\:hms}':x=30:y=h-100:fontsize=48:fontcolor=white:box=1:boxcolor=black@0.7" \
		--entrypoint sh "$image" -c '
k=0 start=0
while :; do
	echo "START $start"
	ffmpeg -nostdin -hide_banner -loglevel error -re -f lavfi -i "color=c=black:size=1280x720:rate=25" \
		-re -f lavfi -i "aevalsrc=exprs='\''if(lt(mod(t,1),0.1),0.5*sin(2*PI*1000*t),0)'\'':s=48000" -t 20 \
		-map 0:v -map 1:a -vf "$VF" \
		-c:v libx264 -preset veryfast -profile:v high -bf 2 -g 50 -keyint_min 50 -sc_threshold 0 -pix_fmt yuv420p -b:v 2000k \
		-c:a aac -b:a 128k -ar 48000 -ac 2 \
		-f hls -hls_time 2 -hls_list_size 6 -hls_flags delete_segments+omit_endlist -start_number "$start" \
		-master_pl_name master.m3u8 -var_stream_map "v:0,agroup:aud a:0,agroup:aud,default:yes,language:eng" \
		-hls_segment_filename "/out/%v/r${k}_%d.ts" "/out/%v/index.m3u8"
	k=$((k + 1))
	start=$((start + 7))
done' >/dev/null
	docker run -d --name "$prefix-src-b" --label "$label" -v "$work/hls-b:/out" \
		-e VF="drawtext=fontfile=$font:text='B BACKUP  HTTPS segments  src %{pts\\:hms}':x=30:y=h-100:fontsize=48:fontcolor=white:box=1:boxcolor=black@0.7" \
		-e BASE="https://127.0.0.1:$port_c/" --entrypoint sh "$image" -c '
ffmpeg -nostdin -hide_banner -loglevel error -re -f lavfi -i "testsrc=size=1280x720:rate=25" \
	-re -f lavfi -i "sine=frequency=440:sample_rate=48000" -vf "$VF" \
	-c:v libx264 -preset veryfast -profile:v high -bf 2 -g 50 -keyint_min 50 -sc_threshold 0 -pix_fmt yuv420p -b:v 2000k \
	-c:a aac -b:a 128k -ar 48000 -ac 2 \
	-f hls -hls_time 2 -hls_list_size 6 -hls_flags delete_segments+omit_endlist -hls_base_url "$BASE" \
	-hls_segment_filename /out/s%d.ts /out/index.m3u8' >/dev/null
	"$ev_tool" serve -addr "127.0.0.1:$port_a" -dir "$dir" -log "$scn_dir/requests-a.log" &
	serve_pids="$serve_pids $!"
	"$ev_tool" serve -addr "127.0.0.1:$port_b" -dir "$work/hls-b" -log "$scn_dir/requests-b.log" &
	serve_pids="$serve_pids $!"
	"$ev_tool" serve -addr "127.0.0.1:$port_c" -dir "$work/hls-b" -log "$scn_dir/requests-c.log" \
		-cert "$work/tls/cert.pem" -key "$work/tls/key.pem" &
	serve_pids="$serve_pids $!"
	cat >"$work/agent.json" <<JSON
{"listen": "127.0.0.1:$agent_port",
 "hls": {"dir": "$work/hls"},
 "workers": {"binary": "$work/bin/iptv-worker", "runtime_dir": "$runtime", "ca_file": "$work/tls/cert.pem"},
 "channels": [{"id": "evid", "sources": [{"url": "http://127.0.0.1:$port_a/master.m3u8"}, {"url": "http://127.0.0.1:$port_b/index.m3u8"}]}]}
JSON
	local i na nb
	for i in $(seq 60); do # three segments in both playlists
		na=$(grep -c '^r' "$dir/1/index.m3u8" 2>/dev/null || true)
		nb=$(grep -c '^https' "$work/hls-b/index.m3u8" 2>/dev/null || true)
		if [ "${na:-0}" -ge 3 ] && [ "${nb:-0}" -ge 3 ]; then
			break
		fi
		: "$i"
		sleep 0.5
	done
	start_agent
	begin
	sleep 60
	docker pause "$prefix-src-a" >/dev/null
	ev primary_freeze
	sleep 25
	ev requests_a "$(awk '{n[$2]++; if ($2 ~ /^\/1\/r.*\.ts$/) a++} END {printf "master %d video %d audio %d audio_segments %d", n["/master.m3u8"], n["/0/index.m3u8"], n["/1/index.m3u8"], a}' "$scn_dir/requests-a.log")"
	ev requests_b "$(awk '/\.m3u8$/ {p++} END {printf "playlist %d", p}' "$scn_dir/requests-b.log") $(awk '/\.ts$/ {s++} END {printf "https_segments %d", s}' "$scn_dir/requests-c.log")"
	ev workers "$(curl -fsS -m 2 "$agent_url/status.json" | jq '[.workers // [] | .[] | .sessions] | add // 0')"
	ev source_starts "$(docker logs "$prefix-src-a" 2>/dev/null | grep -c START)"
	docker unpause "$prefix-src-a" >/dev/null 2>&1 || true
	finish
	stop_serve
	stop_workers
}

stop_serve() {
	local p
	for p in $serve_pids; do
		kill "$p" 2>/dev/null || true
		wait "$p" 2>/dev/null || true
	done
	serve_pids=""
}

# analyze: packets, decode errors and durations of every part (in hls-audio
# also the times of its flashes and beeps), and one frame mosaic per client.
analyze() {
	local start stop dur every rows
	start=$(awk '$2 == "start" {print $1; exit}' "$scn_dir/events.log")
	stop=$(awk '$2 == "stop" {print $1; exit}' "$scn_dir/events.log")
	dur=$(((stop - start) / 1000))
	every=$(((dur + 29) / 30))
	[ "$every" -ge 2 ] || every=2
	rows=$(((dur / every + 5) / 6))
	echo "${scn}_mosaic_every=$every" >>"$work/meta.txt"
	docker run --rm --label "$label" -v "$scn_dir:/work" -v "$out:/out" -w /work \
		-e SCN="$scn" -e VF="setpts=PTS-STARTPTS,fps=1/$every,drawtext=fontfile=$font:text='rec %{pts\\:hms}':x=w-tw-24:y=24:fontsize=80:fontcolor=white:box=1:boxcolor=black@0.7,scale=320:-2,tile=6x$rows" \
		--entrypoint sh "$image" -c '
for k in ts hls; do
	: >"$k.list"
	for f in $(ls "$k"-*.ts 2>/dev/null | sort -t- -k2 -n); do
		[ -s "$f" ] || continue
		b=${f%.ts}
		ffprobe -v error -show_entries packet=codec_type,dts_time,flags -of csv=p=0 "$f" >"$b.pkt.csv"
		ffmpeg -nostdin -v error -i "$f" -f null - 2>"$b.err.txt"
		ffprobe -v error -show_entries format=duration -of csv=p=0 "$f" >"$b.dur.txt"
		if [ "$SCN" = hls-audio ]; then # A/V sync: when the flashes and the beeps start
			ffprobe -v error -f lavfi -i "movie=$f,blackdetect=d=0:pix_th=0.5:pic_th=0.9[out0]" \
				-show_entries frame_tags=lavfi.black_start,lavfi.black_end -of compact=p=0 | grep . >"$b.flash.txt" || :
			ffprobe -v error -f lavfi -i "amovie=$f,silencedetect=n=-30dB:d=0.05[out0]" \
				-show_entries frame_tags=lavfi.silence_end -of csv=p=0 >"$b.beep.txt" || :
		fi
		echo "file '\''$f'\''" >>"$k.list"
	done
	if [ -s "$k.list" ]; then
		ffmpeg -nostdin -v error -f concat -safe 0 -i "$k.list" -an -vf "$VF" -frames:v 1 -y "/out/$SCN-$k.png" ||
			echo "mosaic failed: $k" >&2
	fi
done'
}

for scn in $scenarios; do
	case $scn in
	steady | pause | switch | restart | upgrade | playout | hls-source | hls-audio) ;;
	*) log "unknown scenario: $scn"; exit 2 ;;
	esac
	scn_dir=$work/$scn
	mkdir -p "$scn_dir"
	log "scenario $scn"
	"run_${scn//-/_}"
	log "analysing $scn"
	analyze
done

log "writing the report"
if "$ev_tool" report -work "$work" -out "$out"; then
	log "done: $out/report.md"
else
	status=$?
	log "done with failures (status $status): $out/report.md"
	exit "$status"
fi
