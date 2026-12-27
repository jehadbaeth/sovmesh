#!/bin/bash
# nettest.sh MESH_BINARY: tests -tun with the kernel's network stack. Everything
# runs in private namespaces. It needs no root and does not touch the system.
#
# Three machines share two networks: hub (1), a (2) and b (3).
[ -n "$INSIDE" ] || INSIDE=1 exec unshare -Urnm --pid --fork --kill-child --mount-proc "$0" "$(realpath "$1")" "$(mktemp -d)"
M=$1; W=$2; cd "$W" || exit 1; fail=0
trap 'rm -rf "$W"' EXIT
mount -t tmpfs tmpfs /run && mkdir -p /run/netns
ok() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; fail=1; fi; }
in_() { local n=$1; shift; ip netns exec "$n" "$@"; }
plain() { local n=$1; shift; ip netns exec "$n" setpriv --bounding-set=-all --inh-caps=-all "$@"; } # no rights at all
for b in 0 1; do ip link add sw$b type bridge; ip link set sw$b up; done
for x in hub:1 a:2 b:3; do n=${x%:*} i=${x#*:}
  ip netns add $n; in_ $n ip link set lo up
  for b in 0 1; do
    ip link add p$n$b type veth peer name eth$b netns $n; ip link set p$n$b master sw$b up
    in_ $n ip addr add 10.$((b+1)).0.$i/24 dev eth$b; in_ $n ip link set eth$b up
  done
  [ $n = a ] && continue # here the program creates the interface
  in_ $n ip tuntap add dev mesh0 mode tun user 0
  in_ $n ip addr add 10.77.0.$i/24 dev mesh0; in_ $n ip link set mesh0 mtu 1280 up
done
for n in hub a b; do "$M" genkey $n.key > $n.pub; done
hubcmd() { plain hub "$M" hub -key hub.key -devices "2=a=$(cat a.pub),3=b=$(cat b.pub)" -tun mesh0 >> hub.log 2>&1 & HUB=$!; }
hubcmd
for x in a:2 b:3; do n=${x%:*}
  echo "{\"id\":${x#*:},\"hub_key\":\"$(cat hub.pub)\",\"hub_addrs\":[\"10.1.0.1:51900\",\"10.2.0.1:51900\"]}" > $n.json
done
plain a timeout 3 "$M" node -key a.key -state a.json -tun mesh0 2>&1 | grep -q 'needs CAP_NET_ADMIN'; ok $? "without the right to create the interface: clear message"
[ -z "$(in_ a ip -br link show mesh0 2>/dev/null)" ]; ok $? "and nothing left behind"
ip netns exec a setpriv --bounding-set=-all,+net_admin --inh-caps=-all "$M" node -key a.key -state a.json -tun mesh0 -status 127.0.0.1:7701 > a.log 2>&1 & NA=$!
plain b "$M" node -key b.key -state b.json -tun mesh0 -status 127.0.0.1:7701 > b.log 2>&1 &
path() { in_ a curl -s -m 2 http://127.0.0.1:7701/status | python3 -c 'import json,sys; print([p["path"] for p in json.load(sys.stdin)["peers"] if p["id"]==3][0])' 2>/dev/null; }
until_() { local want=$1 i; for i in $(seq "$2"); do [ "$(path)" = "$want" ] && return 0; sleep 0.1; done; return 1; }

sleep 1.5
[ "$(in_ a ip -br addr show mesh0 | awk '{print $3}') $(in_ a cat /sys/class/net/mesh0/mtu)" = "10.77.0.2/24 1280" ]; ok $? "a has created its interface with that right alone"
if grep -qw bbr /proc/sys/net/ipv4/tcp_available_congestion_control; then
  in_ a ip route show dev mesh0 | grep -q 'congctl bbr'; ok $? "BBR is set for the mesh: $(in_ a ip route show dev mesh0)"
  [ "$(in_ a cat /proc/sys/net/ipv4/tcp_congestion_control)" = cubic ] && ! in_ a ip route show dev eth0 | grep -q congctl; ok $? "and only there"
fi
in_ a ping -c 3 -i 0.2 -W 1 10.77.0.1 >/dev/null; ok $? "a reaches the hub"
in_ a ping -c 5 -i 0.1 -W 1 10.77.0.3 >/dev/null; ok $? "a reaches b, path $(path)"
until_ direct 100; ok $? "a and b go direct"
in_ a ping -c 20 -i 0.05 -W 1 10.77.0.3 | grep -q ' 0% packet loss'; ok $? "no loss on the direct path"

cat > srv.py <<'PY'
import socket, hashlib, sys
s = socket.create_server(("10.77.0.3", 5000))
while True:
    c, _ = s.accept(); h = hashlib.sha256(); n = 0
    while n < int(sys.argv[1]):
        d = c.recv(65536)
        if not d: break
        h.update(d); n += len(d)
    c.sendall(h.hexdigest().encode()); c.close()
PY
cat > cli.py <<'PY'
import socket, hashlib, os, sys, time
size, rate = int(sys.argv[1]), float(sys.argv[2]) * 1e6
c = socket.create_connection(("10.77.0.3", 5000), 5); c.settimeout(20)
h, n, t, worst = hashlib.sha256(), 0, time.time(), 0
while n < size:
    d = os.urandom(min(65536, size - n)); s = time.time(); c.sendall(d); worst = max(worst, time.time() - s)
    h.update(d); n += len(d)
    if rate: time.sleep(max(0, t + n * 8 / rate - time.time()))
ok = c.recv(100).decode() == h.hexdigest(); s = time.time() - t
print(f"{n/1e6:.0f} MB in {s:.1f} s, {n*8/1e6/s:.0f} Mbit/s, longest wait {worst:.1f} s, content {'ok' if ok else 'WRONG'}")
sys.exit(not ok)
PY
until_way() { local i; for i in $(seq "$2"); do grep -aq "Using $1" a.log && return 0; sleep 0.1; done; return 1; }
if in_ a tc qdisc add dev eth0 root netem loss 15% 2>/dev/null && in_ hub tc qdisc add dev eth0 root netem loss 15%; then
  sleep 12; until_way eth1 200; ok $? "15 % loss on network 1, a goes to network 2: $(grep -ao 'eth0 loses.*' a.log | tail -1)"
  in_ a ping -c 100 -i 0.02 -W 1 10.77.0.1 | grep -q ' 0% packet loss'; ok $? "no loss to the hub after that"
  in_ a tc qdisc del dev eth0 root; in_ hub tc qdisc del dev eth0 root; : > a.log
  ip netns exec a ping -i 0.05 -W 1 10.77.0.1 > cut.out & P=$!
  sleep 0.5; in_ hub ip link set eth1 down; until_way eth0 80; ok $? "network 2 goes silent: $(grep -ao 'eth1 loses.*' a.log | tail -1)"
  sleep 1; kill -INT $P; wait $P; echo "      pings during that: $(grep transmitted cut.out)"
  in_ hub ip link set eth1 up
else echo "      no netem here, loss test skipped"; fi
N=50000000; in_ b python3 srv.py $N & sleep 0.5
r=$(in_ a python3 cli.py $N 0 2>&1 | tail -1; exit ${PIPESTATUS[0]}); ok $? "one TCP connection: $r"

in_ a python3 cli.py $N 40 > roam.out 2>&1 & T=$!
sleep 3; in_ b ip link set eth0 down; wait $T; ok $? "b loses its first network during a transfer: $(tail -1 roam.out)"
until_ direct 200; ok $? "direct again over the second network"
# Network 2 is the slow one. After the return to network 1, traffic has to go there.
in_ a python3 cli.py $N 40 > back.out 2>&1 & T=$!
sleep 2; in_ b ip link set eth0 up; wait $T; ok $? "b gets its first network back during a transfer: $(tail -1 back.out)"
until_ direct 200; sleep 1
cnt() { in_ b awk -v i="$1:" '$1==i{print $2+$10}' /proc/net/dev; }
x=$(cnt eth0) y=$(cnt eth1); in_ a python3 cli.py $N 0 >/dev/null; x=$(( ($(cnt eth0)-x)/1000000 )) y=$(( ($(cnt eth1)-y)/1000000 ))
echo "      traffic of b after the return: $x MB on network 1, $y MB on network 2"

kill $HUB; wait $HUB 2>/dev/null
in_ a python3 cli.py $N 40 > nohub.out 2>&1; ok $? "transfer without the hub: $(tail -1 nohub.out)"
hubcmd; sleep 9
kill $HUB; wait $HUB 2>/dev/null; hubcmd; t=$(date +%s%N)
until in_ a ping -c 1 -W 0.2 10.77.0.1 >/dev/null; do :; done; t=$(( ($(date +%s%N)-t)/1000000 ))
# This hub keeps no secrets, so the device also has to find out that there is none any more.
[ $t -lt 9000 ]; ok $? "hub restarted, reachable again after $t ms"
in_ a ping -c 2 -i 0.3 -W 1 10.77.0.1 >/dev/null; ok $? "hub back after a restart"

in_ a ip route add 10.2.0.1/32 dev mesh0 2>/dev/null; before=$(in_ hub cat /proc/net/dev | awk '/mesh0/{print $3}')
in_ a ping -c 2 -i 0.2 -W 1 -I 10.77.0.2 10.2.0.1 >/dev/null; [ $? != 0 ]; ok $? "a cannot reach the network behind the hub"
in_ a ip route del 10.2.0.1/32 dev mesh0
for _ in {1..30}; do in_ b ping -c 1 -W 0.5 10.77.0.1 >/dev/null && break; done # the hub was away for b too
in_ b ip link set mesh0 down; sleep 1; in_ b ip link set mesh0 up; sleep 1
in_ a ping -c 3 -i 0.2 -W 1 10.77.0.3 >/dev/null; ok $? "interface switched off and on"
pgrep -c -f "$M" | grep -q '^[3-9]'; ok $? "no program has crashed"
kill $NA; sleep 0.5; [ -z "$(in_ a ip -br link show mesh0 2>/dev/null)" ]; ok $? "interface gone when the program ends"
if [ $fail != 0 ]; then for n in hub a b; do echo "--- $n"; tail -15 $n.log; done; fi
exit $fail
