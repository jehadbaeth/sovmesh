#!/bin/bash
# fast.sh [PARTS]: all Go tests of the engine with the race detector, split into
# parts that run at the same time. Each part has its own network, so the fixed
# ports of the tests do not collide. It needs unprivileged user namespaces.
cd "$(dirname "$0")/.." || exit 1
parts=${1:-6}; w=$(mktemp -d); trap 'rm -rf "$w"' EXIT
go test -race -c -o "$w/t" ./engine || exit 1
mapfile -t all < <("$w/t" -test.list . | grep ^Test)
cd engine || exit 1
for ((p = 0; p < parts; p++)); do
  names=; for ((i = p; i < ${#all[@]}; i += parts)); do names+="|${all[i]}"; done
  unshare -Urn sh -c 'ip link set lo up; exec "$@"' - "$w/t" -test.timeout 170s -test.run "^(${names#|})\$" > "$w/$p.log" 2>&1 &
  pids[p]=$!
done
bad=0
for ((p = 0; p < parts; p++)); do wait "${pids[p]}" || { bad=1; grep -v "^20" "$w/$p.log" | tail -40; }; done
echo "${#all[@]} tests, $([ $bad = 0 ] && echo all passed || echo FAILED)"
exit $bad
