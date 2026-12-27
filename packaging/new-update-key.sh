#!/bin/bash
# Creates the key that signs updates and hands it to GitHub. Run it once. Every
# sovmesh installs only what this key has signed. Whoever has the key can put any
# program on all those devices, and without it nobody can update them.
set -e
key=$(realpath -m "${1:-$HOME/sovmesh-update-key.txt}"); repo=${2:-jehadbaeth/sovmesh}
cd "$(dirname "$0")/.."
[ ! -e "$key" ] || { echo "$key exists already"; exit 1; }
gh auth status > /dev/null || exit 1
umask 077
new=$(go run ./packaging/sign new)
printf '%s\n' "$new" > "$key"
packaging/protect-update-key.sh "$key" "$repo"
echo "Done. This half is public and belongs into engine/release.go:"
tail -n 1 "$key"
echo "Now keep a copy of $key in a safe place away from this computer. Nobody else may see it."
