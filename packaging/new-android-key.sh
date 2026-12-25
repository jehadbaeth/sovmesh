#!/bin/bash
# Creates the key that signs the Android app and hands it to GitHub. Run it once.
# Android updates an app only if the new version has the same key. Whoever has
# the key can publish updates in your name, and without it nobody can.
set -e
key=${1:-$HOME/sovmesh-android-key.p12}; repo=${2:-jehadbaeth/sovmesh}
[ ! -e "$key" ] || { echo "$key exists already"; exit 1; }
read -rsp "New password for the key, at least 12 characters: " p; echo
read -rsp "Once more: " q; echo
[ "$p" = "$q" ] && [ ${#p} -ge 12 ] || { echo "too short, or not the same twice"; exit 1; }
umask 077
KEYPASS=$p keytool -genkeypair -keystore "$key" -storetype PKCS12 -storepass:env KEYPASS -alias sovmesh -keyalg RSA -keysize 4096 -validity 20000 -dname CN=sovmesh
base64 -w0 "$key" | gh secret set ANDROID_KEYSTORE -R "$repo"
printf %s "$p" | gh secret set ANDROID_KEYSTORE_PASSWORD -R "$repo"
echo "Done. Now keep a copy of $key and its password in a safe place away from this computer."
