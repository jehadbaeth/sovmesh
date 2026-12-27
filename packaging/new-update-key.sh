#!/bin/bash
# Creates the key that signs updates and hands it to GitHub. Run it once. Every
# sovmesh installs only what this key has signed. Whoever has the key can put any
# program on all those devices, and without it nobody can update them.
set -e; cd "$(dirname "$0")/.."
key=${1:-$HOME/sovmesh-update-key.txt}; repo=${2:-jehadbaeth/sovmesh}
[ ! -e "$key" ] || { echo "$key exists already"; exit 1; }
gh auth status > /dev/null || exit 1
umask 077
new=$(go run ./packaging/sign new)
printf '%s\n' "$new" > "$key"
head -n 1 "$key" | tr -d '\n' | gh secret set UPDATE_KEY -R "$repo"
echo "Done. This half is public and belongs into engine/release.go:"
tail -n 1 "$key"
echo "Now keep a copy of $key in a safe place away from this computer. Nobody else may see it."
