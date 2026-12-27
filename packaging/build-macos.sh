#!/bin/bash
# Makes the disk image for macOS in dist/, for the kind of Mac it runs on. Needs
# Go and a JDK 17 or newer in JAVA_HOME.
#
# Nothing is signed by a publisher that Apple knows, which costs money each year.
# "codesign -s -" only gives it the seal without which it would not start at all.
set -e; cd "$(dirname "$0")/.."
arch=$(uname -m); kind=arm64; name=apple-silicon; [ "$arch" = arm64 ] || { kind=x64; name=intel; }
rm -rf dist; mkdir -p dist/image desktop/build/icon.iconset; to=desktop/resources/macos-$kind; mkdir -p "$to"
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$to/mesh" ./cmd/mesh
for s in 16 32 128 256; do
  sips -z $s $s desktop/src/main/resources/icon.png --out desktop/build/icon.iconset/icon_${s}x$s.png > /dev/null
  [ $s = 256 ] || sips -z $((s * 2)) $((s * 2)) desktop/src/main/resources/icon.png --out desktop/build/icon.iconset/icon_${s}x$s@2x.png > /dev/null
done
iconutil -c icns -o desktop/build/icon.icns desktop/build/icon.iconset
(cd desktop && ../packaging/again.sh ./gradlew --console=plain -q createDistributable)
app=dist/image/sovmesh.app; cp -R desktop/build/compose/binaries/main/app/sovmesh.app "$app"
inside=$(find "$app" -name mesh -type f); chmod 755 "$inside" # the packager drops this right
packaging/licences.sh > "$app/Contents/Resources/THIRD-PARTY-LICENCES.txt"; cp LICENSE "$app/Contents/Resources/LICENSE.txt"
v=$("$inside" version); [ "$v" = "$(packaging/check-version.sh)" ]
/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $v" "$app/Contents/Info.plist"
codesign --force --deep -s - "$app"; codesign --verify --deep --strict "$app"
ln -s /Applications dist/image/Applications
hdiutil create -quiet -volname sovmesh -srcfolder dist/image -ov -format UDZO "dist/sovmesh-$v-macos-$name.dmg"
rm -rf dist/image; ls -l dist
