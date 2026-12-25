#!/bin/bash
# Installs, starts and removes the packages from dist/ in containers of three
# systems. Needs docker. Tests the real service only on GitHub's machine.
cd "$(dirname "$0")/../dist" || exit 1
try() { # IMAGE, INSTALL, REMOVE
  docker run --rm -v "$PWD:/dist:ro" "$1" sh -ec "
    { $2; } >/tmp/log 2>&1 || { tail -n 20 /tmp/log; exit 1; }
    /opt/sovmesh/lib/app/resources/mesh version
    test -s /usr/share/licenses/sovmesh/THIRD-PARTY-LICENCES.txt
    ldd /opt/sovmesh/lib/app/*.so /opt/sovmesh/lib/runtime/lib/libawt_xawt.so /opt/sovmesh/lib/runtime/lib/libfontmanager.so 2>/dev/null | grep 'not found' && exit 1
    { $3; } >/tmp/log 2>&1 || { tail -n 20 /tmp/log; exit 1; }
    test ! -e /opt/sovmesh" && echo "ok    $1" || { echo "FAIL  $1"; return 1; }
}
p=()
try ubuntu:24.04 "apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends /dist/*.deb" "apt-get remove -y sovmesh" & p+=($!)
try fedora:latest "dnf install -y --setopt=install_weak_deps=False /dist/*.rpm" "dnf remove -y sovmesh" & p+=($!)
try archlinux:latest "pacman -Sy --noconfirm && pacman -U --noconfirm /dist/*.pkg.tar.zst" "pacman -R --noconfirm sovmesh" & p+=($!)
r=0; for i in "${p[@]}"; do wait "$i" || r=1; done
if [ -n "$GITHUB_ACTIONS" ]; then # a machine of its own, with systemd
  set -e
  sudo apt-get update -q >/dev/null; sudo apt-get install -y ./*.deb >/dev/null
  sudo /opt/sovmesh/lib/app/resources/mesh install >/dev/null; sleep 2
  sudo mesh init >/dev/null; mesh status | grep -q "hub"
  sudo apt-get install -y --reinstall ./*.deb >/dev/null; sleep 3 # an update keeps the mesh and restarts the service
  mesh status | grep -q "hub"
  sudo apt-get remove -y sovmesh >/dev/null
  ! systemctl is-active -q mesh.service; ! grep -q sovmesh /etc/hosts; echo "ok    service in the package"
fi
exit $r
