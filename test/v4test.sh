#!/bin/bash
# v4test.sh: does the network check see that a network has no IPv4? Runs in a
# private namespace, needs no root and does not touch the system.
cd "$(dirname "$0")/.." && T=$(mktemp -d) && trap 'rm -rf "$T"' EXIT && go test -c -o "$T/t" ./engine || exit 1
unshare -Urn bash -c '
  ip link set lo up; ip link add eth0 type dummy; ip link set eth0 up
  ip addr add 2001:db8::2/64 dev eth0 nodad; ip route add default via 2001:db8::1
  ask() { WANT_V4=$1 "$0" -test.run "^TestHasV4$" >/dev/null && echo "ok    $2" || { echo "FAIL  $2"; exit 1; }; }
  ask no "only IPv6"
  ip addr add 169.254.7.7/16 dev eth0; ask no "only an address the device gave itself"
  ip addr add 192.168.0.5/24 dev eth0; ip route add default via 192.168.0.1; ask yes "an IPv4 address and a router"
' "$T/t"
