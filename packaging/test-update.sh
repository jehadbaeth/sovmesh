#!/bin/bash
# Updates a real service, once from the archive and once from a package. The
# versions are made up and come from a server on this computer, with a key made
# for this run. It installs a service and removes it again, so it is only for a
# machine that is thrown away, such as those of GitHub.
[ -n "$GITHUB_ACTIONS" ] || { echo "This installs and removes the service. Only for GitHub's machines."; exit 1; }
cd "$(dirname "$0")/.." || exit 1
W=$(mktemp -d); bad=0; arch=$(go env GOARCH); from=http://127.0.0.1:8099; E=github.com/jehadbaeth/sovmesh/engine
ok() { if [ "$1" = 0 ]; then echo "ok    $2"; else echo "FAIL  $2"; bad=1; mesh status -json | head -c 1500; sudo journalctl -u mesh-update -u mesh --no-pager -n 25; fi; }
{ read -r secret; read -r public; } < <(go run ./packaging/sign new)
flags="-X $E.updateKeys=$public -X $E.updateFrom=$from"
mkdir -p "$W/www/latest"; python3 -m http.server 8099 --bind 127.0.0.1 -d "$W/www" >/dev/null 2>&1 & web=$!
trap 'kill $web; rm -rf "$W"' EXIT

archive() { # VERSION PROGRAM
  local d="$W/www/download/v$1" n=sovmesh-$1-linux-$arch; mkdir -p "$d" "$W/$n"; cp "$2" "$W/$n/mesh"; chmod 755 "$W/$n/mesh"
  tar -C "$W" -czf "$d/$n.tar.gz" "$n"
}
package() { # VERSION PROGRAM, the same scripts as in the real one
  local p="$W/p$1"; mkdir -p "$p/DEBIAN" "$p/opt/sovmesh/lib/app/resources" "$W/www/download/v$1"; cp "$2" "$p/opt/sovmesh/lib/app/resources/mesh"; chmod 755 "$p/opt/sovmesh/lib/app/resources/mesh"
  printf 'Package: sovmesh\nVersion: %s\nArchitecture: amd64\nMaintainer: test\nDescription: test\n' "$1" > "$p/DEBIAN/control"
  install -m 755 packaging/after-install.sh "$p/DEBIAN/postinst"; install -m 755 packaging/before-remove.sh "$p/DEBIAN/prerm"
  dpkg-deb --root-owner-group -Znone -b "$p" "$W/www/download/v$1/sovmesh_$1_amd64.deb" >/dev/null
}
publish() { UPDATE_KEY=$secret go run -ldflags "$flags" ./packaging/sign "$W/www/download/v$1" "$1" || bad=1; }
newest() { rm -f "$W/www/latest/download"; ln -s "../download/v$1" "$W/www/latest/download"; }
is() { mesh status -json | python3 -c 'import json,sys; s=json.load(sys.stdin); sys.exit(not (s["me"]["version"]==sys.argv[1] and s["role"]=="hub"))' "$1"; }

for v in 98.0.0 98.0.1; do CGO_ENABLED=0 go build -ldflags "$flags -X $E.Version=$v" -o "$W/mesh-$v" ./cmd/mesh; done
# This one can be installed, but its service ends at once.
cat > "$W/mesh-98.0.2" <<'X'
#!/bin/sh
[ "$1" = install ] || exit 1
install -m 755 "$0" /usr/local/bin/mesh.new && mv -f /usr/local/bin/mesh.new /usr/local/bin/mesh && systemctl restart --no-block mesh.service
X
for v in 98.0.0 98.0.1 98.0.2; do archive $v "$W/mesh-$v"; [ "$arch" = amd64 ] && package $v "$W/mesh-$v"; publish $v; done

round() { # NAME
  newest 98.0.0; mesh update check | grep -q "newest one"; ok $? "$1: nothing new"
  newest 98.0.1; mesh update check | grep -q "98.0.1 is there"; ok $? "$1: it sees the new version"
  is 98.0.0; ok $? "$1: and does not install it by itself"
  sudo mesh update; is 98.0.1; ok $? "$1: the update works, still the hub"
  before=$(systemctl show -p MainPID --value mesh.service); sleep 5
  [ "$(systemctl show -p MainPID --value mesh.service)" = "$before" ]; ok $? "$1: and then it is quiet"
  newest 98.0.2; sudo mesh update > "$W/out" 2>&1; [ $? != 0 ] && grep -q "98.0.1 is back" "$W/out"; ok $? "$1: a version that does not start: $(tail -n 1 "$W/out" | cut -c1-150)"
  for _ in {1..20}; do is 98.0.1 && break; sleep 0.5; done; is 98.0.1; ok $? "$1: the old one is back, still the hub"
  sudo mesh update install; sleep 12; is 98.0.1 && [ "$(systemctl show -p Result --value mesh.service)" = success ] && ! systemctl is-active -q mesh-update; ok $? "$1: and it is not tried again by itself"
}
sudo "$W/mesh-98.0.0" install >/dev/null; sudo mesh init -stun none; sleep 2
round archive
sudo mesh uninstall -purge >/dev/null; [ ! -e /etc/systemd/system/mesh-update.path ] && [ ! -e /var/lib/mesh-update ]; ok $? "nothing of it is left"
if [ "$arch" = amd64 ]; then
  sudo dpkg -i "$W/www/download/v98.0.0/sovmesh_98.0.0_amd64.deb" >/dev/null; sudo /opt/sovmesh/lib/app/resources/mesh install >/dev/null; sudo mesh init -stun none; sleep 2
  round package
  [ "$(dpkg-query -W -f '${Version}' sovmesh)" = 98.0.1 ]; ok $? "package: the system knows the right version"
  sudo mesh update tell; sudo dpkg -r sovmesh >/dev/null
fi
exit $bad
