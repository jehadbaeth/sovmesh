#!/bin/bash
# detourtest.sh MESH_BINARY: a device at home has reached the hub over the
# public address, for example because the Wi-Fi was still waking up. It has to
# go back to the short way by itself. Private namespaces, no root.
[ -n "$INSIDE" ] || INSIDE=1 exec unshare -Urnm --pid --fork --kill-child --mount-proc "$0" "$(realpath "$1")" "$(mktemp -d)"
M=$1; W=$2; cd "$W" || exit 1; fail=0; trap 'rm -rf "$W"' EXIT
mount -t tmpfs tmpfs /run && mkdir -p /run/netns
ok() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; fail=1; fi; }
in_() { local n=$1; shift; ip netns exec "$n" "$@"; }
soon() { local end=$((SECONDS + $1)); shift; while [ $SECONDS -lt $end ]; do "$@" && return 0; sleep 0.1; done; return 1; }
ip link add sw type bridge; ip link set sw up
for x in hub:14 a:2 router:1; do n=${x%:*}; ip netns add $n; in_ $n ip link set lo up; ip link add p$n type veth peer name eth0 netns $n; ip link set p$n master sw up; in_ $n ip addr add 192.168.5.${x#*:}/24 dev eth0; in_ $n ip link set eth0 up; done
for n in hub a; do "$M" genkey $n.key > $n.pub; done
# 203.0.113.7 is the public address. The router sends packets for it back into the home, as its own.
in_ router ip addr add 203.0.113.7/32 dev eth0; in_ a ip route add 203.0.113.7 via 192.168.5.1
cat > relay.py <<'P'
import select, socket
out = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); out.bind(("203.0.113.7", 51900)); home = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); home.bind(("192.168.5.1", 42000)); a = None
while True:
    for s in select.select([out, home], [], [])[0]:
        d, f = s.recvfrom(2000)
        if s is out: a = f; home.sendto(d, ("192.168.5.14", 51900))
        elif a: out.sendto(d, a)
P
ip netns exec router python3 relay.py & R=$!
echo "{\"id\":2,\"hub_key\":\"$(cat hub.pub)\",\"hub_addrs\":[\"192.168.5.14:51900\",\"203.0.113.7:51900\"]}" > a.json
in_ hub tc qdisc add dev eth0 clsact; in_ hub tc filter add dev eth0 ingress pref 1 protocol ip u32 match ip src 192.168.5.2/32 match ip protocol 17 0xff action drop
in_ hub setpriv --bounding-set=-all,+net_admin --inh-caps=-all "$M" hub -key hub.key -devices "2=a=$(cat a.pub)" -tun mesh0 > hub.log 2>&1 &
in_ a setpriv --bounding-set=-all,+net_admin --inh-caps=-all "$M" node -key a.key -state a.json -tun mesh0 > a.log 2>&1 &
soon 15 in_ a ping -c 1 -W 1 10.77.0.1 >/dev/null 2>&1; ok $? "connected the long way"
sleep 3; ! grep -q 'short way' a.log; ok $? "and it stays there while the short way is closed"
in_ hub tc filter del dev eth0 ingress pref 1; soon 25 grep -q 'short way' a.log; ok $? "the short way is found: $(grep 'short way' a.log | cut -d' ' -f3-)"
sleep 4; kill $R
in_ a ping -c 20 -i 0.1 -W 1 10.77.0.1 | grep -q ' 0% packet loss'; ok $? "nothing takes the long way any more"
[ $fail = 0 ] || { tail -20 a.log; tail -5 hub.log; }
exit $fail
