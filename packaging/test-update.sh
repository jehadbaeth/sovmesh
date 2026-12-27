#!/bin/bash
# Updates a real service on Linux, macOS or Windows (in Git Bash, after
# build-windows.sh). The versions are made up and come from a server on this
# computer, with a key made for this run. It installs a service and removes it
# again, so it is only for a machine that is thrown away, such as those of GitHub.
[ -n "$GITHUB_ACTIONS" ] || { echo "This installs and removes the service. Only for GitHub's machines."; exit 1; }
cd "$(dirname "$0")/.." || exit 1
W=$(mktemp -d); bad=0; os=$(go env GOOS); arch=$(go env GOARCH); from=http://127.0.0.1:8099; E=github.com/jehadbaeth/sovmesh/engine
sudo=sudo; py=python3; exe=; root=$W; mesh=/usr/local/bin/mesh
[ "$os" = windows ] && { sudo=; py=python; exe=.exe; W=$(cygpath -m "$W"); root=$(cygpath -u "$W"); mesh="/c/Program Files/sovmesh/app/resources/mesh.exe"; export MSYS2_ARG_CONV_EXCL='*'; }
logs() {
  "$mesh" status -json | head -c 1800; echo
  case $os in
    linux) sudo journalctl -u mesh-update -u mesh --no-pager -n 25 ;;
    darwin) sudo tail -n 20 "/Library/Application Support/sovmesh/state/update/update.log" ;;
    windows) tail -n 20 /c/ProgramData/sovmesh/state/update/update.log; tail -n 15 /c/ProgramData/sovmesh/state/update/setup.log ;;
  esac
}
ok() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; bad=1; logs; fi; }
{ read -r secret; read -r public; } < <(go run ./packaging/sign new | tr -d '\r')
flags="-X $E.updateKeys=$public -X $E.updateFrom=$from"
mkdir -p "$root/www"
# Without asking for the name of this computer, which hangs on some Macs.
cat > "$root/www.py" <<'P'
import functools, http.server, socketserver, sys
socketserver.ThreadingTCPServer.allow_reuse_address = True
h = functools.partial(http.server.SimpleHTTPRequestHandler, directory=sys.argv[1])
socketserver.ThreadingTCPServer(("127.0.0.1", 8099), h).serve_forever()
P
$py "$W/www.py" "$W/www" >/dev/null 2>&1 & web=$!
trap 'kill $web; rm -rf "$root"' EXIT

archive() { # VERSION PROGRAM: what a person would download for this system
  local d="$root/www/download/v$1" n; mkdir -p "$d"
  case $os in
    linux) n=sovmesh-$1-linux-$arch; mkdir -p "$W/$n"; cp "$2" "$W/$n/mesh"; chmod 755 "$W/$n/mesh"; tar -C "$W" -czf "$d/$n.tar.gz" "$n" ;;
    darwin) n=$W/i$1; mkdir -p "$n/sovmesh.app/Contents/app/resources"; cp "$2" "$n/sovmesh.app/Contents/app/resources/mesh"; chmod 755 "$n/sovmesh.app/Contents/app/resources/mesh"; echo "$1" > "$n/sovmesh.app/Contents/version"
      hdiutil create -quiet -volname sovmesh -srcfolder "$n" -format UDZO "$d/sovmesh-$1-macos-$([ "$arch" = arm64 ] && echo apple-silicon || echo intel).dmg" ;;
    windows) find desktop/build/compose/binaries/main/app/sovmesh -name mesh.exe | while read -r f; do cp "$2" "$f"; done
      mkdir -p dist; [ -e dist/THIRD-PARTY-LICENCES.txt ] || { echo test > dist/THIRD-PARTY-LICENCES.txt; }
      sed 's/^Compression=.*/Compression=none/; s/^SolidCompression=.*/SolidCompression=no/; s/^OutputDir=.*/OutputDir=..\\update-test/' packaging/sovmesh.iss > packaging/update-test.iss
      "/c/Program Files (x86)/Inno Setup 6/ISCC.exe" /Qp "/DVersion=$1" 'packaging\update-test.iss' && mv "update-test/sovmesh-$1-windows-setup.exe" "$d/"
      rm -f packaging/update-test.iss dist/THIRD-PARTY-LICENCES.txt ;;
  esac
}
package() { # VERSION PROGRAM, a deb with the same scripts as the real one
  local p="$W/p$1"; mkdir -p "$p/DEBIAN" "$p/opt/sovmesh/lib/app/resources"; cp "$2" "$p/opt/sovmesh/lib/app/resources/mesh"; chmod 755 "$p/opt/sovmesh/lib/app/resources/mesh"
  printf 'Package: sovmesh\nVersion: %s\nArchitecture: amd64\nMaintainer: test\nDescription: test\n' "$1" > "$p/DEBIAN/control"
  install -m 755 packaging/after-install.sh "$p/DEBIAN/postinst"; install -m 755 packaging/before-remove.sh "$p/DEBIAN/prerm"
  dpkg-deb --root-owner-group -Znone -b "$p" "$W/www/download/v$1/sovmesh_$1_amd64.deb" >/dev/null
}
publish() { UPDATE_KEY=$secret go run -ldflags "$flags" ./packaging/sign "$W/www/download/v$1" "$1" || bad=1; }
newest() { rm -rf "$root/www/latest"; mkdir -p "$root/www/latest/download"; cp "$root/www/download/v$1"/release.json* "$root/www/latest/download/"; }
is() { "$mesh" status -json | $py -c 'import json,sys; s=json.load(sys.stdin); sys.exit(not (s["me"]["version"]==sys.argv[1] and s["role"]=="hub"))' "$1"; }
wait_is() { for _ in {1..80}; do is "$1" 2>/dev/null && return; sleep 0.5; done; return 1; }
pid() {
  case $os in
    linux) systemctl show -p MainPID --value mesh.service ;;
    darwin) sudo launchctl print system/io.github.jehadbaeth.sovmesh | awk '/^\tpid =/{print $3}' ;;
    windows) powershell -NoProfile -Command "(Get-CimInstance Win32_Service -Filter \"Name='sovmesh'\").ProcessId" | tr -d '\r' ;;
  esac
}

for v in 98.0.0 98.0.1; do CGO_ENABLED=0 go build -ldflags "$flags -X $E.Version=$v" -o "$W/mesh-$v$exe" ./cmd/mesh; done
# This one can be installed, but its service ends at once.
if [ "$os" = windows ]; then
  mkdir -p "$root/broken"; cat > "$root/broken/main.go" <<'X'
package main

import (
	"os"
	"os/exec"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] == "run" {
		os.Exit(1)
	}
	_ = exec.Command("sc.exe", "start", "sovmesh").Run()
}
X
  go build -o "$W/mesh-98.0.2.exe" "$W/broken/main.go"
else
  cat > "$W/mesh-98.0.2" <<'X'
#!/bin/sh
[ "$1" = install ] || exit 1
to=/usr/local/bin/mesh; [ -d /Library/LaunchDaemons ] && to="/Library/Application Support/sovmesh/bin/mesh"
install -m 755 "$0" "$to.new" && mv -f "$to.new" "$to"
if [ -d /Library/LaunchDaemons ]; then launchctl kickstart -k system/io.github.jehadbaeth.sovmesh; else systemctl restart --no-block mesh.service; fi
exit 0
X
fi
for v in 98.0.0 98.0.1 98.0.2; do archive $v "$W/mesh-$v$exe"; [ "$os$arch" = linuxamd64 ] && package $v "$W/mesh-$v"; publish $v; done
ls -l "$root"/www/download/*

held() { # Somebody without rights can keep a file open. Then nothing may change, and the service has to go on.
  powershell -NoProfile -Command '$f = [IO.File]::Open("$env:ProgramFiles\sovmesh\app\resources\wintun.dll", "Open", "Read", "Read"); Start-Sleep 60' & local p=$!
  sleep 5; "$copy" update > "$W/out" 2>&1; [ $? != 0 ] && grep -q "files of sovmesh open" "$W/out"; ok $? "a file is held open: the update says so: $(tail -n 1 "$W/out" | cut -c1-150)"
  wait_is 98.0.0; ok $? "and the old version goes on"; wait $p
}
round() { # NAME
  newest 98.0.0; $sudo "$mesh" update check | grep -q "newest one"; ok $? "$1: nothing new"
  newest 98.0.1; $sudo "$mesh" update check | grep -q "98.0.1 is there"; ok $? "$1: it sees the new version"
  is 98.0.0; ok $? "$1: and does not install it by itself"
  [ "$os" != windows ] || held
  $sudo "$copy" update; wait_is 98.0.1; ok $? "$1: the update works, still the hub"
  before=$(pid); sleep 5; [ -n "$before" ] && [ "$(pid)" = "$before" ]; ok $? "$1: and then it is quiet"
  newest 98.0.2; $sudo "$copy" update > "$W/out" 2>&1; [ $? != 0 ] && grep -q "98.0.1 is back" "$W/out"; ok $? "$1: a version that does not start: $(tail -n 1 "$W/out" | cut -c1-150)"
  wait_is 98.0.1; ok $? "$1: the old one is back, still the hub"
  before=$(pid); $sudo "$mesh" update install; sleep 12; is 98.0.1 && [ "$(pid)" = "$before" ]; ok $? "$1: and it is not tried again by itself"
}
copy="$W/mesh-98.0.1$exe"; [ "$os" = windows ] && { copy="$W/other.exe"; cp "$W/mesh-98.0.1.exe" "$copy"; } # the setup program ends every mesh.exe
case $os in
  linux)
    sudo "$W/mesh-98.0.0" install >/dev/null; sudo mesh init -stun none; sleep 2
    round archive
    sudo mesh uninstall -purge >/dev/null; [ ! -e /etc/systemd/system/mesh-update.path ] && [ ! -e /var/lib/mesh-update ]; ok $? "nothing of it is left"
    if [ "$arch" = amd64 ]; then
      sudo dpkg -i "$W/www/download/v98.0.0/sovmesh_98.0.0_amd64.deb" >/dev/null; sudo /opt/sovmesh/lib/app/resources/mesh install >/dev/null; sudo mesh init -stun none; sleep 2
      round package
      [ "$(dpkg-query -W -f '${Version}' sovmesh)" = 98.0.1 ]; ok $? "package: the system knows the right version"
      sudo mesh update tell; sudo dpkg -r sovmesh >/dev/null
    fi ;;
  darwin)
    sudo rm -rf /Applications/sovmesh.app; cp -R "$W/i98.0.0/sovmesh.app" /Applications/
    sudo /Applications/sovmesh.app/Contents/app/resources/mesh install >/dev/null; sudo "$mesh" init -stun none; sleep 2
    round image
    [ "$(cat /Applications/sovmesh.app/Contents/version)" = 98.0.1 ] && [ ! -e /Applications/sovmesh.app.old ] && [ ! -e /Applications/sovmesh.app.new ]; ok $? "the app was replaced too"
    [ "$(stat -f %Su /Applications/sovmesh.app)" = "$USER" ]; ok $? "and still belongs to the same person"
    mount | grep -c sovmesh.*image; ! mount | grep -q 'sovmesh.*image'; ok $? "no disk image is left open"
    sudo "$mesh" uninstall -purge >/dev/null; sudo rm -rf /Applications/sovmesh.app ;;
  windows)
    "$W/www/download/v98.0.0/sovmesh-98.0.0-windows-setup.exe" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /TASKS=incoming; sleep 2; "$mesh" leave; sleep 8; "$mesh" init -stun none -port 41944; sleep 2
    powershell -NoProfile -Command 'Start-Process "$env:ProgramFiles\sovmesh\sovmesh.exe"; Start-Sleep 12; Get-Process sovmesh | Format-Table Id, SessionId'
    round setup
    powershell -NoProfile -Command 'Start-Sleep 5; Get-Process sovmesh | Format-Table Id, SessionId; exit [int]-not (Get-Process sovmesh -ErrorAction SilentlyContinue)'; ok $? "the window came back"
    powershell -NoProfile -Command 'exit [int]-not (Get-NetFirewallRule -DisplayName "sovmesh, services for my devices" -ErrorAction SilentlyContinue)'; ok $? "the choice for the firewall has stayed"
    "/c/Program Files/sovmesh/unins000.exe" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART; sleep 5; rm -rf update-test ;;
esac
exit $bad
