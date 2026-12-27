# Three machines for the tests: hub, a and b, each in a namespace of its own with
# the real service. For "source", inside of unshare. $1 is the program, $2 a new folder.
M=$1; W=$2; cd "$W" || exit 1; fail=0; trap 'rm -rf "$W"' EXIT
mount -t tmpfs tmpfs /run && mkdir -p /run/netns
ok() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; fail=1; fi; }
in_() { local n=$1; shift; ip netns exec "$n" "$@"; }
mesh() { local n=$1 c=$2; shift 2; "$M" "$c" -socket "$W/$n.sock" "$@"; }
# Not in_ here: an older bash keeps a shell around it, and "stop" would only end that.
start() { mkdir -p $1; ip netns exec $1 setpriv --bounding-set=-all,+net_admin --inh-caps=-all "$M" run -dir "$W/$1" -socket "$W/$1.sock" >> $1.log 2>&1 & eval "P_$1=$!"; for _ in {1..50}; do mesh $1 status >/dev/null 2>&1 && return; sleep 0.1; done; }
stop() { eval "kill \$P_$1; wait \$P_$1 2>/dev/null"; }
state() { mesh $1 status -json | python3 -c 'import json,sys; print(*[d["state"] for d in json.load(sys.stdin)["devices"] if d["name"]==sys.argv[1]])' "$2"; }
until_() { local i; for i in {1..200}; do [ "$(state $1 $2)" = "$3" ] && return 0; sleep 0.1; done; return 1; }
reach() { in_ $1 ping -c 3 -i 0.2 -W 1 $2 >/dev/null; }
ip link add sw type bridge; ip link set sw up
for x in hub:1 a:2 b:3; do n=${x%:*}
  ip netns add $n; in_ $n ip link set lo up; ip link add p$n type veth peer name eth0 netns $n
  ip link set p$n master sw up; in_ $n ip link set eth0 address 00:00:5e:00:53:0${x#*:}; in_ $n ip addr add 10.1.0.${x#*:}/24 brd + dev eth0; in_ $n ip link set eth0 up; start $n
done
