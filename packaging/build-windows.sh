#!/bin/bash
# Makes the setup program for Windows in dist/. Runs on Windows in Git Bash and
# needs Go, a JDK 17 or newer in JAVA_HOME, and Inno Setup 6.
set -e; cd "$(dirname "$0")/.."
rm -rf dist; mkdir -p dist desktop/resources/windows-x64
to=desktop/resources/windows-x64
# The driver for the network interface, exactly as its authors have signed it.
# Its licence allows this next to a program that uses it as intended.
curl -sSfL --retry 3 -o dist/wintun.zip https://www.wintun.net/builds/wintun-0.14.1.zip
echo "07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51 *dist/wintun.zip" | sha256sum -c -
/c/Windows/System32/tar.exe -xf dist/wintun.zip -C dist
cp dist/wintun/bin/amd64/wintun.dll "$to/"
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$to/mesh.exe" ./cmd/mesh
{ packaging/licences.sh
  printf '\n%s\n%s\n' "================================================================" "wintun.dll (WireGuard LLC)"
  cat dist/wintun/LICENSE.txt; } > dist/THIRD-PARTY-LICENCES.txt
rm -rf dist/wintun dist/wintun.zip
(cd desktop && ../packaging/again.sh ./gradlew --console=plain -q createDistributable)
v=$("$to/mesh.exe" version)
iscc=$(command -v iscc || ls "/c/Program Files (x86)/Inno Setup 6/ISCC.exe")
MSYS2_ARG_CONV_EXCL='*' "$iscc" /Qp "/DVersion=$v" "packaging\\sovmesh.iss"
rm dist/THIRD-PARTY-LICENCES.txt
ls -l dist
