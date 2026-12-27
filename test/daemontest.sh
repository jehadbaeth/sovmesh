#!/bin/bash
# daemontest.sh MESH_BINARY: the service and its commands on three machines in
# private namespaces. It needs no root and does not touch the system.
[ -n "$INSIDE" ] || INSIDE=1 exec unshare -Urnm --pid --fork --kill-child --mount-proc "$0" "$(realpath "$1")" "$(mktemp -d)"
M=$1; W=$2; cd "$W" || exit 1; fail=0; trap 'rm -rf "$W"' EXIT
mount -t tmpfs tmpfs /run && mkdir -p /run/netns
ok() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; fail=1; fi; }
in_() { local n=$1; shift; ip netns exec "$n" "$@"; }
mesh() { local n=$1 c=$2; shift 2; "$M" "$c" -socket "$W/$n.sock" "$@"; }
start() { mkdir -p $1; in_ $1 setpriv --bounding-set=-all,+net_admin --inh-caps=-all "$M" run -dir "$W/$1" -socket "$W/$1.sock" >> $1.log 2>&1 & eval "P_$1=$!"; for _ in {1..50}; do mesh $1 status >/dev/null 2>&1 && return; sleep 0.1; done; }
stop() { eval "kill \$P_$1; wait \$P_$1 2>/dev/null"; }
state() { mesh $1 status -json | python3 -c 'import json,sys; print(*[d["state"] for d in json.load(sys.stdin)["devices"] if d["name"]==sys.argv[1]])' "$2"; }
until_() { local i; for i in {1..200}; do [ "$(state $1 $2)" = "$3" ] && return 0; sleep 0.1; done; return 1; }
reach() { in_ $1 ping -c 3 -i 0.2 -W 1 $2 >/dev/null; }
ip link add sw type bridge; ip link set sw up
for x in hub:1 a:2 b:3; do n=${x%:*}
  ip netns add $n; in_ $n ip link set lo up; ip link add p$n type veth peer name eth0 netns $n
  ip link set p$n master sw up; in_ $n ip link set eth0 address 00:00:5e:00:53:0${x#*:}; in_ $n ip addr add 10.1.0.${x#*:}/24 brd + dev eth0; in_ $n ip link set eth0 up; start $n
done
mesh a status | grep -q 'not in a mesh yet'; ok $? "a new computer has no role"
mesh hub init >/dev/null; ok $? "init"
code() { mesh hub add $1 | grep -o 'mesh1-.*'; }
CA=$(code laptop); CB=$(code phone); [ ${#CA} -gt 80 ]; ok $? "two codes, ${#CA} characters"
mesh a join $CA > join.out; ok $? "a joins: $(tail -1 join.out)"
mesh b join $CA >/dev/null 2>err; [ $? != 0 ]; ok $? "the used code is refused: $(cat err)"
mesh b join $CB >/dev/null; ok $? "b joins"
until_ hub phone online; ok $? "hub sees both"
reach a 10.77.0.1 && reach a 10.77.0.3; ok $? "a reaches the hub and b"
until_ a phone direct && until_ b laptop direct; ok $? "a and b go direct, both ways"
mesh a ping -c 3 -i 0.2s phone > ping.out; ok $? "mesh ping: $(tail -1 ping.out)"; [ $(grep -c ' direct ' ping.out) = 3 ]; ok $? "and it knows that the way is direct"
mesh a ping -c 2 -i 0.2s hub >/dev/null && mesh hub ping -c 2 -i 0.2s laptop | grep -q " direct "; ok $? "ping to and from the hub"
mesh a ping -c 1 nobody 2>&1 | grep -q 'no device called'; ok $? "ping to an unknown name"
mesh a status -json | python3 -c 'import json,sys; s=json.load(sys.stdin); d=s["devices"][0]; sys.exit(not (d["host"] and d["os"] and d["version"] and s["hub"]["os"]))'; ok $? "devices know each other's system"
mesh hub rename hub homelab >/dev/null && mesh hub rename phone mobile >/dev/null; ok $? "renamed the hub and a device"
for _ in {1..40}; do grep -q 'mobile.mesh' hosts 2>/dev/null && break; sleep 0.1; done
until_ a mobile direct; mesh a ping -c 1 homelab >/dev/null && mesh a ping -c 1 mobile.mesh >/dev/null; ok $? "ping by the new names, the direct path has stayed"
mesh hub rename mobile laptop 2>&1 | grep -q taken && mesh hub rename mobile phone >/dev/null; ok $? "a taken name is refused"
until_ a phone direct
mesh a add tv 2>&1 | grep -q 'mesh admin laptop'; ok $? "a may not add devices yet, and is told how"
mesh a admin laptop 2>&1 | grep -q 'only be given on the hub'; ok $? "and cannot give itself the right"
mesh hub admin laptop | grep -q 'sudo mesh pin'; ok $? "the hub says that a PIN is missing"
mesh a add tv 2>&1 | grep -q 'sudo mesh pin'; ok $? "without a PIN nothing works from afar"
echo 123456 | mesh hub pin 2>&1 | grep -q 'too easy'; ok $? "a simple PIN is refused"
echo 408216 | mesh hub pin >/dev/null; for _ in {1..50}; do mesh a status -json | grep -q '"admin":true' && break; sleep 0.1; done
echo 999111 | mesh a add tv 2>&1 | grep -q 'wrong PIN'; ok $? "a wrong PIN is refused"
pin() { echo 408216 | mesh "$@"; }
pin a add -only hub:7 -days 1 lost >/dev/null; soon_() { local i; for i in {1..50}; do "$@" && return; sleep 0.1; done; return 1; }
sees() { mesh $1 status -json | python3 -c 'import json,sys; sys.exit(not [d for d in json.load(sys.stdin)["devices"] if d["name"]=="lost" and d["waiting"] and d["access"]=="hub:7" and d["ends"] and not d.get("key")])'; }; sees_not() { ! mesh $1 status | grep -q lost; }
soon_ sees a; ok $? "a sees the open invitation and what it allows"; sees_not b; ok $? "b, which may not manage, does not"
pin a remove lost >/dev/null; soon_ sees_not a && sees_not hub; ok $? "a withdraws it"
C1=$(pin a add tv | grep -o 'mesh1-.*'); C2=$(pin a add tv | grep -o 'mesh1-.*'); [ ${#C2} -gt 80 ] && [ "$C1" != "$C2" ]; ok $? "allowed: a gets a code, and a new one when it asks again"
mesh b leave >/dev/null; sleep 1; start b; mesh b join $C1 >/dev/null 2>&1; [ $? != 0 ]; ok $? "the replaced code is refused"
mesh b join $C2 >/dev/null && until_ a tv direct; ok $? "b joins with the code from a"
pin a remove laptop 2>&1 | grep -q 'cannot remove itself'; ok $? "a cannot remove itself by mistake"
mesh b remove laptop 2>&1 | grep -q 'mesh admin tv'; ok $? "b has not got the right"
pin a remove phone >/dev/null && pin a rename tv phone >/dev/null && until_ a phone direct; ok $? "a removes one device and renames another"
stop hub; start hub; until_ hub laptop online; pin a rename phone x1 >/dev/null && pin a rename x1 phone >/dev/null; ok $? "the right survives a restart of the hub"
mesh hub admin -remove laptop >/dev/null; pin a add tv 2>&1 | grep -q 'mesh admin'; ok $? "the right is taken back at once"
until_ a phone direct
mesh a off; sleep 0.5; ! reach a 10.77.0.1; ok $? "switched off"
stop a; start a; mesh a status | grep -q 'switched off'; ok $? "still off after a restart"
mesh a join $CB 2>&1 | grep -q 'already belongs'; ok $? "and cannot join a second mesh"
mesh a on; until_ a phone direct && until_ b laptop direct; ok $? "switched on again"
mesh hub access phone laptop:7 >/dev/null; [ "$(mesh hub access phone)" = laptop:7 ]; ok $? "a limit is stored and shown"
for _ in {1..50}; do mesh b status -json | grep -q '"limited":true' && break; sleep 0.1; done
A=$(mesh a status -json | python3 -c 'import json,sys; print(json.load(sys.stdin)["address"])')
B=$(mesh b status -json | python3 -c 'import json,sys; print(json.load(sys.stdin)["address"])')
serve() { in_ $1 python3 -m http.server $2 -d / >/dev/null 2>&1 & }; serve a 7; serve a 8; serve hub 7; serve b 8; sleep 1
get() { in_ $1 curl -s -m 2 -o /dev/null http://$2/; }
get b $A:7 && ! get b $A:8 && ! get b 10.77.0.1:7; ok $? "the limited device reaches the one port only"
get a $B:8; ok $? "and the other way everything goes on"
mesh hub access phone all >/dev/null; for _ in {1..50}; do get b 10.77.0.1:7 && break; sleep 0.1; done; get b $A:8; ok $? "the limit is lifted"
mesh a log -n 50 | grep -q 'refused .* packets of device'; ok $? "refused packets are in the log"
! grep -qE "$CA|$CB|408216" a/mesh.log* b/mesh.log* hub/mesh.log*; ok $? "no code and no PIN in any log"
mesh hub add -only laptop:7 -days 2 guest >/dev/null; mesh hub status | grep guest | grep -q 'laptop:7, until'; ok $? "a guest with an end"; mesh hub remove guest >/dev/null
mesh hub add -only nobody guest2 >/dev/null 2>&1; ! mesh hub status | grep -q guest2; ok $? "a guest with a wrong rule is not let in at all"
until_ a phone direct; until_ b laptop direct
head -c 30000000 /dev/urandom > big.bin; echo hello > "a b.txt"; mkdir got
mesh a send phone big.bin "a b.txt" > send.out 2>&1; ok $? "two files sent: $(mesh a log -n 400 | grep 'to phone: 30000000' | grep -o '[0-9.]* Mbit/s')"
mesh b files | grep -q 'a b.txt.*from laptop.*done'; ok $? "they are listed"
mesh b get -d got >/dev/null && cmp big.bin got/big.bin && cmp "a b.txt" "got/a b.txt" && mesh b files | grep -q 'No files'; ok $? "and arrive unchanged"
mesh hub send laptop "a b.txt" >/dev/null && mesh a send hub "a b.txt" >/dev/null; ok $? "to and from the hub"
in_ a tc qdisc add dev eth0 root tbf rate 40mbit burst 64k latency 50ms
mesh a send phone big.bin > send2.out 2>&1 & X=$!; sleep 2; stop b; start b; wait $X; ok $? "the receiver restarts in the middle: $(grep going send2.out | tail -1)"
mesh b get -d got >/dev/null; cmp big.bin "got/big (1).bin" && grep -q 'going on' send2.out; ok $? "it goes on where it stopped, and replaces no file"
in_ a tc qdisc del dev eth0 root
mesh hub access phone hub:7 >/dev/null; for _ in {1..50}; do mesh b status -json | grep -q '"limited":true' && break; sleep 0.1; done; sleep 1; mesh b send laptop "a b.txt" 2>&1 | grep -q 'no device\|does not answer'; ok $? "a limited device cannot send where it may not reach"
mesh hub access phone all >/dev/null; until_ a phone direct; until_ b laptop direct
mkdir page; echo '<html><title>My &amp; Page</title>' > page/index.html; python3 -c 'import struct,zlib; c=lambda t,d: struct.pack(">I",len(d))+t+d+struct.pack(">I",zlib.crc32(t+d)); open("page/favicon.ico","wb").write(b"\x89PNG\r\n\x1a\n"+c(b"IHDR",struct.pack(">2I5B",16,16,8,2,0,0,0))+c(b"IDAT",zlib.compress((b"\0"+b"\xff\0\0"*16)*16))+c(b"IEND",b""))'; in_ hub python3 -m http.server 3010 -d page >/dev/null 2>&1 & sleep 0.5
mesh hub services off; mesh hub services on; for _ in {1..80}; do mesh a status | grep -q 'My & Page' && break; sleep 0.1; done
mesh a status | grep -q 'My & Page *http://10.77.0.1:3010'; ok $? "the hub finds its web page"
icon() { in_ $1 curl -s --unix-socket $1.sock http://mesh/icon?port=$2 | base64 -d 2>/dev/null | file - | grep -q "PNG image data, 16 x 16"; }
icon a 3010 && icon hub 3010 && ! icon a 7; ok $? "and its picture"
mesh hub access phone hub:7 >/dev/null; for _ in {1..50}; do mesh b status | grep -q 'My & Page' || break; sleep 0.1; done; ! mesh b status | grep -q 'My & Page'; ! icon b 3010; ok $? "and shows it only to those who may open it"
mesh hub access phone all >/dev/null; until_ a phone direct; until_ b laptop direct
mesh a check > check.out; grep -q '^+ Connected to homelab' check.out && grep -q '^+ phone is connected directly' check.out; ok $? "mesh check on a device"
mesh hub check | grep -q 'devices are here'; ok $? "mesh check on the hub"
mesh a report > report.out; grep -q 'Newest log' report.out && ! grep -qiE '\bphone\b|homelab|big.bin' report.out; ok $? "the report has no names"
mesh a wake phone 2>&1 | grep -q 'already on'; ok $? "a device that is on is not woken"
stop b; cat > hear.py <<'P'
import socket; s=socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("",9)); s.settimeout(25); d=s.recv(200); print(len(d), d[:6].hex(), d[6:12].hex(":"))
P
ip netns exec b python3 hear.py > heard & X=$!
for _ in {1..150}; do mesh a status -json | grep -q '"wakes":true' && break; sleep 0.1; done; mesh a wake phone >/dev/null; ok $? "a device wakes another one through the hub"
wait $X; grep -q "102 ffffffffffff $(in_ b cat /sys/class/net/eth0/address)" heard; ok $? "the signal arrives: $(cut -c1-16 heard)"; start b; until_ a phone direct; until_ b laptop direct
stop hub; reach a $(mesh b status -json | python3 -c 'import json,sys; print(json.load(sys.stdin)["address"])'); ok $? "hub stopped, direct path goes on"
start hub; stop a; start a; until_ a phone direct; ok $? "hub and a restarted, all by itself direct again"
[ -z "$(find hub a b -type f ! -perm 600)" ]; ok $? "keys and settings are private"
mesh hub remove phone >/dev/null; sleep 3; ! reach b 10.77.0.1; ok $? "removed device cannot reach the hub"
! reach b 10.77.0.2; ok $? "nor the other device over the old direct path"
reach a 10.77.0.1; ok $? "a is not affected"
mesh b leave >/dev/null; sleep 1; start b; mesh b status | grep -q 'not in a mesh yet' && [ ! -e b/key ]; ok $? "b has left, key deleted"
mesh b join $(code phone) >/dev/null; until_ a phone direct; ok $? "b joins again with a new code"
if [ $fail != 0 ]; then for n in hub a b; do echo "--- $n"; tail -12 $n.log; done; fi
exit $fail
