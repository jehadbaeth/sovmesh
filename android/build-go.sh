#!/bin/sh
# Builds the engine for Android into app/libs. Needs gomobile, the SDK and the NDK.
set -e; cd "$(dirname "$0")/.."
mkdir -p android/app/libs
exec gomobile bind -target="${TARGETS:-android/arm64,android/arm,android/amd64}" -androidapi 25 -ldflags='-s -w' -o android/app/libs/mesh.aar ./mobile
