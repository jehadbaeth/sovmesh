#!/bin/sh
# Builds the desktop app with the mesh program inside into build/compose/binaries.
# Needs a JDK 17 or newer with jpackage in JAVA_HOME.
set -e; cd "$(dirname "$0")"
mkdir -p resources/linux-x64
(cd .. && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o desktop/resources/linux-x64/mesh ./cmd/mesh)
app=build/compose/binaries/main/app/sovmesh
rm -rf "$app" # Gradle does not notice when only the program inside has changed
../packaging/again.sh ./gradlew --console=plain -q createDistributable
chmod 755 "$app/lib/app/resources/mesh" # the packager drops this right
"$app/lib/app/resources/mesh" version > /dev/null
cmp resources/linux-x64/mesh "$app/lib/app/resources/mesh"
echo "built: $(pwd)/build/compose/binaries/main/app/sovmesh"
