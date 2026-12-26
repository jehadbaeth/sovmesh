#!/bin/bash
# Installs, starts and removes the packages from dist/ in containers of three
# systems. Needs docker. Tests the real service only on GitHub's machine.
cd "$(dirname "$0")/../dist" || exit 1
try() { # IMAGE, INSTALL, REMOVE
  docker run --rm -v "$PWD:/dist:ro" "$1" sh -ec "
    { $2; } >/tmp/log 2>&1 || { tail -n 20 /tmp/log; exit 1; }
    /opt/sovmesh/lib/app/resources/mesh version
    test -s /usr/share/licenses/sovmesh/THIRD-PARTY-LICENCES.txt
    export LD_LIBRARY_PATH=/opt/sovmesh/lib/runtime/lib/server:/opt/sovmesh/lib/runtime/lib # Java finds its own parts
    ldd /opt/sovmesh/lib/app/*.so /opt/sovmesh/lib/runtime/lib/libawt_xawt.so /opt/sovmesh/lib/runtime/lib/libfontmanager.so 2>/dev/null | grep 'not found' && exit 1
    unset LD_LIBRARY_PATH
    { $3; } >/tmp/log 2>&1 || { tail -n 20 /tmp/log; exit 1; }
    test ! -e /opt/sovmesh" && echo "ok    $1" || { echo "FAIL  $1"; return 1; }
}
p=()
r=0; tar --zstd -xOf ./*.pkg.tar.zst .INSTALL | grep -A8 "post_upgrade()" | grep -q "Written by mesh install" && echo "ok    an update on Arch reaches the service" || { echo "FAIL  an update on Arch leaves the old service running"; r=1; }
try ubuntu:24.04 "apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends /dist/*.deb" "apt-get remove -y sovmesh" & p+=($!)
try fedora:latest "dnf install -y --setopt=install_weak_deps=False /dist/*.rpm" "dnf remove -y sovmesh" & p+=($!)
try archlinux:latest "pacman -Sy --noconfirm && pacman -U --noconfirm /dist/*.pkg.tar.zst" "pacman -R --noconfirm sovmesh" & p+=($!)
for i in "${p[@]}"; do wait "$i" || r=1; done
if [ -n "$GITHUB_ACTIONS" ]; then # a machine of its own, with systemd
  step() { # TEXT, COMMAND
    if bash -c "$2" >/tmp/step 2>&1; then echo "ok    $1"; return; fi
    echo "FAIL  $1"; tail -n 15 /tmp/step; mesh status; systemctl status mesh.service --no-pager -n 15; r=1
  }
  hub='for i in {1..50}; do mesh status | grep -q "is the hub" && exit; sleep 0.2; done; exit 1'
  sudo apt-get update -q >/dev/null
  step "install the package" "sudo apt-get install -y ./*.deb"
  step "set up the service" "sudo /opt/sovmesh/lib/app/resources/mesh install"
  step "make it the hub" "sleep 1; sudo mesh init -stun none"
  step "it is the hub" "$hub"
  before=$(systemctl show -p MainPID --value mesh.service)
  step "install the package again" "sudo apt-get install -y --reinstall ./*.deb"
  step "the service was restarted" "[ \"\$(systemctl show -p MainPID --value mesh.service)\" != $before ]"
  step "it is still the hub" "$hub"
  step "remove the package" "sudo apt-get remove -y sovmesh"
  step "the service is gone" "! systemctl is-active mesh.service && [ ! -e /etc/systemd/system/mesh.service ]"
  step "the names are gone" "! grep sovmesh /etc/hosts"
fi
exit $r
