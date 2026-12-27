#!/bin/bash
# hometest.sh MESH_BINARY: internet through home, and the network at home. A
# home, a hotel and an internet in private namespaces. It needs no root.
[ -n "$INSIDE" ] || INSIDE=1 exec unshare -Urnm --pid --fork --kill-child --mount-proc "$0" "$(realpath "$1")" "$(mktemp -d)"
M=$1; W=$2; cd "$W" || exit 1; fail=0; trap 'rm -rf "$W"' EXIT
mount -t tmpfs tmpfs /run && mkdir -p /run/netns
ok() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; fail=1; fi; }
in_() { local n=$1; shift; ip netns exec "$n" "$@"; }
mesh() { local n=$1 c=$2; shift 2; "$M" "$c" -socket "$W/$n.sock" "$@"; }
start() { mkdir -p $1; ip netns exec $1 sh -c "mount --bind $W/resolv.$1 /etc/resolv.conf; exec setpriv --bounding-set=-all,+net_admin --inh-caps=-all $M run -dir $W/$1 -socket $W/$1.sock" >> $1.log 2>&1 & eval "P_$1=$!"; for _ in {1..50}; do mesh $1 status >/dev/null 2>&1 && return; sleep 0.1; done; }
soon() { local end=$((SECONDS + 12)); while [ $SECONDS -lt $end ]; do "$@" && return 0; sleep 0.1; done; return 1; }
# router: home 192.168.5.0/24, hotel 192.168.7.0/24, internet 203.0.113.0/24
for n in router hub printer pc net; do ip netns add $n; in_ $n ip link set lo up; done
in_ hub sysctl -qw net.ipv4.ping_group_range="0 0"
in_ router sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1
for x in home:5 hotel:7 wan:0; do ip link add br-${x%:*} type bridge; ip link set br-${x%:*} up; ip link add r${x%:*} type veth peer name ${x%:*} netns router; ip link set r${x%:*} master br-${x%:*} up; in_ router ip link set ${x%:*} up; done
in_ router ip addr add 192.168.5.1/24 dev home; in_ router ip addr add 192.168.7.1/24 dev hotel; in_ router ip addr add 203.0.113.1/24 dev wan
in_ router ip -6 addr add 2001:db8:7::1/64 dev hotel nodad; in_ router ip -6 addr add 2001:db8:9::1/64 dev wan nodad
plug() { ip link add p$1 type veth peer name eth0 netns $1; ip link set p$1 master br-$2 up; in_ $1 ip addr add $3/24 dev eth0; in_ $1 ip link set eth0 up; [ -z "$4" ] || in_ $1 ip route add default via $4; }
plug hub home 192.168.5.14 192.168.5.1; plug printer home 192.168.5.9; plug pc hotel 192.168.7.2 192.168.7.1; plug net wan 203.0.113.80 203.0.113.1
in_ net ip addr add 203.0.113.53/24 dev eth0
in_ pc ip -6 addr add 2001:db8:7::2/64 dev eth0 nodad; in_ pc ip -6 route add default via 2001:db8:7::1; in_ net ip -6 addr add 2001:db8:9::80/64 dev eth0 nodad; in_ net ip -6 route add default via 2001:db8:9::1
# Often a link into /run, which is empty here.
r=$(readlink -m /etc/resolv.conf); [ -e "$r" ] || { mkdir -p "$(dirname "$r")"; touch "$r"; }
echo "nameserver 203.0.113.53" > resolv.hub; echo "nameserver 192.168.7.1" > resolv.pc
cat > web.py <<'P'
import http.server, socket, socketserver, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s):
        if s.path == "/big": b = bytes(20_000_000)
        else: b = s.client_address[0].encode()
        s.send_response(200); s.send_header("Content-Length", str(len(b))); s.end_headers(); s.wfile.write(b)
    def log_message(s, *a): pass
class S(socketserver.ThreadingMixIn, http.server.HTTPServer): address_family = socket.AF_INET6
S(("::", int(sys.argv[1])), H).serve_forever()
P
cat > dns.py <<'P'
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind((sys.argv[1], 53)); f = open(sys.argv[2], "w")
while True:
    q, a = s.recvfrom(2000); print(a[0], file=f, flush=True); e = q.index(b"\0", 12) + 5
    s.sendto(q[:2] + b"\x81\x80\0\1\0\1\0\0\0\0" + q[12:e] + b"\xc0\x0c\0\1\0\1\0\0\0\x3c\0\4" + socket.inet_aton("203.0.113.80"), a)
P
cat > ask.py <<'P'
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(3); s.sendto(b"\1\2\1\0\0\1\0\0\0\0\0\0\7example\3org\0\0\1\0\1", (sys.argv[1], 53)); print(socket.inet_ntoa(s.recv(500)[-4:]))
P
cat > echo.py <<'P'
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("", 7))
while True: d, a = s.recvfrom(2000); s.sendto(a[0].encode(), a)
P
cat > udp.py <<'P'
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(3); s.sendto(b"x", ("203.0.113.80", 7)); print(s.recv(100).decode())
P
in_ net python3 web.py 80 & in_ printer python3 web.py 80 & in_ hub python3 web.py 81 & in_ net python3 dns.py 203.0.113.53 dns.home & in_ router python3 dns.py 192.168.7.1 dns.hotel & in_ net python3 echo.py &
start hub; start pc; sleep 0.5
get() { in_ pc curl -s -m ${3:-4} "$1"; }
[ "$(get http://203.0.113.80/)" = ::ffff:192.168.7.2 ]; ok $? "without the mesh the website sees the hotel"
mesh hub init >/dev/null; mesh pc join $(mesh hub add pc | grep -o 'mesh1-.*') >/dev/null; soon in_ pc ping -c1 -W1 10.77.0.1 >/dev/null; ok $? "the pc in the hotel joins"
mesh pc use internet on 2>&1 | grep -q 'does not offer'; ok $? "the hub offers nothing by itself"
! get http://192.168.5.9/ 1 1 >/dev/null; ok $? "the printer cannot be reached"
mesh hub share home on; soon sh -c "$M status -socket $W/pc.sock -json | grep -q '\"home\":true'"
mesh pc use home on; ok $? "use the home network"
soon sh -c "ip netns exec pc curl -s -m 1 http://192.168.5.9/ | grep -q 192.168.5.14"; ok $? "the printer is there, and sees the hub"
[ "$(get http://203.0.113.80/)" = ::ffff:192.168.7.2 ]; ok $? "the internet still goes directly"
in_ pc ping -c 2 -i 0.2 -W 2 192.168.5.9 >/dev/null; ok $? "ping to the printer"
! in_ pc ping -c 1 -W 5 192.168.5.77 >/dev/null; ok $? "and no answer from a device that does not exist"
mesh pc use internet on 2>&1 | grep -q 'does not offer'; ok $? "the internet is a separate permission"
mesh hub share internet on; soon mesh pc use internet on 2>/dev/null; ok $? "use the internet through home"
soon sh -c "ip netns exec pc curl -s -m 1 http://203.0.113.80/ | grep -q 192.168.5.14"; ok $? "the website sees the home"
[ "$(in_ pc python3 udp.py)" = 192.168.5.14 ]; ok $? "with UDP too"
t=$(date +%s%N); ! in_ pc curl -s -m 4 'http://[2001:db8:9::80]/'; [ $((($(date +%s%N) - t) / 1000000)) -lt 1000 ]; ok $? "IPv6 does not go past home, and fails at once"
: > dns.hotel; : > dns.home; [ "$(in_ pc python3 ask.py 192.168.7.1)" = 203.0.113.80 ] && [ ! -s dns.hotel ] && grep -q 192.168.5.14 dns.home; ok $? "a DNS question to the hotel is answered at home"
r=$(in_ pc curl -s -m 30 -o /dev/null -w '%{size_download} %{speed_download}' http://203.0.113.80/big); [ "${r% *}" = 20000000 ]; ok $? "a large download: $(python3 -c "print(round(${r#* }*8/1e6), 'Mbit/s')")"
mesh hub status -json | python3 -c 'import json,sys; d=[d for d in json.load(sys.stdin)["devices"] if d["name"]=="pc"][0]; sys.exit(not (d["sent"] > 2e7 and d["received"] > 1e4))'; ok $? "the hub counts this traffic"
in_ pc ping -c 1 -W 1 192.168.7.1 >/dev/null; ok $? "the hotel's own network stays usable"
! in_ pc curl -s -m 2 http://127.0.0.1:81/ && ! in_ pc curl -s -m 2 http://172.17.0.1:81/; ok $? "nothing else on the hub's side is reachable"
mesh hub access pc hub >/dev/null; soon sh -c "$M status -socket $W/pc.sock -json | grep -q '\"limited\":true'"; sleep 1; ! in_ pc curl -s -m 2 http://192.168.5.9/ >/dev/null; ok $? "a limited device may not"
mesh hub access pc hub home >/dev/null; soon sh -c "ip netns exec pc curl -s -m 1 http://192.168.5.9/ | grep -q 192"; ok $? "unless it is allowed to"
! get http://203.0.113.80/ 1 2 >/dev/null; ok $? "not the internet, and it does not go past home in silence"
mesh pc status -json | grep -q '"use_error": *"home does not offer'; ok $? "the reason is shown"
mesh hub access pc all >/dev/null; soon sh -c "ip netns exec pc curl -s -m 1 http://203.0.113.80/ | grep -q 192.168.5.14"
kill $P_pc; wait $P_pc 2>/dev/null; start pc; soon sh -c "ip netns exec pc curl -s -m 1 http://203.0.113.80/ | grep -q 192.168.5.14"; ok $? "still so after a restart"
# a Wi-Fi that hands out routes: to the hub itself, and more exact ones than ours to everything
hostile() { in_ pc ip route $1 10.77.0.1/32 via 192.168.7.1; in_ pc ip route $1 0.0.0.0/1 via 192.168.7.1; in_ pc ip route $1 128.0.0.0/1 via 192.168.7.1; in_ pc ip -6 route $1 2000::/3 via 2001:db8:7::1; }
# Programs that insist on the network card, in two ways.
cat > bound.py <<'P'
import socket, struct, sys
kind = socket.SOCK_STREAM if sys.argv[1] == "web" else socket.SOCK_DGRAM
s = socket.socket(socket.AF_INET, kind); s.settimeout(3)
if sys.argv[1] == "dns": s.setsockopt(0, 50, struct.pack("!I", socket.if_nametoindex("eth0"))) # IP_UNICAST_IF, as systemd-resolved
else: s.setsockopt(socket.SOL_SOCKET, 25, b"eth0") # SO_BINDTODEVICE
if sys.argv[1] != "web": s.sendto(b"\1\2\1\0\0\1\0\0\0\0\0\0\7example\3org\0\0\1\0\1", ("192.168.7.1", 53)); print(socket.inet_ntoa(s.recv(500)[-4:]))
else: s.connect(("203.0.113.80", 80)); print("CONNECTED")
P
: > dns.hotel; [ "$(in_ pc python3 bound.py dns)" = 203.0.113.80 ] && [ ! -s dns.hotel ]; ok $? "names that systemd-resolved wants from the hotel are looked up at home"
in_ pc python3 bound.py dns2 >/dev/null 2>&1; [ ! -s dns.hotel ]; ok $? "a program bound to the card asks nobody in the hotel"
! in_ pc python3 bound.py web 2>/dev/null | grep -q CONNECTED; ok $? "and it cannot go past home"
in_ pc nft delete table inet sovmesh 2>/dev/null; sleep 5; in_ pc nft list tables 2>/dev/null | grep -q sovmesh; ok $? "the block comes back when another program removes it"
mesh pc use internet pause; soon sh -c "ip netns exec pc curl -s -m 1 http://203.0.113.80/ | grep -q 192.168.7.2" && mesh pc status -json | grep -q '"paused"'; ok $? "a pause for the login page of the hotel"
mesh pc use internet on; soon sh -c "ip netns exec pc curl -s -m 1 http://203.0.113.80/ | grep -q 192.168.5.14"; ok $? "and back"
hostile add
in_ pc ip route get 10.77.0.1 | grep -q 'dev mesh0'; ok $? "the Wi-Fi cannot take over the address of the hub"
get http://203.0.113.80/ | grep -q 192.168.5.14; ok $? "nor lead traffic past home"
! in_ pc curl -s -m 2 'http://[2001:db8:9::80]/' >/dev/null; ok $? "nor IPv6"
kill -9 $P_pc; wait $P_pc 2>/dev/null; ! get http://203.0.113.80/ 1 2 >/dev/null && ! in_ pc curl -s -m 2 'http://[2001:db8:9::80]/' >/dev/null; ok $? "after a crash nothing goes past home"
: > dns.hotel; ! in_ pc python3 bound.py dns 2>/dev/null | grep -q . && ! in_ pc python3 bound.py web 2>/dev/null | grep -q CONNECTED && [ ! -s dns.hotel ]; ok $? "not even names, or programs bound to the card"
! in_ pc ping -c 1 -W 1 10.77.0.1 >/dev/null && in_ pc ip route get 10.77.0.1 2>&1 | grep -q unreachable; ok $? "and nobody else gets what is for the hub"
in_ pc ping -c 1 -W 1 192.168.7.1 >/dev/null; ok $? "the hotel's own network is still there"
hostile del
in_ pc sysctl -qw net.ipv6.conf.default.disable_ipv6=1
start pc; soon sh -c "ip netns exec pc curl -s -m 1 http://203.0.113.80/ | grep -q 192.168.5.14"
! in_ pc curl -s -m 2 'http://[2001:db8:9::80]/' >/dev/null; ok $? "IPv6 stays closed where new interfaces have none"
in_ pc sysctl -qw net.ipv6.conf.default.disable_ipv6=0
kill -HUP $P_pc; sleep 0.3; kill $P_pc; wait $P_pc 2>/dev/null; ! get http://203.0.113.80/ 1 2 >/dev/null; ok $? "an update leaves no gap"
start pc; soon sh -c "ip netns exec pc curl -s -m 1 http://203.0.113.80/ | grep -q 192.168.5.14"; ok $? "and the new one takes over"
kill $P_pc; wait $P_pc 2>/dev/null; [ -z "$(in_ pc ip rule | grep 52[67])$(in_ pc ip -6 rule | grep 52[67])$(in_ pc nft list tables)" ] && [ "$(get http://203.0.113.80/)" = ::ffff:192.168.7.2 ]; ok $? "a normal stop leaves no rule and the internet works"
in_ pc sysctl -qw net.ipv4.conf.all.rp_filter=1 net.ipv4.conf.eth0.rp_filter=1; start pc
soon sh -c "$M status -socket $W/pc.sock -json | grep -q 'until you switch this off'" && ! get http://203.0.113.80/ 1 2 >/dev/null; ok $? "routes that cannot be set close the internet, with a reason"
in_ pc sysctl -qw net.ipv4.conf.all.rp_filter=0 net.ipv4.conf.eth0.rp_filter=0
mesh pc use internet off; mesh pc use home off; soon sh -c "ip netns exec pc curl -s -m 1 http://203.0.113.80/ | grep -q 192.168.7.2"; ok $? "switched off"
clean() { [ -z "$(in_ pc ip rule | grep 527)$(in_ pc ip -6 rule | grep 527)$(in_ pc nft list tables)" ]; }; soon clean; ok $? "no rule is left"
# the pc comes home: the same network, so nothing takes the way round
mesh pc use home on; soon sh -c "ip netns exec pc curl -s -m 1 http://192.168.5.9/ | grep -q 192.168.5.14"
ip link set ppc nomaster; ip link set ppc master br-home; in_ pc ip addr flush dev eth0; in_ pc ip route flush dev eth0; in_ pc ip addr add 192.168.5.2/24 dev eth0; in_ pc ip route add default via 192.168.5.1 dev eth0
# first a slow way to the hub, as if a foreign Wi-Fi only looked like home and passed our packets on
in_ pc tc qdisc add dev eth0 root netem delay 20ms
soon sh -c "$M status -socket $W/pc.sock | grep -q 'hub'"; sleep 8; get http://192.168.5.9/ 1 3 | grep -q 192.168.5.14; ok $? "what only looks like home gets no traffic for home"
in_ pc tc qdisc del dev eth0 root
for _ in 1 2 3 4; do soon sh -c "ip netns exec pc curl -s -m 1 http://192.168.5.9/ | grep -q 192.168.5.2" && break; done; ok $? "at home the printer sees the pc itself"
mesh pc use home always; soon sh -c "ip netns exec pc curl -s -m 1 http://192.168.5.9/ | grep -q 192.168.5.14"; ok $? "unless the person wants always through the hub"
mesh pc use home on
ip link set ppc nomaster; ip link set ppc master br-hotel; in_ pc ip addr flush dev eth0; in_ pc ip route flush dev eth0; in_ pc ip addr add 192.168.7.2/24 dev eth0; in_ pc ip route add default via 192.168.7.1 dev eth0
soon sh -c "ip netns exec pc curl -s -m 1 http://192.168.5.9/ | grep -q 192.168.5.14"; ok $? "and away from home it is reached through the hub again"
[ $fail = 0 ] && echo "all fine" || { tail -15 pc.log; echo; tail -5 hub.log; }
exit $fail
