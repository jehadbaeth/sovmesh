#!/bin/bash
# Prints the licences of everything that the released files contain.
set -eo pipefail; cd "$(dirname "$0")/.."
echo "sovmesh contains the following work of others. Our own licence is in LICENSE."
line() { printf '\n%s\n%s\n' "================================================================" "$1"; }
parts="./cmd/mesh ./mobile"; [ "$(go env GOOS)" != windows ] || parts=./cmd/mesh
modules=$(CGO_ENABLED=0 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}' $parts | sort -u)
for m in $modules; do
  dir=$(go list -m -f '{{.Dir}}' "$m"); found=
  for f in "$dir"/LICENSE* "$dir"/COPYING* "$dir"/NOTICE*; do
    [ -f "$f" ] || continue
    line "$m, $(basename "$f")"; cat "$f"; found=1
  done
  [ -n "$found" ] || { echo "no licence found for $m" >&2; exit 1; }
done
line "The Go standard library"; cat "$(go env GOROOT)/LICENSE" 2>/dev/null || cat /usr/share/licenses/go/LICENSE
line "Used by the apps, under the Apache License 2.0 (text below):
Compose Multiplatform, Kotlin and Skiko (JetBrains), Jetpack libraries (The Android Open Source Project),
ZXing, ZXing Android Embedded (Journey Mobile)"
cat "$(go list -m -f '{{.Dir}}' github.com/google/btree)/LICENSE"
line "Used by the desktop app, under the MIT License:
dbus-java (David M. and others), SLF4J (QOS.ch)"
cat packaging/mit.txt
line "Used by the desktop app:
JSON-java (org.json) is in the public domain. Skia (Google) is under the BSD 3-Clause License.
The Java runtime (OpenJDK) is under the GPL 2 with the Classpath Exception. Its licences are in lib/runtime/legal."
