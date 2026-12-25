#!/bin/sh
# Installs the built app for this user, without root. "install.sh remove" undoes it.
set -e; cd "$(dirname "$0")"
to="$HOME/.local/opt/homemesh"; entry="$HOME/.local/share/applications/homemesh.desktop"
rm -rf "$to"; rm -f "$entry"
[ "$1" = remove ] && { rm -f "$HOME/.config/autostart/homemesh.desktop"; exit; }
mkdir -p "$(dirname "$to")" "$(dirname "$entry")"
cp -r build/compose/binaries/main/app/homemesh "$to"
cat > "$entry" <<END
[Desktop Entry]
Type=Application
Name=homemesh
Comment=Connects your own devices
Exec=$to/bin/homemesh
Icon=$to/lib/homemesh.png
Categories=Network;
StartupWMClass=io-github-jehadbaeth-homemesh-MainKt
END
echo "homemesh is in your application menu now"
