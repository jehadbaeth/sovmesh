#!/bin/bash
# pagestest.sh MESH_BINARY: web pages on the hub and on another computer, who
# hears of them, and their pictures. It needs no root and does not touch the system.
[ -n "$INSIDE" ] || INSIDE=1 exec unshare -Urnm --pid --fork --kill-child --mount-proc "$0" "$(realpath "$1")" "$(mktemp -d)"
. "$(dirname "$0")/machines.sh"
mesh hub init >/dev/null; mesh a join $(mesh hub add laptop | grep -o 'mesh1-.*') >/dev/null; mesh b join $(mesh hub add phone | grep -o 'mesh1-.*') >/dev/null
until_ a phone direct && until_ b laptop direct; ok $? "a hub and two devices"
mkdir page; echo '<html><title>My &amp; Page</title>' > page/index.html; python3 -c 'import struct,zlib; c=lambda t,d: struct.pack(">I",len(d))+t+d+struct.pack(">I",zlib.crc32(t+d)); open("page/favicon.ico","wb").write(b"\x89PNG\r\n\x1a\n"+c(b"IHDR",struct.pack(">2I5B",16,16,8,2,0,0,0))+c(b"IDAT",zlib.compress((b"\0"+b"\xff\0\0"*16)*16))+c(b"IEND",b""))'; in_ hub python3 -m http.server 3010 -d page >/dev/null 2>&1 & sleep 0.5
mesh hub services off; mesh hub services on; for _ in {1..80}; do mesh a status | grep -q 'My & Page' && break; sleep 0.1; done
mesh a status | grep -q 'My & Page *http://10.77.0.1:3010'; ok $? "the hub finds its web page"
icon() { in_ $1 curl -s --unix-socket $1.sock http://mesh/icon?port=$2 | base64 -d 2>/dev/null | file - | grep -q "PNG image data, 16 x 16"; }
icon a 3010 && icon hub 3010 && ! icon a 7; ok $? "and its picture"
mesh hub access phone hub:7 >/dev/null; for _ in {1..50}; do mesh b status | grep -q 'My & Page' || break; sleep 0.1; done; ! mesh b status | grep -q 'My & Page'; ! icon b 3010; ok $? "and shows it only to those who may open it"
mesh hub access phone all >/dev/null; until_ a phone direct; until_ b laptop direct
mkdir page2; sed 's/My/Your/' page/index.html > page2/index.html; cp page/favicon.ico page2; for p in 3020 3021; do in_ a python3 -m http.server $p -d page2 >/dev/null 2>&1 & done; sleep 0.5
in_ a nft 'add table inet t; add chain inet t i { type filter hook input priority 0; }; add rule inet t i iifname "mesh0" tcp dport 3021 drop'
again() { mesh a services off; sleep 0.3; mesh a services on; }; again
A=$(mesh a status -json | python3 -c 'import json,sys; print(json.load(sys.stdin)["address"])')
for _ in {1..200}; do mesh b status | grep -q "Your & Page *http://$A:3020" && break; sleep 0.1; done; mesh b status | grep -q "Your & Page *http://$A:3020" && mesh hub status | grep -q "http://$A:3020"; ok $? "a page on a is known to b and the hub"
picture() { in_ $1 curl -s --unix-socket $1.sock "http://mesh/icon?port=$2&on=$3" | base64 -d 2>/dev/null | file - | grep -q "PNG image data, 16 x 16"; }
picture b 3020 $A && picture hub 3020 $A && picture a 3020 $A && ! picture b 3020 192.0.2.1; ok $? "and its picture"
for _ in {1..100}; do mesh a status -json | grep -q '"closed":true' && break; sleep 0.1; done
! mesh b status | grep -q ":3021" && mesh a status -json | python3 -c 'import json,sys; sys.exit([s["port"] for s in json.load(sys.stdin)["services"] if s.get("closed")]!=[3021])'; ok $? "one behind a firewall is not shown, and a knows why"
mesh hub access phone laptop:3021 >/dev/null; for _ in {1..80}; do mesh b status | grep -q ":3020" || break; sleep 0.1; done; ! mesh b status | grep -q ":3020"; ok $? "nor to a device that may not open it"; sleep 1.5; ! picture b 3020 $A; ok $? "which does not get the picture either"; mesh hub access phone all >/dev/null
sleep 11; mesh a services off; for _ in {1..150}; do mesh b status | grep -q ":3020" || break; sleep 0.1; done; ! mesh b status | grep -q ":3020" && mesh a status -json | grep -qv '"shows":true'; ok $? "a stops telling"
until_ a phone direct; until_ b laptop direct
if [ $fail != 0 ]; then for n in hub a b; do echo "--- $n"; mesh $n log -all | grep -E 'services|rules' | tail -12; mesh $n status; done; fi
exit $fail
