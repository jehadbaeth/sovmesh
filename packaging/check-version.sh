#!/bin/bash
# The version is written in three places. They and the tag must agree.
cd "$(dirname "$0")/.."
v=$(sed -n 's/.*Version = "\(.*\)".*/\1/p' engine/about.go)
grep -rq "VERSION = \"$v\"" desktop/src/main && grep -q "versionName = \"$v\"" android/app/build.gradle.kts && [ "${1:-v$v}" = "v$v" ] ||
  { echo "versions differ: engine $v, tag ${1:-none}, see also desktop/src/main and android/app/build.gradle.kts"; exit 1; }
echo "$v"
