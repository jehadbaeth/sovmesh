#!/bin/bash
# Makes everything for Linux in dist/: packages, and an archive with only the
# command line program. Needs Go and a JDK 17 or newer in JAVA_HOME.
set -e; cd "$(dirname "$0")/.."
rm -rf dist; mkdir dist
packaging/licences.sh > dist/THIRD-PARTY-LICENCES.txt
desktop/build.sh
export VERSION; VERSION=$(desktop/resources/linux-x64/mesh version)
for a in amd64 arm64; do
  d=dist/sovmesh-$VERSION-linux-$a; mkdir "$d"
  CGO_ENABLED=0 GOOS=linux GOARCH=$a go build -trimpath -ldflags='-s -w' -o "$d/mesh" ./cmd/mesh
  cp LICENSE README.md dist/THIRD-PARTY-LICENCES.txt "$d"
  tar -C dist --owner=0 --group=0 -czf "$d.tar.gz" "$(basename "$d")"; rm -r "$d"
done
for p in deb rpm archlinux; do GOTOOLCHAIN=auto go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2 package -f packaging/nfpm.yaml -p $p -t dist/; done
ls -l dist
