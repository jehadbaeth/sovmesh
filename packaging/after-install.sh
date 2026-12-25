#!/bin/sh
# The app sets up the background service when the person asks for it. If it is
# there already, it gets the new version, or security fixes would not reach it.
if head -n 1 /etc/systemd/system/mesh.service 2>/dev/null | grep -q '^# Written by mesh install'; then
  names=true; [ -e /etc/systemd/system/mesh-names.path ] || names=false
  /opt/sovmesh/lib/app/resources/mesh install -names=$names || echo "The service was not updated. Open sovmesh to do it."
fi
exit 0
