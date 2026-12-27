#!/bin/bash
# Tests the desktop app with real services in a private folder. No root, no
# network interface, no window. Needs a build of mesh: test.sh MESH_BINARY [FOLDER FOR PICTURES]
set -e; mesh=$(realpath "$1"); cd "$(dirname "$0")"
grep -rq "VERSION = \"$("$mesh" version)\"" src/main || { echo "app and mesh have different versions"; exit 1; }
export MESH_TEST_DIR=$(d=$(mktemp -d); [ "$OS" != Windows_NT ] && echo "$d" || cygpath -m "$d") MESH_TEST_PORT=${MESH_TEST_PORT:-51977} XDG_CONFIG_HOME
XDG_CONFIG_HOME=$MESH_TEST_DIR/config
# Windows keeps the files of a program that has just ended for a moment. That is no failed test.
trap 'kill $(jobs -p) 2>/dev/null; wait 2>/dev/null; rm -rf "$MESH_TEST_DIR" 2>/dev/null || true' EXIT
# With MESH_TEST_NAMES=1 each service sees its own host name, for pictures.
declare -A host=([hub]=home-server [a]=laptop [b]=living-room)
for n in hub a b; do
  as=(); [ -z "$MESH_TEST_NAMES" ] || as=(unshare -Uru sh -c 'hostname "$0"; exec "$@"' "${host[$n]}")
  mkdir "$MESH_TEST_DIR/$n"; chmod 700 "$MESH_TEST_DIR/$n" 2>/dev/null || true # Windows has other rights
  # The service manager would start it again after "leave".
  (trap 'kill $p' TERM; while :; do "${as[@]}" "$mesh" run -tun "" -dir "$MESH_TEST_DIR/$n" -socket "$MESH_TEST_DIR/$n.sock" 2>"$MESH_TEST_DIR/$n.log" & p=$!; wait $p; done) &
done
# On a desktop bus of its own, or it would talk to the app of the person testing.
bus="dbus-run-session --"; [ "$OS" != Windows_NT ] || bus=
r=0; $bus ./gradlew --no-daemon test --rerun --console=plain -q || r=$?
[ -z "$2" ] || cp "$MESH_TEST_DIR"/shots/*.png "$2"
[ $r = 0 ] || grep -hE -A1 "<testcase|<failure" build/test-results/test/*.xml | grep -B1 -A3 "<failure" | cut -c1-900
[ $r = 0 ] || for f in "$MESH_TEST_DIR"/*.log; do echo "--- $f"; tail -n 5 "$f"; done
exit $r
