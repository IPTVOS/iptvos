#!/bin/sh
# Network chaos profiles for bench runs (plan 21 §16): delay, jitter, loss and
# a bandwidth cap with tc netem on one interface. Run as root on the machine
# whose traffic should suffer (a load generator, a stream server or the test
# source host); "clear" removes it again.
#
#   scripts/bench/netem.sh <interface> <profile|clear|show>
#
# Profiles: wan (40 ms ± 10 ms, 0.1 % loss), lossy (20 ms, 2 % loss),
# far (150 ms ± 30 ms, 0.5 % loss), cap100 (100 Mbit/s with 20 ms),
# or "custom" with NETEM="delay 30ms loss 1%" in the environment.
# Needs iproute2 (tc) and the sch_netem module.
set -eu

dev=${1:?usage: scripts/bench/netem.sh <interface> <wan|lossy|far|cap100|custom|clear|show>}
profile=${2:?usage: scripts/bench/netem.sh <interface> <profile|clear|show>}

case $profile in
wan) spec="delay 40ms 10ms distribution normal loss 0.1%" ;;
lossy) spec="delay 20ms loss 2%" ;;
far) spec="delay 150ms 30ms distribution normal loss 0.5%" ;;
cap100) spec="delay 20ms rate 100mbit" ;;
custom) spec=${NETEM:?custom needs NETEM} ;;
clear)
	tc qdisc del dev "$dev" root 2>/dev/null || true
	echo "netem: cleared on $dev"
	exit 0
	;;
show)
	tc qdisc show dev "$dev"
	exit 0
	;;
*)
	echo "unknown profile: $profile" >&2
	exit 2
	;;
esac
# shellcheck disable=SC2086 # the spec is several tc arguments
tc qdisc replace dev "$dev" root netem $spec
echo "netem: $profile on $dev ($spec)"
