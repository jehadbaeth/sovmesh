#!/bin/sh
# Installs the built app for this user, without root. "install.sh remove" undoes it.
set -e; cd "$(dirname "$0")"
to="$HOME/.local/opt/sovmesh"; entry="$HOME/.local/share/applications/sovmesh.desktop"
rm -rf "$to"; rm -f "$entry"
# Until 0.6 it had another name. Its autostart entry moves along, its shortcuts too.
old=homemesh; auto="$HOME/.config/autostart"; conf="${XDG_CONFIG_HOME:-$HOME/.config}"
if [ -f "$HOME/.local/opt/$old/lib/app/resources/mesh" ]; then
  [ ! -f "$auto/$old.desktop" ] || { sed "s/$old/sovmesh/g" "$auto/$old.desktop" > "$auto/sovmesh.desktop"; rm "$auto/$old.desktop"; }
  [ ! -f "$conf/$old/shortcuts.json" ] || [ -e "$conf/sovmesh" ] || mv "$conf/$old" "$conf/sovmesh"
  rm -rf "$HOME/.local/opt/$old"; rm -f "$HOME/.local/share/applications/$old.desktop"
fi
[ "$1" = remove ] && { rm -f "$HOME/.config/autostart/sovmesh.desktop"; exit; }
mkdir -p "$(dirname "$to")" "$(dirname "$entry")"
cp -r build/compose/binaries/main/app/sovmesh "$to"
cat > "$entry" <<END
[Desktop Entry]
Type=Application
Name=sovmesh
Comment=Connects your own devices
Exec=$to/bin/sovmesh
Icon=$to/lib/sovmesh.png
Categories=Network;
StartupWMClass=io-github-jehadbaeth-sovmesh-MainKt
END
echo "sovmesh is in your application menu now"
