#!/bin/bash
# Installs the service on macOS, joins a hub and sends the internet through home.
# It changes the system, so only for GitHub's throwaway machine.
[ -n "$GITHUB_ACTIONS" ] || { echo "only on a throwaway machine"; exit 1; }
cd "$(dirname "$0")/.."; bad=0
check() { # TEXT SECONDS COMMAND...
  local text=$1 end=$((SECONDS + $2)); shift 2
  while ! "$@" > /tmp/check 2>&1; do
    [ $SECONDS -lt $end ] || { echo "FAIL  $text"; tail -5 /tmp/check; bad=$((bad + 1)); return; }
    sleep .3
  done
  echo "ok    $text"
}
has() { local p=$1 out; shift; out=$("$@" 2>&1); echo "$out"; grep -qE -- "$p" <<< "$out"; }
no() { ! "$@"; }
# Or the machine could not even tell GitHub that something is wrong.
trap 'sudo pfctl -a com.apple/sovmesh -F all > /dev/null 2>&1; sudo /tmp/h/mesh uninstall > /dev/null 2>&1' EXIT
mesh=/usr/local/bin/mesh; H=/tmp/h; mkdir -p $H/hub; site=https://www.apple.com/robots.txt
label=system/io.github.jehadbaeth.sovmesh
sw_vers; uname -m
if ls dist/*.dmg > /dev/null 2>&1; then # as a person would, from the disk image
  hdiutil attach -quiet -nobrowse -mountpoint /tmp/image dist/*.dmg; cp -R /tmp/image/sovmesh.app /Applications/; hdiutil detach -quiet /tmp/image
  cp "$(find /Applications/sovmesh.app -name mesh -type f)" $H/mesh
  xattr -w com.apple.quarantine "0083;00000000;Safari;" $H/mesh
  open /Applications/sovmesh.app; sleep 15
  check "the app runs" 20 pgrep -f sovmesh.app/Contents/MacOS/sovmesh
  screencapture -x screen.png
  xattr -d com.apple.quarantine $H/mesh # a terminal would refuse it, the app does not start it by itself
else CGO_ENABLED=0 go build -trimpath -o $H/mesh ./cmd/mesh; fi
# The app asks for the password with this, and hands over the words like so. Root is not asked.
check "a command with administrator rights" 5 has "^a b;c it's\$" sudo osascript -e 'on run argv' -e 'set c to ""' -e 'repeat with a in argv' -e 'set c to c & quoted form of (a as text) & " "' -e 'end repeat' -e 'do shell script c with prompt "x" with administrator privileges' -e 'end run' /bin/echo 'a b;c' "it's"
check "it installs" 1 sudo $H/mesh install -manager "$USER"
check "it answers" 5 has "not in a mesh yet" $mesh status
check "nobody else may replace the program" 1 [ "$(stat -L -f '%Su %Lp' $mesh)" = "root 755" ]

# The hub is a second program on the same computer, without an interface.
hub() { sudo $H/mesh run -tun "" -dir $H/hub -socket $H/s > $H/log 2>&1 & sleep 1; sudo chmod 666 $H/s; }
hubpid() { pgrep -f "^$H/mesh run -tun"; }
hub
check "a hub" 10 sudo $H/mesh init -socket $H/s -stun none -port 41945
code=$(sudo $H/mesh add -socket $H/s mac | grep -oE 'mesh1-[A-Za-z0-9_-]+' | head -1)
check "a device joins with the code, without sudo" 5 has Joined $mesh join "$code"
check "ping by name inside the mesh" 20 has ' ms' $mesh ping -c 1 hub
check "macOS itself reaches it" 20 ping -c 1 -t 2 10.77.0.1
check "and its own address" 5 ping -c 1 -t 2 10.77.0.2
check "the names are in the hosts file" 10 grep -E '^10\.77\.0\.1 .*\.mesh' /etc/hosts
card=$(route -n get default | awk '/interface:/{print $2}'); gate=$(route -n get default | awk '/gateway:/{print $2}'); own=$(ipconfig getifaddr "$card")
sudo route -n add -host 10.77.0.1 "$gate" > /dev/null
check "also when a Wi-Fi hands out a route to it" 5 ping -c 1 -t 2 10.77.0.1
echo hello > $H/file; $mesh send hub $H/file
check "a file arrives" 20 has 'file.*done' sudo $H/mesh files -socket $H/s

# A page on a port that nobody would guess.
# Not the web server of Python, which hangs on some Macs.
cat > $H/page.py <<'P'
import socket
s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.bind(("0.0.0.0", 34567)); s.listen(20)
page = b"<html><title>Shelf of books</title></html>"
while True:
    c, _ = s.accept(); c.settimeout(5)
    try: c.recv(9000); c.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nConnection: close\r\nContent-Length: %d\r\n\r\n" % len(page) + page)
    except OSError: pass
    c.close()
P
python3 $H/page.py & web=$!
check "the page is there" 20 curl -sS -m 2 -o /dev/null http://127.0.0.1:34567/
curl -sS -m 3 -o /dev/null http://10.77.0.2:34567/ && echo "also over the mesh address"
$mesh services off; $mesh services on
check "it finds a web page on this computer" 40 has 'Shelf of books.*10\.77\.0\.2:34567' $mesh status
netstat -an -p tcp | grep -E "34567|LISTEN" | head -20; sudo $mesh log -all | grep services | tail -5
kill $web

# Which address of this computer a connection uses.
way() { curl -4 -s -o /dev/null -m 8 -w '%{http_code} %{local_ip}' "$@" $site | grep -v ^000; }
home() { has '10\.77\.0\.' way; }
past() { has "$own" way; }
name() { [ -n "$(dig +short +time=2 +tries=1 "$@" example.com A | grep -E '^[0-9.]+$')" ]; }
fresh() { sudo dscacheutil -flushcache; sudo killall -HUP mDNSResponder; dscacheutil -q host -a name "$1" | grep -q ip_address; }
# These machines have no IPv6, so it gets a made up address. What a program says
# about sending is not enough, so this counts packets at the network card. Over
# IPv6 the first one is the question who has that address.
sudo ifconfig "$card" inet6 2001:db8::1 prefixlen 64 alias; sleep 3
seen() { # 4 or 6
  local to=2001:db8::$((RANDOM % 9000 + 1000)) # macOS remembers where nobody has answered
  sudo tcpdump -ni "$card" udp port 9999 or icmp6 > $H/seen 2> /dev/null & sleep 2
  if [ $1 = 6 ]; then ping6 -c 2 $to > /dev/null; else python3 - "$card" <<'P'
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.setsockopt(socket.IPPROTO_IP, 25, socket.if_nametoindex(sys.argv[1])) # IP_BOUND_IF
for _ in range(3):
    try: s.sendto(b"x", ("203.0.113.9", 9999))
    except OSError as e: print(e, file=sys.stderr)
P
  fi
  sleep 1; sudo killall tcpdump; sleep 1; grep -cE "\.9999|has $to" $H/seen
}
check "without the block IPv6 leaves" 20 has '^[1-9]' seen 6
check "and IPv4 for a program that names the card" 20 has '^[1-9]' seen 4
echo "before: $(way), our card is $card"
check "past home first" 10 past
sudo $H/mesh share -socket $H/s internet on
check "the device may use it" 10 $mesh use internet on
was=$bad; check "the internet goes through home" 30 home
if [ $was != $bad ]; then # what it looks like from inside
  (sudo tcpdump -c 12 -ni "$card" udp port 41945 > $H/t1 2>&1 & sudo tcpdump -c 12 -ni lo0 udp port 41945 > $H/t2 2>&1 & sleep 6; sudo killall tcpdump); echo "-- card"; cat $H/t1; echo "-- lo0"; cat $H/t2
  curl -4 -v -m 5 $site 2>&1 | tail -5; dig +time=2 +tries=1 example.com | tail -5; $mesh ping -c 2 hub; ping -c 2 -t 3 10.77.0.1
  route -n get "$own"; route -n get -ifscope "$card" "$own"; $mesh log -all | tail -30; tail -20 $H/log; sudo pfctl -a com.apple/sovmesh -vsr; sudo pfctl -a com.apple/sovmesh -vsn; sudo pfctl -s info | head -5
  netstat -rn -f inet | grep -E 'default|^0/1|^128'
  exit 1
fi
$mesh status; netstat -rn -f inet | head -12; sudo pfctl -a com.apple/sovmesh -s nat; sudo pfctl -a com.apple/sovmesh -sr
check "names work" 10 fresh example.com
check "names of a program that insists on a server" 5 name @1.1.1.1
check "our own server answers them all" 5 has '^10\.77\.0\.1$' dig +short +time=2 +tries=1 @1.1.1.1 hub.mesh A
check "nothing leaves by the network card" 1 no way --interface "$card"
check "nor over IPv6" 1 [ "$(seen 6)" = 0 ]
check "nor over IPv4 for a program that names the card" 1 [ "$(seen 4)" = 0 ]
# What really leaves: only packets of our own program. The hub is on the same
# computer, so its connections are known by their group, and the rules counted.
sudo pfctl -a com.apple/sovmesh -vsr | grep -A1 'group\|block'
t=$SECONDS; for _ in 1 2 3 4 5; do way > /dev/null; done; echo "5 pages took $((SECONDS - t)) s"
sudo kill -9 $(hubpid)
check "without the hub there is no internet" 1 no way
hub
was=$bad; check "it comes back with the hub" 45 home
if [ $was != $bad ]; then
  sudo tcpdump -c 40 -ni any udp port 53 > $H/t2 2>&1 & sleep 1
  for q in "@1.1.1.1 example.com" "@1.1.1.1 hub.mesh" "example.net"; do echo "dig $q: $(dig +short +time=6 +tries=1 $q A | tr '\n' ' ')"; done
  echo "without a name: $(curl -4 -s -o /dev/null -m 5 -w '%{http_code} %{local_ip}' --resolve www.apple.com:443:$(dig +short @1.1.1.1 www.apple.com A | tail -1) $site)"
  time fresh example.org; way; sudo killall tcpdump; cat $H/t2; scutil --dns | head -20
  sudo $H/mesh log -socket $H/s -all | tail -15; $mesh log -all | tail -8; sudo pfctl -ss | grep ':53 ' | head -20
  echo "after telling mDNSResponder"; sudo killall -HUP mDNSResponder; sleep 1; way; sudo killall mDNSResponder; sleep 3; way
fi
sudo launchctl kill SIGSTOP $label; sleep 1
check "a service that hangs lets nothing past" 1 no way
sudo launchctl kill SIGCONT $label
check "it goes on" 60 home
(for _ in $(seq 40); do curl -4 -s -o /dev/null -m 1 -w '%{http_code} %{local_ip}\n' $site; sleep .1; done) > $H/crash &
sleep 1; sudo launchctl kill SIGKILL $label; wait $! 
check "during a crash nothing goes past home" 1 no grep -q "[1-5]0.* $own" $H/crash
check "and it comes back by itself" 90 home
(for _ in $(seq 60); do curl -4 -s -o /dev/null -m 1 -w '%{http_code} %{local_ip}\n' $site; sleep .1; done) > $H/update &
p=$!; check "an update" 1 sudo $H/mesh install; wait $p
check "during it nothing goes past home" 1 no grep -q "[1-5]0.* $own" $H/update
check "and it works afterwards" 90 home
sudo pfctl -a com.apple/sovmesh -F all > /dev/null 2>&1
check "it notices when another program removes the block" 15 has block sudo pfctl -a com.apple/sovmesh -sr
$mesh use internet pause
check "a pause goes past home" 15 past
$mesh use internet on
check "and ends" 30 home
$mesh use internet off
check "switched off, everything is as before" 30 past
check "also the names" 10 fresh example.org
$mesh use internet on; check "on once more" 30 home
sudo launchctl kill SIGHUP $label; sudo launchctl bootout $label; sleep 2
check "it stays closed without the service" 1 no way
check "there is a way out" 5 sudo $mesh use internet off
check "and then everything is as before" 15 past
sudo $H/mesh install; $mesh use internet on; check "through home for the last part" 60 home
$mesh log -all | grep -iE 'through home|routes|card|block' | tail -20
check "the app is still there" 1 pgrep -f sovmesh.app/Contents/MacOS/sovmesh
screencapture -x screen2.png; pkill -f sovmesh.app/Contents/MacOS/sovmesh
check "it uninstalls" 5 sudo $mesh uninstall -purge
check "the internet works afterwards" 15 past
check "nothing is left" 1 [ ! -e $mesh -a ! -e "/Library/Application Support/sovmesh" -a ! -e /Library/LaunchDaemons/io.github.jehadbaeth.sovmesh.plist -a -z "$(grep 10.77 /etc/hosts)$(sudo pfctl -a com.apple/sovmesh -sr 2>/dev/null)" ]
[ $bad = 0 ] || { tail -40 $H/log; exit 1; }
