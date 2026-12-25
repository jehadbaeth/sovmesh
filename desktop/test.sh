#!/bin/bash
# Tests the desktop app with real services in a private folder. No root, no
# network interface, no window. Needs a build of mesh: test.sh MESH_BINARY [FOLDER FOR PICTURES]
set -e; mesh=$(realpath "$1"); cd "$(dirname "$0")"
grep -rq "VERSION = \"$("$mesh" version)\"" src/main || { echo "app and mesh have different versions"; exit 1; }
export MESH_TEST_DIR=$(mktemp -d) MESH_TEST_PORT=${MESH_TEST_PORT:-51977} XDG_CONFIG_HOME
XDG_CONFIG_HOME=$MESH_TEST_DIR/config
trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$MESH_TEST_DIR"' EXIT
for n in hub a b; do
  mkdir -m 700 "$MESH_TEST_DIR/$n"
  # The service manager would start it again after "leave".
  (trap 'kill $p' TERM; while :; do "$mesh" run -tun "" -dir "$MESH_TEST_DIR/$n" -socket "$MESH_TEST_DIR/$n.sock" 2>"$MESH_TEST_DIR/$n.log" & p=$!; wait $p; done) &
done
# On a desktop bus of its own, or it would talk to the app of the person testing.
r=0; dbus-run-session -- ./gradlew --no-daemon test --rerun --console=plain -q || r=$?
[ -z "$2" ] || cp "$MESH_TEST_DIR"/shots/*.png "$2"
[ $r = 0 ] || for f in "$MESH_TEST_DIR"/*.log; do echo "--- $f"; tail -n 5 "$f"; done
exit $r
