#!/bin/bash
# abusetest.sh MESH_BINARY: what a guest may try against the hub and against
# other devices with a limit, with real systems. Private namespaces, no root.
[ -n "$INSIDE" ] || INSIDE=1 exec unshare -Urnm --pid --fork --kill-child --mount-proc "$0" "$(realpath "$1")" "$(mktemp -d)"
M=$1; W=$2; cd "$W" || exit 1; fail=0; trap 'rm -rf "$W"' EXIT
mount -t tmpfs tmpfs /run && mkdir -p /run/netns
ok() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; fail=1; fi; }
in_() { local n=$1; shift; ip netns exec "$n" "$@"; }
mesh() { local n=$1 c=$2; shift 2; "$M" "$c" -socket "$W/$n.sock" "$@"; }
soon() { local end=$((SECONDS + $1)); shift; while [ $SECONDS -lt $end ]; do "$@" && return 0; sleep 0.1; done; return 1; }
start() { mkdir -p $1; in_ $1 "$M" run -dir "$W/$1" -socket "$W/$1.sock" >> $1.log 2>&1 & for _ in {1..50}; do mesh $1 status >/dev/null 2>&1 && return; sleep 0.1; done; }
ip link add sw type bridge; ip link set sw up
for x in hub:1 pc:2 tv:3 cam:4 guest:5; do n=${x%:*}
  ip netns add $n; in_ $n ip link set lo up; ip link add p$n type veth peer name eth0 netns $n
  ip link set p$n master sw up; in_ $n ip addr add 192.168.5.${x#*:}/24 brd + dev eth0; in_ $n ip link set eth0 up; start $n
done
mesh hub init >/dev/null
for n in pc tv cam; do mesh $n join "$(mesh hub add $n | grep -o 'mesh1-.*')" >/dev/null; done
mesh guest join "$(mesh hub add -only 'pc:8096 home' guest | grep -o 'mesh1-.*')" >/dev/null
mesh hub access tv none; mesh hub access cam hub:7; mesh hub share home on
soon 15 in_ guest ping -c 1 -W 1 10.77.0.2 >/dev/null; ok $? "the guest is in"
cat > srv.py <<'P'
import socket, threading
def udp(port):
    u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); u.bind(("", port))
    while True: d, a = u.recvfrom(999); print("UDP", port, "from", a[0], flush=True); u.sendto(b"answer", a)
def tcp(port):
    t = socket.create_server(("", port))
    while True: c, a = t.accept(); print("TCP", port, "from", a[0], flush=True); c.close()
for f, p in ((udp, 5353), (tcp, 22), (tcp, 8096)): threading.Thread(target=f, args=(p,)).start()
P
for n in hub pc tv cam; do in_ $n python3 srv.py > srv.$n 2>&1 & done
cat > try.py <<'P'
import socket, struct, sys
to = sys.argv[1]
def one(kind, port):
    s = socket.socket(socket.AF_INET, kind); s.settimeout(1)
    try:
        s.connect((to, port))
        if kind == socket.SOCK_DGRAM: s.send(b"x"); s.recv(99)
        return True
    except OSError: return False
def sum16(b):
    s = sum(struct.unpack("!%dH" % (len(b) // 2), b)); s = (s & 0xffff) + (s >> 16); return ~((s & 0xffff) + (s >> 16)) & 0xffff
def pieces(port):  # the first piece of the SYN is too short to show its flags
    me = "10.77.0.5"; r = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_RAW); a = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_TCP); a.settimeout(1)
    t = struct.pack("!HHIIBBHHH", 4444, port, 1, 0, 0x50, 2, 999, 0, 0); ph = socket.inet_aton(me) + socket.inet_aton(to) + struct.pack("!HH", 6, 20)
    t = t[:16] + struct.pack("!H", sum16(ph + t)) + t[18:]
    for at, part in ((0, t[:8]), (1, t[8:])): r.sendto(struct.pack("!BBHHHBBH4s4s", 0x45, 0, 20 + len(part), 77, at | (0x2000 if at == 0 else 0), 64, 6, 0, socket.inet_aton(me), socket.inet_aton(to)) + part, (to, 0))
    try:
        while True:
            p, f = a.recvfrom(99)
            if f[0] == to and p[33] & 0x12 == 0x12: return True
    except OSError: return False
print(*[n for n, y in (("udp", one(socket.SOCK_DGRAM, 5353)), ("ssh", one(socket.SOCK_STREAM, 22)), ("web", one(socket.SOCK_STREAM, 8096)), ("pieces", pieces(22))) if y])
P
for x in 1:hub 3:tv 4:cam; do r=$(in_ guest python3 try.py 10.77.0.${x%:*}); [ -z "$r" ]; ok $? "the guest cannot reach ${x#*:} $r"; done
[ "$(in_ guest python3 try.py 10.77.0.2)" = web ]; ok $? "of the pc only the one page"
[ ! -s srv.hub ] && [ ! -s srv.tv ] && [ ! -s srv.cam ]; ok $? "nothing has arrived there, not even without an answer $(cat srv.hub srv.tv srv.cam)"
# From another network, so that the home network is reached through the hub.
in_ guest ip addr flush dev eth0; in_ hub ip addr add 192.168.6.1/24 dev eth0; in_ guest ip addr add 192.168.6.5/24 dev eth0; in_ guest ip route add default via 192.168.6.1; mesh guest use home on
soon 40 sh -c "ip netns exec guest python3 -c 'import socket; socket.create_connection((\"192.168.5.2\", 22), 1)' 2>/dev/null"; ok $? "through home the guest reaches the network there"
! in_ guest python3 -c 'import socket; socket.create_connection(("192.168.5.1", 22), 2)' 2>/dev/null; ok $? "but not the hub itself"
cat > flood.py <<'P'
import socket, time
u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); n = 0; s = time.time()
while time.time() - s < 45:
    for _ in range(30):
        try: u.sendto(b"", ("10.77.0.%d" % (100 + (n >> 16)), 1 + n % 65535))
        except OSError: pass
        n += 1
    time.sleep(max(0, s + n / 3000 - time.time()))
P
soon 15 in_ guest ping -c 1 -W 1 10.77.0.2 >/dev/null; ok $? "the guest is still connected"
ip netns exec guest python3 flood.py & F=$!
sleep 38; lost=$(in_ pc ping -c 50 -i 0.1 -W 1 10.77.0.1 | grep -o '[0-9.]*% packet loss'); [ "$lost" = "0% packet loss" ]; ok $? "3000 refused packets a second do not disturb the others: $lost"
kill $F 2>/dev/null
exit $fail
