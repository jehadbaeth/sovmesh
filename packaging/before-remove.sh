#!/bin/sh
# Not on an update, which deb calls "upgrade" and rpm calls 1. The membership in
# the mesh stays in /var/lib/private/mesh, "mesh uninstall -purge" removes it too.
case "$1" in upgrade|failed-upgrade|1) exit 0 ;; esac
if head -n 1 /etc/systemd/system/mesh.service 2>/dev/null | grep -q '^# Written by mesh install'; then
  /opt/sovmesh/lib/app/resources/mesh uninstall || true
fi
exit 0
